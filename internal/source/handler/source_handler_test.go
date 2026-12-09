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

package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/source/apikey"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	"github.com/wso2/identity-customer-data-service/internal/system/database/provider"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

var sourceHandlerOrgCounter atomic.Int64

const validBody = `{"name":"Mobile App","type":"APPLICATION","description":"Events from the mobile apps"}`

type sourceHandlerEnv struct {
	db     *sql.DB
	handle string
	orgID  string
	auth   setup.AuthStub
	h      *SourceHandler
}

// newSourceHandlerEnv gives the test a fresh SQLite database, an organization with CDS enabled and a token stub
// that accepts the source scopes.
func newSourceHandlerEnv(t *testing.T) *sourceHandlerEnv {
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
	auth := setup.InstallAuthStub(t, "source:create", "source:view", "source:update", "source:delete")

	handle := fmt.Sprintf("acme-%d", sourceHandlerOrgCounter.Add(1))
	env := &sourceHandlerEnv{db: testDB.DB, handle: handle, orgID: setup.TestOrgID(handle), auth: auth,
		h: NewSourceHandler()}
	setup.TestOrg(t, handle)
	_, err = env.db.Exec(`INSERT INTO cds_config (org_id, config, value) VALUES (?, 'cds_enabled', 'true')`, env.orgID)
	require.NoError(t, err)
	return env
}

// call runs a handler on a request to the organization of the test, as the router would.
func (e *sourceHandlerEnv) call(t *testing.T, handler http.HandlerFunc, method, token, body,
	sourceID string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "/t/"+e.handle+"/cds/api/v1/sources", strings.NewReader(body))
	request = request.WithContext(context.WithValue(request.Context(), constants.TenantContextKey, e.handle))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	request.Header.Set("Content-Type", "application/json")
	if sourceID != "" {
		request.SetPathValue("sourceId", sourceID)
	}
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	return recorder
}

// add creates a source through the handler and returns the response.
func (e *sourceHandlerEnv) add(t *testing.T) (*httptest.ResponseRecorder, model.SourceCreated) {
	t.Helper()
	recorder := e.call(t, e.h.AddSource, http.MethodPost, e.auth.ValidToken, validBody, "")
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	var created model.SourceCreated
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &created))
	return recorder, created
}

// errorCode returns the code of an error response.
func errorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body), recorder.Body.String())
	return body.Code
}

func TestAddSource(t *testing.T) {
	env := newSourceHandlerEnv(t)

	recorder, created := env.add(t)

	assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
	assert.NotEmpty(t, created.SourceID)
	assert.Equal(t, "Mobile App", created.Name)
	assert.Equal(t, model.TypeApplication, created.Type)
	require.Len(t, created.APIKeys, 1)
	key := created.APIKeys[0]
	assert.NotEmpty(t, key.KeyID)
	assert.True(t, key.Latest)
	assert.Len(t, key.KeyValue, 50)
	assert.True(t, strings.HasPrefix(key.KeyValue, apikey.Prefix))
	assert.True(t, strings.HasSuffix(recorder.Header().Get("Location"),
		"/t/"+env.handle+"/cds/api/v1/sources/"+created.SourceID), recorder.Header().Get("Location"))

	// The body shows permissions as an empty list, not null.
	assert.Contains(t, recorder.Body.String(), `"permissions":[]`)
}

// addTier stores the trait traits.tier in the profile schema of the organization, so a permission can name it.
func (e *sourceHandlerEnv) addTier(t *testing.T) {
	t.Helper()
	_, err := e.db.Exec(`INSERT INTO profile_schema (attribute_id, scope, attribute_name, display_name, value_type,
		merge_strategy, application_identifier, mutability, org_id)
		VALUES ('a-tier', 'traits', 'traits.tier', 'Tier', 'string', 'overwrite', '', 'readWrite', ?)`, e.orgID)
	require.NoError(t, err)
}

func TestAddSourceWithPermissions(t *testing.T) {
	env := newSourceHandlerEnv(t)
	env.addTier(t)

	recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken,
		`{"name":"Mobile App","type":"APPLICATION","description":"d",
		"permissions":[{"attribute":"traits.tier","read":true,"write":true}]}`, "")
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(),
		`"permissions":[{"attribute":"traits.tier","read":true,"write":true}]`)
}

