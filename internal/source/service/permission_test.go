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
		[]string{"identity_attributes.email"})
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
	op := func(name string, paths ...string) model.SourcePermissionOperation {
		return model.SourcePermissionOperation{Op: name, Value: model.Optional[[]string]{Set: true, Value: paths}}
	}
	patch := func(operations ...model.SourcePermissionOperation) model.SourcePermissionPatch {
		return model.SourcePermissionPatch{
			Operations: model.Optional[[]model.SourcePermissionOperation]{Set: true, Value: operations}}
	}

	// The paths of every add operation, and of every remove operation, in the order sent.
	add, remove, err := validatePermissionPatch(patch(op("add", "traits.a"), op("remove", "traits.b"),
		op("add", "traits.c")))
	assert.NoError(t, err)
	assert.Equal(t, []string{"traits.a", "traits.c"}, add)
	assert.Equal(t, []string{"traits.b"}, remove)

	nullValue := model.SourcePermissionOperation{Op: "add", Value: model.Optional[[]string]{Set: true, Null: true}}
	for name, req := range map[string]model.SourcePermissionPatch{
		"no operations":    {},
		"null operations":  {Operations: model.Optional[[]model.SourcePermissionOperation]{Set: true, Null: true}},
		"empty operations": patch(),
		"unknown op":       patch(op("replace", "traits.a")),
		"empty value":      patch(op("remove")),
		"null value":       patch(nullValue),
	} {
		_, _, err := validatePermissionPatch(req)
		assert.True(t, utils.HasClientErrorCode(err, errors2.InvalidSourceRequest.Code), name)
	}
}
