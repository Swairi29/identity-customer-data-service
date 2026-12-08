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
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/utils"
)

func TestAttributePath(t *testing.T) {
	tests := []struct {
		path  string
		valid bool
	}{
		{"identity_attributes.email", true},
		{"traits.loyalty_tier", true},
		{"application_data.mobile_app.theme", true},
		{"traits.address.city", false},    // a sub-attribute
		{"application_data.theme", false}, // no application
		{"profile.email", false},          // not a scope
		{"traits.", false},                // no name
	}
	for _, tc := range tests {
		assert.Equal(t, tc.valid, attributePath.MatchString(tc.path), tc.path)
	}
}

func TestSplitAttributePath(t *testing.T) {
	scope, name, app := splitAttributePath("application_data.mobile_app.theme")
	assert.Equal(t, []string{constants.ApplicationData, "application_data.theme", "mobile_app"},
		[]string{scope, name, app})

	scope, name, app = splitAttributePath("traits.loyalty_tier")
	assert.Equal(t, []string{constants.Traits, "traits.loyalty_tier", ""}, []string{scope, name, app})
}

func TestCheckGrant(t *testing.T) {
	tests := []struct {
		name        string
		scope       string
		mutability  string
		read, write bool
		valid       bool
	}{
		{"read and write", constants.Traits, constants.MutabilityReadWrite, true, true, true},
		{"read only", constants.IdentityAttributes, constants.MutabilityReadWrite, true, false, true},
		{"write without read", constants.Traits, constants.MutabilityReadWrite, false, true, false},
		{"write on an identity attribute", constants.IdentityAttributes, constants.MutabilityReadWrite, true, true,
			false},
		{"write on a readOnly attribute", constants.Traits, constants.MutabilityReadOnly, true, true, false},
		{"write without read on writeOnly", constants.Traits, constants.MutabilityWriteOnly, false, true, true},
		{"read on writeOnly", constants.Traits, constants.MutabilityWriteOnly, true, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkGrant(model.SourcePermission{Attribute: "traits.x", Read: tc.read, Write: tc.write},
				tc.scope, tc.mutability)
			if tc.valid {
				assert.NoError(t, err)
				return
			}
			assert.True(t, utils.HasClientErrorCode(err, errors2.InvalidSourcePermission.Code), err)
		})
	}
}
