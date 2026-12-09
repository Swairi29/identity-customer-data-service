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

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	"github.com/wso2/identity-customer-data-service/internal/source/apikey"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	"github.com/wso2/identity-customer-data-service/internal/system/database/provider"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

var sourceOrgCounter atomic.Int64

type sourceEnv struct {
	ctx context.Context
	db  *sql.DB
	org orgModel.Ref
	svc SourceServiceInterface
}

// newSourceEnv gives the test a fresh SQLite database with one primary organization.
func newSourceEnv(t *testing.T) *sourceEnv {
	t.Helper()
	require.NoError(t, log.Init("ERROR"))
	setup.EnableOrganizationManagement()
	testDB, err := setup.SetupTestSQLite()
	require.NoError(t, err)
	provider.SetTestDB(testDB.DB, database.TypeSQLite)
	t.Cleanup(func() {
		provider.SetTestDB(nil, "")
		testDB.Terminate()
	})

	env := &sourceEnv{ctx: context.Background(), db: testDB.DB, svc: GetSourceService()}
	env.org = env.addPrimaryOrg(t)
	return env
}

func (e *sourceEnv) addPrimaryOrg(t *testing.T) orgModel.Ref {
	t.Helper()
	handle := fmt.Sprintf("acme-%d", sourceOrgCounter.Add(1))
	org := orgModel.Ref{ID: setup.TestOrgID(handle), Handle: handle}
	require.NoError(t, setup.InsertTestOrganization(e.db, org.ID, org.Handle))
	return org
}

func (e *sourceEnv) addChildOrg(t *testing.T, parent orgModel.Ref) orgModel.Ref {
	t.Helper()
	handle := fmt.Sprintf("child-%d", sourceOrgCounter.Add(1))
	child := orgModel.Ref{ID: setup.TestOrgID(handle), Handle: handle}
	_, err := e.db.Exec(`INSERT INTO organizations (org_id, org_handle, parent_org_id, primary_org_id, status)
		VALUES ($1, $2, $3, $3, 'ACTIVE')`, child.ID, child.Handle, parent.ID)
	require.NoError(t, err)
	return child
}

func (e *sourceEnv) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	require.NoError(t, e.db.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&n))
	return n
}

func validRequest() model.SourceRequest {
	return model.SourceRequest{Name: "Mobile App", Type: model.TypeApplication,
		Description: "Events from the mobile apps"}
}

// decode builds a request from JSON, as the handler does, so null and missing fields are what a client sends.
func decode(t *testing.T, body string) model.SourceRequest {
	t.Helper()
	var req model.SourceRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req))
	return req
}

// requireClientError checks that err is a client error with the status and the code, and returns its description.
func requireClientError(t *testing.T, err error, status int, code string) string {
	t.Helper()
	var clientErr *errors2.ClientError
	require.True(t, errors.As(err, &clientErr), "want a client error, got %v", err)
	assert.Equal(t, status, clientErr.StatusCode)
	assert.Equal(t, code, clientErr.Code)
	return clientErr.Description
}

func TestAddSource(t *testing.T) {
	env := newSourceEnv(t)
	req := validRequest()
	req.Name = "  Mobile App  "
	req.Description = "  Events from the mobile apps  "
	req.IconURL = model.Optional[string]{Set: true, Value: "https://cdn.example.com/icon.png"}

	created, err := env.svc.AddSource(env.ctx, env.org, req)
	require.NoError(t, err)

	assert.True(t, isLowerUUID(created.SourceID), "source_id is a lowercase UUID")
	assert.Equal(t, "Mobile App", created.Name, "the name is trimmed")
	assert.Equal(t, "Events from the mobile apps", created.Description, "the description is trimmed")
	assert.Equal(t, "https://cdn.example.com/icon.png", created.IconURL)
	assert.Equal(t, model.TypeApplication, created.Type)
	assert.NotNil(t, created.Permissions)
	assert.Empty(t, created.Permissions)
	assert.Equal(t, created.CreatedAt, created.UpdatedAt)
	assert.Equal(t, time.UTC, created.CreatedAt.Location())
	assert.Zero(t, created.CreatedAt.Nanosecond()%1000, "no nanoseconds beyond microseconds")

	require.Len(t, created.APIKeys, 1)
	key := created.APIKeys[0]
	assert.True(t, isLowerUUID(key.KeyID), "key_id is a lowercase UUID")
	assert.True(t, key.Latest)
	assert.Len(t, key.KeyValue, 50)
	assert.True(t, strings.HasPrefix(key.KeyValue, apikey.Prefix))

	var storedHash string
	require.NoError(t, env.db.QueryRow("SELECT key_hash FROM source_api_keys WHERE key_id = ?", key.KeyID).
		Scan(&storedHash))
	assert.Equal(t, apikey.Hash(key.KeyValue), storedHash, "only the hash of the key is stored")

	got, err := env.svc.GetSource(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, created.SourceDetails, *got, "a read returns what the create returned, times included")
}

