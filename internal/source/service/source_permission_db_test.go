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

package service

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	schemaModel "github.com/wso2/identity-customer-data-service/internal/profile_schema/model"
	schemaStore "github.com/wso2/identity-customer-data-service/internal/profile_schema/store"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

// addSchemaAttributes adds attributes, by full name such as traits.email, to the profile schema of the org.
func (e *sourceEnv) addSchemaAttributes(t *testing.T, org orgModel.Ref, names ...string) {
	t.Helper()
	for _, name := range names {
		scope, _, _ := strings.Cut(name, ".")
		require.NoError(t, schemaStore.AddProfileSchemaAttributesForScope(e.ctx, []schemaModel.ProfileSchemaAttribute{{
			AttributeID:   uuid.New().String(),
			AttributeName: name,
			Scope:         scope,
			ValueType:     constants.StringDataType,
			MergeStrategy: "overwrite",
			Mutability:    constants.MutabilityReadWrite,
		}}, scope, org.ID))
	}
}

// newPermissionEnv is a source env whose org has a small profile schema: a complex traits.address with a
// sub-attribute, traits.email, traits.city and identity_attributes.phone_number.
func newPermissionEnv(t *testing.T) *sourceEnv {
	t.Helper()
	env := newSourceEnv(t)
	env.addSchemaAttributes(t, env.org, "traits.email", "traits.city", "traits.address", "traits.address.city",
		"identity_attributes.phone_number")
	return env
}

func perm(attribute string, read, write bool) model.AttributePermission {
	return model.AttributePermission{Attribute: attribute, Permission: model.Permission{Read: read, Write: write}}
}

func (e *sourceEnv) permissionRows(t *testing.T, sourceID string) int {
	t.Helper()
	var count int
	require.NoError(t, e.db.QueryRow(`SELECT COUNT(*) FROM source_attribute_permissions WHERE source_id = ?`,
		sourceID).Scan(&count))
	return count
}

