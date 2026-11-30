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
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/profile/model"
	profileService "github.com/wso2/identity-customer-data-service/internal/profile/service"
	sourceModel "github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

func readOnly(attribute string) sourceModel.AttributePermission {
	return sourceModel.AttributePermission{Attribute: attribute, Permission: sourceModel.Permission{Read: true}}
}

// createProfileWith stores a profile with the traits through the profile service, without a source.
func (e *sourceEnv) createProfileWith(t *testing.T, traits map[string]any) *model.ProfileResponse {
	t.Helper()
	created, err := e.profiles().CreateProfile(e.ctx, model.ProfileRequest{Traits: traits}, e.orgID)
	require.NoError(t, err)
	return created
}

// profiles is the profile service; sourceEnv.svc is the source service.
func (e *sourceEnv) profiles() *profileService.ProfilesService { return e.profileHandlerEnv.svc }

func (e *sourceEnv) storedTraits(t *testing.T, profileID string) map[string]any {
	t.Helper()
	stored, err := e.profiles().GetProfile(e.ctx, profileID, e.orgID)
	require.NoError(t, err)
	return stored.Traits
}

// requireClientErrorCode checks that err is a client error with the status and code, and returns its
// description.
func requireClientErrorCode(t *testing.T, err error, status int, code errors2.ErrorMessage) string {
	t.Helper()
	var clientErr *errors2.ClientError
	require.True(t, errors.As(err, &clientErr), "expected a client error, got %v", err)
	assert.Equal(t, status, clientErr.StatusCode)
	assert.Equal(t, code.Code, clientErr.Code)
	return clientErr.Description
}

func requireRefused(t *testing.T, recorder interface{ Result() *http.Response }, body []byte, want string) {
	t.Helper()
	description := requireErrorCode(t, recorder, body, http.StatusForbidden, errors2.SourceWriteNotPermitted)
	assert.Equal(t, want, description)
}

func TestASourceWithoutPermissionsCanWriteNothing(t *testing.T) {
	env := newSourceEnv(t)
	bare := env.addSourceWith(t, "Bare App", nil, []sourceModel.AttributePermission{})
	existing := env.createProfileWith(t, map[string]any{"city": "Colombo"})
	length := env.historyLength(t, existing.ProfileID)

	recorder := env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+bare.SourceID,
		`{"traits":{"city":"Kandy","age":30}}`, nil)
	requireRefused(t, recorder, recorder.Body.Bytes(), "The source may not write: traits.age, traits.city.")
	assert.Equal(t, 1, env.profileCount(t), "a refused create stores nothing")

	recorder = env.call(t, env.h.PatchProfile, http.MethodPatch, env.auth.ValidToken,
		"/"+existing.ProfileID+"?source="+bare.SourceID, `{"traits":{"city":"Kandy"}}`,
		profileIDOf(existing.ProfileID))
	requireRefused(t, recorder, recorder.Body.Bytes(), "The source may not write: traits.city.")
	assert.Equal(t, length, env.historyLength(t, existing.ProfileID), "and writes no history")
	assert.Equal(t, "Colombo", env.storedTraits(t, existing.ProfileID)["city"])
}

