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
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// decodePatch decodes a PATCH body the way the handler will: unknown fields are refused.
func decodePatch(body string) (SourcePatch, error) {
	var patch SourcePatch
	decoder := json.NewDecoder(bytes.NewBufferString(body))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&patch)
	return patch, err
}

func TestOptionalTellsMissingNullAndValueApart(t *testing.T) {
	patch, err := decodePatch(`{"name": "Mobile App", "icon_url": null}`)
	require.NoError(t, err)

	assert.Equal(t, Optional[string]{Set: true, Value: "Mobile App"}, patch.Name, "sent with a value")
	assert.Equal(t, Optional[string]{Set: true, Null: true}, patch.IconURL, "sent as null")
	assert.Equal(t, Optional[string]{}, patch.Description, "left out")
	assert.False(t, patch.Permissions.Set, "left out")
}

func TestOptionalReadsAnEmptyListAsAValue(t *testing.T) {
	patch, err := decodePatch(`{"permissions": []}`)
	require.NoError(t, err)

	assert.True(t, patch.Permissions.Set)
	assert.False(t, patch.Permissions.Null)
	assert.NotNil(t, patch.Permissions.Value, "[] removes every permission, so it must not look like null")
	assert.Empty(t, patch.Permissions.Value)
}

func TestOptionalReadsAPermissionList(t *testing.T) {
	patch, err := decodePatch(`{"permissions": [{"attribute": "traits.loyalty_tier", "read": true, "write": false}]}`)
	require.NoError(t, err)

	assert.Equal(t, []SourcePermission{{Attribute: "traits.loyalty_tier", Read: true}}, patch.Permissions.Value)
}

func TestOptionalRefusesAValueOfTheWrongType(t *testing.T) {
	_, err := decodePatch(`{"name": 42}`)
	assert.Error(t, err)
}

func TestSourcePatchRefusesFieldsThatCannotChange(t *testing.T) {
	for _, body := range []string{`{"type": "WEBHOOK"}`, `{"source_id": "x"}`, `{"created_at": "x"}`,
		`{"updated_at": "x"}`, `{"nickname": "x"}`} {
		_, err := decodePatch(body)
		assert.Error(t, err, body)
	}
}

func TestSourcePatchIsEmpty(t *testing.T) {
	for body, empty := range map[string]bool{
		`{}`:                  true,
		`null`:                true,
		`{"name": "x"}`:       false,
		`{"icon_url": null}`:  false,
		`{"permissions": []}`: false,
	} {
		patch, err := decodePatch(body)
		require.NoError(t, err, body)
		assert.Equal(t, empty, patch.IsEmpty(), body)
	}
}
