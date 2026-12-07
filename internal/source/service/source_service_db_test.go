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
		"permissions not supported yet": {valid(`, "permissions": [{"attribute": "traits.age", "read": true}]`),
			errors2.InvalidSourcePermission.Code},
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

	lower := validRequest()
	lower.Name = "mobile app"
	_, err = env.svc.AddSource(env.ctx, env.org, lower)
	assert.NoError(t, err, "names are case-sensitive")

	_, err = env.svc.AddSource(env.ctx, env.addPrimaryOrg(t), validRequest())
	assert.NoError(t, err, "another organization may use the name")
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

func TestGetAllSources(t *testing.T) {
	env := newSourceEnv(t)
	none, err := env.svc.GetAllSources(env.ctx, env.org)
	require.NoError(t, err)
	assert.NotNil(t, none, "an empty list, not nil")
	assert.Empty(t, none)

	mobile, err := env.svc.AddSource(env.ctx, env.org, validRequest())
	require.NoError(t, err)
	web := validRequest()
	web.Name = "  Web App  "
	web.Type = model.TypeWebhook
	web.IconURL = model.Optional[string]{Set: true, Value: "https://cdn.example.com/icon.png"}
	webCreated, err := env.svc.AddSource(env.ctx, env.org, web)
	require.NoError(t, err)
	_, err = env.svc.AddSource(env.ctx, env.addPrimaryOrg(t), validRequest())
	require.NoError(t, err)

	sources, err := env.svc.GetAllSources(env.ctx, env.org)
	require.NoError(t, err)
	assert.Equal(t, []model.Source{
		{SourceID: webCreated.SourceID, Name: "Web App", Type: model.TypeWebhook,
			Description: "Events from the mobile apps", IconURL: "https://cdn.example.com/icon.png"},
		{SourceID: mobile.SourceID, Name: "Mobile App", Type: model.TypeApplication,
			Description: "Events from the mobile apps"},
	}, sources, "newest first, trimmed, only this organization's")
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
