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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	sourceModel "github.com/wso2/identity-customer-data-service/internal/source/model"
	sourceService "github.com/wso2/identity-customer-data-service/internal/source/service"
	sourceStore "github.com/wso2/identity-customer-data-service/internal/source/store"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

// guestTransformations is a TransformationLookup for these tests. Each transformation renames the source's
// guest_city to traits.city, and back.
type guestTransformations struct {
	active map[string]bool
}

func (g guestTransformations) GetTransformation(_ context.Context, _, id string) (
	*sourceService.LinkedTransformation, error) {
	active, ok := g.active[id]
	if !ok {
		return nil, nil
	}
	return &sourceService.LinkedTransformation{ID: id, Active: active}, nil
}

func (guestTransformations) Transform(_ context.Context, _, _ string, payload map[string]any) (
	map[string]any, error) {
	return map[string]any{"traits": map[string]any{"city": payload["guest_city"]}}, nil
}

func (guestTransformations) ReverseTransform(_ context.Context, _, _ string, profile map[string]any) (
	map[string]any, error) {
	traits, _ := profile["traits"].(map[string]any)
	return map[string]any{"guest_city": traits["city"]}, nil
}

const (
	activeTransformation   = "7b1e0c2a-5d4f-4e8b-9a3c-2f6d8e1b4a70"
	inactiveTransformation = "0f1e2d3c-4b5a-4968-8776-655443322110"
)

// sourceEnv is a profile handler env whose source service knows an active and an inactive transformation.
type sourceEnv struct {
	*profileHandlerEnv
	org orgModel.Ref
	svc *sourceService.SourceService
}

func newSourceEnv(t *testing.T) *sourceEnv {
	t.Helper()
	env := &sourceEnv{profileHandlerEnv: newProfileHandlerEnv(t)}
	env.org = orgModel.Ref{ID: env.orgID, Handle: env.handle}
	env.svc = sourceService.NewSourceService(guestTransformations{active: map[string]bool{
		activeTransformation: true, inactiveTransformation: false}})
	previous := sources
	sources = func() sourceService.SourceServiceInterface { return env.svc }
	t.Cleanup(func() { sources = previous })
	return env
}

// addSource adds a source that may read and write both traits of the env's schema, traits.city and
// traits.age, and remembers its key, so call sends it with ?source=.
func (e *sourceEnv) addSource(t *testing.T, name string, transformationID *string) *sourceModel.CreatedSource {
	t.Helper()
	return e.addSourceWith(t, name, transformationID, []sourceModel.AttributePermission{
		readWrite("traits.city"), readWrite("traits.age")})
}

// addSourceWith adds a source with exactly the given permissions, and remembers its key.
func (e *sourceEnv) addSourceWith(t *testing.T, name string, transformationID *string,
	permissions []sourceModel.AttributePermission) *sourceModel.CreatedSource {
	t.Helper()
	source, err := e.svc.AddSource(e.ctx, e.org, sourceModel.Source{Name: name,
		Type: sourceModel.SourceTypeApplication, IconURL: "https://cdn.example.com/icon.png",
		TransformationID: transformationID})
	require.NoError(t, err)
	_, err = e.svc.ReplacePermissions(e.ctx, e.org, source.SourceID, permissions)
	require.NoError(t, err)
	if e.sourceKeys == nil {
		e.sourceKeys = map[string]string{}
	}
	e.sourceKeys[source.SourceID] = source.APIKey
	return source
}

func readWrite(attribute string) sourceModel.AttributePermission {
	return sourceModel.AttributePermission{Attribute: attribute,
		Permission: sourceModel.Permission{Read: true, Write: true}}
}

// latest returns the newest history entry of an attribute of a profile, as "action by source".
func (e *sourceEnv) latest(t *testing.T, profileID, attribute string) string {
	t.Helper()
	changes, err := sourceStore.GetAttributeChanges(e.ctx, profileID, e.orgID, attribute)
	require.NoError(t, err)
	require.NotEmpty(t, changes, "no history for "+attribute)
	source := "no source"
	if changes[0].SourceName != nil {
		source = *changes[0].SourceName
	}
	return changes[0].Action + " by " + source
}