func TestAddSourceRefusesAnInvalidRequest(t *testing.T) {
	invalid := errors2.InvalidSourceRequest.Code
	// valid returns a valid body with the extra fields added.
	valid := func(extra string) string {
		return `{"name": "n", "type": "APPLICATION", "description": "d"` + extra + `}`
	}
	tests := map[string]struct {
		body string
		code string
	}{
		"missing name": {`{"type": "APPLICATION", "description": "d"}`, invalid},
		"blank name":   {`{"name": "   ", "type": "APPLICATION", "description": "d"}`, invalid},
		"name too long": {`{"name": "` + strings.Repeat("a", 256) + `", "type": "WEBHOOK", "description": "d"}`,
			invalid},
		"missing type":        {`{"name": "n", "description": "d"}`, invalid},
		"lowercase type":      {`{"name": "n", "type": "application", "description": "d"}`, invalid},
		"unknown type":        {`{"name": "n", "type": "CRM", "description": "d"}`, invalid},
		"missing description": {`{"name": "n", "type": "APPLICATION"}`, invalid},
		"description too long": {`{"name": "n", "type": "WEBHOOK", "description": "` + strings.Repeat("a", 1025) + `"}`,
			invalid},
		"http icon":        {valid(`, "icon_url": "http://cdn.example.com/icon.png"`), invalid},
		"empty icon":       {valid(`, "icon_url": ""`), invalid},
		"null icon":        {valid(`, "icon_url": null`), invalid},
		"null permissions": {valid(`, "permissions": null`), invalid},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			env := newSourceEnv(t)
			_, err := env.svc.AddSource(env.ctx, env.org, decode(t, tc.body))
			requireClientError(t, err, http.StatusBadRequest, tc.code)
			assert.Zero(t, env.count(t, "sources"), "nothing is stored")
			assert.Zero(t, env.count(t, "source_api_keys"), "no key is stored")
		})
	}
}

func TestAddSourceAcceptsTheLimits(t *testing.T) {
	env := newSourceEnv(t)
	req := validRequest()
	req.Name = strings.Repeat("é", model.NameMaxLength) // 255 characters, 510 bytes
	req.Description = strings.Repeat("a", model.DescriptionMaxLength)
	_, err := env.svc.AddSource(env.ctx, env.org, req)
	require.NoError(t, err)

	empty := decode(t, `{"name": "Web", "type": "WEBHOOK", "description": "d", "permissions": []}`)
	_, err = env.svc.AddSource(env.ctx, env.org, empty)
	require.NoError(t, err, "an empty permission list is accepted")
}

func TestAddSourceWithPermissions(t *testing.T) {
	env := newSourceEnv(t)
	env.addAttribute(t, constants.Traits, "traits.tier", "")
	env.addAttribute(t, constants.Traits, "traits.age", "")

	created, err := env.svc.AddSource(env.ctx, env.org, decode(t, `{"name": "n", "type": "WEBHOOK",
		"description": "d", "permissions": [
		{"attribute": "traits.tier", "read": true, "write": true},
		{"attribute": "traits.age", "read": true, "write": false},
		{"attribute": "traits.not_in_schema", "read": false, "write": false}]}`))
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{
		{Attribute: "traits.age", Read: true},
		{Attribute: "traits.tier", Read: true, Write: true},
	}, created.Permissions, "sorted; the all-false entry is not stored")

	got, err := env.svc.GetSource(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, created.SourceDetails, *got, "the 201 lists what is stored")
}

