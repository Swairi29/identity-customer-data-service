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

	"github.com/wso2/identity-customer-data-service/internal/destination/model"
	"github.com/wso2/identity-customer-data-service/internal/system/config"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	"github.com/wso2/identity-customer-data-service/internal/system/database/provider"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

var destinationHandlerOrgCounter atomic.Int64

// validBody is a WEBHOOK with API key auth. Its secret must never be in a response.
const (
	secretText = "example-api-key-1"
	validBody  = `{"name":"Loyalty webhook","type":"WEBHOOK","description":"Sends loyalty changes",` +
		`"endpoint":{"url":"https://hooks.example.com/cds","headers":{"X-Tenant":"acme"},"timeout_ms":5000,` +
		`"auth":{"type":"API_KEY","value":"` + secretText + `"}}}`
	unknownID = "8c2f4e1a-5b7d-4e3a-9f6c-1a2b3c4d5e6f"
	// testKey is 32 zero bytes, base64 encoded.
	testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
)

type destinationHandlerEnv struct {
	db     *sql.DB
	handle string
	orgID  string
	auth   setup.AuthStub
	h      *DestinationHandler
}

// newDestinationHandlerEnv gives the test a fresh SQLite database, an organization with CDS enabled, the
// destination key, and a token stub that accepts the destination scopes.
func newDestinationHandlerEnv(t *testing.T) *destinationHandlerEnv {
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
	// The service builds its sealer once per process, so every test sets the same key.
	_ = config.InitializeCDSRuntime(t.TempDir(), &config.Config{})
	config.GetCDSRuntime().Config.Destination.Secrets.EncryptionKey = testKey
	auth := setup.InstallAuthStub(t, "destination:create", "destination:view", "destination:update",
		"destination:delete")

	handle := fmt.Sprintf("acme-%d", destinationHandlerOrgCounter.Add(1))
	env := &destinationHandlerEnv{db: testDB.DB, handle: handle, orgID: setup.TestOrgID(handle), auth: auth,
		h: NewDestinationHandler()}
	setup.TestOrg(t, handle)
	_, err = env.db.Exec(`INSERT INTO cds_config (org_id, config, value) VALUES (?, 'cds_enabled', 'true')`, env.orgID)
	require.NoError(t, err)
	return env
}

// call runs a handler on a request to the organization of the test, as the router would.
func (e *destinationHandlerEnv) call(t *testing.T, handler http.HandlerFunc, method, token, body,
	destinationID string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "/t/"+e.handle+"/cds/api/v1/destinations", strings.NewReader(body))
	request = request.WithContext(context.WithValue(request.Context(), constants.TenantContextKey, e.handle))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	request.Header.Set("Content-Type", "application/json")
	if destinationID != "" {
		request.SetPathValue("destinationId", destinationID)
	}
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	return recorder
}

// add creates the destination of validBody through the handler and returns the response.
func (e *destinationHandlerEnv) add(t *testing.T) (*httptest.ResponseRecorder, model.DestinationCreated) {
	t.Helper()
	recorder := e.call(t, e.h.AddDestination, http.MethodPost, e.auth.ValidToken, validBody, "")
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	var created model.DestinationCreated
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

// TestAddAndGetDestination checks the 201, its Location, the body shape, and that neither POST nor GET returns
// the secret.
func TestAddAndGetDestination(t *testing.T) {
	env := newDestinationHandlerEnv(t)
	recorder, created := env.add(t)

	assert.True(t, strings.HasSuffix(recorder.Header().Get("Location"),
		"/t/"+env.handle+"/cds/api/v1/destinations/"+created.DestinationID), recorder.Header().Get("Location"))
	assert.NotContains(t, recorder.Body.String(), secretText)
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.JSONEq(t, `{"url":"https://hooks.example.com/cds","headers":{"X-Tenant":"acme"},"timeout_ms":5000,`+
		`"auth":{"type":"API_KEY","header":"X-API-Key"}}`, string(body["endpoint"]))
	assert.JSONEq(t, `[]`, string(body["permissions"]))
	assert.JSONEq(t, `true`, string(body["enabled"]))
	assert.NotContains(t, body, "icon_url", "an optional field left out is not written as null")

	get := env.call(t, env.h.GetDestination, http.MethodGet, env.auth.ValidToken, "", created.DestinationID)
	require.Equal(t, http.StatusOK, get.Code, get.Body.String())
	assert.NotContains(t, get.Body.String(), secretText)
	var details map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &details))
	assert.NotContains(t, details, "destination_id", "the path names the destination already")
	assert.JSONEq(t, string(body["endpoint"]), string(details["endpoint"]))
}

