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

func TestSourceTypeValid(t *testing.T) {
	for _, valid := range []SourceType{TypeWebhook, TypeApplication} {
		assert.True(t, valid.Valid(), valid)
	}
	for _, invalid := range []SourceType{"webhook", "Application", "IDENTITY_PROVIDER", "", "CRM"} {
		assert.False(t, invalid.Valid(), invalid)
	}
}

func TestValidAttributePath(t *testing.T) {
	tests := []struct {
		path  string
		valid bool
	}{
		{"identity_attributes.email", true},
		{"traits.loyalty_tier", true},
		{"application_data.mobile_app.theme", true},
		{"traits.address.city", false},                // a sub-attribute
		{"application_data.theme", false},             // no application
		{"profile.email", false},                      // not a scope
		{"traits.", false},                            // no name
		{"traits." + strings.Repeat("é", 248), true},  // 255 characters, more bytes
		{"traits." + strings.Repeat("a", 249), false}, // 256 characters
	}
	for _, tc := range tests {
		assert.Equal(t, tc.valid, ValidAttributePath(tc.path), tc.path)
	}
}
