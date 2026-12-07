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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/source/apikey"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	"github.com/wso2/identity-customer-data-service/internal/system/database/provider"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

const testOrgID = "org-1"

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
	source.IconURL = "https://cdn.example.com/icon.png"
	key, value := newKey(t)

	require.NoError(t, AddSource(ctx, source, key))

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
	require.NoError(t, AddSource(context.Background(), source, key))

	var icon sql.NullString
	require.NoError(t, db.QueryRow("SELECT icon_url FROM sources WHERE source_id = ?", source.SourceID).Scan(&icon))
	assert.False(t, icon.Valid, "no icon is stored as NULL, not as an empty string")
}

// duplicate names check
func TestAddSourceNameTaken(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, newSource(testOrgID, "Mobile App"), key))

	key2, _ := newKey(t)
	err := AddSource(ctx, newSource(testOrgID, "Mobile App"), key2)
	assert.ErrorIs(t, err, ErrNameTaken)
	assert.Equal(t, 1, count(t, db, "sources"), "the second source is not stored")
	assert.Equal(t, 1, count(t, db, "source_api_keys"), "nor its key")

	key3, _ := newKey(t)
	assert.NoError(t, AddSource(ctx, newSource(testOrgID, "mobile app"), key3), "names are case-sensitive")
	key4, _ := newKey(t)
	assert.NoError(t, AddSource(ctx, newSource("org-2", "Mobile App"), key4), "another organization may use it")
}

// TestAddSourceRollsBack makes the key insert fail after the source insert, and checks that the source is not kept.
func TestAddSourceRollsBack(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, newSource(testOrgID, "Mobile App"), key))

	sameHash := KeyRecord{KeyID: uuid.New().String(), Hash: key.Hash, CreatedAt: key.CreatedAt}
	err := AddSource(ctx, newSource(testOrgID, "Web App"), sameHash)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNameTaken, "a repeated key hash is not a name conflict")
	assert.Equal(t, 1, count(t, db, "sources"), "the source of the failed key is rolled back")
}

func TestGetSourceNotFound(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	source := newSource(testOrgID, "Mobile App")
	key, _ := newKey(t)
	require.NoError(t, AddSource(ctx, source, key))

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
	require.NoError(t, AddSource(ctx, source, key))

	permissions, err := GetSourcePermissions(ctx, source.SourceID)
	require.NoError(t, err)
	assert.NotNil(t, permissions, "an empty list, not nil")
	assert.Empty(t, permissions)

	// Noy written yet, so the rows are inserted here, with their schema attributes.
	for _, attr := range []struct{ id, name string }{{"a-2", "traits.tier"}, {"a-1", "traits.age"}} {
		_, err := db.Exec(`INSERT INTO profile_schema (attribute_id, scope, attribute_name, display_name, value_type,
			merge_strategy, application_identifier, mutability, org_id)
			VALUES (?, 'traits', ?, ?, 'string', 'overwrite', '', 'readWrite', ?)`,
			attr.id, attr.name, attr.name, testOrgID)
		require.NoError(t, err)
	}
	_, err = db.Exec(`INSERT INTO source_attribute_permissions (source_id, attribute, attribute_id, org_id, can_read,
		can_write) VALUES (?, 'traits.tier', 'a-2', ?, 1, 1), (?, 'traits.age', 'a-1', ?, 1, 0)`,
		source.SourceID, testOrgID, source.SourceID, testOrgID)
	require.NoError(t, err)

	permissions, err = GetSourcePermissions(ctx, source.SourceID)
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{
		{Attribute: "traits.age", Read: true, Write: false},
		{Attribute: "traits.tier", Read: true, Write: true},
	}, permissions, "sorted by attribute")
}