func TestGetAllDestinations(t *testing.T) {
	env := newDestinationHandlerEnv(t)
	empty := env.call(t, env.h.GetAllDestinations, http.MethodGet, env.auth.ValidToken, "", "")
	require.Equal(t, http.StatusOK, empty.Code, empty.Body.String())
	assert.JSONEq(t, `[]`, empty.Body.String())

	_, created := env.add(t)
	list := env.call(t, env.h.GetAllDestinations, http.MethodGet, env.auth.ValidToken, "", "")
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	assert.JSONEq(t, `[{"destination_id":"`+created.DestinationID+`","name":"Loyalty webhook","type":"WEBHOOK",`+
		`"description":"Sends loyalty changes","enabled":true}]`, list.Body.String(),
		"a short summary: no endpoint, permissions or times, and no icon_url when unset")
}

func TestDeleteDestination(t *testing.T) {
	env := newDestinationHandlerEnv(t)
	_, created := env.add(t)

	recorder := env.call(t, env.h.DeleteDestination, http.MethodDelete, env.auth.ValidToken, "",
		created.DestinationID)
	assert.Equal(t, http.StatusNoContent, recorder.Code)
	assert.Empty(t, recorder.Body.String())

	get := env.call(t, env.h.GetDestination, http.MethodGet, env.auth.ValidToken, "", created.DestinationID)
	assert.Equal(t, http.StatusNotFound, get.Code)
	assert.Equal(t, "CDS-18106", errorCode(t, get))

	again := env.call(t, env.h.DeleteDestination, http.MethodDelete, env.auth.ValidToken, "", created.DestinationID)
	assert.Equal(t, http.StatusNoContent, again.Code, "deleting again is not an error")
}

// TestPatchDestination checks the 200 and its shape, that the new secret is not in it, and that a field PATCH does
// not have is refused as unknown.
func TestPatchDestination(t *testing.T) {
	env := newDestinationHandlerEnv(t)
	_, created := env.add(t)

	recorder := env.call(t, env.h.PatchDestination, http.MethodPatch, env.auth.ValidToken,
		`{"name":"Renamed","endpoint":{"auth":{"type":"API_KEY","value":"example-api-key-2"}}}`,
		created.DestinationID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "example-api-key-2")
	var updated model.DestinationUpdated
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &updated))
	assert.Equal(t, created.DestinationID, updated.DestinationID)
	assert.Equal(t, "Renamed", updated.Name)
	assert.Equal(t, created.Endpoint.Headers, updated.Endpoint.Headers, "the fields left out are kept")

	refused := env.call(t, env.h.PatchDestination, http.MethodPatch, env.auth.ValidToken, `{"type":"MI_INTEGRATOR"}`,
		created.DestinationID)
	assert.Equal(t, http.StatusBadRequest, refused.Code)
	assert.Equal(t, "CDS-18101", errorCode(t, refused), "type cannot be changed: it is not a field of a PATCH")
}

func TestAddDestinationRefusesABadBody(t *testing.T) {
	env := newDestinationHandlerEnv(t)
	tests := map[string]struct{ body, code string }{
		"malformed JSON":   {`{"name":`, "CDS-18101"},
		"an empty body":    {``, "CDS-18101"},
		"an unknown field": {strings.Replace(validBody, `"name"`, `"color":"red","name"`, 1), "CDS-18101"},
		"an unknown endpoint field": {strings.Replace(validBody, `"timeout_ms"`, `"retries":3,"timeout_ms"`, 1),
			"CDS-18101"},
		// An object inside an Optional is decoded by the model, not by the handler's decoder: both levels refuse.
		"an unknown auth field": {strings.Replace(validBody, `"type":"API_KEY"`, `"type":"API_KEY","ttl":60`, 1),
			"CDS-18101"},
		"a wrong type": {strings.Replace(validBody, `"timeout_ms":5000`, `"timeout_ms":"5000"`, 1),
			"CDS-18101"},
		"another type's field": {strings.Replace(validBody, `"timeout_ms"`, `"deployment":"ON_PREM","timeout_ms"`, 1),
			"CDS-18105"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			recorder := env.call(t, env.h.AddDestination, http.MethodPost, env.auth.ValidToken, tc.body, "")
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.Equal(t, tc.code, errorCode(t, recorder))
		})
	}
	var count int
	require.NoError(t, env.db.QueryRow("SELECT COUNT(*) FROM destinations").Scan(&count))
	assert.Zero(t, count, "a refused request stores nothing")
}