func TestGetSource(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, created := env.add(t)

	recorder := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", created.SourceID)

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.Equal(t, "Mobile App", body["name"])
	assert.Equal(t, []any{}, body["permissions"])
	assert.NotContains(t, body, "source_id", "the details do not repeat the ID of the path")
	assert.NotContains(t, body, "api_keys")
	assert.NotContains(t, recorder.Body.String(), "key_value", "the key value is shown only when it is created")
	assert.NotContains(t, recorder.Body.String(), created.APIKeys[0].KeyValue)
}

func TestGetSourceNotFound(t *testing.T) {
	env := newSourceHandlerEnv(t)

	recorder := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "",
		"3f6c2a1e-0000-4000-8000-000000000000")

	assert.Equal(t, http.StatusNotFound, recorder.Code)
	assert.Equal(t, "CDS-18006", errorCode(t, recorder))
}

func TestAddSourceRefusesABadBody(t *testing.T) {
	env := newSourceHandlerEnv(t)
	tests := map[string]string{
		"malformed JSON":     `{"name":`,
		"an empty body":      ``,
		"an unknown field":   `{"name":"X","type":"APPLICATION","description":"Y","color":"red"}`,
		"a wrong type":       `{"name":1,"type":"APPLICATION","description":"Y"}`,
		"an invalid request": `{"name":"X","type":"application","description":"Y"}`,
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, body, "")
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.Equal(t, "CDS-18001", errorCode(t, recorder))
		})
	}
	var count int
	require.NoError(t, env.db.QueryRow("SELECT COUNT(*) FROM sources").Scan(&count))
	assert.Zero(t, count, "a refused request stores nothing")
}

func TestAddSourceNameConflict(t *testing.T) {
	env := newSourceHandlerEnv(t)
	env.add(t)

	recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, validBody, "")

	assert.Equal(t, http.StatusConflict, recorder.Code)
	assert.Equal(t, "CDS-18007", errorCode(t, recorder))
}

func TestGetSourceRefusesAnIDThatIsNotAUUID(t *testing.T) {
	env := newSourceHandlerEnv(t)

	for _, id := range []string{"abc", "3f6c2a1e", "3f6c2a1e0000400080000000000000000000"} {
		recorder := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", id)
		assert.Equal(t, http.StatusBadRequest, recorder.Code, id)
		assert.Equal(t, "CDS-18002", errorCode(t, recorder), id)
	}
}

func TestSourceHandlersRefuseWhenCDSIsDisabled(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, err := env.db.Exec(`UPDATE cds_config SET value = 'false' WHERE org_id = ? AND config = 'cds_enabled'`,
		env.orgID)
	require.NoError(t, err)

	add := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, validBody, "")
	get := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "",
		"3f6c2a1e-0000-4000-8000-000000000000")
	list := env.call(t, env.h.GetAllSources, http.MethodGet, env.auth.ValidToken, "", "")
	remove := env.call(t, env.h.DeleteSource, http.MethodDelete, env.auth.ValidToken, "",
		"3f6c2a1e-0000-4000-8000-000000000000")
	patch := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken, `{"name":"X"}`,
		"3f6c2a1e-0000-4000-8000-000000000000")
	createKey := env.call(t, env.h.CreateSourceAPIKey, http.MethodPost, env.auth.ValidToken, "", "")
	getKeys := env.call(t, env.h.GetSourceAPIKeys, http.MethodGet, env.auth.ValidToken, "", "")
	deleteKey := env.call(t, env.h.DeleteSourceAPIKey, http.MethodDelete, env.auth.ValidToken, "", "")
	getPermissions := env.call(t, env.h.GetSourcePermissions, http.MethodGet, env.auth.ValidToken, "",
		"3f6c2a1e-0000-4000-8000-000000000000")
	putPermissions := env.call(t, env.h.PutSourcePermissions, http.MethodPut, env.auth.ValidToken,
		`{"permissions":[]}`, "3f6c2a1e-0000-4000-8000-000000000000")
	patchPermissions := env.call(t, env.h.PatchSourcePermissions, http.MethodPatch, env.auth.ValidToken,
		`{"permissions":[]}`, "3f6c2a1e-0000-4000-8000-000000000000")

	for name, recorder := range map[string]*httptest.ResponseRecorder{"add": add, "get": get, "list": list,
		"delete": remove, "patch": patch, "create key": createKey, "get keys": getKeys, "delete key": deleteKey,
		"get permissions": getPermissions, "put permissions": putPermissions,
		"patch permissions": patchPermissions} {
		assert.Equal(t, http.StatusBadRequest, recorder.Code, name)
		assert.Equal(t, "CDS-16001", errorCode(t, recorder), name)
	}
}