func (e *sourceEnv) historyLength(t *testing.T, profileID string) int {
	t.Helper()
	changes, err := sourceStore.GetAttributeChanges(e.ctx, profileID, e.orgID, "")
	require.NoError(t, err)
	return len(changes)
}

func (e *sourceEnv) profileCount(t *testing.T) int {
	t.Helper()
	var count int
	require.NoError(t, e.db.QueryRow(`SELECT COUNT(*) FROM profiles WHERE org_id = ?`, e.orgID).Scan(&count))
	return count
}

func requireErrorCode(t *testing.T, recorder interface {
	Result() *http.Response
}, body []byte, status int, code errors2.ErrorMessage) string {
	t.Helper()
	require.Equal(t, status, recorder.Result().StatusCode, string(body))
	var response struct {
		Code        string `json:"code"`
		Description string `json:"description"`
	}
	require.NoError(t, json.Unmarshal(body, &response), string(body))
	assert.Equal(t, code.Code, response.Code, string(body))
	return response.Description
}

func strPtr(s string) *string { return &s }

func TestCreateProfileWithAnUnregisteredSource(t *testing.T) {
	env := newSourceEnv(t)
	for _, id := range []string{uuid.New().String(), "abc123", ""} {
		recorder := env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+id,
			`{"traits":{"city":"Colombo"}}`, nil)
		description := requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusBadRequest,
			errors2.SourceNotRegistered)
		assert.Contains(t, description, "is not registered for organization '"+env.handle+"'")
	}

	// Another org's source is not registered in this one.
	otherHandle := env.handle + "-other"
	other := setup.TestOrg(t, otherHandle)
	theirs, err := env.svc.AddSource(env.ctx, other, sourceModel.Source{Name: "Their App",
		Type: sourceModel.SourceTypeApplication, IconURL: "https://cdn.example.com/icon.png"})
	require.NoError(t, err)
	recorder := env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+theirs.SourceID,
		`{"traits":{"city":"Colombo"}}`, nil)
	requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusBadRequest, errors2.SourceNotRegistered)
	assert.Equal(t, 0, env.profileCount(t), "nothing is stored")
}

func TestSourceWithoutATransformationSendsCDSFormat(t *testing.T) {
	env := newSourceEnv(t)
	booking := env.addSource(t, "Booking App", nil)

	recorder := env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+booking.SourceID,
		`{"traits":{"city":"Colombo"}}`, nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	created := decodeProfile(t, recorder)
	assert.Equal(t, "Colombo", created.Traits["city"], "the body is stored as it is")
	assert.Equal(t, "SET by Booking App", env.latest(t, created.ProfileID, "traits.city"))

	recorder = env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "",
		`{"traits":{"city":"Galle"}}`, nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	assert.Equal(t, "SET by no source", env.latest(t, decodeProfile(t, recorder).ProfileID, "traits.city"))

	// The body is checked as strictly as without a source.
	recorder = env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+booking.SourceID,
		`{"guest_city":"Colombo"}`, nil)
	requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusBadRequest, errors2.AddProfile)

	// GET with the source returns CDS format. The caller is a system app, so consent does not filter traits.
	env.markConsoleSystemApp(t)
	recorder = env.call(t, env.h.GetProfile, http.MethodGet, env.auth.ValidToken, "/"+created.ProfileID+
		"?source="+booking.SourceID, "", profileIDOf(created.ProfileID))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "Colombo", decodeProfile(t, recorder).Traits["city"])
}

func TestPatchProfileWithASource(t *testing.T) {
	env := newSourceEnv(t)
	booking := env.addSource(t, "Booking App", nil)
	created := env.createProfile(t, "Colombo")

	recorder := env.call(t, env.h.PatchProfile, http.MethodPatch, env.auth.ValidToken,
		"/"+created.ProfileID+"?source="+booking.SourceID, `{"traits":{"city":"Kandy"}}`,
		profileIDOf(created.ProfileID))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "Kandy", decodeProfile(t, recorder).Traits["city"])
	assert.Equal(t, "SET by Booking App", env.latest(t, created.ProfileID, "traits.city"))
	length := env.historyLength(t, created.ProfileID)

	// A patch from an unregistered source changes nothing.
	recorder = env.call(t, env.h.PatchProfile, http.MethodPatch, env.auth.ValidToken,
		"/"+created.ProfileID+"?source="+uuid.New().String(), `{"traits":{"city":"Matara"}}`,
		profileIDOf(created.ProfileID))
	requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusBadRequest, errors2.SourceNotRegistered)
	env.markConsoleSystemApp(t)
	recorder = env.call(t, env.h.GetProfile, http.MethodGet, env.auth.ValidToken, "/"+created.ProfileID, "",
		profileIDOf(created.ProfileID))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "Kandy", decodeProfile(t, recorder).Traits["city"], "the refused patch was not applied")
	assert.Equal(t, length, env.historyLength(t, created.ProfileID), "and added no history")
}

