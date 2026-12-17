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

func TestSourcePermissionNeedsAttribute(t *testing.T) {
	var p SourcePermission
	require.NoError(t, json.Unmarshal([]byte(`{"attribute":"traits.tier"}`), &p))
	assert.Equal(t, SourcePermission{Attribute: "traits.tier"}, p)

	for _, body := range []string{`{}`, `{"attribute":null}`} {
		var missing *MissingPermissionField
		require.ErrorAs(t, json.Unmarshal([]byte(body), &p), &missing, body)
		assert.Equal(t, "attribute", missing.Field, body)
	}

	// The read and write of the old format are unknown fields now.
	err := json.Unmarshal([]byte(`{"attribute":"traits.tier","write":true}`), &p)
	assert.EqualError(t, err, `json: unknown field "write"`)
}

func TestSourceTemplatesCoverEveryType(t *testing.T) {
	templates := SourceTemplates()
	require.Len(t, templates, 2)
	for _, template := range templates {
		assert.True(t, template.Type.Valid(), template.Type)
		assert.NotEmpty(t, template.DisplayName)
		assert.NotEmpty(t, template.Description)
	}
	templates[0].DisplayName = "changed"
	assert.Equal(t, "Webhook", SourceTemplates()[0].DisplayName, "a caller cannot change the templates")
}