func TestSourceHandlersRequireAuthentication(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, created := env.add(t)
	calls := []struct {
		name    string
		handler http.HandlerFunc
		method  string
		body    string
	}{
		{"add", env.h.AddSource, http.MethodPost, validBody},
		{"get", env.h.GetSource, http.MethodGet, ""},
		{"list", env.h.GetAllSources, http.MethodGet, ""},
		{"delete", env.h.DeleteSource, http.MethodDelete, ""},
		{"patch", env.h.PatchSource, http.MethodPatch, `{"name":"X"}`},
		{"create key", env.h.CreateSourceAPIKey, http.MethodPost, ""},
		{"get keys", env.h.GetSourceAPIKeys, http.MethodGet, ""},
		{"delete key", env.h.DeleteSourceAPIKey, http.MethodDelete, ""},
		{"get permissions", env.h.GetSourcePermissions, http.MethodGet, ""},
		{"put permissions", env.h.PutSourcePermissions, http.MethodPut, `{"permissions":[]}`},
		{"patch permissions", env.h.PatchSourcePermissions, http.MethodPatch, `{"permissions":[]}`},
	}
	for _, tc := range calls {
		t.Run(tc.name+" without a token", func(t *testing.T) {
			recorder := env.call(t, tc.handler, tc.method, "", tc.body, created.SourceID)
			assert.Equal(t, http.StatusUnauthorized, recorder.Code)
		})
		t.Run(tc.name+" with the wrong scope", func(t *testing.T) {
			recorder := env.call(t, tc.handler, tc.method, env.auth.OtherToken, tc.body, created.SourceID)
			assert.Equal(t, http.StatusForbidden, recorder.Code)
		})
	}
}

func TestGetAllSources(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, mobile := env.add(t)
	webBody := `{"name":"Web App","type":"WEBHOOK","description":"Contacts","icon_url":"https://cdn.example.com/w.png"}`
	recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, webBody, "")
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	var web model.SourceCreated
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &web))

	recorder = env.call(t, env.h.GetAllSources, http.MethodGet, env.auth.ValidToken, "", "")

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
	var items []map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &items), "a plain array")
	assert.Equal(t, []map[string]any{
		{"source_id": web.SourceID, "name": "Web App", "type": "WEBHOOK", "description": "Contacts",
			"icon_url": "https://cdn.example.com/w.png"},
		{"source_id": mobile.SourceID, "name": "Mobile App", "type": "APPLICATION",
			"description": "Events from the mobile apps"},
	}, items, "newest first; only the summary fields; icon_url only when set")
	assert.NotContains(t, recorder.Body.String(), "key_value")
	assert.NotContains(t, recorder.Body.String(), mobile.APIKeys[0].KeyValue)
}

func TestGetAllSourcesEmpty(t *testing.T) {
	env := newSourceHandlerEnv(t)

	recorder := env.call(t, env.h.GetAllSources, http.MethodGet, env.auth.ValidToken, "", "")

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "[]", strings.TrimSpace(recorder.Body.String()), "an empty array, not null")
}

func TestDeleteSource(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, created := env.add(t)

	for _, attempt := range []string{"first", "second"} {
		recorder := env.call(t, env.h.DeleteSource, http.MethodDelete, env.auth.ValidToken, "", created.SourceID)
		assert.Equal(t, http.StatusNoContent, recorder.Code, attempt)
		assert.Empty(t, recorder.Body.String(), attempt)
		assert.Empty(t, recorder.Header().Get("Content-Type"), "no body, so no content type")
	}

	get := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
	assert.Equal(t, http.StatusNotFound, get.Code)
}

func TestDeleteSourceRefusesAnIDThatIsNotAUUID(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, created := env.add(t)

	for _, id := range []string{"abc", "3f6c2a1e", "3f6c2a1e0000400080000000000000000000"} {
		recorder := env.call(t, env.h.DeleteSource, http.MethodDelete, env.auth.ValidToken, "", id)
		assert.Equal(t, http.StatusBadRequest, recorder.Code, id)
		assert.Equal(t, "CDS-18002", errorCode(t, recorder), id)
	}
	get := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
	assert.Equal(t, http.StatusOK, get.Code, "nothing was deleted")
}