// TestAddSourceRefusesABadPermission checks that a permission the schema refuses creates nothing, and that it is a
// 400 even when the name is taken: the request is checked before it is compared with other sources.
func TestAddSourceRefusesABadPermission(t *testing.T) {
	env := newSourceEnv(t)
	bad := `{"name": "Mobile App", "type": "WEBHOOK", "description": "d",
		"permissions": [{"attribute": "traits.age", "read": true, "write": false}]}`

	_, err := env.svc.AddSource(env.ctx, env.org, decode(t, bad))
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourcePermission.Code)
	assert.Zero(t, env.count(t, "sources"), "no source")
	assert.Zero(t, env.count(t, "source_api_keys"), "no key")

	_, err = env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	_, err = env.svc.AddSource(env.ctx, env.org, decode(t, bad))
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourcePermission.Code)
}

func TestAddSourceNameConflict(t *testing.T) {
	env := newSourceEnv(t)
	_, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)

	_, err = env.svc.AddSource(env.ctx, env.org, validRequest())
	description := requireClientError(t, err, http.StatusConflict, errors2.SourceAlreadyExists.Code)
	assert.Equal(t, "A source named 'Mobile App' already exists in this organization.", description)

	padded := validRequest()
	padded.Name = " Mobile App "
	_, err = env.svc.AddSource(env.ctx, env.org, padded)
	requireClientError(t, err, http.StatusConflict, errors2.SourceAlreadyExists.Code)
}

// TestAddSourceNameRace creates the same name from many goroutines at once: exactly one wins, the others get a
// conflict, and none gets a server error.
func TestAddSourceNameRace(t *testing.T) {
	env := newSourceEnv(t)
	const attempts = 8
	var wg sync.WaitGroup
	errs := make([]error, attempts)
	for i := range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = env.svc.AddSource(env.ctx, env.org, validRequest())
		}()
	}
	wg.Wait()

	created := 0
	for _, err := range errs {
		if err == nil {
			created++
			continue
		}
		requireClientError(t, err, http.StatusConflict, errors2.SourceAlreadyExists.Code)
	}
	assert.Equal(t, 1, created)
	assert.Equal(t, 1, env.count(t, "sources"))
	assert.Equal(t, 1, env.count(t, "source_api_keys"))
}

func TestGetSourceNotFound(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)

	unknown := uuid.New().String()
	_, err = env.svc.GetSource(env.ctx, env.org, unknown)
	description := requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	assert.Equal(t, fmt.Sprintf("No source with ID '%s' exists in organization '%s'.", unknown, env.org.Handle),
		description)

	_, err = env.svc.GetSource(env.ctx, env.addPrimaryOrg(t), created.SourceID)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
}

func TestChildOrganization(t *testing.T) {
	env := newSourceEnv(t)
	parentSource, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	child := env.addChildOrg(t, env.org)

	_, err = env.svc.AddSource(env.ctx, child, validRequest())
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)
	assert.Equal(t, 1, env.count(t, "sources"), "the child organization stored nothing")

	_, err = env.svc.GetSource(env.ctx, child, parentSource.SourceID)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
}

// isLowerUUID reports whether s is a UUID in its lower-case 8-4-4-4-12 form.
func isLowerUUID(s string) bool {
	parsed, err := uuid.Parse(s)
	return err == nil && parsed.String() == s
}

// TestGetAllSources checks what the service adds to the store's list: the names come back as stored, trimmed.
// The order, the empty list and the organization filter are checked in the store tests.
func TestGetAllSources(t *testing.T) {
	env := newSourceEnv(t)
	req := validRequest()
	req.Name = "  Web App  "
	created, err := env.svc.AddSource(env.ctx, env.org, req)
	require.NoError(t, err)

	sources, err := env.svc.GetAllSources(env.ctx, env.org)
	require.NoError(t, err)
	assert.Equal(t, []model.Source{{SourceID: created.SourceID, Name: "Web App", Type: model.TypeApplication,
		Description: "Events from the mobile apps"}}, sources)
}

