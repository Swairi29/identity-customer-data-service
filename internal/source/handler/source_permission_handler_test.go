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
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	schemaModel "github.com/wso2/identity-customer-data-service/internal/profile_schema/model"
	schemaStore "github.com/wso2/identity-customer-data-service/internal/profile_schema/store"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

func (e *sourceHandlerEnv) addSchemaAttributes(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		scope, _, _ := strings.Cut(name, ".")
		require.NoError(t, schemaStore.AddProfileSchemaAttributesForScope(context.Background(),
			[]schemaModel.ProfileSchemaAttribute{{
				AttributeID: uuid.New().String(), AttributeName: name, Scope: scope,
				ValueType: constants.StringDataType, MergeStrategy: "overwrite",
				Mutability: constants.MutabilityReadWrite,
			}}, scope, e.org.ID))
	}
}

func TestSourcePermissionsRoundTrip(t *testing.T) {
	env := newSourceHandlerEnv(t)
	env.addSchemaAttributes(t, "traits.email", "identity_attributes.phone_number")
	created := env.addMobileApp(t)

	recorder := env.call(t, env.h.GetSourcePermissions, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, `{"attributes":[]}`, recorder.Body.String(), "a new source has no permissions")

	recorder = env.call(t, env.h.PutSourcePermissions, http.MethodPut, env.auth.ValidToken, `{"attributes":[
		{"attribute":"traits.email","read":true,"write":true},
		{"attribute":"identity_attributes.phone_number","read":true,"write":false}]}`, created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	sorted := `{"attributes":[
		{"attribute":"identity_attributes.phone_number","read":true,"write":false},
		{"attribute":"traits.email","read":true,"write":true}]}`
	assert.JSONEq(t, sorted, recorder.Body.String(), "PUT returns the stored list, sorted")

	recorder = env.call(t, env.h.GetSourcePermissions, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, sorted, recorder.Body.String())

	recorder = env.call(t, env.h.PutSourcePermissions, http.MethodPut, env.auth.ValidToken, `{"attributes":[]}`,
		created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, `{"attributes":[]}`, recorder.Body.String(), "[] removes every permission")
	recorder = env.call(t, env.h.GetSourcePermissions, http.MethodGet, env.auth.ValidToken, "", created.SourceID)
	assert.JSONEq(t, `{"attributes":[]}`, recorder.Body.String())
}

func TestPutSourcePermissionsRejectsAMalformedBody(t *testing.T) {
	env := newSourceHandlerEnv(t)
	env.addSchemaAttributes(t, "traits.email")
	created := env.addMobileApp(t)

	for body, description := range map[string]string{
		``:                                  "The request body must be an object with an 'attributes' array.",
		`{}`:                                "'attributes' is required; send [] to remove every permission.",
		`{"attributes":null}`:               "'attributes' is required; send [] to remove every permission.",
		`{"attributes":{}}`:                 "",
		`{"attributes":"all"}`:              "",
		`[]`:                                "",
		`{"attributes":[],"source_id":"x"}`: "Unknown field",
		`{"attributes":[{"attribute":"traits.email","read":true,"write":true,"x":1}]}`: "Unknown field",
		`{"attributes":[{"read":true,"write":true}]}`:                                  "Entry 0 of 'attributes' has no 'attribute'.",
		`{"attributes":[{"attribute":"traits.email","write":false}]}`:                  "Entry 0 of 'attributes' has no 'read'.",
		`{"attributes":[{"attribute":"traits.email","read":true}]}`:                    "Entry 0 of 'attributes' has no 'write'.",
		`{"attributes":[{"attribute":"traits.email","read":true,"write":null}]}`:       "Entry 0 of 'attributes' has no 'write'.",
		`{"attributes":[{"attribute":"traits.email","read":"yes","write":false}]}`:     "",
		`{"attributes":[{"attribute":7,"read":true,"write":false}]}`:                   "",
		`{"attributes":[{"attribute":"traits.email","read":1,"write":0}]}`:             "",
	} {
		recorder := env.call(t, env.h.PutSourcePermissions, http.MethodPut, env.auth.ValidToken, body,
			created.SourceID)
		got := requireError(t, recorder, http.StatusBadRequest, errors2.SourcePermissionsBadRequest)
		if description != "" {
			assert.Contains(t, got, description, body)
		}
	}
}

func TestPutSourcePermissionsValidationCodes(t *testing.T) {
	env := newSourceHandlerEnv(t)
	env.addSchemaAttributes(t, "traits.email")
	created := env.addMobileApp(t)

	for body, code := range map[string]errors2.ErrorMessage{
		`{"attributes":[{"attribute":"application_data.x","read":true,"write":false}]}`: errors2.SourcePermissionAttributeInvalid,
		`{"attributes":[{"attribute":"traits.unknown","read":true,"write":false}]}`:     errors2.SourcePermissionAttributeInvalid,
		`{"attributes":[{"attribute":"traits.email","read":true,"write":false},
			{"attribute":"traits.email","read":true,"write":true}]}`: errors2.SourcePermissionAttributeDuplicate,
		`{"attributes":[{"attribute":"traits.email","read":false,"write":true}]}`: errors2.SourcePermissionWriteWithoutRead,
	} {
		recorder := env.call(t, env.h.PutSourcePermissions, http.MethodPut, env.auth.ValidToken, body,
			created.SourceID)
		requireError(t, recorder, http.StatusBadRequest, code)
	}

	for _, handler := range []http.HandlerFunc{env.h.GetSourcePermissions, env.h.PutSourcePermissions} {
		recorder := env.call(t, handler, http.MethodPut, env.auth.ValidToken, `{"attributes":[]}`,
			uuid.New().String())
		requireError(t, recorder, http.StatusNotFound, errors2.SourceNotFound)
		recorder = env.call(t, handler, http.MethodPut, env.auth.ValidToken, `{"attributes":[]}`, "abc123")
		requireError(t, recorder, http.StatusBadRequest, errors2.SourceIDInvalid)
	}
}

func TestDeletingASourceDeletesItsPermissionsThroughTheAPI(t *testing.T) {
	env := newSourceHandlerEnv(t)
	env.addSchemaAttributes(t, "traits.email")
	created := env.addMobileApp(t)
	recorder := env.call(t, env.h.PutSourcePermissions, http.MethodPut, env.auth.ValidToken,
		`{"attributes":[{"attribute":"traits.email","read":true,"write":true}]}`, created.SourceID)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	recorder = env.call(t, env.h.DeleteSource, http.MethodDelete, env.auth.ValidToken, "", created.SourceID)
	require.Equal(t, http.StatusNoContent, recorder.Code)

	var rows int
	require.NoError(t, env.db.QueryRow(`SELECT COUNT(*) FROM source_attribute_permissions WHERE source_id = ?`,
		created.SourceID).Scan(&rows))
	assert.Zero(t, rows)
}
