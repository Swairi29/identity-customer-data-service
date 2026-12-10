/*
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/source/apikey"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	dbmodel "github.com/wso2/identity-customer-data-service/internal/system/database/model"
	"github.com/wso2/identity-customer-data-service/internal/system/database/provider"
	"github.com/wso2/identity-customer-data-service/internal/system/database/scripts"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

const (
	testOrgID   = "org-1"
	testIconURL = "https://cdn.example.com/icon.png"
)

// Setup helpers
// newTestDB gives the test a fresh SQLite database with the CDS schema.
func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	require.NoError(t, log.Init("ERROR"))
	testDB, err := setup.SetupTestSQLite()
	require.NoError(t, err)
	provider.SetTestDB(testDB.DB, database.TypeSQLite)
	t.Cleanup(func() {
		provider.SetTestDB(nil, "")
		testDB.Terminate()
	})
	return testDB.DB
}

func newSource(orgID, name string) model.SourceRecord {
	now := time.Now().UTC().Truncate(time.Microsecond)
	return model.SourceRecord{
		SourceID:    uuid.New().String(),
		OrgID:       orgID,
		Name:        name,
		Type:        model.TypeApplication,
		Description: "Events from the mobile apps",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

func newKey(t *testing.T) (KeyRecord, string) {
	t.Helper()
	value, hash, err := apikey.Generate()
	require.NoError(t, err)
	return KeyRecord{KeyID: uuid.New().String(), Hash: hash, CreatedAt: time.Now().UTC().Truncate(time.Microsecond)},
		value
}

func count(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&n))
	return n
}

// Tests
// save then read back
func TestAddAndGetSource(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	source.IconURL = testIconURL
	key, value := newKey(t)

	require.NoError(t, AddSource(ctx, source, key, nil))

	got, err := GetSource(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, source, *got, "every field reads back as written, the times in UTC")

	var storedHash string
	require.NoError(t, db.QueryRow("SELECT key_hash FROM source_api_keys WHERE key_id = ?", key.KeyID).
		Scan(&storedHash))
	assert.Equal(t, apikey.Hash(value), storedHash, "the hash is stored")
	assert.NotEqual(t, value, storedHash, "the key value is never stored")
	assert.Equal(t, 1, count(t, db, "source_api_keys"))
}

func TestAddSourceWithoutIconStoresNull(t *testing.T) {
	db := newTestDB(t)
	source := newSource(testOrgID, "Mobile App")
	key, _ := newKey(t)
	require.NoError(t, AddSource(context.Background(), source, key, nil))

	var icon sql.NullString
	require.NoError(t, db.QueryRow("SELECT icon_url FROM sources WHERE source_id = ?", source.SourceID).Scan(&icon))
	assert.False(t, icon.Valid, "no icon is stored as NULL, not as an empty string")
}

// duplicate names check
func TestAddSourceNameTaken(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, newSource(testOrgID, "Mobile App"), key, nil))

	key2, _ := newKey(t)
	err := AddSource(ctx, newSource(testOrgID, "Mobile App"), key2, nil)
	assert.ErrorIs(t, err, ErrNameTaken)
	assert.Equal(t, 1, count(t, db, "sources"), "the second source is not stored")
	assert.Equal(t, 1, count(t, db, "source_api_keys"), "nor its key")

	key3, _ := newKey(t)
	assert.NoError(t, AddSource(ctx, newSource(testOrgID, "mobile app"), key3, nil), "names are case-sensitive")
	key4, _ := newKey(t)
	assert.NoError(t, AddSource(ctx, newSource("org-2", "Mobile App"), key4, nil), "another organization may use it")
}

// TestAddSourceRollsBack makes the key insert fail after the source insert, and checks that the source is not kept.
func TestAddSourceRollsBack(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, newSource(testOrgID, "Mobile App"), key, nil))

	sameHash := KeyRecord{KeyID: uuid.New().String(), Hash: key.Hash, CreatedAt: key.CreatedAt}
	err := AddSource(ctx, newSource(testOrgID, "Web App"), sameHash, nil)
	requireServerError(t, err, errors2.SourceAPIKey.Code)
	assert.NotErrorIs(t, err, ErrNameTaken, "a repeated key hash is not a name conflict")
	assert.Equal(t, 1, count(t, db, "sources"), "the source of the failed key is rolled back")
}

// TestInTxRollsBackOnPanic checks that a panic after a write rolls the transaction back, and still panics: the
// insert is gone, and the transaction no longer holds the database, so the next write goes through.
func TestInTxRollsBackOnPanic(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")

	assert.Panics(t, func() {
		_ = inTx(ctx, errors2.AddSource, "add a source", func(tx *dbmodel.Tx) error {
			_, err := tx.ExecContext(ctx, scripts.InsertSource, source.SourceID, source.OrgID, source.Name,
				string(source.Type), source.Description, nil, source.CreatedAt, source.UpdatedAt)
			require.NoError(t, err)
			panic("after the insert")
		})
	})
	assert.Zero(t, count(t, db, "sources"), "the insert is rolled back")
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, source, key, nil), "the next write is not blocked")
}

// TestSourceStoreServerErrors runs every store call on a database client that fails, and checks each returns a
// server error with the code of its operation, CDS-15701 to CDS-15707. A failed insert in a transaction, and that
// nothing of it is kept, is tested by TestAddSourceRollsBack and TestReplaceSourcePermissionsRollsBack.
func TestSourceStoreServerErrors(t *testing.T) {
	db := newTestDB(t)
	require.NoError(t, db.Close())
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	key, _ := newKey(t)
	noChange := func(*model.SourceRecord) {}

	for name, tc := range map[string]struct {
		call func() error
		code string
	}{
		"AddSource": {func() error { return AddSource(ctx, source, key, nil) }, errors2.AddSource.Code},
		"GetSource": {func() error { _, err := GetSource(ctx, source.SourceID, testOrgID); return err },
			errors2.GetSource.Code},
		"GetSourcePermissions": {func() error {
			_, err := GetSourcePermissions(ctx, source.SourceID, testOrgID)
			return err
		}, errors2.GetSource.Code},
		"GetSourceAPIKeys": {func() error { _, err := GetSourceAPIKeys(ctx, source.SourceID, testOrgID); return err },
			errors2.GetSource.Code},
		"GetAllSources": {func() error { _, err := GetAllSources(ctx, testOrgID); return err },
			errors2.ListSources.Code},
		"UpdateSource": {func() error {
			_, err := UpdateSource(ctx, source.SourceID, testOrgID, nil, noChange)
			return err
		}, errors2.UpdateSource.Code},
		"DeleteSource": {func() error { return DeleteSource(ctx, source.SourceID, testOrgID, time.Now()) },
			errors2.DeleteSource.Code},
		"ReplaceSourcePermissions": {func() error {
			_, err := ReplaceSourcePermissions(ctx, source.SourceID, testOrgID, nil, source.UpdatedAt)
			return err
		}, errors2.SourcePermissions.Code},
		"PatchSourcePermissions": {func() error {
			_, err := PatchSourcePermissions(ctx, source.SourceID, testOrgID, nil, nil, source.UpdatedAt)
			return err
		}, errors2.SourcePermissions.Code},
		"InTransaction": {func() error {
			return InTransaction(ctx, errors2.SourceAPIKey, "add an API key", func(context.Context) error {
				return nil
			})
		}, errors2.SourceAPIKey.Code},
		"LockSource": {func() error { _, err := LockSource(ctx, source.SourceID, testOrgID); return err },
			errors2.SourceAPIKey.Code},
		"GetSourceOfAPIKey": {func() error { _, err := GetSourceOfAPIKey(ctx, key.KeyID, testOrgID); return err },
			errors2.SourceAPIKey.Code},
		"LockSourceAPIKeys": {func() error {
			_, err := LockSourceAPIKeys(ctx, source.SourceID, testOrgID)
			return err
		}, errors2.SourceAPIKey.Code},
		"InsertSourceAPIKey": {func() error { return InsertSourceAPIKey(ctx, source.SourceID, testOrgID, key) },
			errors2.SourceAPIKey.Code},
		"DeleteSourceAPIKey": {func() error { return DeleteSourceAPIKey(ctx, key.KeyID, testOrgID) },
			errors2.SourceAPIKey.Code},
	} {
		t.Run(name, func(t *testing.T) {
			requireServerError(t, tc.call(), tc.code)
		})
	}
}

// requireServerError checks that err is a server error with the code, which the handler turns into a 500.
func requireServerError(t *testing.T, err error, code string) {
	t.Helper()
	var serverErr *errors2.ServerError
	require.True(t, errors.As(err, &serverErr), "want a server error %s, got %v", code, err)
	assert.Equal(t, code, serverErr.Code)
}

func TestGetSourceNotFound(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, source, key, nil))

	got, err := GetSource(ctx, uuid.New().String(), testOrgID)
	require.NoError(t, err)
	assert.Nil(t, got, "unknown ID")

	got, err = GetSource(ctx, source.SourceID, "org-2")
	require.NoError(t, err)
	assert.Nil(t, got, "another organization cannot read the source")
}

func TestGetSourcePermissions(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, source, key, nil))

	permissions, err := GetSourcePermissions(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.NotNil(t, permissions, "an empty list, not nil")
	assert.Empty(t, permissions)

	// Inserted out of order, to show the read sorts them.
	addPermission(t, db, source.SourceID, "a-2", "traits.tier", true)
	addPermission(t, db, source.SourceID, "a-1", "traits.age", false)

	permissions, err = GetSourcePermissions(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{
		{Attribute: "traits.age", Read: true, Write: false},
		{Attribute: "traits.tier", Read: true, Write: true},
	}, permissions, "sorted by attribute")

	permissions, err = GetSourcePermissions(ctx, source.SourceID, "org-2")
	require.NoError(t, err)
	assert.Empty(t, permissions, "another organization reads none")
}

// addAttribute stores a trait of the profile schema, which a permission must name.
func addAttribute(t *testing.T, db *sql.DB, attributeID, attribute string) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO profile_schema (attribute_id, scope, attribute_name, display_name, value_type,
		merge_strategy, application_identifier, mutability, org_id)
		VALUES (?, 'traits', ?, ?, 'string', 'overwrite', '', 'readWrite', ?)`,
		attributeID, attribute, attribute, testOrgID)
	require.NoError(t, err)
}

// addPermission stores a schema attribute and a read permission of the source on it, with write as given,
// inserting the rows directly so the reads are tested on their own.
func addPermission(t *testing.T, db *sql.DB, sourceID, attributeID, attribute string, write bool) {
	t.Helper()
	addAttribute(t, db, attributeID, attribute)
	_, err := db.Exec(`INSERT INTO source_attribute_permissions (source_id, attribute_id, org_id, can_read,
		can_write) VALUES (?, ?, ?, ?, ?)`, sourceID, attributeID, testOrgID, true, write)
	require.NoError(t, err)
}

// summaryOf is the list item of a stored source.
func summaryOf(source model.SourceRecord) model.Source {
	return model.Source{SourceID: source.SourceID, Name: source.Name, Type: source.Type,
		Description: source.Description, IconURL: source.IconURL}
}

func TestGetAllSources(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	first := time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC)
	added := make([]model.SourceRecord, 0, 3)
	for i, name := range []string{"Oldest", "Middle", "Newest"} {
		source := newSource(testOrgID, name)
		source.CreatedAt = first.Add(time.Duration(i) * time.Hour)
		source.UpdatedAt = source.CreatedAt
		if name == "Middle" {
			source.IconURL = testIconURL
		}
		key, _ := newKey(t)
		require.NoError(t, AddSource(ctx, source, key, nil))
		added = append(added, source)
	}
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, newSource("org-2", "Other"), key, nil))

	sources, err := GetAllSources(ctx, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, []model.Source{summaryOf(added[2]), summaryOf(added[1]), summaryOf(added[0])}, sources,
		"newest first, only this organization's, icon_url only where set")

	none, err := GetAllSources(ctx, "org-3")
	require.NoError(t, err)
	assert.NotNil(t, none, "an empty list, not nil")
	assert.Empty(t, none)
}

// TestGetAllSourcesTieBreak checks that sources created in the same microsecond come back in source_id order.
func TestGetAllSourcesTieBreak(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	createdAt := time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC)
	ids := make([]string, 0, 4)
	for _, name := range []string{"A", "B", "C", "D"} {
		source := newSource(testOrgID, name)
		source.CreatedAt, source.UpdatedAt = createdAt, createdAt
		key, _ := newKey(t)
		require.NoError(t, AddSource(ctx, source, key, nil))
		ids = append(ids, source.SourceID)
	}
	sort.Strings(ids)

	sources, err := GetAllSources(ctx, testOrgID)
	require.NoError(t, err)
	got := make([]string, 0, len(sources))
	for _, source := range sources {
		got = append(got, source.SourceID)
	}
	assert.Equal(t, ids, got)
}

// TestDeleteSourceSoftDeletes checks that a delete keeps the source's row as deleted, hides it from every read,
// removes its API keys and permissions, frees its name, and touches nothing of another source.
func TestDeleteSourceSoftDeletes(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, source, key, nil))
	addPermission(t, db, source.SourceID, "a-1", "traits.age", false)
	other := newSource(testOrgID, "Web App")
	otherKey, _ := newKey(t)
	require.NoError(t, AddSource(ctx, other, otherKey, nil))
	addPermission(t, db, other.SourceID, "a-2", "traits.tier", false)

	require.NoError(t, DeleteSource(ctx, source.SourceID, testOrgID, time.Now().UTC()))

	assert.Equal(t, 1, deletedSources(t, db), "the row of the deleted source is kept, marked as deleted")
	assert.Equal(t, 2, count(t, db, "sources"), "the other source stays")
	got, err := GetSource(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Nil(t, got, "a deleted source is not found")
	all, err := GetAllSources(ctx, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, []model.Source{summaryOf(other)}, all, "a deleted source is not listed")
	locked, err := LockSource(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.False(t, locked, "a deleted source cannot be changed")
	assert.Equal(t, 1, count(t, db, "source_api_keys"), "the key of the deleted source is gone, the other stays")
	assert.Equal(t, 1, count(t, db, "source_attribute_permissions"),
		"the permission of the deleted source is gone, the other stays")
	assert.Equal(t, 2, count(t, db, "profile_schema"), "the schema attributes are not touched")

	again := newSource(testOrgID, "Mobile App")
	againKey, _ := newKey(t)
	assert.NoError(t, AddSource(ctx, again, againKey, nil), "the name of a deleted source can be used again")
}

func TestDeleteSourceIsIdempotentAndScoped(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, source, key, nil))

	assert.NoError(t, DeleteSource(ctx, uuid.New().String(), testOrgID, time.Now().UTC()),
		"an unknown ID is not an error")
	assert.NoError(t, DeleteSource(ctx, source.SourceID, "org-2", time.Now().UTC()),
		"nor is another organization's source")
	assert.Zero(t, deletedSources(t, db), "another organization cannot delete the source")
	assert.Equal(t, 1, count(t, db, "source_api_keys"), "nor its key")

	first := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, DeleteSource(ctx, source.SourceID, testOrgID, first))
	assert.NoError(t, DeleteSource(ctx, source.SourceID, testOrgID, first.Add(time.Hour)),
		"a second delete is not an error")
	var deletedAt time.Time
	require.NoError(t, db.QueryRow(`SELECT deleted_at FROM sources WHERE source_id = $1`, source.SourceID).
		Scan(&deletedAt))
	assert.True(t, first.Equal(deletedAt), "a second delete keeps the time of the first")
}

// deletedSources counts the rows of sources marked as deleted.
func deletedSources(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM sources WHERE deleted_at IS NOT NULL`).Scan(&n))
	return n
}

// addSourceWithKey stores a source with one key and returns the key's ID.
func addSourceWithKey(t *testing.T, source model.SourceRecord) string {
	t.Helper()
	key, _ := newKey(t)
	require.NoError(t, AddSource(context.Background(), source, key, nil))
	return key.KeyID
}

// update changes
func TestUpdateSource(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	source.IconURL = testIconURL
	keyID := addSourceWithKey(t, source)
	later := source.UpdatedAt.Add(time.Minute)

	updated, err := UpdateSource(ctx, source.SourceID, testOrgID, nil, func(r *model.SourceRecord) {
		r.Name = "Mobile App v2"
		r.UpdatedAt = later
	})
	require.NoError(t, err)
	require.NotNil(t, updated)

	want := source
	want.Name = "Mobile App v2"
	want.UpdatedAt = later
	assert.Equal(t, want, *updated, "only the name and updated_at change")

	stored, err := GetSource(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, want, *stored, "what is returned is what is stored")

	var storedKeyID string
	require.NoError(t, db.QueryRow("SELECT key_id FROM source_api_keys WHERE source_id = ?", source.SourceID).
		Scan(&storedKeyID))
	assert.Equal(t, keyID, storedKeyID, "the key is not touched")
}

func TestUpdateSourceRemovesTheIcon(t *testing.T) {
	db := newTestDB(t)
	source := newSource(testOrgID, "Mobile App")
	source.IconURL = testIconURL
	addSourceWithKey(t, source)

	_, err := UpdateSource(context.Background(), source.SourceID, testOrgID, nil, func(r *model.SourceRecord) {
		r.IconURL = ""
	})
	require.NoError(t, err)

	var icon sql.NullString
	require.NoError(t, db.QueryRow("SELECT icon_url FROM sources WHERE source_id = ?", source.SourceID).Scan(&icon))
	assert.False(t, icon.Valid, "a removed icon is stored as NULL")
}

func TestUpdateSourceNotFound(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	addSourceWithKey(t, source)

	called := false
	change := func(r *model.SourceRecord) {
		called = true
		r.Name = "Changed"
	}

	got, err := UpdateSource(ctx, uuid.New().String(), testOrgID, nil, change)
	require.NoError(t, err)
	assert.Nil(t, got, "an unknown ID is not found")

	got, err = UpdateSource(ctx, source.SourceID, "org-2", nil, change)
	require.NoError(t, err)
	assert.Nil(t, got, "another organization's source is not found")

	assert.False(t, called, "change is not called when there is no source")
	stored, err := GetSource(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, source, *stored, "the source is not changed")
}

func TestUpdateSourceNameTaken(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	taken := newSource(testOrgID, "Web App")
	source := newSource(testOrgID, "Mobile App")
	addSourceWithKey(t, taken)
	addSourceWithKey(t, source)

	_, err := UpdateSource(ctx, source.SourceID, testOrgID, nil, func(r *model.SourceRecord) {
		r.Name = "Web App"
		r.Description = "Changed too"
		r.UpdatedAt = r.UpdatedAt.Add(time.Minute)
	})
	assert.ErrorIs(t, err, ErrNameTaken)

	stored, err := GetSource(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, source, *stored, "nothing is changed, not even the other fields or updated_at")

	renameToWebApp := func(r *model.SourceRecord) { r.Name = "web app" }
	updated, err := UpdateSource(ctx, source.SourceID, testOrgID, nil, renameToWebApp)
	require.NoError(t, err)
	assert.Equal(t, "web app", updated.Name, "names are case-sensitive")

	updated, err = UpdateSource(ctx, source.SourceID, testOrgID, nil, renameToWebApp)
	require.NoError(t, err)
	assert.Equal(t, "web app", updated.Name, "a source may keep its own name")
}

// TestUpdateSourceLosesNoChange runs many updates of the same source at once. Each one adds a character to the
// description it read. Without the lock, two updates could read the same description and one addition would be
// lost; with it, every addition is kept.
func TestUpdateSourceLosesNoChange(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	source.Description = "x"
	addSourceWithKey(t, source)

	const updates = 20
	var wg sync.WaitGroup
	errs := make(chan error, updates)
	for range updates {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := UpdateSource(ctx, source.SourceID, testOrgID, nil, func(r *model.SourceRecord) {
				r.Description += "x"
			})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	stored, err := GetSource(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Len(t, stored.Description, 1+updates, "every update is kept")
}

// keyAt is a new API key created at the given time.
func keyAt(t *testing.T, createdAt time.Time) KeyRecord {
	t.Helper()
	key, _ := newKey(t)
	key.CreatedAt = createdAt
	return key
}

// sourceWithKeys stores a source and its first key, adds the other keys, and returns the key IDs in the order
// given.
func sourceWithKeys(t *testing.T, source model.SourceRecord, first KeyRecord, more ...KeyRecord) []string {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, AddSource(ctx, source, first, nil))
	ids := make([]string, 0, 1+len(more))
	ids = append(ids, first.KeyID)
	for _, key := range more {
		require.NoError(t, InsertSourceAPIKey(ctx, source.SourceID, source.OrgID, key))
		ids = append(ids, key.KeyID)
	}
	return ids
}

func TestGetSourceAPIKeys(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	older := time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC)
	ids := sourceWithKeys(t, source, keyAt(t, older), keyAt(t, older.Add(time.Hour)))

	got, err := GetSourceAPIKeys(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, []string{ids[1], ids[0]}, got, "the latest key first")

	got, err = GetSourceAPIKeys(ctx, source.SourceID, "org-2")
	require.NoError(t, err)
	assert.Empty(t, got, "another organization sees no keys")

	got, err = GetSourceAPIKeys(ctx, uuid.New().String(), testOrgID)
	require.NoError(t, err)
	assert.NotNil(t, got, "an empty list, not nil")
	assert.Empty(t, got, "an unknown source has no keys")
}

// TestGetSourceAPIKeysTieBreak checks that two keys created in the same microsecond come back in key_id order.
func TestGetSourceAPIKeysTieBreak(t *testing.T) {
	newTestDB(t)
	source := newSource(testOrgID, "Mobile App")
	createdAt := time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC)
	ids := sourceWithKeys(t, source, keyAt(t, createdAt), keyAt(t, createdAt))
	sort.Strings(ids)

	got, err := GetSourceAPIKeys(context.Background(), source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, ids, got)
}

// The key rules (at most two keys, never fewer than one, the lock order) are the service's, tested there and,
// under real concurrency, in test/integration. These tests cover the statements.

func TestInsertSourceAPIKey(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	first := keyAt(t, source.CreatedAt)
	require.NoError(t, AddSource(ctx, source, first, nil))
	key, value := newKey(t)

	require.NoError(t, InsertSourceAPIKey(ctx, source.SourceID, testOrgID, key))

	var storedHash string
	require.NoError(t, db.QueryRow("SELECT key_hash FROM source_api_keys WHERE key_id = ?", key.KeyID).
		Scan(&storedHash))
	assert.Equal(t, apikey.Hash(value), storedHash, "the hash of the new key is stored")
	stored, err := GetSource(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, source, *stored, "the source, updated_at included, is not changed")
}

func TestLockSourceAndItsAPIKeys(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	ids := sourceWithKeys(t, source, keyAt(t, source.CreatedAt), keyAt(t, source.CreatedAt.Add(time.Minute)))

	err := InTransaction(ctx, errors2.SourceAPIKey, "lock", func(ctx context.Context) error {
		found, err := LockSource(ctx, source.SourceID, testOrgID)
		require.NoError(t, err)
		assert.True(t, found)
		keys, err := LockSourceAPIKeys(ctx, source.SourceID, testOrgID)
		require.NoError(t, err)
		assert.Equal(t, []string{ids[1], ids[0]}, keys, "the latest first")

		found, err = LockSource(ctx, source.SourceID, "org-2")
		require.NoError(t, err)
		assert.False(t, found, "another organization's source")
		keys, err = LockSourceAPIKeys(ctx, source.SourceID, "org-2")
		require.NoError(t, err)
		assert.Empty(t, keys, "another organization reads no keys")
		return nil
	})
	require.NoError(t, err)
}

func TestGetSourceOfAPIKey(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	keyID := addSourceWithKey(t, source)

	for name, tc := range map[string]struct{ keyID, orgID, want string }{
		"its key":                    {keyID, testOrgID, source.SourceID},
		"an unknown key":             {uuid.New().String(), testOrgID, ""},
		"another organization's key": {keyID, "org-2", ""},
	} {
		got, err := GetSourceOfAPIKey(ctx, tc.keyID, tc.orgID)
		require.NoError(t, err, name)
		assert.Equal(t, tc.want, got, name)
	}
}

func TestDeleteSourceAPIKey(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	ids := sourceWithKeys(t, source, keyAt(t, source.CreatedAt), keyAt(t, source.CreatedAt.Add(time.Minute)))

	require.NoError(t, DeleteSourceAPIKey(ctx, ids[1], "org-2"))
	require.NoError(t, DeleteSourceAPIKey(ctx, ids[1], testOrgID))

	stored, err := GetSourceAPIKeys(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, []string{ids[0]}, stored, "only the organization's own key is deleted; the other stays")
	got, err := GetSource(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, source, *got, "the source, updated_at included, is not changed")
}

// sourceUpdatedAt reads the updated_at of a source as stored.
func sourceUpdatedAt(t *testing.T, sourceID string) time.Time {
	t.Helper()
	source, err := GetSource(context.Background(), sourceID, testOrgID)
	require.NoError(t, err)
	require.NotNil(t, source)
	return source.UpdatedAt
}

func TestReplaceSourcePermissions(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	addSourceWithKey(t, source)
	addPermission(t, db, source.SourceID, "a-old", "traits.old", false)
	addAttribute(t, db, "a-tier", "traits.tier")
	addAttribute(t, db, "a-age", "traits.age")
	updatedAt := source.UpdatedAt.Add(time.Hour)

	stored, err := ReplaceSourcePermissions(ctx, source.SourceID, testOrgID, []PermissionRecord{
		{Attribute: "traits.tier", AttributeID: "a-tier", Read: true, Write: true},
		{Attribute: "traits.age", AttributeID: "a-age", Read: true},
	}, updatedAt)
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{
		{Attribute: "traits.age", Read: true},
		{Attribute: "traits.tier", Read: true, Write: true},
	}, stored, "the old permission is gone, the new ones come back sorted")
	assert.Equal(t, updatedAt, sourceUpdatedAt(t, source.SourceID))

	stored, err = ReplaceSourcePermissions(ctx, source.SourceID, testOrgID, nil, updatedAt)
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{}, stored, "an empty list removes every permission")
}

func TestPatchSourcePermissions(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	addSourceWithKey(t, source)
	addPermission(t, db, source.SourceID, "a-age", "traits.age", false)
	addPermission(t, db, source.SourceID, "a-tier", "traits.tier", false)
	addPermission(t, db, source.SourceID, "a-city", "traits.city", false)
	addAttribute(t, db, "a-email", "traits.email")
	updatedAt := source.UpdatedAt.Add(time.Hour)

	stored, err := PatchSourcePermissions(ctx, source.SourceID, testOrgID, []PermissionRecord{
		{Attribute: "traits.tier", AttributeID: "a-tier", Read: true, Write: true},
		{Attribute: "traits.email", AttributeID: "a-email", Read: true},
	}, []string{"a-city", "a-none"}, updatedAt)
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{
		{Attribute: "traits.age", Read: true},
		{Attribute: "traits.email", Read: true},
		{Attribute: "traits.tier", Read: true, Write: true},
	}, stored, "age kept, email added, tier changed, city removed, an unknown removal ignored")
	assert.Equal(t, updatedAt, sourceUpdatedAt(t, source.SourceID))
}

// TestSourcePermissionsInBatches writes and removes one permission more than a statement holds, so both run in two
// statements.
func TestSourcePermissionsInBatches(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	addSourceWithKey(t, source)
	grants := make([]PermissionRecord, permissionBatchSize+1)
	attributeIDs := make([]string, len(grants))
	for i := range grants {
		attributeIDs[i] = fmt.Sprintf("a-%03d", i)
		addAttribute(t, db, attributeIDs[i], fmt.Sprintf("traits.a%03d", i))
		grants[i] = PermissionRecord{AttributeID: attributeIDs[i], Read: true}
	}
	updatedAt := source.UpdatedAt.Add(time.Hour)

	stored, err := ReplaceSourcePermissions(ctx, source.SourceID, testOrgID, grants, updatedAt)
	require.NoError(t, err)
	assert.Len(t, stored, len(grants), "every batch is stored")

	stored, err = PatchSourcePermissions(ctx, source.SourceID, testOrgID, nil, attributeIDs, updatedAt)
	require.NoError(t, err)
	assert.Empty(t, stored, "every batch is removed")
}

// TestPermissionsFollowTheSchema checks that a read takes the path and the limits of a permission from its schema
// attribute as it is now, not as it was when the permission was stored.
func TestPermissionsFollowTheSchema(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	addSourceWithKey(t, source)
	addPermission(t, db, source.SourceID, "a-tier", "traits.tier", true)
	setAttribute := func(name, mutability string) {
		t.Helper()
		_, err := db.Exec(`UPDATE profile_schema SET attribute_name = ?, mutability = ? WHERE attribute_id = 'a-tier'`,
			name, mutability)
		require.NoError(t, err)
	}

	for _, c := range []struct {
		name, mutability string
		want             []model.SourcePermission
	}{
		{"traits.level", constants.MutabilityReadWrite, []model.SourcePermission{
			{Attribute: "traits.level", Read: true, Write: true}}}, // a rename shows the new path
		{"traits.level", constants.MutabilityReadOnly, []model.SourcePermission{
			{Attribute: "traits.level", Read: true}}}, // readOnly loses write
		{"traits.level", constants.MutabilityWriteOnly, []model.SourcePermission{
			{Attribute: "traits.level", Write: true}}}, // writeOnly loses read
		// Renamed out of what a permission can be on, the attribute's permission grants nothing and is left out:
		{"traits.level.city", constants.MutabilityReadWrite, []model.SourcePermission{}},         // a sub-attribute
		{"identity_attributes.level", constants.MutabilityReadWrite, []model.SourcePermission{}}, // another scope
	} {
		setAttribute(c.name, c.mutability)
		got, err := GetSourcePermissions(ctx, source.SourceID, testOrgID)
		require.NoError(t, err)
		assert.Equal(t, c.want, got, c.mutability)
	}

	// Stored as write without read on a writeOnly attribute, the permission grants nothing once the attribute can
	// be read: write needs read there, so it is left out.
	_, err := db.Exec(`UPDATE source_attribute_permissions SET can_read = FALSE WHERE attribute_id = 'a-tier'`)
	require.NoError(t, err)
	setAttribute("traits.level", constants.MutabilityReadWrite)
	got, err := GetSourcePermissions(ctx, source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestSourcePermissionsNotFound(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	addSourceWithKey(t, source)
	addPermission(t, db, source.SourceID, "a-age", "traits.age", false)
	later := source.UpdatedAt.Add(time.Hour)

	for _, id := range []struct{ sourceID, orgID string }{
		{uuid.New().String(), testOrgID}, {source.SourceID, "org-2"},
	} {
		stored, err := ReplaceSourcePermissions(ctx, id.sourceID, id.orgID, nil, later)
		require.NoError(t, err)
		assert.Nil(t, stored)
		stored, err = PatchSourcePermissions(ctx, id.sourceID, id.orgID, nil, []string{"a-age"}, later)
		require.NoError(t, err)
		assert.Nil(t, stored)
	}
	assert.Equal(t, 1, count(t, db, "source_attribute_permissions"), "nothing removed")
	assert.Equal(t, source.UpdatedAt, sourceUpdatedAt(t, source.SourceID), "updated_at not set")
}

// TestDeletingASchemaAttributeRemovesItsPermission checks the foreign key from the permission to the schema.
func TestDeletingASchemaAttributeRemovesItsPermission(t *testing.T) {
	db := newTestDB(t)
	source := newSource(testOrgID, "Mobile App")
	addSourceWithKey(t, source)
	addPermission(t, db, source.SourceID, "a-age", "traits.age", false)
	addPermission(t, db, source.SourceID, "a-tier", "traits.tier", false)

	_, err := db.Exec("DELETE FROM profile_schema WHERE attribute_id = ?", "a-age")
	require.NoError(t, err)

	stored, err := GetSourcePermissions(context.Background(), source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{{Attribute: "traits.tier", Read: true}}, stored)
}

// TestReplaceSourcePermissionsRollsBack checks that a failed insert keeps the old permissions: an attribute ID that
// is not in the schema fails its foreign key after the old rows were deleted.
func TestReplaceSourcePermissionsRollsBack(t *testing.T) {
	db := newTestDB(t)
	source := newSource(testOrgID, "Mobile App")
	addSourceWithKey(t, source)
	addPermission(t, db, source.SourceID, "a-age", "traits.age", false)

	_, err := ReplaceSourcePermissions(context.Background(), source.SourceID, testOrgID, []PermissionRecord{
		{Attribute: "traits.gone", AttributeID: "a-gone", Read: true},
	}, source.UpdatedAt.Add(time.Hour))
	requireServerError(t, err, errors2.SourcePermissions.Code)

	stored, err := GetSourcePermissions(context.Background(), source.SourceID, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{{Attribute: "traits.age", Read: true}}, stored)
	assert.Equal(t, source.UpdatedAt, sourceUpdatedAt(t, source.SourceID))
}

// storedPermissions reads the permissions of a source as stored.
func storedPermissions(t *testing.T, sourceID string) []model.SourcePermission {
	t.Helper()
	stored, err := GetSourcePermissions(context.Background(), sourceID, testOrgID)
	require.NoError(t, err)
	return stored
}

// TestAddSourceWithPermissions checks that the permissions are stored with the source, and that a permission that
// fails rolls back the source and its key too: a bad permission on POST leaves nothing behind.
func TestAddSourceWithPermissions(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	addAttribute(t, db, "a-tier", "traits.tier")
	source := newSource(testOrgID, "Mobile App")
	key, _ := newKey(t)

	require.NoError(t, AddSource(ctx, source, key, []PermissionRecord{
		{Attribute: "traits.tier", AttributeID: "a-tier", Read: true, Write: true},
	}))
	assert.Equal(t, []model.SourcePermission{{Attribute: "traits.tier", Read: true, Write: true}},
		storedPermissions(t, source.SourceID))

	// An attribute ID not in the schema fails its foreign key after the source and key inserts.
	key2, _ := newKey(t)
	err := AddSource(ctx, newSource(testOrgID, "Web App"), key2, []PermissionRecord{
		{Attribute: "traits.gone", AttributeID: "a-gone", Read: true},
	})
	require.Error(t, err)
	assert.Equal(t, 1, count(t, db, "sources"), "no second source")
	assert.Equal(t, 1, count(t, db, "source_api_keys"), "no second key")
	assert.Equal(t, 1, count(t, db, "source_attribute_permissions"), "no second permission")
}

// TestUpdateSourcePermissions checks the three cases of the permissions of an update: a list replaces them, nil
// leaves them, and a name conflict changes nothing, the permissions included.
func TestUpdateSourcePermissions(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	addSourceWithKey(t, newSource(testOrgID, "Web App"))
	source := newSource(testOrgID, "Mobile App")
	addSourceWithKey(t, source)
	addPermission(t, db, source.SourceID, "a-old", "traits.old", false)
	addAttribute(t, db, "a-tier", "traits.tier")
	touch := func(r *model.SourceRecord) { r.UpdatedAt = r.UpdatedAt.Add(time.Minute) }

	tier := []PermissionRecord{{Attribute: "traits.tier", AttributeID: "a-tier", Read: true}}
	_, err := UpdateSource(ctx, source.SourceID, testOrgID, &tier, touch)
	require.NoError(t, err)
	want := []model.SourcePermission{{Attribute: "traits.tier", Read: true}}
	assert.Equal(t, want, storedPermissions(t, source.SourceID), "the list replaces the old permissions")

	_, err = UpdateSource(ctx, source.SourceID, testOrgID, nil, touch)
	require.NoError(t, err)
	assert.Equal(t, want, storedPermissions(t, source.SourceID), "nil leaves them")

	none := []PermissionRecord{}
	_, err = UpdateSource(ctx, source.SourceID, testOrgID, &none, func(r *model.SourceRecord) { r.Name = "Web App" })
	assert.ErrorIs(t, err, ErrNameTaken)
	assert.Equal(t, want, storedPermissions(t, source.SourceID), "a name conflict keeps them")
}
