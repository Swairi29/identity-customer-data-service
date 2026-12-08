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
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// keysOf marshals v and returns the names of its top-level JSON fields, sorted.
func keysOf(t *testing.T, v any) []string {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &fields))
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func details() SourceDetails {
	at := time.Date(2026, 11, 25, 6, 0, 0, 0, time.UTC)
	return SourceDetails{
		Name:        "Mobile App",
		Type:        TypeApplication,
		Description: "Events from the iOS and Android apps",
		Permissions: []SourcePermission{},
		CreatedAt:   at,
		UpdatedAt:   at,
	}
}

func TestSourceLeavesOutAnUnsetIconURL(t *testing.T) {
	source := Source{SourceID: "3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90", Name: "Mobile App", Type: TypeApplication,
		Description: "Events"}
	assert.Equal(t, []string{"description", "name", "source_id", "type"}, keysOf(t, source))

	source.IconURL = "https://cdn.example.com/icons/mobile.png"
	assert.Contains(t, keysOf(t, source), "icon_url")
}

func TestSourceDetailsHasNoSourceIDAndAlwaysHasPermissions(t *testing.T) {
	assert.Equal(t, []string{"created_at", "description", "name", "permissions", "type", "updated_at"},
		keysOf(t, details()))

	data, err := json.Marshal(details())
	require.NoError(t, err)
	assert.Contains(t, string(data), `"permissions":[]`)
	assert.Contains(t, string(data), `"created_at":"2026-11-25T06:00:00Z"`)
}

func TestSourceCreatedWritesTheDetailsAtTheTopLevel(t *testing.T) {
	created := SourceCreated{
		SourceID:      "3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90",
		SourceDetails: details(),
		APIKeys: []SourceAPIKeyEntry{{KeyID: "5b1e9c3a-7d2f-4e8b-9a6c-2f4d8e1b7c35", Latest: true,
			KeyValue: "cds_sk_BwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyAhIiMkJSY"}},
	}
	assert.Equal(t, []string{"api_keys", "created_at", "description", "name", "permissions", "source_id",
		"type", "updated_at"}, keysOf(t, created))
}

func TestSourceUpdatedIsTheDetailsWithTheSourceID(t *testing.T) {
	updated := SourceUpdated{SourceID: "3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90", SourceDetails: details()}
	assert.Equal(t, []string{"created_at", "description", "name", "permissions", "source_id", "type",
		"updated_at"}, keysOf(t, updated))
}

func TestSourceAPIKeyEntryShowsTheKeyValueOnlyWhenSet(t *testing.T) {
	assert.Equal(t, []string{"key_id", "latest"},
		keysOf(t, SourceAPIKeyEntry{KeyID: "5b1e9c3a-7d2f-4e8b-9a6c-2f4d8e1b7c35"}))
	assert.Equal(t, []string{"key_id", "key_value", "latest"},
		keysOf(t, SourceAPIKeyEntry{KeyID: "5b1e9c3a-7d2f-4e8b-9a6c-2f4d8e1b7c35", Latest: true, KeyValue: "cds_sk_x"}))
}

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
