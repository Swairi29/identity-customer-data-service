/*
 * Copyright (c) 2026, WSO2 LLC. (http://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

const mobileApp = `{"name":"Mobile App","type":"APPLICATION","description":"Events from the iOS and Android apps",` +
	`"icon_url":"https://cdn.example.com/icons/mobile.png"}`

var sourceHandlerOrgCounter atomic.Int64

type sourceHandlerEnv struct {
	handle string
	org    orgModel.Ref
	db     *sql.DB
	auth   setup.AuthStub
	h      *SourceHandler
}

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
	auth := setup.InstallAuthStub(t, "source:view", "source:create", "source:update", "source:delete",
		"profile:view")

	handle := fmt.Sprintf("acme-%d", sourceHandlerOrgCounter.Add(1))
	org := setup.TestOrg(t, handle)
	return &sourceHandlerEnv{handle: handle, org: org, db: testDB.DB, auth: auth, h: NewSourceHandler()}
}

func (e *sourceHandlerEnv) call(t *testing.T, handler http.HandlerFunc, method, token, body,
	sourceID string) *httptest.ResponseRecorder {
	t.Helper()
	path := "/t/" + e.handle + "/cds/api/v1/sources"
	if sourceID != "" {
		path += "/" + sourceID
	}
	request := httptest.NewRequest(method, path, strings.NewReader(body))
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

// addMobileApp creates the mobileApp source and returns it.
func (e *sourceHandlerEnv) addMobileApp(t *testing.T) model.SourceResponse {
	t.Helper()
	recorder := e.call(t, e.h.AddSource, http.MethodPost, e.auth.ValidToken, mobileApp, "")
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	var created model.SourceResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &created))
	return created
}

func requireError(t *testing.T, recorder *httptest.ResponseRecorder, status int, code errors2.ErrorMessage) string {
	t.Helper()
	require.Equal(t, status, recorder.Code, recorder.Body.String())
	var body struct {
		Code        string `json:"code"`
		Message     string `json:"message"`
		Description string `json:"description"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.Equal(t, code.Code, body.Code)
	assert.Equal(t, code.Message, body.Message)
	return body.Description
}

func TestAddSourceReturnsTheCreatedSource(t *testing.T) {
	env := newSourceHandlerEnv(t)

	recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, mobileApp, "")

	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.ElementsMatch(t, []string{"source_id", "name", "type", "description", "icon_url", "api_key",
		"api_key_hint", "created_at", "updated_at"}, keys(body),
		"the body has the fields of the SourceCreated schema, no org_id, and no transformation_id when none is linked")
	apiKey := body["api_key"].(string)
	assert.True(t, strings.HasPrefix(apiKey, "cds_sk_"), "the key starts with cds_sk_")
	assert.Len(t, apiKey, model.APIKeyLength)
	assert.Equal(t, "cds_sk_…"+apiKey[len(apiKey)-4:], body["api_key_hint"])
	assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"), "no cache keeps the key")

	sourceID := body["source_id"].(string)
	_, err := uuid.Parse(sourceID)
	assert.NoError(t, err)
	assert.Equal(t, "Mobile App", body["name"])
	assert.Equal(t, "APPLICATION", body["type"])
	assert.Equal(t, "/t/"+env.handle+"/cds/api/v1/sources/"+sourceID, recorder.Header().Get("Location"))
	assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
}

func TestAddSourceRejectsUnknownFields(t *testing.T) {
	env := newSourceHandlerEnv(t)

	for _, body := range []string{
		`{"source_id":"3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90","name":"A","icon_url":"https://a.example.com/a.png"}`,
		`{"name":"A","icon_url":"https://a.example.com/a.png","url":"https://a.example.com"}`,
	} {
		recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, body, "")
		description := requireError(t, recorder, http.StatusBadRequest, errors2.AddSourceBadRequest)
		assert.Contains(t, description, "Unknown field")
	}

	recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, `{"name":`, "")
	requireError(t, recorder, http.StatusBadRequest, errors2.AddSourceBadRequest)
}

func TestAddSourceValidationAndConflict(t *testing.T) {
	env := newSourceHandlerEnv(t)

	recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken,
		`{"icon_url":"https://a.example.com/a.png"}`, "")
	requireError(t, recorder, http.StatusBadRequest, errors2.SourceNameInvalid)

	recorder = env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken,
		`{"name":"A","type":"WEBHOOK","icon_url":"http://a.example.com/a.png"}`, "")
	requireError(t, recorder, http.StatusBadRequest, errors2.SourceIconURLInvalid)

	env.addMobileApp(t)
	recorder = env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, mobileApp, "")
	description := requireError(t, recorder, http.StatusConflict, errors2.SourceAlreadyExists)
	assert.Equal(t, "A source named 'Mobile App' already exists in this organization.", description)
}

func TestGetSources(t *testing.T) {
	env := newSourceHandlerEnv(t)

	recorder := env.call(t, env.h.GetAllSources, http.MethodGet, env.auth.ValidToken, "", "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, `[]`, recorder.Body.String(), "an org without sources gets an empty array")

	created := env.addMobileApp(t)
	recorder = env.call(t, env.h.GetAllSources, http.MethodGet, env.auth.ValidToken, "", "")
	require.Equal(t, http.StatusOK, recorder.Code)
	var listed []model.SourceResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &listed))
	require.Len(t, listed, 1)
	assert.Equal(t, created, listed[0])

	assert.Contains(t, recorder.Body.String(), `"source_id":"`+created.SourceID+`"`,
		"the list keeps source_id, so the items can be told apart")

	recorder = env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code)
	var fetched model.SourceDetailsResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &fetched))
	assert.Equal(t, created.SourceDetailsResponse, fetched)
	requireNoKey(t, recorder, "source_id", "GET by ID does not repeat the ID the caller gave")
}

// requireNoKey checks that the JSON object of the response has no such key.
func requireNoKey(t *testing.T, recorder *httptest.ResponseRecorder, key, msg string) {
	t.Helper()
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.NotContains(t, keys(body), key, msg)
}

func TestGetSourceErrors(t *testing.T) {
	env := newSourceHandlerEnv(t)

	recorder := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", "abc123")
	requireError(t, recorder, http.StatusBadRequest, errors2.SourceIDInvalid)

	recorder = env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", uuid.New().String())
	requireError(t, recorder, http.StatusNotFound, errors2.SourceNotFound)
}

func TestPatchSource(t *testing.T) {
	env := newSourceHandlerEnv(t)
	created := env.addMobileApp(t)

	recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"description":"Events from mobile apps and the wearable"}`, created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	requireNoKey(t, recorder, "source_id", "PATCH does not repeat the ID the caller gave")
	var updated model.SourceDetailsResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &updated))
	assert.Equal(t, "Events from mobile apps and the wearable", updated.Description)
	assert.Equal(t, created.Name, updated.Name)

	// name and icon_url can change too, and the response still has no source_id.
	recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"name":"Mobile Apps","icon_url":"https://cdn.example.com/icons/mobile-v2.png"}`, created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	requireNoKey(t, recorder, "source_id", "PATCH does not repeat the ID the caller gave")
	var renamed model.SourceDetailsResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &renamed))
	assert.Equal(t, "Mobile Apps", renamed.Name)
	assert.Equal(t, "https://cdn.example.com/icons/mobile-v2.png", renamed.IconURL)
	assert.Equal(t, updated.Description, renamed.Description)
	assert.Equal(t, created.CreatedAt, updated.CreatedAt)
	assert.False(t, updated.UpdatedAt.Before(created.UpdatedAt))
}

func TestPatchSourceErrors(t *testing.T) {
	env := newSourceHandlerEnv(t)
	created := env.addMobileApp(t)

	// The fields CDS sets are named as such.
	for _, field := range []string{"source_id", "created_at", "updated_at"} {
		body := fmt.Sprintf(`{"description":"x",%q:"y"}`, field)
		recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken, body, created.SourceID)
		description := requireError(t, recorder, http.StatusBadRequest, errors2.UpdateSourceBadRequest)
		assert.Equal(t, "'"+field+"' cannot be changed; it is set by CDS.", description)
	}

	// Any other field outside the schema is named too.
	recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"description":"x","org_id":"y"}`, created.SourceID)
	description := requireError(t, recorder, http.StatusBadRequest, errors2.UpdateSourceBadRequest)
	assert.Equal(t, "Only 'name', 'description', 'icon_url' and 'transformation_id' can be updated; "+
		"'org_id' is not allowed.", description)

	// null is rejected for every field but transformation_id.
	for _, field := range []string{"name", "description", "icon_url"} {
		recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
			fmt.Sprintf(`{%q:null}`, field), created.SourceID)
		description := requireError(t, recorder, http.StatusBadRequest, errors2.UpdateSourceBadRequest)
		assert.Equal(t, "'"+field+"' cannot be null.", description)
	}

	// A name another source has is a conflict.
	recorder = env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken,
		`{"name":"Salesforce CRM","type":"WEBHOOK","icon_url":"https://cdn.example.com/icons/salesforce.png"}`, "")
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"name":"Salesforce CRM"}`, created.SourceID)
	requireError(t, recorder, http.StatusConflict, errors2.SourceAlreadyExists)

	for _, body := range []string{"", "{}"} {
		recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken, body, created.SourceID)
		requireError(t, recorder, http.StatusBadRequest, errors2.SourceEmptyUpdate)
	}

	recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"description":"x"}`, "abc123")
	requireError(t, recorder, http.StatusBadRequest, errors2.SourceIDInvalid)

	recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"description":"x"}`, uuid.New().String())
	requireError(t, recorder, http.StatusNotFound, errors2.SourceNotFound)
}

func TestDeleteSource(t *testing.T) {
	env := newSourceHandlerEnv(t)
	created := env.addMobileApp(t)

	for range 2 {
		recorder := env.call(t, env.h.DeleteSource, http.MethodDelete, env.auth.ValidToken, "", created.SourceID)
		assert.Equal(t, http.StatusNoContent, recorder.Code, "a delete, and a repeated one, give a 204")
		assert.Empty(t, recorder.Body.String())
	}

	recorder := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
	requireError(t, recorder, http.StatusNotFound, errors2.SourceNotFound)

	recorder = env.call(t, env.h.DeleteSource, http.MethodDelete, env.auth.ValidToken, "", "abc123")
	requireError(t, recorder, http.StatusBadRequest, errors2.SourceIDInvalid)
}

func TestSourceEndpointsRequireTheScope(t *testing.T) {
	env := newSourceHandlerEnv(t)
	sourceID := uuid.New().String()

	endpoints := []struct {
		name    string
		handler http.HandlerFunc
		method  string
		body    string
		id      string
	}{
		{"add", env.h.AddSource, http.MethodPost, mobileApp, ""},
		{"list", env.h.GetAllSources, http.MethodGet, "", ""},
		{"get", env.h.GetSource, http.MethodGet, "", sourceID},
		{"patch", env.h.PatchSource, http.MethodPatch, `{"description":"x"}`, sourceID},
		{"delete", env.h.DeleteSource, http.MethodDelete, "", sourceID},
		{"rotate-key", env.h.RotateSourceKey, http.MethodPost, "", sourceID},
		{"get permissions", env.h.GetSourcePermissions, http.MethodGet, "", sourceID},
		{"put permissions", env.h.PutSourcePermissions, http.MethodPut, `{"attributes":[]}`, sourceID},
	}
	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			recorder := env.call(t, ep.handler, ep.method, "", ep.body, ep.id)
			assert.Equal(t, http.StatusUnauthorized, recorder.Code, "no token")

			recorder = env.call(t, ep.handler, ep.method, env.auth.OtherToken, ep.body, ep.id)
			assert.Equal(t, http.StatusForbidden, recorder.Code, "a token without the scope")
		})
	}
}

func keys(m map[string]interface{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestSourceWithoutTransformation(t *testing.T) {
	env := newSourceHandlerEnv(t)

	// Omitted and an explicit null both give a source with no transformation, and the field is left out of
	// every response rather than returned as null.
	created := env.addMobileApp(t)
	assert.Nil(t, created.TransformationID)
	recorder := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	requireNoKey(t, recorder, "transformation_id", "GET by ID")

	recorder = env.call(t, env.h.GetAllSources, http.MethodGet, env.auth.ValidToken, "", "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "transformation_id", "GET /sources")

	recorder = env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken,
		`{"name":"Booking App","type":"APPLICATION","icon_url":"https://cdn.example.com/b.png",`+
			`"transformation_id":null}`, "")
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	requireNoKey(t, recorder, "transformation_id", "POST with an explicit null")

	// A patch with only transformation_id: null is not empty, and keeps the description.
	recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"transformation_id":null}`, created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	requireNoKey(t, recorder, "transformation_id", "PATCH that unlinks")
	var patched model.SourceDetailsResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &patched))
	assert.Nil(t, patched.TransformationID)
	assert.Equal(t, created.Description, patched.Description)
}

func TestTransformationLinksAreRejectedUntilTransformationsExist(t *testing.T) {
	env := newSourceHandlerEnv(t)
	created := env.addMobileApp(t)
	id := uuid.New().String()

	recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken,
		`{"name":"Booking App","type":"APPLICATION","icon_url":"https://cdn.example.com/b.png",`+
			`"transformation_id":"`+id+`"}`, "")
	description := requireError(t, recorder, http.StatusBadRequest, errors2.SourceTransformationInvalid)
	assert.Equal(t, "Transformations are not available yet, so 'transformation_id' must be null or omitted.",
		description)

	recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"transformation_id":"`+id+`"}`, created.SourceID)
	requireError(t, recorder, http.StatusBadRequest, errors2.SourceTransformationInvalid)

	recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"transformation_id":"abc123"}`, created.SourceID)
	description = requireError(t, recorder, http.StatusBadRequest, errors2.SourceTransformationInvalid)
	assert.Equal(t, "'abc123' is not a valid UUID.", description)

	recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"transformation_id":42}`, created.SourceID)
	requireError(t, recorder, http.StatusBadRequest, errors2.UpdateSourceBadRequest)
}

func TestDestinationIDsAreRejected(t *testing.T) {
	env := newSourceHandlerEnv(t)
	created := env.addMobileApp(t)
	id := uuid.New().String()

	// Sources no longer link to destinations, so destination_ids is an unknown field.
	recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken,
		`{"name":"Booking App","icon_url":"https://cdn.example.com/b.png","destination_ids":["`+id+`"]}`, "")
	requireError(t, recorder, http.StatusBadRequest, errors2.AddSourceBadRequest)

	recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
		`{"destination_ids":[]}`, created.SourceID)
	description := requireError(t, recorder, http.StatusBadRequest, errors2.UpdateSourceBadRequest)
	assert.Equal(t, "Only 'name', 'description', 'icon_url' and 'transformation_id' can be updated; "+
		"'destination_ids' is not allowed.", description)
}

func TestAddSourceRequiresAValidType(t *testing.T) {
	env := newSourceHandlerEnv(t)

	for _, typeField := range []string{``, `"type":"",`, `"type":null,`, `"type":"webhook",`,
		`"type":"OTHER",`} {
		body := `{"name":"A",` + typeField + `"icon_url":"https://a.example.com/a.png"}`
		recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, body, "")
		description := requireError(t, recorder, http.StatusBadRequest, errors2.SourceTypeInvalid)
		assert.Equal(t, "'type' is required and must be one of WEBHOOK, APPLICATION or IDENTITY_PROVIDER.",
			description, body)
	}

	// A type that is not a string is a malformed body.
	recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken,
		`{"name":"A","type":7,"icon_url":"https://a.example.com/a.png"}`, "")
	requireError(t, recorder, http.StatusBadRequest, errors2.AddSourceBadRequest)

	recorder = env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, "", "")
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	recorder = env.call(t, env.h.GetAllSources, http.MethodGet, env.auth.ValidToken, "", "")
	assert.JSONEq(t, `[]`, recorder.Body.String(), "a rejected source is not stored")
}

func TestEachTypeIsInEveryResponse(t *testing.T) {
	env := newSourceHandlerEnv(t)

	for _, sourceType := range model.SourceTypes {
		t.Run(string(sourceType), func(t *testing.T) {
			body := fmt.Sprintf(`{"name":"Source %s","type":%q,"icon_url":"https://cdn.example.com/a.png"}`,
				sourceType, sourceType)
			recorder := env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken, body, "")
			require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
			requireType(t, recorder, sourceType, "POST")
			var created model.SourceResponse
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &created))

			recorder = env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			requireType(t, recorder, sourceType, "GET by ID")

			recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken,
				`{"description":"x"}`, created.SourceID)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			requireType(t, recorder, sourceType, "PATCH")
		})
	}

	recorder := env.call(t, env.h.GetAllSources, http.MethodGet, env.auth.ValidToken, "", "")
	require.Equal(t, http.StatusOK, recorder.Code)
	var listed []map[string]interface{}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &listed))
	require.Len(t, listed, len(model.SourceTypes))
	for _, item := range listed {
		assert.Equal(t, "Source "+item["type"].(string), item["name"], "the list has the type of each source")
	}
}

// requireType checks that the JSON object of the response has the type.
func requireType(t *testing.T, recorder *httptest.ResponseRecorder, want model.SourceType, call string) {
	t.Helper()
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.Equal(t, string(want), body["type"], call)
}

func TestPatchSourceRejectsTheType(t *testing.T) {
	env := newSourceHandlerEnv(t)
	created := env.addMobileApp(t)

	for _, body := range []string{`{"type":"WEBHOOK"}`, `{"description":"x","type":"APPLICATION"}`,
		`{"type":null}`} {
		recorder := env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken, body, created.SourceID)
		description := requireError(t, recorder, http.StatusBadRequest, errors2.UpdateSourceBadRequest)
		assert.Equal(t, "'type' cannot be changed after the source is added.", description, body)
	}

	recorder := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code)
	var fetched model.SourceDetailsResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &fetched))
	assert.Equal(t, created.SourceDetailsResponse, fetched, "a rejected patch changes nothing")
}

// addMobileAppWithKey creates the mobileApp source and returns its ID, key and hint.
func (e *sourceHandlerEnv) addMobileAppWithKey(t *testing.T) (string, string, string) {
	t.Helper()
	recorder := e.call(t, e.h.AddSource, http.MethodPost, e.auth.ValidToken, mobileApp, "")
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	var created model.SourceCreatedResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &created))
	require.NotEmpty(t, created.APIKey)
	return created.SourceID, created.APIKey, created.APIKeyHint
}

func TestTheKeyIsOnlyInThePostAndRotateResponses(t *testing.T) {
	env := newSourceHandlerEnv(t)
	sourceID, apiKey, hint := env.addMobileAppWithKey(t)

	for name, recorder := range map[string]*httptest.ResponseRecorder{
		"GET by ID": env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", sourceID),
		"PATCH": env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken, `{"description":"x"}`,
			sourceID),
	} {
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		requireNoKey(t, recorder, "api_key", name+" has no key")
		assert.NotContains(t, recorder.Body.String(), apiKey, name)
		var body map[string]interface{}
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
		assert.Equal(t, hint, body["api_key_hint"], name+" shows the hint")
	}

	recorder := env.call(t, env.h.GetAllSources, http.MethodGet, env.auth.ValidToken, "", "")
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.NotContains(t, recorder.Body.String(), apiKey, "the list has no key")
	assert.NotContains(t, recorder.Body.String(), `"api_key":`)
	assert.Contains(t, recorder.Body.String(), `"api_key_hint":"`+hint+`"`)

	// A key cannot be sent on POST or PATCH.
	recorder = env.call(t, env.h.PatchSource, http.MethodPatch, env.auth.ValidToken, `{"api_key":"cds_sk_x"}`,
		sourceID)
	requireError(t, recorder, http.StatusBadRequest, errors2.UpdateSourceBadRequest)
	recorder = env.call(t, env.h.AddSource, http.MethodPost, env.auth.ValidToken,
		`{"name":"B","type":"WEBHOOK","icon_url":"https://a.example.com/a.png","api_key":"cds_sk_x"}`, "")
	requireError(t, recorder, http.StatusBadRequest, errors2.AddSourceBadRequest)
}

func TestRotateSourceKey(t *testing.T) {
	env := newSourceHandlerEnv(t)
	sourceID, oldKey, oldHint := env.addMobileAppWithKey(t)
	before := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", sourceID)

	recorder := env.call(t, env.h.RotateSourceKey, http.MethodPost, env.auth.ValidToken, "", sourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.ElementsMatch(t, []string{"api_key", "api_key_hint"}, keys(body), "the SourceKey schema")
	newKey := body["api_key"].(string)
	assert.NotEqual(t, oldKey, newKey)
	assert.Len(t, newKey, model.APIKeyLength)
	assert.Equal(t, "cds_sk_…"+newKey[len(newKey)-4:], body["api_key_hint"])

	after := env.call(t, env.h.GetSource, http.MethodGet, env.auth.ValidToken, "", sourceID)
	var beforeBody, afterBody model.SourceDetailsResponse
	require.NoError(t, json.Unmarshal(before.Body.Bytes(), &beforeBody))
	require.NoError(t, json.Unmarshal(after.Body.Bytes(), &afterBody))
	assert.Equal(t, oldHint, beforeBody.APIKeyHint)
	assert.Equal(t, body["api_key_hint"], afterBody.APIKeyHint, "GET shows the hint of the new key")
	afterBody.APIKeyHint = beforeBody.APIKeyHint
	assert.Equal(t, beforeBody, afterBody, "nothing else changes, updated_at included")

	recorder = env.call(t, env.h.RotateSourceKey, http.MethodPost, env.auth.ValidToken, "", "abc123")
	requireError(t, recorder, http.StatusBadRequest, errors2.SourceIDInvalid)
	recorder = env.call(t, env.h.RotateSourceKey, http.MethodPost, env.auth.ValidToken, "", uuid.New().String())
	requireError(t, recorder, http.StatusNotFound, errors2.SourceNotFound)
}
