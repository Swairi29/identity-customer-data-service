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

func TestSplitAttributePath(t *testing.T) {
	scope, name, app := splitAttributePath("application_data.mobile_app.theme")
	assert.Equal(t, []string{constants.ApplicationData, "application_data.theme", "mobile_app"},
		[]string{scope, name, app})

	scope, name, app = splitAttributePath("traits.loyalty_tier")
	assert.Equal(t, []string{constants.Traits, "traits.loyalty_tier", ""}, []string{scope, name, app})
}

func TestIdentityAttributesCannotBeListed(t *testing.T) {
	// Refused from the path alone, before the schema is read.
	_, err := resolvePermissions(t.Context(), "org-1",
		[]model.SourcePermission{{Attribute: "identity_attributes.email"}})
	assert.True(t, utils.HasClientErrorCode(err, errors2.InvalidSourcePermission.Code), err)
}

func TestCheckPath(t *testing.T) {
	r := newPermissionResolver("org-1")
	assert.NoError(t, r.checkPath("traits.tier"))
	for _, path := range []string{"traits.tier", "traits.address.city", "profile.tier"} {
		err := r.checkPath(path)
		assert.True(t, utils.HasClientErrorCode(err, errors2.InvalidSourcePermission.Code), path)
	}
}

func TestValidatePermissionPatch(t *testing.T) {
	list := func(paths ...string) model.Optional[[]model.SourcePermission] {
		permissions := make([]model.SourcePermission, 0, len(paths))
		for _, path := range paths {
			permissions = append(permissions, model.SourcePermission{Attribute: path})
		}
		return model.Optional[[]model.SourcePermission]{Set: true, Value: permissions}
	}
	null := model.Optional[[]model.SourcePermission]{Set: true, Null: true}

	assert.NoError(t, validatePermissionPatch(model.SourcePermissionPatch{Add: list("traits.a")}))
	assert.NoError(t, validatePermissionPatch(model.SourcePermissionPatch{Add: list("traits.a"),
		Remove: list("traits.b")}))
	for name, req := range map[string]model.SourcePermissionPatch{
		"neither list": {},
		"null add":     {Add: null},
		"empty remove": {Add: list("traits.a"), Remove: list()},
	} {
		err := validatePermissionPatch(req)
		assert.True(t, utils.HasClientErrorCode(err, errors2.InvalidSourceRequest.Code), name)
	}
}
