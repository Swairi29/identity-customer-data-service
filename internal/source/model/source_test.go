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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSourcePatchTellsAbsentFromNull(t *testing.T) {
	cases := []struct {
		body    string
		set     bool
		value   *string
		isEmpty bool
	}{
		{`{}`, false, nil, true},
		{`{"description":"x"}`, false, nil, false},
		{`{"transformation_id":null}`, true, nil, false},
		{`{"transformation_id":"7b1e0c2a-5d4f-4e8b-9a3c-2f6d8e1b4a70"}`, true,
			strPtr("7b1e0c2a-5d4f-4e8b-9a3c-2f6d8e1b4a70"), false},
	}
	for _, c := range cases {
		var patch SourcePatch
		require.NoError(t, json.Unmarshal([]byte(c.body), &patch), c.body)
		assert.Equal(t, c.set, patch.TransformationID.Set, c.body)
		assert.Equal(t, c.value, patch.TransformationID.Value, c.body)
		assert.Equal(t, c.isEmpty, patch.IsEmpty(), c.body)
	}

	var patch SourcePatch
	assert.Error(t, json.Unmarshal([]byte(`{"transformation_id":42}`), &patch), "a number is not an ID")
}

func strPtr(s string) *string { return &s }

func TestResponseJSON(t *testing.T) {
	at := time.Date(2026, 11, 25, 6, 0, 0, 0, time.FixedZone("IST", 5*3600+1800))
	source := Source{SourceID: "3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90", OrgID: "org-a", Name: "Mobile App",
		IconURL: "https://cdn.example.com/icons/mobile.png", CreatedAt: at, UpdatedAt: at}

	t.Run("no transformation: the field is left out, not null", func(t *testing.T) {
		withID, err := json.Marshal(source.ToResponse())
		require.NoError(t, err)
		assert.JSONEq(t, `{"source_id":"3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90","name":"Mobile App",
			"description":"","icon_url":"https://cdn.example.com/icons/mobile.png",
			"created_at":"2026-11-25T00:30:00Z","updated_at":"2026-11-25T00:30:00Z"}`, string(withID))

		details, err := json.Marshal(source.ToDetailsResponse())
		require.NoError(t, err)
		assert.JSONEq(t, `{"name":"Mobile App","description":"",
			"icon_url":"https://cdn.example.com/icons/mobile.png",
			"created_at":"2026-11-25T00:30:00Z","updated_at":"2026-11-25T00:30:00Z"}`, string(details),
			"the details have no source_id and no org_id")
	})

	t.Run("a linked transformation is present", func(t *testing.T) {
		source.TransformationID = strPtr("7b1e0c2a-5d4f-4e8b-9a3c-2f6d8e1b4a70")
		for _, response := range []any{source.ToResponse(), source.ToDetailsResponse()} {
			encoded, err := json.Marshal(response)
			require.NoError(t, err)
			assert.Contains(t, string(encoded), `"transformation_id":"7b1e0c2a-5d4f-4e8b-9a3c-2f6d8e1b4a70"`)
		}
	})
}

func TestSourceRequestToleratesNullTransformation(t *testing.T) {
	var request SourceRequest
	require.NoError(t, json.Unmarshal([]byte(`{"name":"x","icon_url":"https://a.b/c.png","transformation_id":null}`),
		&request))
	assert.Nil(t, request.ToSource("org-a").TransformationID, "an explicit null is the same as omitted")
}

func TestSourcePatchNullAndEmpty(t *testing.T) {
	cases := []struct {
		body      string
		isEmpty   bool
		nullField string
	}{
		{`{}`, true, ""},
		{`{"name":"Mobile Apps"}`, false, ""},
		{`{"icon_url":"https://cdn.example.com/a.png"}`, false, ""},
		{`{"description":""}`, false, ""},
		{`{"transformation_id":null}`, false, ""},
		{`{"name":null}`, false, "name"},
		{`{"description":null}`, false, "description"},
		{`{"icon_url":null}`, false, "icon_url"},
		{`{"name":"x","icon_url":null}`, false, "icon_url"},
	}
	for _, c := range cases {
		var patch SourcePatch
		require.NoError(t, json.Unmarshal([]byte(c.body), &patch), c.body)
		assert.Equal(t, c.isEmpty, patch.IsEmpty(), c.body)
		assert.Equal(t, c.nullField, patch.NullField(), c.body)
	}

	var patch SourcePatch
	assert.Error(t, json.Unmarshal([]byte(`{"name":42}`), &patch), "a number is not a name")
}

func TestIsImmutableField(t *testing.T) {
	for _, field := range []string{"source_id", "created_at", "updated_at"} {
		assert.True(t, IsImmutableField(field), field)
	}
	for _, field := range []string{"name", "description", "icon_url", "transformation_id", "org_id"} {
		assert.False(t, IsImmutableField(field), field)
	}
}