// getBody reads a source through the handler and returns its JSON body.
func (e *sourceHandlerEnv) getBody(t *testing.T, sourceID string) string {
	t.Helper()
	recorder := e.call(t, e.h.GetSource, http.MethodGet, e.auth.ValidToken, "", sourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	return recorder.Body.String()
}

func TestPatchSource(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, created := env.add(t)

	recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"name":"Mobile App v2","icon_url":null}`, created.SourceID)

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
	var body map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.Equal(t, created.SourceID, body["source_id"], "the updated source has its ID")
	assert.Equal(t, "Mobile App v2", body["name"])
	assert.Equal(t, "Events from the mobile apps", body["description"])
	assert.Equal(t, "APPLICATION", body["type"])
	assert.Equal(t, []any{}, body["permissions"])
	assert.Contains(t, body, "created_at")
	assert.Contains(t, body, "updated_at")
	assert.NotContains(t, body, "icon_url", "a removed icon is left out, never null")
	assert.NotContains(t, body, "api_keys")
	assert.NotContains(t, recorder.Body.String(), "key_value")
	assert.NotContains(t, recorder.Body.String(), created.APIKeys[0].KeyValue)

	assert.Contains(t, env.getBody(t, created.SourceID), `"name":"Mobile App v2"`, "the change is stored")
}

func TestPatchSourceRefusesABadBody(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, created := env.add(t)
	before := env.getBody(t, created.SourceID)

	// The decoding cases are the handler's own. The rules on the values are tested in validate_test.go; one case,
	// the empty object, shows that their 400 reaches the client.
	tests := map[string]string{
		"malformed JSON":   `{"name":`,
		"an empty body":    ``,
		"an unknown field": `{"color":"red"}`,
		"type":             `{"type":"WEBHOOK"}`,
		"source_id":        `{"source_id":"3f6c2a1e-0000-4000-8000-000000000000"}`,
		"created_at":       `{"created_at":"2026-01-01T00:00:00Z"}`,
		"updated_at":       `{"updated_at":"2026-01-01T00:00:00Z"}`,
		"a wrong type":     `{"name":1}`,
		"an empty object":  `{}`,
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken, body, created.SourceID)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.Equal(t, "CDS-18001", errorCode(t, recorder))
		})
	}
	assert.Equal(t, before, env.getBody(t, created.SourceID), "a refused patch changes nothing")
}

func TestPatchSourceRefusesAnIDThatIsNotAUUID(t *testing.T) {
	env := newSourceHandlerEnv(t)

	for _, id := range []string{"abc", "3f6c2a1e", "3f6c2a1e0000400080000000000000000000"} {
		recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken, `{"name":"X"}`, id)
		assert.Equal(t, http.StatusBadRequest, recorder.Code, id)
		assert.Equal(t, "CDS-18002", errorCode(t, recorder), id)
	}
}

func TestPatchSourceNotFound(t *testing.T) {
	env := newSourceHandlerEnv(t)

	recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken, `{"name":"X"}`,
		"3f6c2a1e-0000-4000-8000-000000000000")

	assert.Equal(t, http.StatusNotFound, recorder.Code)
	assert.Equal(t, "CDS-18006", errorCode(t, recorder))
}

func TestPatchSourceNameConflict(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, mobile := env.add(t)
	web := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken,
		`{"name":"Web App","type":"WEBHOOK","description":"Contacts"}`, "")
	require.Equal(t, http.StatusCreated, web.Code, web.Body.String())

	recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken, `{"name":"Web App"}`,
		mobile.SourceID)

	assert.Equal(t, http.StatusConflict, recorder.Code)
	assert.Equal(t, "CDS-18007", errorCode(t, recorder))
}

// callKeys runs a key handler on a request to /sources/rotate-key of the organization of the test, with query as
// its query string and keyID, when set, as the keyId of the path.
func (e *sourceHandlerEnv) callKeys(t *testing.T, handler http.HandlerFunc, method, query,
	keyID string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "/t/"+e.handle+"/cds/api/v1/sources/rotate-key?"+query, nil)
	request = request.WithContext(context.WithValue(request.Context(), constants.TenantContextKey, e.handle))
	request.Header.Set("Authorization", "Bearer "+e.auth.ValidToken)
	if keyID != "" {
		request.SetPathValue("keyId", keyID)
	}
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	return recorder
}

// TestSourceAPIKeys rotates a key, lists the keys and deletes the old one. key_value is in the 201 only, on the new
// key; the list never has one; the delete is a 204 with no body.
func TestSourceAPIKeys(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, created := env.add(t)
	query := "source_id=" + strings.ToUpper(created.SourceID)

	recorder := env.callKeys(t, env.h.CreateSourceAPIKey, http.MethodPost, query, "")
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
	assert.Equal(t, 1, strings.Count(recorder.Body.String(), `"key_value"`), "only the new key has its value")
	var rotated model.SourceAPIKeyList
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &rotated))
	require.Len(t, rotated.APIKeys, 2)
	assert.True(t, strings.HasPrefix(rotated.APIKeys[0].KeyValue, apikey.Prefix), "the new key comes first")

	recorder = env.callKeys(t, env.h.GetSourceAPIKeys, http.MethodGet, query, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "key_value", "a list never shows a key value")
	assert.JSONEq(t, fmt.Sprintf(`{"api_keys":[{"key_id":%q,"latest":true},{"key_id":%q,"latest":false}]}`,
		rotated.APIKeys[0].KeyID, created.APIKeys[0].KeyID), recorder.Body.String())

	recorder = env.callKeys(t, env.h.DeleteSourceAPIKey, http.MethodDelete, "",
		strings.ToUpper(created.APIKeys[0].KeyID))
	assert.Equal(t, http.StatusNoContent, recorder.Code, recorder.Body.String())
	assert.Empty(t, recorder.Body.String())
	assert.Empty(t, recorder.Header().Get("Content-Type"))
}

func TestSourceAPIKeyHandlersRefuseABadID(t *testing.T) {
	env := newSourceHandlerEnv(t)
	for name, query := range map[string]string{"missing": "", "not a UUID": "source_id=abc",
		"empty": "source_id="} {
		for _, call := range []struct {
			handler http.HandlerFunc
			method  string
		}{{env.h.CreateSourceAPIKey, http.MethodPost}, {env.h.GetSourceAPIKeys, http.MethodGet}} {
			recorder := env.callKeys(t, call.handler, call.method, query, "")
			assert.Equal(t, http.StatusBadRequest, recorder.Code, call.method+" "+name)
			assert.Equal(t, "CDS-18002", errorCode(t, recorder), call.method+" "+name)
		}
	}

	recorder := env.callKeys(t, env.h.DeleteSourceAPIKey, http.MethodDelete, "", "abc")
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Equal(t, "CDS-18003", errorCode(t, recorder))
}

// TestSourcePermissionHandlers replaces, patches and reads the permissions of a source: each answers 200 with the
// stored list in the contract's shape.
func TestSourcePermissionHandlers(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, created := env.add(t)
	env.addTier(t)

	recorder := env.call(t, env.h.PutSourcePermissions, http.MethodPut, env.auth.ValidToken,
		`{"permissions":[{"attribute":"traits.tier","read":true,"write":true}]}`, created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, `{"permissions":[{"attribute":"traits.tier","read":true,"write":true}]}`, recorder.Body.String())

	recorder = env.call(t, env.h.PatchSourcePermissions, http.MethodPatch, env.auth.ValidToken,
		`{"permissions":[{"attribute":"traits.tier","read":false,"write":false}]}`, created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, `{"permissions":[]}`, recorder.Body.String())

	recorder = env.call(t, env.h.GetSourcePermissions, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, `{"permissions":[]}`, recorder.Body.String())
}

// TestSourcePermissionHandlersRefuseABadBody checks the body errors the handler owns: a permission without a
// field, and an unknown field inside a permission.
func TestSourcePermissionHandlersRefuseABadBody(t *testing.T) {
	env := newSourceHandlerEnv(t)
	_, created := env.add(t)
	for body, want := range map[string]string{
		`{"permissions":[{"attribute":"traits.tier","read":true}]}`:                    "'write' is missing",
		`{"permissions":[{"attribute":"traits.tier","read":true,"write":true,"x":1}]}`: `Unknown field "x"`,
	} {
		recorder := env.call(t, env.h.PutSourcePermissions, http.MethodPut, env.auth.ValidToken, body,
			created.SourceID)
		assert.Equal(t, http.StatusBadRequest, recorder.Code, body)
		var response struct {
			Code        string `json:"code"`
			Description string `json:"description"`
		}
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
		assert.Equal(t, "CDS-18001", response.Code, body)
		assert.Contains(t, response.Description, want, body)
	}
}
