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

package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The JSON shapes of the responses are checked on real responses, in the handler tests.

func TestSourcePermissionNeedsEveryField(t *testing.T) {
	var p SourcePermission
	require.NoError(t, json.Unmarshal([]byte(`{"attribute":"traits.tier","read":true,"write":false}`), &p))
	assert.Equal(t, SourcePermission{Attribute: "traits.tier", Read: true}, p)

	for body, field := range map[string]string{
		`{"read":true,"write":true}`:                           "attribute",
		`{"attribute":"traits.tier","write":true}`:             "read",
		`{"attribute":"traits.tier","read":true,"write":null}`: "write",
	} {
		var missing *MissingPermissionField
		require.ErrorAs(t, json.Unmarshal([]byte(body), &p), &missing, body)
		assert.Equal(t, field, missing.Field, body)
	}

	err := json.Unmarshal([]byte(`{"attribute":"traits.tier","read":true,"write":true,"note":1}`), &p)
	assert.EqualError(t, err, `json: unknown field "note"`)
}
