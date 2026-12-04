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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

const sampleUUID = "3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90"

func TestParseUUID(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
		ok    bool
	}{
		{"lower case", sampleUUID, sampleUUID, true},
		{"upper case is returned in lower case", strings.ToUpper(sampleUUID), sampleUUID, true},
		{"mixed case", "3F6c2A1e-8b4D-4c7a-9E2f-1d5b6A7c8e90", sampleUUID, true},
		{"braces", "{" + sampleUUID + "}", "", false},
		{"urn form", "urn:uuid:" + sampleUUID, "", false},
		{"no dashes", strings.ReplaceAll(sampleUUID, "-", ""), "", false},
		{"one character short", sampleUUID[:35], "", false},
		{"one character long", sampleUUID + "0", "", false},
		{"not hex", "3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e9g", "", false},
		{"dashes in the wrong place", "3f6c2a1e8-b4d-4c7a-9e2f-1d5b6a7c8e90", "", false},
		{"spaces around it", " " + sampleUUID[1:], "", false},
		{"empty", "", "", false},
		{"a name", "mobile-app", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseUUID(tc.input)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestTrimLength(t *testing.T) {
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
		{"exactly the maximum", strings.Repeat("a", NameMaxLength), strings.Repeat("a", NameMaxLength), true},
		{"one over the maximum", strings.Repeat("a", NameMaxLength+1), strings.Repeat("a", NameMaxLength+1), false},
		{"maximum after trimming", " " + strings.Repeat("a", NameMaxLength) + " ", strings.Repeat("a", NameMaxLength),
			true},
		// 255 characters of two bytes each is 510 bytes: it must pass, because the limit counts characters.
		{"two-byte characters count once", strings.Repeat("é", NameMaxLength), strings.Repeat("é", NameMaxLength),
			true},
		{"four-byte characters count once", strings.Repeat("😀", NameMaxLength), strings.Repeat("😀", NameMaxLength),
			true},
		{"one multi-byte character over", strings.Repeat("é", NameMaxLength+1), strings.Repeat("é", NameMaxLength+1),
			false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := TrimLength(tc.input, 1, NameMaxLength)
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
		{"exactly the maximum", prefix + strings.Repeat("a", IconURLMaxLength-len(prefix)), true},
		{"one over the maximum", prefix + strings.Repeat("a", IconURLMaxLength-len(prefix)+1), false},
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
			assert.Equal(t, tc.ok, ValidIconURL(tc.input))
		})
	}
}

func TestSourceTypeValid(t *testing.T) {
	for _, valid := range []SourceType{TypeWebhook, TypeApplication, TypeIdentityProvider} {
		assert.True(t, valid.Valid(), valid)
	}
	for _, invalid := range []SourceType{"webhook", "Application", "IDENTITY PROVIDER", "", "CRM"} {
		assert.False(t, invalid.Valid(), invalid)
	}
}
