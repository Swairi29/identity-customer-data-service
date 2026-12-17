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
	"context"
	"fmt"
	"net/http"
	"strings"

	schemaModel "github.com/wso2/identity-customer-data-service/internal/profile_schema/model"
	schemaService "github.com/wso2/identity-customer-data-service/internal/profile_schema/service"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/source/store"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

// permissionChanges is a checked permission change: the permissions to store, and the IDs of the schema
// attributes whose permissions a patch removes. A list that replaces the stored one has only grants.
type permissionChanges struct {
	grants  []store.PermissionRecord
	removes []string
}

// permissionResolver checks permission entries against the contract and the profile schema of an organization.
// It is used for one request: seen holds every attribute checked so far, so an attribute can be sent only once,
// in one list or, on a patch, across add and remove.
type permissionResolver struct {
	schema *orgSchema
	seen   map[string]bool
}

func newPermissionResolver(orgID string) *permissionResolver {
	return &permissionResolver{schema: &orgSchema{orgID: orgID}, seen: map[string]bool{}}
}

// resolvePermissions checks a list that replaces the stored one (POST and PATCH /sources, PUT
// /sources/{id}/permissions) and returns what to store, with the ID of each schema attribute. The first entry
// that breaks a rule is a 400 that names its attribute.
func resolvePermissions(ctx context.Context, orgID string,
	permissions []model.SourcePermission) (permissionChanges, error) {
	r := newPermissionResolver(orgID)
	grants, err := r.grants(ctx, permissions)
	if err != nil {
		return permissionChanges{}, err
	}
	return permissionChanges{grants: grants}, nil
}

// resolvePatch checks the add and remove lists of PATCH /sources/{id}/permissions. An entry of add follows the
// same rules as a list that replaces the stored one. An entry of remove needs only a valid path: an attribute no
// longer in the schema is skipped, because its delete already removed its permissions.
func resolvePatch(ctx context.Context, orgID string, add, remove []model.SourcePermission) (permissionChanges, error) {
	r := newPermissionResolver(orgID)
	grants, err := r.grants(ctx, add)
	if err != nil {
		return permissionChanges{}, err
	}
	changes := permissionChanges{grants: grants}
	for _, p := range remove {
		if err := r.checkPath(p.Attribute); err != nil {
			return permissionChanges{}, err
		}
		_, name, app := splitAttributePath(p.Attribute)
		attribute, err := r.schema.find(ctx, name, app)
		if err != nil {
			return permissionChanges{}, err
		}
		if attribute != nil {
			changes.removes = append(changes.removes, attribute.AttributeID)
		}
	}
	return changes, nil
}

// grants checks entries that give a source write access and returns them with the ID of each schema attribute.
func (r *permissionResolver) grants(ctx context.Context,
	permissions []model.SourcePermission) ([]store.PermissionRecord, error) {
	grants := make([]store.PermissionRecord, 0, len(permissions))
	for _, p := range permissions {
		if err := r.checkPath(p.Attribute); err != nil {
			return nil, err
		}
		scope, name, app := splitAttributePath(p.Attribute)
		if scope == constants.IdentityAttributes {
			return nil, invalidPermission(fmt.Sprintf("The attribute '%s' is an identity attribute, which the "+
				"identity provider manages, so a source cannot write it.", p.Attribute))
		}
		attribute, err := r.schema.find(ctx, name, app)
		if err != nil {
			return nil, err
		}
		if attribute == nil {
			return nil, invalidPermission(fmt.Sprintf(
				"The attribute '%s' is not in the profile schema of the organization.", p.Attribute))
		}
		if attribute.Mutability == constants.MutabilityReadOnly {
			return nil, invalidPermission(fmt.Sprintf("The attribute '%s' is readOnly, so a source cannot write it.",
				p.Attribute))
		}
		grants = append(grants, store.PermissionRecord{Attribute: p.Attribute, AttributeID: attribute.AttributeID})
	}
	return grants, nil
}

// checkPath refuses an attribute path the contract does not allow, and one already checked in this request.
func (r *permissionResolver) checkPath(path string) error {
	if !model.ValidAttributePath(path) {
		return invalidPermission(fmt.Sprintf("The attribute '%s' must be identity_attributes.<name>, "+
			"traits.<name> or application_data.<application_identifier>.<name>, of at most 255 characters.", path))
	}
	if r.seen[path] {
		return invalidPermission(fmt.Sprintf("The attribute '%s' is listed more than once.", path))
	}
	r.seen[path] = true
	return nil
}

// splitAttributePath splits a path that matches attributePath into its scope, the attribute name the schema
// stores and, for application data, the application identifier. The schema stores
// application_data.mobile_app.theme as the name application_data.theme with the application mobile_app.
func splitAttributePath(path string) (scope, name, app string) {
	parts := strings.SplitN(path, ".", 3)
	if parts[0] == constants.ApplicationData {
		return constants.ApplicationData, constants.ApplicationData + "." + parts[2], parts[1]
	}
	return parts[0], path, ""
}

// schemaKey finds an attribute of the profile schema: its name and, for application data, its application. The
// name alone is not enough: two applications can each have an attribute named theme.
type schemaKey struct {
	name, app string
}

// orgSchema is the profile schema an organization sees (its own, inherited and shared attributes), read once per
// request on the first entry that needs it, so a list of N entries costs the reads of one schema, not of N.
type orgSchema struct {
	orgID      string
	attributes map[schemaKey]schemaModel.ProfileSchemaAttribute
}

// find returns the attribute with this name and application, or nil when the organization's schema has none.
func (s *orgSchema) find(ctx context.Context, name, app string) (*schemaModel.ProfileSchemaAttribute, error) {
	if s.attributes == nil {
		attributes, err := schemaService.GetEffectiveProfileSchemaAttributes(ctx, s.orgID)
		if err != nil {
			return nil, err
		}
		s.attributes = make(map[schemaKey]schemaModel.ProfileSchemaAttribute, len(attributes))
		for _, attribute := range attributes {
			key := schemaKey{name: attribute.AttributeName, app: attribute.ApplicationIdentifier}
			if _, seen := s.attributes[key]; !seen { // the organization's own attribute comes first
				s.attributes[key] = attribute
			}
		}
	}
	attribute, ok := s.attributes[schemaKey{name: name, app: app}]
	if !ok {
		return nil, nil
	}
	return &attribute, nil
}

// invalidPermission is the 400 of a permission entry that breaks a rule. The description names the attribute.
func invalidPermission(description string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.InvalidSourcePermission.Code,
		Message:     errors2.InvalidSourcePermission.Message,
		Description: description,
	}, http.StatusBadRequest)
}
