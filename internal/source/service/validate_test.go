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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/identity-customer-data-service/internal/source/model"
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
			got, ok := trimLength(tc.input, 1, maxLength)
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