func TestWritePermissionIsCheckedPerAttribute(t *testing.T) {
	env := newSourceEnv(t)
	// city may be written; age may only be read.
	booking := env.addSourceWith(t, "Booking App", nil, []sourceModel.AttributePermission{
		readWrite("traits.city"), readOnly("traits.age")})

	t.Run("create", func(t *testing.T) {
		before := env.profileCount(t)
		recorder := env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+booking.SourceID,
			`{"traits":{"city":"Kandy","age":30}}`, nil)
		requireRefused(t, recorder, recorder.Body.Bytes(), "The source may not write: traits.age.")
		assert.Equal(t, before, env.profileCount(t))

		recorder = env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+booking.SourceID,
			`{"traits":{"city":"Kandy"}}`, nil)
		require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	})

	existing := env.createProfileWith(t, map[string]any{"city": "Colombo", "age": 30})
	ids := profileIDOf(existing.ProfileID)
	query := "/" + existing.ProfileID + "?source=" + booking.SourceID

	t.Run("change", func(t *testing.T) {
		recorder := env.call(t, env.h.PatchProfile, http.MethodPatch, env.auth.ValidToken, query,
			`{"traits":{"city":"Galle"}}`, ids)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		assert.Equal(t, "SET by Booking App", env.latest(t, existing.ProfileID, "traits.city"))

		length := env.historyLength(t, existing.ProfileID)
		recorder = env.call(t, env.h.PatchProfile, http.MethodPatch, env.auth.ValidToken, query,
			`{"traits":{"age":31}}`, ids)
		requireRefused(t, recorder, recorder.Body.Bytes(), "The source may not write: traits.age.")

		// One refused change refuses the whole patch: city does not change either.
		recorder = env.call(t, env.h.PatchProfile, http.MethodPatch, env.auth.ValidToken, query,
			`{"traits":{"city":"Matara","age":31}}`, ids)
		requireRefused(t, recorder, recorder.Body.Bytes(), "The source may not write: traits.age.")
		assert.Equal(t, map[string]any{"city": "Galle", "age": float64(30)}, env.storedTraits(t, existing.ProfileID))
		assert.Equal(t, length, env.historyLength(t, existing.ProfileID), "no history for refused writes")
	})

	t.Run("resending a value is not a change", func(t *testing.T) {
		recorder := env.call(t, env.h.PatchProfile, http.MethodPatch, env.auth.ValidToken, query,
			`{"traits":{"age":30,"city":"Negombo"}}`, ids)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		assert.Equal(t, "Negombo", env.storedTraits(t, existing.ProfileID)["city"])
	})

	t.Run("remove", func(t *testing.T) {
		// A write that removes age needs write on age; one that removes city is allowed.
		removeAge := model.ProfileRequest{Traits: map[string]any{"city": "Negombo"}}
		_, err := env.profiles().UpdateProfile(writeContext(env.ctx, &booking.Source, map[string]sourceModel.Permission{
			"traits.city": {Read: true, Write: true}, "traits.age": {Read: true}}), existing.ProfileID, env.orgID,
			removeAge)
		description := requireClientErrorCode(t, err, http.StatusForbidden, errors2.SourceWriteNotPermitted)
		assert.Equal(t, "The source may not write: traits.age.", description)

		removeCity := model.ProfileRequest{Traits: map[string]any{"age": 30}}
		_, err = env.profiles().UpdateProfile(writeContext(env.ctx, &booking.Source, map[string]sourceModel.Permission{
			"traits.city": {Read: true, Write: true}, "traits.age": {Read: true}}), existing.ProfileID, env.orgID,
			removeCity)
		require.NoError(t, err)
		assert.Equal(t, "REMOVED by Booking App", env.latest(t, existing.ProfileID, "traits.city"))
	})
}

func TestAWriteWithoutASourceIsNotChecked(t *testing.T) {
	env := newSourceEnv(t)
	env.addSourceWith(t, "Bare App", nil, []sourceModel.AttributePermission{})

	recorder := env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "",
		`{"traits":{"city":"Kandy","age":30}}`, nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	created := decodeProfile(t, recorder)

	recorder = env.call(t, env.h.PatchProfile, http.MethodPatch, env.auth.ValidToken, "/"+created.ProfileID,
		`{"traits":{"age":31}}`, profileIDOf(created.ProfileID))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
}

func TestAContextWithASourceButNoPermissionsFailsClosed(t *testing.T) {
	env := newSourceEnv(t)
	booking := env.addSource(t, "Booking App", nil)

	// writeContext always adds the permissions; a context with only the source denies every write.
	_, err := env.profiles().CreateProfile(writeContext(env.ctx, &booking.Source, nil), model.ProfileRequest{
		Traits: map[string]any{"city": "Kandy"}}, env.orgID)
	requireClientErrorCode(t, err, http.StatusForbidden, errors2.SourceWriteNotPermitted)
}

func TestAWriteThroughATransformationIsCheckedInCDSNames(t *testing.T) {
	env := newSourceEnv(t)
	guests := env.addSourceWith(t, "Guest App", strPtr(activeTransformation),
		[]sourceModel.AttributePermission{readWrite("traits.age")})

	// The source sends guest_city; its transformation writes traits.city, which it may not write.
	recorder := env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+guests.SourceID,
		`{"guest_city":"Kandy"}`, nil)
	requireRefused(t, recorder, recorder.Body.Bytes(), "The source may not write: traits.city.")
	assert.Equal(t, 0, env.profileCount(t))
}

