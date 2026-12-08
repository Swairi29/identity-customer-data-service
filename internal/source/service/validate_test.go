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

package service

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/source/model"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

func TestTrimLength(t *testing.T) {
	const maxLength = model.NameMaxLength
	tests := []struct {
		name  string
		input string
		want  string
		ok    bool
	}{
		{"plain", "Mobile App", "Mobile App", true},
		{"spaces around it are trimmed", "  Mobile App \t\n", "Mobile App", true},
		{"spaces inside are kept", "Mobile   App", "Mobile   App", true},
		{"one character", "a", "a", true},
		{"empty", "", "", false},
		{"only spaces", "   ", "", false},
		{"exactly the maximum", strings.Repeat("a", maxLength), strings.Repeat("a", maxLength), true},
		{"one over the maximum", strings.Repeat("a", maxLength+1), strings.Repeat("a", maxLength+1), false},
		{"maximum after trimming", " " + strings.Repeat("a", maxLength) + " ", strings.Repeat("a", maxLength),
			true},
		// 255 characters of two bytes each is 510 bytes: it must pass, because the limit counts characters.
		{"two-byte characters count once", strings.Repeat("é", maxLength), strings.Repeat("é", maxLength),
			true},
		{"four-byte characters count once", strings.Repeat("😀", maxLength), strings.Repeat("😀", maxLength),
			true},
		{"one multi-byte character over", strings.Repeat("é", maxLength+1), strings.Repeat("é", maxLength+1),
			false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := trimLength(tc.input, maxLength)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestValidIconURL(t *testing.T) {
	const prefix = "https://cdn.example.com/"
	tests := []struct {
		name  string
		input string
		ok    bool
	}{
		{"https", "https://cdn.example.com/icons/mobile.png", true},
		{"https with a port and query", "https://cdn.example.com:8443/icon.png?v=2", true},
		{"upper-case scheme", "HTTPS://cdn.example.com/icon.png", true},
		{"exactly the maximum", prefix + strings.Repeat("a", model.IconURLMaxLength-len(prefix)), true},
		{"one over the maximum", prefix + strings.Repeat("a", model.IconURLMaxLength-len(prefix)+1), false},
		{"http", "http://cdn.example.com/icon.png", false},
		{"ftp", "ftp://cdn.example.com/icon.png", false},
		{"no scheme", "cdn.example.com/icon.png", false},
		{"scheme-relative", "//cdn.example.com/icon.png", false},
		{"relative path", "/icons/mobile.png", false},
		{"no host", "https:///icon.png", false},
		{"opaque", "https:cdn.example.com", false},
		{"data URL", "data:image/png;base64,iVBORw0KGgo=", false},
		{"spaces around it", " https://cdn.example.com/icon.png", false},
		{"empty", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.ok, validIconURL(tc.input))
		})
	}
}

// decodePatch builds a PATCH body from JSON, as the handler does, so null and missing fields are what a client
// sends.
func decodePatch(t *testing.T, body string) model.SourcePatch {
	t.Helper()
	var patch model.SourcePatch
	require.NoError(t, json.Unmarshal([]byte(body), &patch))
	return patch
}

// TestValidatePatchRefuses checks each body validatePatch refuses: the code, and that the description names the
// field.
func TestValidatePatchRefuses(t *testing.T) {
	invalid := errors2.InvalidSourceRequest.Code
	tests := []struct {
		name string
		body string
		code string
		want string // part of the description
	}{
		{"empty object", `{}`, invalid, "at least one field"},
		{"null name", `{"name": null}`, invalid, "name cannot be null"},
		{"null description", `{"description": null}`, invalid, "description cannot be null"},
		{"null permissions", `{"permissions": null}`, invalid, "permissions must be a list"},
		{"empty name", `{"name": ""}`, invalid, "name must be"},
		{"blank name", `{"name": "   "}`, invalid, "name must be"},
		{"name too long", `{"name": "` + strings.Repeat("a", model.NameMaxLength+1) + `"}`, invalid, "name must be"},
		{"blank description", `{"description": " \t "}`, invalid, "description must be"},
		{"description too long", `{"description": "` + strings.Repeat("a", model.DescriptionMaxLength+1) + `"}`,
			invalid, "description must be"},
		{"http icon", `{"icon_url": "http://cdn.example.com/icon.png"}`, invalid, "icon_url must be"},
		{"empty icon", `{"icon_url": ""}`, invalid, "icon_url must be"},
		{"permissions with items", `{"permissions": [{"attribute": "traits.tier", "read": true, "write": false}]}`,
			errors2.InvalidSourcePermission.Code, "not supported yet"},
		// A valid field does not hide an invalid one sent with it.
		{"valid name, null description", `{"name": "Mobile App", "description": null}`, invalid,
			"description cannot be null"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validatePatch(decodePatch(t, tc.body))
			description := requireClientError(t, err, http.StatusBadRequest, tc.code)
			assert.Contains(t, description, tc.want)
		})
	}
}

func TestValidatePatchAccepts(t *testing.T) {
	t.Run("only the fields sent change", func(t *testing.T) {
		changes, err := validatePatch(decodePatch(t, `{"name": "  Mobile App v2  "}`))
		require.NoError(t, err)
		require.NotNil(t, changes.Name)
		assert.Equal(t, "Mobile App v2", *changes.Name, "the name is trimmed")
		assert.Nil(t, changes.Description)
		assert.Nil(t, changes.IconURL)
	})

	t.Run("description is trimmed", func(t *testing.T) {
		changes, err := validatePatch(decodePatch(t, `{"description": "\tEvents from the app \n"}`))
		require.NoError(t, err)
		require.NotNil(t, changes.Description)
		assert.Equal(t, "Events from the app", *changes.Description)
		assert.Nil(t, changes.Name)
	})

	t.Run("null icon removes it", func(t *testing.T) {
		changes, err := validatePatch(decodePatch(t, `{"icon_url": null}`))
		require.NoError(t, err)
		require.NotNil(t, changes.IconURL)
		assert.Equal(t, "", *changes.IconURL)
	})

	t.Run("a new icon replaces it", func(t *testing.T) {
		changes, err := validatePatch(decodePatch(t, `{"icon_url": "https://cdn.example.com/v2.png"}`))
		require.NoError(t, err)
		require.NotNil(t, changes.IconURL)
		assert.Equal(t, "https://cdn.example.com/v2.png", *changes.IconURL)
	})

	t.Run("the contract example renameAndRemoveIcon", func(t *testing.T) {
		changes, err := validatePatch(decodePatch(t, `{"name": "Mobile App v2", "icon_url": null}`))
		require.NoError(t, err)
		require.NotNil(t, changes.Name)
		require.NotNil(t, changes.IconURL)
		assert.Equal(t, "Mobile App v2", *changes.Name)
		assert.Equal(t, "", *changes.IconURL)
		assert.Nil(t, changes.Description)
	})

	t.Run("an empty permissions list changes no field", func(t *testing.T) {
		changes, err := validatePatch(decodePatch(t, `{"permissions": []}`))
		require.NoError(t, err)
		assert.Equal(t, sourceChanges{}, changes)
	})

	t.Run("limits count characters", func(t *testing.T) {
		name := strings.Repeat("é", model.NameMaxLength)
		description := strings.Repeat("😀", model.DescriptionMaxLength)
		changes, err := validatePatch(decodePatch(t,
			`{"name": "`+name+`", "description": "`+description+`"}`))
		require.NoError(t, err)
		assert.Equal(t, name, *changes.Name)
		assert.Equal(t, description, *changes.Description)
	})
}
