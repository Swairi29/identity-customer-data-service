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
	assert.NotEmpty(t, key.KeyValue, "the value is shown once, here (its format: TestGenerateValueFormat)")

	got, err := env.svc.GetSource(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, created.SourceDetails, *got, "a read returns what the create returned, times included")
}

// TestAddSourceRefusesAnInvalidRequest checks that validateSourceRequest calls each check, with the right limit.
// The formats each check refuses are tested on their own: TestTrimLength, TestValidIconURL, TestSourceTypeValid.
func TestAddSourceRefusesAnInvalidRequest(t *testing.T) {
	// valid returns a valid body with the extra fields added.
	valid := func(extra string) string {
		return `{"name": "n", "type": "APPLICATION", "description": "d"` + extra + `}`
	}
	tests := map[string]string{
		"missing name":         `{"type": "APPLICATION", "description": "d"}`,
		"name too long":        `{"name": "` + strings.Repeat("a", 256) + `", "type": "WEBHOOK", "description": "d"}`,
		"missing type":         `{"name": "n", "description": "d"}`,
		"missing description":  `{"name": "n", "type": "APPLICATION"}`,
		"description too long": `{"name": "n", "type": "WEBHOOK", "description": "` + strings.Repeat("a", 1025) + `"}`,
		"http icon":            valid(`, "icon_url": "http://cdn.example.com/icon.png"`),
		"null icon":            valid(`, "icon_url": null`),
		"null permissions":     valid(`, "permissions": null`),
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			env := newSourceEnv(t)
			_, err := env.svc.AddSource(env.ctx, env.org, decode(t, body))
			requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourceRequest.Code)
			assert.Zero(t, env.count(t, "sources"), "nothing is stored")
			assert.Zero(t, env.count(t, "source_api_keys"), "no key is stored")
		})
	}
}

func TestAddSourceWithPermissions(t *testing.T) {
	env := newSourceEnv(t)
	env.addAttribute(t, constants.Traits, "traits.tier", "")
	env.addAttribute(t, constants.Traits, "traits.age", "")

	created, err := env.svc.AddSource(env.ctx, env.org, decode(t, `{"name": "n", "type": "WEBHOOK",
		"description": "d", "permissions": [
		{"attribute": "traits.tier"},
		{"attribute": "traits.age"}]}`))
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{
		{Attribute: "traits.age"},
		{Attribute: "traits.tier"},
	}, created.Permissions, "sorted")

	got, err := env.svc.GetSource(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, created.SourceDetails, *got, "the 201 lists what is stored")
}