func TestSourceWithATransformationSendsItsOwnFormat(t *testing.T) {
	env := newSourceEnv(t)
	guests := env.addSource(t, "Guest App", strPtr(activeTransformation))

	recorder := env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+guests.SourceID,
		`{"guest_city":"Kandy"}`, nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	created := decodeProfile(t, recorder)
	assert.Equal(t, "Kandy", created.Traits["city"], "the body went through the transformation")
	assert.Equal(t, "SET by Guest App", env.latest(t, created.ProfileID, "traits.city"),
		"the history uses the CDS name, not the source's guest_city")

	recorder = env.call(t, env.h.PatchProfile, http.MethodPatch, env.auth.ValidToken,
		"/"+created.ProfileID+"?source="+guests.SourceID, `{"guest_city":"Galle"}`, profileIDOf(created.ProfileID))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "Galle", decodeProfile(t, recorder).Traits["city"])

	// GET with the source returns the source's own field names.
	env.markConsoleSystemApp(t)
	recorder = env.call(t, env.h.GetProfile, http.MethodGet, env.auth.ValidToken, "/"+created.ProfileID+
		"?source="+guests.SourceID, "", profileIDOf(created.ProfileID))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, `{"guest_city":"Galle"}`, recorder.Body.String())

	// A body that is not a JSON object cannot be transformed.
	recorder = env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+guests.SourceID,
		`["Kandy"]`, nil)
	requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusBadRequest, errors2.AddProfile)
}

func TestSourceWithAnInactiveTransformationIsRefused(t *testing.T) {
	env := newSourceEnv(t)
	paused := env.addSource(t, "Paused App", strPtr(inactiveTransformation))
	created := env.createProfile(t, "Colombo")

	recorder := env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+paused.SourceID,
		`{"guest_city":"Kandy"}`, nil)
	description := requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusBadRequest,
		errors2.SourceTransformationInactive)
	assert.Contains(t, description, "is not active")
	assert.Equal(t, 1, env.profileCount(t), "nothing new is stored")

	for _, call := range []struct {
		handler http.HandlerFunc
		method  string
		body    string
	}{{env.h.PatchProfile, http.MethodPatch, `{"guest_city":"Kandy"}`}, {env.h.GetProfile, http.MethodGet, ""}} {
		recorder = env.call(t, call.handler, call.method, env.auth.ValidToken,
			"/"+created.ProfileID+"?source="+paused.SourceID, call.body, profileIDOf(created.ProfileID))
		requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusBadRequest,
			errors2.SourceTransformationInactive)
	}
}

// callWithKey sends a request with ?source= and the given X-Source-Key, or none when key is "".
func (e *sourceEnv) callWithKey(t *testing.T, handler http.HandlerFunc, method, query, body, key string,
	pathValues map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := e.request(method, e.auth.ValidToken, query, body, pathValues)
	if key != "" {
		request.Header.Set(sourceModel.SourceKeyHeader, key)
	}
	return serve(handler, request)
}