func TestDeleteSource(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)

	require.NoError(t, env.svc.DeleteSource(env.ctx, env.org, created.SourceID))

	_, err = env.svc.GetSource(env.ctx, env.org, created.SourceID)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	assert.Zero(t, env.count(t, "source_api_keys"), "the key went with the source")
	assert.NoError(t, env.svc.DeleteSource(env.ctx, env.org, created.SourceID), "a second delete succeeds too")
	assert.NoError(t, env.svc.DeleteSource(env.ctx, env.org, uuid.New().String()), "so does an unknown ID")

	_, err = env.svc.AddSource(env.ctx, env.org, validRequest())
	assert.NoError(t, err, "the name is free again")
}

func TestDeleteSourceOfAnotherOrganization(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)

	require.NoError(t, env.svc.DeleteSource(env.ctx, env.addPrimaryOrg(t), created.SourceID))

	_, err = env.svc.GetSource(env.ctx, env.org, created.SourceID)
	assert.NoError(t, err, "the source of the first organization is still there")
}

func TestChildOrganizationListAndDelete(t *testing.T) {
	env := newSourceEnv(t)
	parentSource, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	child := env.addChildOrg(t, env.org)

	sources, err := env.svc.GetAllSources(env.ctx, child)
	require.NoError(t, err)
	assert.NotNil(t, sources)
	assert.Empty(t, sources, "a child organization does not see its parent's sources")

	err = env.svc.DeleteSource(env.ctx, child, parentSource.SourceID)
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)
	assert.Equal(t, 1, env.count(t, "sources"), "the parent's source is untouched")
}

// patch runs PatchSource with a body decoded from JSON, as the handler sends it.
func (e *sourceEnv) patch(t *testing.T, org orgModel.Ref, sourceID, body string) (*model.SourceUpdated, error) {
	t.Helper()
	return e.svc.PatchSource(e.ctx, org, sourceID, decodePatch(t, body))
}

func TestPatchSource(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	time.Sleep(2 * time.Millisecond) // so updated_at is visibly later than created_at

	updated, err := env.patch(t, env.org, created.SourceID, `{"name": "  Mobile App v2  "}`)
	require.NoError(t, err)

	assert.Equal(t, created.SourceID, updated.SourceID)
	assert.Equal(t, "Mobile App v2", updated.Name, "the name is trimmed")
	assert.Equal(t, created.Description, updated.Description, "a field not sent is kept")
	assert.Equal(t, created.Type, updated.Type)
	assert.Equal(t, created.CreatedAt, updated.CreatedAt, "created_at never changes")
	assert.True(t, updated.UpdatedAt.After(created.UpdatedAt), "updated_at is set")
	assert.Equal(t, time.UTC, updated.UpdatedAt.Location())
	assert.Zero(t, updated.UpdatedAt.Nanosecond()%1000, "no nanoseconds beyond microseconds")
	assert.NotNil(t, updated.Permissions)
	assert.Empty(t, updated.Permissions)

	got, err := env.svc.GetSource(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, updated.SourceDetails, *got, "a read returns what the patch returned, times included")

	var keyID, keyHash string
	require.NoError(t, env.db.QueryRow("SELECT key_id, key_hash FROM source_api_keys WHERE source_id = ?",
		created.SourceID).Scan(&keyID, &keyHash))
	assert.Equal(t, created.APIKeys[0].KeyID, keyID, "the key is not touched")
	assert.Equal(t, apikey.Hash(created.APIKeys[0].KeyValue), keyHash)
	assert.Equal(t, 1, env.count(t, "source_api_keys"))
}