// TestAddDestinationRefusesABodyOverTheLimit sends a valid body after 1 MiB of spaces: without the limit it would
// be a 201.
func TestAddDestinationRefusesABodyOverTheLimit(t *testing.T) {
	env := newDestinationHandlerEnv(t)
	recorder := env.call(t, env.h.AddDestination, http.MethodPost, env.auth.ValidToken,
		strings.Repeat(" ", maxBodyBytes)+validBody, "")
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Equal(t, "CDS-18101", errorCode(t, recorder))
	assert.Contains(t, recorder.Body.String(), "at most 1 MiB")
}

// TestDestinationHandlersRefuseAnIDThatIsNotAUUID checks that each handler with a destinationId in its path checks
// it.
func TestDestinationHandlersRefuseAnIDThatIsNotAUUID(t *testing.T) {
	env := newDestinationHandlerEnv(t)
	for name, call := range map[string]struct {
		handler http.HandlerFunc
		method  string
	}{
		"get":    {env.h.GetDestination, http.MethodGet},
		"patch":  {env.h.PatchDestination, http.MethodPatch},
		"delete": {env.h.DeleteDestination, http.MethodDelete},
	} {
		recorder := env.call(t, call.handler, call.method, env.auth.ValidToken, "", "abc")
		assert.Equal(t, http.StatusBadRequest, recorder.Code, name)
		assert.Equal(t, "CDS-18102", errorCode(t, recorder), name)
	}
}

func TestDestinationHandlersRefuseWhenCDSIsDisabled(t *testing.T) {
	env := newDestinationHandlerEnv(t)
	_, err := env.db.Exec(`UPDATE cds_config SET value = 'false' WHERE org_id = ? AND config = 'cds_enabled'`,
		env.orgID)
	require.NoError(t, err)

	for name, recorder := range map[string]*httptest.ResponseRecorder{
		"add":  env.call(t, env.h.AddDestination, http.MethodPost, env.auth.ValidToken, validBody, ""),
		"get":  env.call(t, env.h.GetDestination, http.MethodGet, env.auth.ValidToken, "", unknownID),
		"list": env.call(t, env.h.GetAllDestinations, http.MethodGet, env.auth.ValidToken, "", ""),
		"patch": env.call(t, env.h.PatchDestination, http.MethodPatch, env.auth.ValidToken, `{"name":"n"}`,
			unknownID),
		"delete": env.call(t, env.h.DeleteDestination, http.MethodDelete, env.auth.ValidToken, "", unknownID),
	} {
		assert.Equal(t, http.StatusBadRequest, recorder.Code, name)
		assert.Equal(t, "CDS-16001", errorCode(t, recorder), name)
	}
}

func TestDestinationHandlersRequireAuthentication(t *testing.T) {
	env := newDestinationHandlerEnv(t)
	calls := []struct {
		name    string
		handler http.HandlerFunc
		method  string
		body    string
	}{
		{"add", env.h.AddDestination, http.MethodPost, validBody},
		{"get", env.h.GetDestination, http.MethodGet, ""},
		{"list", env.h.GetAllDestinations, http.MethodGet, ""},
		{"patch", env.h.PatchDestination, http.MethodPatch, `{"name":"n"}`},
		{"delete", env.h.DeleteDestination, http.MethodDelete, ""},
	}
	for _, tc := range calls {
		t.Run(tc.name+" without a token", func(t *testing.T) {
			recorder := env.call(t, tc.handler, tc.method, "", tc.body, unknownID)
			assert.Equal(t, http.StatusUnauthorized, recorder.Code)
		})
		t.Run(tc.name+" with the wrong scope", func(t *testing.T) {
			recorder := env.call(t, tc.handler, tc.method, env.auth.OtherToken, tc.body, unknownID)
			assert.Equal(t, http.StatusForbidden, recorder.Code)
		})
	}
}