func TestReadPermissionFiltersEveryResponse(t *testing.T) {
	env := newSourceEnv(t)
	env.markConsoleSystemApp(t)
	// city may be read and written; age may not be read.
	booking := env.addSourceWith(t, "Booking App", nil, []sourceModel.AttributePermission{readWrite("traits.city")})
	existing := env.createProfileWith(t, map[string]any{"city": "Colombo", "age": 30})
	ids := profileIDOf(existing.ProfileID)

	responses := map[string]func() *responseOf{
		"GET": func() *responseOf {
			return respond(env.call(t, env.h.GetProfile, http.MethodGet, env.auth.ValidToken,
				"/"+existing.ProfileID+"?source="+booking.SourceID, "", ids))
		},
		"PATCH": func() *responseOf {
			return respond(env.call(t, env.h.PatchProfile, http.MethodPatch, env.auth.ValidToken,
				"/"+existing.ProfileID+"?source="+booking.SourceID, `{"traits":{"city":"Galle"}}`, ids))
		},
		"POST with an existing cookie": func() *responseOf {
			cookieID := env.createCookie(t, existing.ProfileID, true)
			request := env.request(http.MethodPost, env.auth.ValidToken, "?source="+booking.SourceID,
				`{"traits":{"city":"Kandy"}}`, nil)
			request.Header.Set(sourceModel.SourceKeyHeader, booking.APIKey)
			request.AddCookie(&http.Cookie{Name: constants.ProfileCookie, Value: cookieID})
			return respond(serve(env.h.InitProfile, request))
		},
	}
	for name, call := range responses {
		t.Run(name, func(t *testing.T) {
			response := call()
			require.Equal(t, http.StatusOK, response.code, response.body)
			assert.Equal(t, existing.ProfileID, response.json["profile_id"], "metadata is always returned")
			assert.NotNil(t, response.json["meta"])
			traits, _ := response.json["traits"].(map[string]any)
			assert.Contains(t, traits, "city")
			assert.NotContains(t, traits, "age", "the source may not read age")
		})
	}

	// A source that may read nothing gets the profile without its attributes.
	blind := env.addSourceWith(t, "Blind App", nil, []sourceModel.AttributePermission{})
	response := respond(env.call(t, env.h.GetProfile, http.MethodGet, env.auth.ValidToken,
		"/"+existing.ProfileID+"?source="+blind.SourceID, "", ids))
	require.Equal(t, http.StatusOK, response.code, response.body)
	assert.NotContains(t, response.json, "traits")
	assert.NotContains(t, response.json, "identity_attributes")
	assert.Equal(t, existing.ProfileID, response.json["profile_id"])

	// The 201 of a create shows only what the source may read.
	recorder := env.call(t, env.h.InitProfile, http.MethodPost, env.auth.ValidToken, "?source="+booking.SourceID,
		`{"traits":{"city":"Kandy"}}`, nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	assert.Equal(t, map[string]any{"city": "Kandy"}, decodeProfile(t, recorder).Traits)

	// Without ?source= nothing is filtered.
	response = respond(env.call(t, env.h.GetProfile, http.MethodGet, env.auth.ValidToken, "/"+existing.ProfileID,
		"", ids))
	traits, _ := response.json["traits"].(map[string]any)
	assert.Contains(t, traits, "age")
}

func TestReadFilteringHappensBeforeTheReverseTransformation(t *testing.T) {
	env := newSourceEnv(t)
	env.markConsoleSystemApp(t)
	existing := env.createProfileWith(t, map[string]any{"city": "Colombo", "age": 30})
	ids := profileIDOf(existing.ProfileID)

	// The reverse transformation turns traits.city into guest_city. A source that may not read city never
	// gets it, even under its own name.
	cannotRead := env.addSourceWith(t, "Guest App", strPtr(activeTransformation),
		[]sourceModel.AttributePermission{readWrite("traits.age")})
	recorder := env.call(t, env.h.GetProfile, http.MethodGet, env.auth.ValidToken,
		"/"+existing.ProfileID+"?source="+cannotRead.SourceID, "", ids)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, `{"guest_city":null}`, recorder.Body.String())

	canRead := env.addSourceWith(t, "Guest App 2", strPtr(activeTransformation),
		[]sourceModel.AttributePermission{readOnly("traits.city")})
	recorder = env.call(t, env.h.GetProfile, http.MethodGet, env.auth.ValidToken,
		"/"+existing.ProfileID+"?source="+canRead.SourceID, "", ids)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, `{"guest_city":"Colombo"}`, recorder.Body.String())
}

func TestConsentStillAppliesUnderReadPermission(t *testing.T) {
	env := newSourceEnv(t)
	// The caller is not a system app, so the consent filter runs. The profile has given no consent.
	existing := env.createProfileWith(t, map[string]any{"city": "Colombo"})
	ids := profileIDOf(existing.ProfileID)
	booking := env.addSourceWith(t, "Booking App", nil, []sourceModel.AttributePermission{readWrite("traits.city")})

	withoutSource := respond(env.call(t, env.h.GetProfile, http.MethodGet, env.auth.ValidToken,
		"/"+existing.ProfileID, "", ids))
	require.Equal(t, http.StatusOK, withoutSource.code, withoutSource.body)
	traits, _ := withoutSource.json["traits"].(map[string]any)
	require.NotContains(t, traits, "city", "consent hides city from this caller")

	withSource := respond(env.call(t, env.h.GetProfile, http.MethodGet, env.auth.ValidToken,
		"/"+existing.ProfileID+"?source="+booking.SourceID, "", ids))
	require.Equal(t, http.StatusOK, withSource.code, withSource.body)
	traits, _ = withSource.json["traits"].(map[string]any)
	assert.NotContains(t, traits, "city", "read permission does not override consent: both must pass")
}

type responseOf struct {
	code int
	body string
	json map[string]any
}

func respond(recorder interface {
	Result() *http.Response
}) *responseOf {
	result := recorder.Result()
	defer func() { _ = result.Body.Close() }()
	var raw json.RawMessage
	_ = json.NewDecoder(result.Body).Decode(&raw)
	response := &responseOf{code: result.StatusCode, body: string(raw)}
	_ = json.Unmarshal(raw, &response.json)
	return response
}