func TestANewSourceHasNoPermissions(t *testing.T) {
	env := newPermissionEnv(t)
	added := env.add(t, env.org, "Mobile App")

	permissions, err := env.svc.GetPermissions(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.NotNil(t, permissions)
	assert.Empty(t, permissions)

	byAttribute, err := env.svc.Permissions(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Empty(t, byAttribute, "default deny: no attribute is readable or writable")
}

func TestReplacePermissionsStoresAndSortsThem(t *testing.T) {
	env := newPermissionEnv(t)
	added := env.add(t, env.org, "Mobile App")

	stored, err := env.svc.ReplacePermissions(env.ctx, env.org, added.SourceID, []model.AttributePermission{
		perm("traits.email", true, true),
		perm("identity_attributes.phone_number", true, false),
		perm("traits.address", false, false),
	})
	require.NoError(t, err)
	want := []model.AttributePermission{
		perm("identity_attributes.phone_number", true, false),
		perm("traits.address", false, false),
		perm("traits.email", true, true),
	}
	assert.Equal(t, want, stored, "the response is sorted by attribute")

	fetched, err := env.svc.GetPermissions(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, want, fetched)

	byAttribute, err := env.svc.Permissions(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, map[string]model.Permission{
		"identity_attributes.phone_number": {Read: true},
		"traits.address":                   {},
		"traits.email":                     {Read: true, Write: true},
	}, byAttribute)
	_, listed := byAttribute["traits.city"]
	assert.False(t, listed, "an attribute without an entry is denied")
}

func TestReplacePermissionsReplacesTheWholeList(t *testing.T) {
	env := newPermissionEnv(t)
	added := env.add(t, env.org, "Mobile App")
	other := env.add(t, env.org, "Web App")
	_, err := env.svc.ReplacePermissions(env.ctx, env.org, other.SourceID,
		[]model.AttributePermission{perm("traits.city", true, false)})
	require.NoError(t, err)

	_, err = env.svc.ReplacePermissions(env.ctx, env.org, added.SourceID, []model.AttributePermission{
		perm("traits.email", true, true), perm("traits.city", true, false)})
	require.NoError(t, err)
	_, err = env.svc.ReplacePermissions(env.ctx, env.org, added.SourceID, []model.AttributePermission{
		perm("traits.email", true, false), perm("identity_attributes.phone_number", true, true)})
	require.NoError(t, err)

	fetched, err := env.svc.GetPermissions(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, []model.AttributePermission{
		perm("identity_attributes.phone_number", true, true),
		perm("traits.email", true, false),
	}, fetched, "traits.city is gone and traits.email changed")

	// An empty list removes every permission of the source, and only of that source.
	stored, err := env.svc.ReplacePermissions(env.ctx, env.org, added.SourceID, []model.AttributePermission{})
	require.NoError(t, err)
	assert.Empty(t, stored)
	assert.Zero(t, env.permissionRows(t, added.SourceID))
	assert.Equal(t, 1, env.permissionRows(t, other.SourceID), "the other source keeps its permissions")
}

func TestReplacePermissionsValidation(t *testing.T) {
	env := newPermissionEnv(t)
	added := env.add(t, env.org, "Mobile App")
	before := []model.AttributePermission{perm("traits.email", true, true)}
	_, err := env.svc.ReplacePermissions(env.ctx, env.org, added.SourceID, before)
	require.NoError(t, err)

	cases := []struct {
		name        string
		permissions []model.AttributePermission
		code        errors2.ErrorMessage
		description string
	}{
		{"no group", []model.AttributePermission{perm("email", true, true)},
			errors2.SourcePermissionAttributeInvalid, "'email' is not an attribute permissions can cover"},
		{"application_data", []model.AttributePermission{perm("application_data.app.x", true, true)},
			errors2.SourcePermissionAttributeInvalid, "is not an attribute permissions can cover"},
		{"unknown group", []model.AttributePermission{perm("meta.created_at", true, false)},
			errors2.SourcePermissionAttributeInvalid, "is not an attribute permissions can cover"},
		{"group only", []model.AttributePermission{perm("traits.", true, false)},
			errors2.SourcePermissionAttributeInvalid, "is not an attribute permissions can cover"},
		{"empty", []model.AttributePermission{perm("", true, false)},
			errors2.SourcePermissionAttributeInvalid, "is not an attribute permissions can cover"},
		{"sub-attribute", []model.AttributePermission{perm("traits.address.city", true, false)},
			errors2.SourcePermissionAttributeInvalid, "for a top-level attribute"},
		{"too long", []model.AttributePermission{perm("traits."+strings.Repeat("a", 249), true, false)},
			errors2.SourcePermissionAttributeInvalid, "of at most 255 characters"},
		{"not in the schema", []model.AttributePermission{perm("traits.loyalty_tier", true, false)},
			errors2.SourcePermissionAttributeInvalid,
			"'traits.loyalty_tier' is not in the profile schema of the organization."},
		{"case matters", []model.AttributePermission{perm("traits.Email", true, false)},
			errors2.SourcePermissionAttributeInvalid, "is not in the profile schema"},
		{"duplicate", []model.AttributePermission{perm("traits.city", true, false), perm("traits.email", true,
			false), perm("traits.city", true, true)},
			errors2.SourcePermissionAttributeDuplicate, "'traits.city' is listed more than once."},
		{"write without read", []model.AttributePermission{perm("traits.city", false, true)},
			errors2.SourcePermissionWriteWithoutRead, "'traits.city' has write: true and read: false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.svc.ReplacePermissions(env.ctx, env.org, added.SourceID, tc.permissions)
			clientErr := asClientError(t, err, http.StatusBadRequest, tc.code)
			assert.Contains(t, clientErr.Description, tc.description)

			fetched, err := env.svc.GetPermissions(env.ctx, env.org, added.SourceID)
			require.NoError(t, err)
			assert.Equal(t, before, fetched, "a refused list changes nothing")
		})
	}

	// The longest attribute name that fits passes the form check, and is then checked against the schema.
	_, err = env.svc.ReplacePermissions(env.ctx, env.org, added.SourceID,
		[]model.AttributePermission{perm("traits."+strings.Repeat("a", 248), true, false)})
	clientErr := asClientError(t, err, http.StatusBadRequest, errors2.SourcePermissionAttributeInvalid)
	assert.Contains(t, clientErr.Description, "is not in the profile schema")
}

func TestPermissionsAreCheckedAgainstTheOrgsOwnSchema(t *testing.T) {
	env := newPermissionEnv(t)
	other := env.newOrg(t)
	env.addSchemaAttributes(t, other, "traits.loyalty_tier")
	added := env.add(t, env.org, "Mobile App")

	_, err := env.svc.ReplacePermissions(env.ctx, env.org, added.SourceID,
		[]model.AttributePermission{perm("traits.loyalty_tier", true, false)})
	requireClientError(t, err, http.StatusBadRequest, errors2.SourcePermissionAttributeInvalid)
}

func TestPermissionsOfAnUnknownSource(t *testing.T) {
	env := newPermissionEnv(t)
	added := env.add(t, env.org, "Mobile App")
	other := env.newOrg(t)

	for _, org := range []orgModel.Ref{env.org, other} {
		id := uuid.New().String()
		if org.ID == other.ID {
			id = added.SourceID // the source of another org is unknown in this one
		}
		_, err := env.svc.GetPermissions(env.ctx, org, id)
		requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound)
		_, err = env.svc.ReplacePermissions(env.ctx, org, id, []model.AttributePermission{})
		requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound)
	}

	_, err := env.svc.GetPermissions(env.ctx, env.org, "abc123")
	requireClientError(t, err, http.StatusBadRequest, errors2.SourceIDInvalid)
	_, err = env.svc.ReplacePermissions(env.ctx, env.org, "abc123", nil)
	requireClientError(t, err, http.StatusBadRequest, errors2.SourceIDInvalid)
	_, err = env.svc.Permissions(env.ctx, env.org, "abc123")
	requireClientError(t, err, http.StatusBadRequest, errors2.SourceIDInvalid)

	byAttribute, err := env.svc.Permissions(env.ctx, env.org, uuid.New().String())
	require.NoError(t, err)
	assert.Empty(t, byAttribute, "an unknown source has no permissions")
}