func TestPatchSourceIcon(t *testing.T) {
	env := newSourceEnv(t)
	req := validRequest()
	req.IconURL = model.Optional[string]{Set: true, Value: "https://cdn.example.com/icon.png"}
	created, err := env.svc.AddSource(env.ctx, env.org, req)
	require.NoError(t, err)

	// The contract example renameAndRemoveIcon.
	updated, err := env.patch(t, env.org, created.SourceID, `{"name": "Mobile App v2", "icon_url": null}`)
	require.NoError(t, err)
	assert.Equal(t, "Mobile App v2", updated.Name)
	assert.Empty(t, updated.IconURL, "null removes the icon")
	got, err := env.svc.GetSource(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Empty(t, got.IconURL)

	updated, err = env.patch(t, env.org, created.SourceID, `{"icon_url": "https://cdn.example.com/v2.png"}`)
	require.NoError(t, err)
	assert.Equal(t, "https://cdn.example.com/v2.png", updated.IconURL, "a new icon is set")
	assert.Equal(t, "Mobile App v2", updated.Name, "the earlier rename is kept")
}

// TestPatchSourcePermissions checks that permissions sent on a patch replace the whole list, that [] removes them
// all, and that a patch without permissions leaves them.
func TestPatchSourcePermissions(t *testing.T) {
	env := newSourceEnv(t)
	env.addAttribute(t, constants.Traits, "traits.tier", "")
	env.addAttribute(t, constants.Traits, "traits.age", "")
	created, err := env.svc.AddSource(env.ctx, env.org,
		decode(t, `{"name": "Mobile App", "type": "APPLICATION", "description": "d",
			"permissions": [{"attribute": "traits.tier", "read": true, "write": true}]}`))
	require.NoError(t, err)

	updated, err := env.patch(t, env.org, created.SourceID, `{"name": "Mobile App v2"}`)
	require.NoError(t, err)
	assert.Equal(t, created.Permissions, updated.Permissions, "a patch without permissions leaves them")

	updated, err = env.patch(t, env.org, created.SourceID,
		`{"permissions": [{"attribute": "traits.age", "read": true, "write": false}]}`)
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{{Attribute: "traits.age", Read: true}}, updated.Permissions,
		"the list replaces the old one")
	assert.Equal(t, "Mobile App v2", updated.Name, "a field not sent is kept")
	time.Sleep(2 * time.Millisecond)

	emptied, err := env.patch(t, env.org, created.SourceID, `{"permissions": []}`)
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{}, emptied.Permissions, "[] removes every permission")
	assert.True(t, emptied.UpdatedAt.After(updated.UpdatedAt), "a change of permissions sets updated_at")
	got, err := env.svc.GetSource(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, emptied.SourceDetails, *got, "a read returns what the patch returned")
}

func TestPatchSourceName(t *testing.T) {
	env := newSourceEnv(t)
	mobile, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	webReq := validRequest()
	webReq.Name = "Web App"
	_, err = env.svc.AddSource(env.ctx, env.org, webReq)
	require.NoError(t, err)

	_, err = env.patch(t, env.org, mobile.SourceID, `{"name": " Web App ", "description": "Changed"}`)
	description := requireClientError(t, err, http.StatusConflict, errors2.SourceAlreadyExists.Code)
	assert.Equal(t, "A source named 'Web App' already exists in this organization.", description,
		"the conflict names the new name, trimmed")
	got, err := env.svc.GetSource(env.ctx, env.org, mobile.SourceID)
	require.NoError(t, err)
	assert.Equal(t, "Mobile App", got.Name, "nothing is changed")
	assert.Equal(t, mobile.Description, got.Description, "not even a field sent with the name")
}

// TestPatchSourceNameRace renames four sources to the same new name at once. The unique constraint lets exactly
// one rename win; every other one is a 409, never a 500.
func TestPatchSourceNameRace(t *testing.T) {
	env := newSourceEnv(t)
	const sources = 4
	ids := make([]string, sources)
	for i := range sources {
		req := validRequest()
		req.Name = fmt.Sprintf("Source %d", i)
		created, err := env.svc.AddSource(env.ctx, env.org, req)
		require.NoError(t, err)
		ids[i] = created.SourceID
	}

	// Decoded here, because a failed require must not run in another goroutine.
	rename := decodePatch(t, `{"name": "Taken"}`)
	var wg sync.WaitGroup
	errs := make([]error, sources)
	for i := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = env.svc.PatchSource(env.ctx, env.org, ids[i], rename)
		}()
	}
	wg.Wait()

	renamed := 0
	for _, err := range errs {
		if err == nil {
			renamed++
			continue
		}
		requireClientError(t, err, http.StatusConflict, errors2.SourceAlreadyExists.Code)
	}
	assert.Equal(t, 1, renamed)
	var named int
	require.NoError(t, env.db.QueryRow("SELECT COUNT(*) FROM sources WHERE name = 'Taken'").Scan(&named))
	assert.Equal(t, 1, named)
}