// TestAddSourceRefusesABadPermission checks that a permission the schema refuses creates nothing, and that it is a
// 400 even when the name is taken: the request is checked before it is compared with other sources.
func TestAddSourceRefusesABadPermission(t *testing.T) {
	env := newSourceEnv(t)
	bad := `{"name": "Mobile App", "type": "WEBHOOK", "description": "d",
		"permissions": [{"attribute": "traits.age"}]}`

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

// TestGetSourceNotFound checks the 404 and its text. That another organization's source is not found is the store's
// rule (store TestGetSourceNotFound).
func TestGetSourceNotFound(t *testing.T) {
	env := newSourceEnv(t)

	unknown := uuid.New().String()
	_, err := env.svc.GetSource(env.ctx, env.org, unknown)
	description := requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	assert.Equal(t, fmt.Sprintf("No source with ID '%s' exists in organization '%s'.", unknown, env.org.Handle),
		description)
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
}

// TestPatchSourcePermissions checks that permissions sent on a patch replace the whole list, that [] removes them
// all, and that a patch without permissions leaves them.
func TestPatchSourcePermissions(t *testing.T) {
	env := newSourceEnv(t)
	env.addAttribute(t, constants.Traits, "traits.tier", "")
	env.addAttribute(t, constants.Traits, "traits.age", "")
	created, err := env.svc.AddSource(env.ctx, env.org,
		decode(t, `{"name": "Mobile App", "type": "APPLICATION", "description": "d",
			"permissions": [{"attribute": "traits.tier"}]}`))
	require.NoError(t, err)

	updated, err := env.patch(t, env.org, created.SourceID, `{"name": "Mobile App v2"}`)
	require.NoError(t, err)
	assert.Equal(t, created.Permissions, updated.Permissions, "a patch without permissions leaves them")

	updated, err = env.patch(t, env.org, created.SourceID,
		`{"permissions": [{"attribute": "traits.age"}]}`)
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{{Attribute: "traits.age"}}, updated.Permissions,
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

// TestPatchSourceNotFound checks the 404 and its text, and that the body is checked first. That another
// organization's source is not found is the store's rule (store TestUpdateSourceNotFound).
func TestPatchSourceNotFound(t *testing.T) {
	env := newSourceEnv(t)

	unknown := uuid.New().String()
	_, err := env.patch(t, env.org, unknown, `{"name": "X"}`)
	description := requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	assert.Equal(t, fmt.Sprintf("No source with ID '%s' exists in organization '%s'.", unknown, env.org.Handle),
		description)

	// The body is checked first, so a bad body is a 400 even for a source that does not exist.
	_, err = env.patch(t, env.org, unknown, `{"name": ""}`)
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourceRequest.Code)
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
		`{"name": "Changed", "permissions": [{"attribute": "traits.tier"}]}`)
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

// TestCreateSourceAPIKey checks the 201 body: every key of the source, the new one first with latest: true and its
// value; the older one with latest: false and no value.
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
	assert.NotEmpty(t, newKey.KeyValue, "the new key's value is shown once, here")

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
	_, err = env.svc.CreateSourceAPIKey(env.ctx, env.addPrimaryOrg(t), created.SourceID)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	assert.Equal(t, 2, env.count(t, "source_api_keys"), "no key is stored")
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

	rotated, err := env.svc.CreateSourceAPIKey(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	err = env.svc.DeleteSourceAPIKey(env.ctx, env.addPrimaryOrg(t), rotated.APIKeys[0].KeyID)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceAPIKeyNotFound.Code)
	assert.Equal(t, 2, env.count(t, "source_api_keys"), "another organization's key is not deleted")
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

// addAttribute stores a readWrite attribute of the profile schema of the organization and returns its ID.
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

// setMutability changes the mutability of a schema attribute, as a schema update does.
func (e *sourceEnv) setMutability(t *testing.T, attributeID, mutability string) {
	t.Helper()
	_, err := e.db.Exec(`UPDATE profile_schema SET mutability = $1 WHERE attribute_id = $2`, mutability, attributeID)
	require.NoError(t, err)
}

// permissions builds a permission list from JSON, as the handler does.
func permissions(t *testing.T, list string) model.SourcePermissionList {
	t.Helper()
	var req model.SourcePermissionList
	require.NoError(t, json.Unmarshal([]byte(`{"permissions": `+list+`}`), &req))
	return req
}

// permissionPatch builds the body of a permissions patch from JSON, as the handler does.
func permissionPatch(t *testing.T, body string) model.SourcePermissionPatch {
	t.Helper()
	var req model.SourcePermissionPatch
	require.NoError(t, json.Unmarshal([]byte(body), &req))
	return req
}

// TestSourcePermissions replaces, reads and patches the permissions of a source against a real schema. The two
// applications both have a theme, so storing the attribute_id of mobile_app shows the lookup used the application.
func TestSourcePermissions(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	env.addAttribute(t, constants.Traits, "traits.tier", "")
	env.addAttribute(t, constants.Traits, "traits.age", "")
	mobileTheme := env.addAttribute(t, constants.ApplicationData, "application_data.theme", "mobile_app")
	env.addAttribute(t, constants.ApplicationData, "application_data.theme", "web_app")

	stored, err := env.svc.PutSourcePermissions(env.ctx, env.org, created.SourceID, permissions(t, `[
		{"attribute": "traits.tier"},
		{"attribute": "application_data.mobile_app.theme"}]`))
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{
		{Attribute: "application_data.mobile_app.theme"},
		{Attribute: "traits.tier"},
	}, stored.Permissions, "sorted")
	var n int
	require.NoError(t, env.db.QueryRow(`SELECT COUNT(*) FROM source_attribute_permissions
		WHERE attribute_id = ?`, mobileTheme).Scan(&n))
	assert.Equal(t, 1, n, "the theme of mobile_app, not of web_app")

	got, err := env.svc.GetSourcePermissions(env.ctx, env.org, created.SourceID)
	require.NoError(t, err)
	assert.Equal(t, stored, got)

	patched, err := env.svc.PatchSourcePermissions(env.ctx, env.org, created.SourceID, permissionPatch(t, `{
		"add": [{"attribute": "traits.age"}, {"attribute": "traits.tier"}],
		"remove": [{"attribute": "application_data.mobile_app.theme"}, {"attribute": "traits.not_in_schema"}]}`))
	require.NoError(t, err, "adding a stored attribute or removing one not in the schema is not an error")
	assert.Equal(t, []model.SourcePermission{
		{Attribute: "traits.age"},
		{Attribute: "traits.tier"},
	}, patched.Permissions, "age added, theme removed, tier kept")

	emptied, err := env.svc.PutSourcePermissions(env.ctx, env.org, created.SourceID, permissions(t, `[]`))
	require.NoError(t, err)
	assert.Equal(t, []model.SourcePermission{}, emptied.Permissions, "[] removes every permission")
}