func TestDeletingASourceDeletesItsPermissions(t *testing.T) {
	env := newPermissionEnv(t)
	added := env.add(t, env.org, "Mobile App")
	kept := env.add(t, env.org, "Web App")
	for _, source := range []*model.CreatedSource{added, kept} {
		_, err := env.svc.ReplacePermissions(env.ctx, env.org, source.SourceID,
			[]model.AttributePermission{perm("traits.email", true, true), perm("traits.city", true, false)})
		require.NoError(t, err)
	}

	require.NoError(t, env.svc.DeleteSource(env.ctx, env.org, added.SourceID))

	assert.Zero(t, env.permissionRows(t, added.SourceID), "the permissions are deleted with the source")
	assert.Equal(t, 2, env.permissionRows(t, kept.SourceID))
}

func TestAChildOrganizationCanOnlyReadPermissions(t *testing.T) {
	env := newPermissionEnv(t)
	handle := fmt.Sprintf("child-%d", sourceOrgCounter.Add(1))
	child := orgModel.Ref{ID: setup.TestOrgID(handle), Handle: handle}
	_, err := env.db.Exec(`INSERT INTO organizations (org_id, org_handle, parent_org_id, primary_org_id, status)
		VALUES ($1, $2, $3, $3, 'ACTIVE')`, child.ID, handle, env.org.ID)
	require.NoError(t, err)

	_, err = env.svc.ReplacePermissions(env.ctx, child, uuid.New().String(), []model.AttributePermission{})
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed)

	_, err = env.svc.GetPermissions(env.ctx, child, uuid.New().String())
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound) // a read is allowed, and finds no source
}