func TestPatchSourceNotFound(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)

	unknown := uuid.New().String()
	_, err = env.patch(t, env.org, unknown, `{"name": "X"}`)
	description := requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	assert.Equal(t, fmt.Sprintf("No source with ID '%s' exists in organization '%s'.", unknown, env.org.Handle),
		description)

	_, err = env.patch(t, env.addPrimaryOrg(t), created.SourceID, `{"name": "X"}`)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)

	// The body is checked first, so a bad body is a 400 even for a source that does not exist.
	_, err = env.patch(t, env.org, unknown, `{"name": ""}`)
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourceRequest.Code)

	got, err := env.svc.GetSource(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, created.SourceDetails, *got, "the source is not changed")
}

func TestPatchSourceRefusesAnInvalidBody(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)

	for _, body := range []string{`{}`, `{"name": null}`, `{"description": ""}`, `{"icon_url": "http://x.com/a.png"}`,
		`{"name": "OK", "permissions": null}`} {
		_, err := env.patch(t, env.org, created.SourceID, body)
		requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourceRequest.Code)
	}
	// traits.tier is not in the schema: the name sent with it is not changed either.
	_, err = env.patch(t, env.org, created.SourceID,
		`{"name": "Changed", "permissions": [{"attribute": "traits.tier", "read": true, "write": false}]}`)
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourcePermission.Code)

	got, err := env.svc.GetSource(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, created.SourceDetails, *got, "a refused patch changes nothing, not even updated_at")
}

func TestChildOrganizationPatch(t *testing.T) {
	env := newSourceEnv(t)
	parentSource, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	child := env.addChildOrg(t, env.org)

	_, err = env.patch(t, child, parentSource.SourceID, `{"name": "X"}`)
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)

	got, err := env.svc.GetSource(env.ctx, env.org, parentSource.SourceID)
	require.NoError(t, err)
	assert.Equal(t, parentSource.SourceDetails, *got, "the parent's source is untouched")
}

// TestPatchDoesNotReorderTheList checks that the list stays sorted by created_at: a patch changes updated_at only.
func TestPatchDoesNotReorderTheList(t *testing.T) {
	env := newSourceEnv(t)
	older, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	time.Sleep(2 * time.Millisecond) // so the two created_at differ and the order does not rest on the tie-break
	newerReq := validRequest()
	newerReq.Name = "Web App"
	newer, err := env.svc.AddSource(env.ctx, env.org, newerReq)
	require.NoError(t, err)

	_, err = env.patch(t, env.org, older.SourceID, `{"description": "Changed"}`)
	require.NoError(t, err)

	sources, err := env.svc.GetAllSources(env.ctx, env.org)
	require.NoError(t, err)
	require.Len(t, sources, 2)
	assert.Equal(t, newer.SourceID, sources[0].SourceID, "the newest source stays first")
	assert.Equal(t, older.SourceID, sources[1].SourceID)
}