func TestSourcePermissionsRefused(t *testing.T) {
	env := newSourceEnv(t)
	created, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	env.addAttribute(t, constants.Traits, "traits.tier", "")
	env.setMutability(t, env.addAttribute(t, constants.Traits, "traits.created", ""), constants.MutabilityReadOnly)
	env.addAttribute(t, constants.IdentityAttributes, "identity_attributes.email", "")
	env.addAttribute(t, constants.ApplicationData, "application_data.theme", "mobile_app")

	for name, tc := range map[string]struct{ list, want string }{
		"not in the schema":   {`[{"attribute": "traits.age"}]`, "not in the profile schema"},
		"another application": {`[{"attribute": "application_data.web_app.theme"}]`, "not in the profile schema"},
		"repeated":            {`[{"attribute": "traits.tier"}, {"attribute": "traits.tier"}]`, "more than once"},
		"identity attribute":  {`[{"attribute": "identity_attributes.email"}]`, "identity attribute"},
		"readOnly attribute":  {`[{"attribute": "traits.created"}]`, "readOnly"},
	} {
		_, err := env.svc.PutSourcePermissions(env.ctx, env.org, created.SourceID, permissions(t, tc.list))
		assert.Contains(t, requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourcePermission.Code),
			tc.want, name)
	}
	_, err = env.svc.PatchSourcePermissions(env.ctx, env.org, created.SourceID, permissionPatch(t,
		`{"add": [{"attribute": "traits.tier"}], "remove": [{"attribute": "traits.tier"}]}`))
	assert.Contains(t, requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourcePermission.Code),
		"more than once", "an attribute in both add and remove")

	_, err = env.svc.PutSourcePermissions(env.ctx, env.org, created.SourceID, model.SourcePermissionList{})
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourceRequest.Code)
	_, err = env.svc.PatchSourcePermissions(env.ctx, env.org, created.SourceID, permissionPatch(t, `{"add": []}`))
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidSourceRequest.Code)
	assert.Zero(t, env.count(t, "source_attribute_permissions"), "nothing stored")

	unknown := uuid.New().String()
	_, err = env.svc.GetSourcePermissions(env.ctx, env.org, unknown)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	_, err = env.svc.PutSourcePermissions(env.ctx, env.org, unknown, permissions(t, `[]`))
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
	_, err = env.svc.PatchSourcePermissions(env.ctx, env.org, unknown,
		permissionPatch(t, `{"remove": [{"attribute": "traits.tier"}]}`))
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
		permissionPatch(t, `{"remove": [{"attribute": "traits.tier"}]}`))
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)
	_, err = env.svc.GetSourcePermissions(env.ctx, child, created.SourceID)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound.Code)
}
