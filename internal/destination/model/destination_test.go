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

import "testing"

// The enums are compared exactly, as the contract lists them: a value in another case is not valid.
func TestEnumsValid(t *testing.T) {
	cases := []struct {
		name  string
		valid bool
		want  bool
	}{
		{"WEBHOOK", DestinationType("WEBHOOK").Valid(), true},
		{"MI_INTEGRATOR", DestinationType("MI_INTEGRATOR").Valid(), true},
		{"webhook", DestinationType("webhook").Valid(), false},
		{"empty type", DestinationType("").Valid(), false},
		{"ON_PREM", Deployment("ON_PREM").Valid(), true},
		{"on_prem", Deployment("on_prem").Valid(), false},
		{"OAUTH2_CLIENT_CREDENTIALS", AuthType("OAUTH2_CLIENT_CREDENTIALS").Valid(), true},
		{"NONE", AuthType("NONE").Valid(), true},
		{"OAUTH2", AuthType("OAUTH2").Valid(), false},
	}
	for _, tc := range cases {
		if tc.valid != tc.want {
			t.Errorf("%s: Valid() = %v, want %v", tc.name, tc.valid, tc.want)
		}
	}
}