// TestCreateSourceAPIKey checks the 201 body: every key of the source, the new one first with latest: true and its
// value, whose hash is what is stored; the older one with latest: false and no value.
func TestCreateSourceAPIKey(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	oldKeyID := created.APIKeys[0].KeyID

	keys, err := env.svc.CreateSourceAPIKey(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	require.Len(t, keys.APIKeys, 2)
	newKey, oldKey := keys.APIKeys[0], keys.APIKeys[1]

	assert.True(t, isLowerUUID(newKey.KeyID))
	assert.True(t, newKey.Latest)
	assert.Len(t, newKey.KeyValue, 50)
	var storedHash string
	require.NoError(t, env.db.QueryRow("SELECT key_hash FROM source_api_keys WHERE key_id = ?", newKey.KeyID).
		Scan(&storedHash))
	assert.Equal(t, apikey.Hash(newKey.KeyValue), storedHash, "the value returned is the key stored")

	assert.Equal(t, model.SourceAPIKeyEntry{KeyID: oldKeyID}, oldKey, "the older key: latest false, no value")
}

func TestCreateSourceAPIKeyRefused(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	_, err = env.svc.CreateSourceAPIKey(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)

	_, err = env.svc.CreateSourceAPIKey(env.ctx, env.org, created.SourceID)
	description := requireClientError(t, err, http.StatusConflict, errors2.SourceAPIKeyLimitReached.Code)
	assert.Equal(t, errors2.SourceAPIKeyLimitReached.Description, description)

	unknown := uuid.New().String()
	_, err = env.svc.CreateSourceAPIKey(env.ctx, env.org, unknown)
	description = requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	assert.Equal(t, fmt.Sprintf("No source with ID '%s' exists in organization '%s'.", unknown, env.org.Handle),
		description)
}

// TestGetSourceAPIKeys checks the list: the latest first, no values, and a 404 when there is no source (Q2).
func TestGetSourceAPIKeys(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	rotated, err := env.svc.CreateSourceAPIKey(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)

	keys, err := env.svc.GetSourceAPIKeys(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, []model.SourceAPIKeyEntry{
		{KeyID: rotated.APIKeys[0].KeyID, Latest: true},
		{KeyID: created.APIKeys[0].KeyID},
	}, keys.APIKeys, "the latest first, never a value")

	_, err = env.svc.GetSourceAPIKeys(env.ctx, env.org, uuid.New().String())
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
}

// TestDeleteSourceAPIKey deletes the latest key: the other one becomes the latest.
func TestDeleteSourceAPIKey(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	rotated, err := env.svc.CreateSourceAPIKey(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)

	require.NoError(t, env.svc.DeleteSourceAPIKey(env.ctx, env.org, rotated.APIKeys[0].KeyID))

	keys, err := env.svc.GetSourceAPIKeys(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, []model.SourceAPIKeyEntry{{KeyID: created.APIKeys[0].KeyID, Latest: true}}, keys.APIKeys,
		"the remaining key is the latest")
}

func TestDeleteSourceAPIKeyRefused(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)

	err = env.svc.DeleteSourceAPIKey(env.ctx, env.org, created.APIKeys[0].KeyID)
	description := requireClientError(t, err, http.StatusConflict, errors2.SourceLastAPIKey.Code)
	assert.Equal(t, errors2.SourceLastAPIKey.Description, description)

	unknown := uuid.New().String()
	err = env.svc.DeleteSourceAPIKey(env.ctx, env.org, unknown)
	description = requireClientError(t, err, http.StatusNotFound, errors2.SourceAPIKeyNotFound.Code)
	assert.Equal(t, fmt.Sprintf("No API key with ID '%s' exists in organization '%s'.", unknown, env.org.Handle),
		description, "the contract text")
}

func TestChildOrganizationAPIKeys(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	child := env.addChildOrg(t, env.org)

	_, err = env.svc.CreateSourceAPIKey(env.ctx, child, created.SourceID)
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)
	err = env.svc.DeleteSourceAPIKey(env.ctx, child, created.APIKeys[0].KeyID)
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)
	assert.Equal(t, 1, env.count(t, "source_api_keys"), "the parent's key is untouched")
}

// addAttribute stores a readWrite attribute of the profile schema of the organization and returns its ID. The
// mutability rules are tested on their own, in TestCheckGrant.
func (e *sourceEnv) addAttribute(t *testing.T, scope, name, app string) string {
	t.Helper()
	attributeID := uuid.New().String()
	_, err := e.db.Exec(`INSERT INTO profile_schema (attribute_id, scope, attribute_name, display_name, value_type,
		merge_strategy, application_identifier, mutability, org_id)
		VALUES ($1, $2, $3, $3, 'string', 'overwrite', $4, 'readWrite', $5)`,
		attributeID, scope, name, app, e.org.ID)
	require.NoError(t, err)
	return attributeID
}

// permissions builds a permission list from JSON, as the handler does.
func permissions(t *testing.T, list string) model.SourcePermissionList {
	t.Helper()
	var req model.SourcePermissionList
	require.NoError(t, json.Unmarshal([]byte(`{"permissions": `+list+`}`), &req))
	return req
}

