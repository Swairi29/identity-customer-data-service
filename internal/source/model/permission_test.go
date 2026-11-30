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

package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSourcePermissionsRequestToPermissions(t *testing.T) {
	var request SourcePermissionsRequest
	require.NoError(t, json.Unmarshal([]byte(`{"attributes":[{"attribute":"traits.email","read":true,"write":false}]}`),
		&request))
	permissions, problem := request.ToPermissions()
	assert.Empty(t, problem)
	assert.Equal(t, []AttributePermission{{Attribute: "traits.email", Permission: Permission{Read: true}}},
		permissions)

	require.NoError(t, json.Unmarshal([]byte(`{"attributes":[]}`), &request))
	permissions, problem = request.ToPermissions()
	assert.Empty(t, problem)
	assert.NotNil(t, permissions, "[] is an empty list, not a missing one")
	assert.Empty(t, permissions)

	for body, want := range map[string]string{
		`{}`: "'attributes' is required; send [] to remove every permission.",
		`{"attributes":[{"attribute":"traits.a","read":true,"write":true},{"attribute":"traits.b","read":false}]}`: "Entry 1 of 'attributes' has no 'write'.",
		`{"attributes":[{"attribute":null,"read":true,"write":true}]}`:                                             "Entry 0 of 'attributes' has no 'attribute'.",
	} {
		var r SourcePermissionsRequest
		require.NoError(t, json.Unmarshal([]byte(body), &r))
		_, problem := r.ToPermissions()
		assert.Equal(t, want, problem, body)
	}
}

func TestPermissionsResponseIsNeverNull(t *testing.T) {
	encoded, err := json.Marshal(ToPermissionsResponse(nil))
	require.NoError(t, err)
	assert.JSONEq(t, `{"attributes":[]}`, string(encoded))

	encoded, err = json.Marshal(ToPermissionsResponse([]AttributePermission{
		{Attribute: "traits.email", Permission: Permission{Read: true, Write: true}}}))
	require.NoError(t, err)
	assert.JSONEq(t, `{"attributes":[{"attribute":"traits.email","read":true,"write":true}]}`, string(encoded))
}