func TestEveryCallWithASourceNeedsItsKey(t *testing.T) {
	env := newSourceEnv(t)
	booking := env.addSource(t, "Booking App", nil)
	other := env.addSource(t, "Web App", nil)
	created := env.createProfile(t, "Colombo")
	env.markConsoleSystemApp(t)
	length := env.historyLength(t, created.ProfileID)

	calls := []struct {
		name    string
		handler http.HandlerFunc
		method  string
		query   string
		body    string
		path    map[string]string
	}{
		{"POST /profiles", env.h.InitProfile, http.MethodPost, "?source=" + booking.SourceID,
			`{"traits":{"city":"Kandy"}}`, nil},
		{"GET /profiles/{id}", env.h.GetProfile, http.MethodGet, "/" + created.ProfileID + "?source=" +
			booking.SourceID, "", profileIDOf(created.ProfileID)},
		{"PATCH /profiles/{id}", env.h.PatchProfile, http.MethodPatch, "/" + created.ProfileID + "?source=" +
			booking.SourceID, `{"traits":{"city":"Kandy"}}`, profileIDOf(created.ProfileID)},
	}
	for _, call := range calls {
		t.Run(call.name, func(t *testing.T) {
			recorder := env.callWithKey(t, call.handler, call.method, call.query, call.body, "", call.path)
			description := requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusUnauthorized,
				errors2.SourceKeyInvalid)
			assert.Equal(t, "The 'X-Source-Key' header is required with ?source=.", description)

			for name, key := range map[string]string{
				"a wrong key":                 booking.APIKey[:len(booking.APIKey)-2] + "xx",
				"the key of another source":   other.APIKey,
				"the hint instead of the key": booking.KeyHint,
			} {
				recorder := env.callWithKey(t, call.handler, call.method, call.query, call.body, key, call.path)
				description := requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusUnauthorized,
					errors2.SourceKeyInvalid)
				assert.NotContains(t, recorder.Body.String(), key, name+": the response does not repeat it")
				assert.Contains(t, description, "is not the key of source '"+booking.SourceID+"'", name)
			}

			// The OAuth token is still required: a valid key without one is refused.
			request := env.request(call.method, "", call.query, call.body, call.path)
			request.Header.Set(sourceModel.SourceKeyHeader, booking.APIKey)
			assert.Equal(t, http.StatusUnauthorized, serve(call.handler, request).Code)

			recorder = env.callWithKey(t, call.handler, call.method, call.query, call.body, booking.APIKey,
				call.path)
			assert.Less(t, recorder.Code, 300, "the right key is accepted: %s", recorder.Body.String())
		})
	}
	assert.Equal(t, 2, env.profileCount(t), "only the accepted POST stored a profile")
	assert.Equal(t, length+1, env.historyLength(t, created.ProfileID), "only the accepted PATCH changed it")
}

func TestACallWithoutASourceNeedsNoKey(t *testing.T) {
	env := newSourceEnv(t)
	env.addSource(t, "Booking App", nil)

	recorder := env.callWithKey(t, env.h.InitProfile, http.MethodPost, "", `{"traits":{"city":"Kandy"}}`, "", nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())

	// A stray X-Source-Key on a call without ?source= is ignored.
	recorder = env.callWithKey(t, env.h.InitProfile, http.MethodPost, "", `{"traits":{"city":"Galle"}}`,
		"cds_sk_wrong", nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
}

func TestARotatedOrMissingKeyIsRefused(t *testing.T) {
	env := newSourceEnv(t)
	booking := env.addSource(t, "Booking App", nil)

	key, err := env.svc.RotateSourceKey(env.ctx, env.org, booking.SourceID)
	require.NoError(t, err)
	recorder := env.callWithKey(t, env.h.InitProfile, http.MethodPost, "?source="+booking.SourceID,
		`{"traits":{"city":"Kandy"}}`, booking.APIKey, nil)
	requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusUnauthorized, errors2.SourceKeyInvalid)
	recorder = env.callWithKey(t, env.h.InitProfile, http.MethodPost, "?source="+booking.SourceID,
		`{"traits":{"city":"Kandy"}}`, key.APIKey, nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())

	// A source from before keys existed has none, and is refused until its key is rotated.
	_, err = env.db.Exec(`DELETE FROM source_credentials WHERE source_id = ?`, booking.SourceID)
	require.NoError(t, err)
	recorder = env.callWithKey(t, env.h.InitProfile, http.MethodPost, "?source="+booking.SourceID,
		`{"traits":{"city":"Kandy"}}`, key.APIKey, nil)
	requireErrorCode(t, recorder, recorder.Body.Bytes(), http.StatusUnauthorized, errors2.SourceKeyInvalid)
}