// TestSourcePermissions replaces, reads and patches the permissions of a source against a real schema. The two
// applications both have a theme, so storing the attribute_id of mobile_app shows the lookup used the application.
func TestSourcePermissions(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	env.addAttribute(t, constants.Traits, "traits.tier", "")
	env.addAttribute(t, constants.IdentityAttributes, "identity_attributes.email", "")
	mobileTheme := env.addAttribute(t, constants.ApplicationData, "application_data.theme", "mobile_app")
	env.addAttribute(t, constants.ApplicationData, "application_data.theme", "web_app")

	stored, err := env.svc.PutSourcePermissions(env.ctx, env.org, created.SourceID, permissions(t, `[
		{"attribute": "traits.tier", "read": true, "write": true},
		{"attribute": "identity_attributes.email", "read": true, "write": false},
		{"attribute": "application_data.mobile_app.theme", "read": true, "write": true},
		{"attribute": "traits.not_in_schema", "read": false, "write": false}]`))
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{
		{Attribute: "application_data.mobile_app.theme", Read: true, Write: true},
		{Attribute: "identity_attributes.email", Read: true},
		{Attribute: "traits.tier", Read: true, Write: true},
	}, stored.Permissions, "sorted; the all-false entry is not stored")
	var attributeID string
	require.NoError(t, env.db.QueryRow(`SELECT attribute_id FROM source_attribute_permissions
		WHERE attribute = 'application_data.mobile_app.theme'`).Scan(&attributeID))
	assert.Equal(t, mobileTheme, attributeID, "the theme of mobile_app, not of web_app")

	got, err := env.svc.GetSourcePermissions(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, stored, got)

	patched, err := env.svc.PatchSourcePermissions(env.ctx, env.org, created.SourceID, permissions(t, `[
		{"attribute": "application_data.mobile_app.theme", "read": false, "write": false},
		{"attribute": "traits.tier", "read": true, "write": false}]`))
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{
		{Attribute: "identity_attributes.email", Read: true},
		{Attribute: "traits.tier", Read: true},
	}, patched.Permissions, "theme removed, tier changed, email kept")

	emptied, err := env.svc.PutSourcePermissions(env.ctx, env.org, created.SourceID, permissions(t, `[]`))
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{}, emptied.Permissions, "[] removes every permission")
}

func TestSourcePermissionsRefused(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	env.addAttribute(t, constants.Traits, "traits.tier", "")
	env.addAttribute(t, constants.ApplicationData, "application_data.theme", "mobile_app")
	invalid := errors2.InvalidSourcePermission.Code

	for name, tc := range map[string]struct {
		list, code, want string
	}{
		"not in the schema": {`[{"attribute": "traits.age", "read": true, "write": false}]`, invalid,
			"not in the profile schema"},
		"another application": {`[{"attribute": "application_data.web_app.theme", "read": true, "write": false}]`,
			invalid, "not in the profile schema"},
		"repeated": {`[{"attribute": "traits.tier", "read": true, "write": false},
			{"attribute": "traits.tier", "read": true, "write": true}]`, invalid, "more than once"},
	} {
		_, err := env.svc.PutSourcePermissions(env.ctx, env.org, created.SourceID, permissions(t, tc.list))
		assert.Contains(t, requireClientError(t, err, http.StatusBadRequest, tc.code), tc.want, name)
	}

	_, err = env.svc.PutSourcePermissions(env.ctx, env.org, created.SourceID, model.SourcePermissionList{})
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourceRequest.Code)
	_, err = env.svc.PatchSourcePermissions(env.ctx, env.org, created.SourceID, permissions(t, `[]`))
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourceRequest.Code)
	assert.Zero(t, env.count(t, "source_attribute_permissions"), "nothing stored")

	unknown := uuid.New().String()
	_, err = env.svc.GetSourcePermissions(env.ctx, env.org, unknown)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	_, err = env.svc.PutSourcePermissions(env.ctx, env.org, unknown, permissions(t, `[]`))
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	_, err = env.svc.PatchSourcePermissions(env.ctx, env.org, unknown,
		permissions(t, `[{"attribute": "traits.tier", "read": false, "write": false}]`))
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
}

func TestChildOrganizationPermissions(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	child := env.addChildOrg(t, env.org)

	_, err = env.svc.PutSourcePermissions(env.ctx, child, created.SourceID, permissions(t, `[]`))
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)
	_, err = env.svc.PatchSourcePermissions(env.ctx, child, created.SourceID,
		permissions(t, `[{"attribute": "traits.tier", "read": false, "write": false}]`))
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)
	_, err = env.svc.GetSourcePermissions(env.ctx, child, created.SourceID)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
}
