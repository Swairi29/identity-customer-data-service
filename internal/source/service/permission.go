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

// permissionChanges is a checked permission list: the entries to store, and the IDs of the schema attributes sent
// with read: false and write: false on a patch. A list that replaces the stored one stores only the grants,
// because an all-false entry is not stored; a patch also removes the permissions on the attributes in removes.
type permissionChanges struct {
	grants  []store.PermissionRecord
	removes []string
}

// listMode says what a permission list does to the stored one.
type listMode int

const (
	// replaceList is a list that replaces the stored one: POST and PATCH /sources, PUT /sources/{id}/permissions.
	replaceList listMode = iota
	// patchList is a list that changes only the attributes sent: PATCH /sources/{id}/permissions.
	patchList
)

// resolvePermissions checks every entry of a permission list against the contract and the profile schema of the
// organization, and returns what to store with the ID of each schema attribute. The first entry that breaks a
// rule is a 400 that names its attribute.
func resolvePermissions(ctx context.Context, orgID string, permissions []model.SourcePermission,
	mode listMode) (permissionChanges, error) {
	var changes permissionChanges
	schema := &orgSchema{orgID: orgID}
	seen := make(map[string]bool, len(permissions))
	for _, p := range permissions {
		if !model.ValidAttributePath(p.Attribute) {
			return permissionChanges{}, invalidPermission(fmt.Sprintf("The attribute '%s' must be "+
				"identity_attributes.<name>, traits.<name> or application_data.<application_identifier>.<name>, "+
				"of at most 255 characters.", p.Attribute))
		}
		if seen[p.Attribute] {
			return permissionChanges{}, invalidPermission(
				fmt.Sprintf("The attribute '%s' is listed more than once.", p.Attribute))
		}
		seen[p.Attribute] = true

		grantsNothing := !p.Read && !p.Write
		scope, name, app := splitAttributePath(p.Attribute)
		attribute, err := schema.find(ctx, name, app)
		if err != nil {
			return permissionChanges{}, err
		}
		// On a patch, an all-false entry removes the attribute's permission. An attribute no longer in the schema
		// has none left to remove: its delete removed its permissions.
		if grantsNothing && mode == patchList {
			if attribute != nil {
				changes.removes = append(changes.removes, attribute.AttributeID)
			}
			continue
		}
		if attribute == nil {
			return permissionChanges{}, invalidPermission(fmt.Sprintf(
				"The attribute '%s' is not in the profile schema of the organization.", p.Attribute))
		}
		if grantsNothing {
			continue // in a list that replaces the stored one, an all-false entry is checked but not stored
		}
		if err := checkGrant(p, scope, attribute.Mutability); err != nil {
			return permissionChanges{}, err
		}
		changes.grants = append(changes.grants, store.PermissionRecord{
			Attribute:   p.Attribute,
			AttributeID: attribute.AttributeID,
			Read:        p.Read,
			Write:       p.Write,
		})
	}
	return changes, nil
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

// checkGrant applies the contract's read and write rules to an entry that grants something. A writeOnly attribute
// cannot be read back, so it takes write without read; every other attribute needs read for write. Identity
// attributes and readOnly attributes cannot be written.
func checkGrant(p model.SourcePermission, scope, mutability string) error {
	switch {
	case mutability == constants.MutabilityWriteOnly && p.Read:
		return invalidPermission(fmt.Sprintf(
			"The attribute '%s' is writeOnly, so it cannot be read; send read: false.", p.Attribute))
	case p.Write && scope == constants.IdentityAttributes:
		return invalidPermission(fmt.Sprintf(
			"The attribute '%s' is an identity attribute, so it cannot be written.", p.Attribute))
	case p.Write && mutability == constants.MutabilityReadOnly:
		return invalidPermission(fmt.Sprintf("The attribute '%s' is readOnly, so it cannot be written.",
			p.Attribute))
	case p.Write && !p.Read && mutability != constants.MutabilityWriteOnly:
		return invalidPermission(fmt.Sprintf("The attribute '%s' needs read: true to get write: true.",
			p.Attribute))
	}
	return nil
}

// invalidPermission is the 400 of a permission entry that breaks a rule. The description names the attribute.
func invalidPermission(description string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.InvalidSourcePermission.Code,
		Message:     errors2.InvalidSourcePermission.Message,
		Description: description,
	}, http.StatusBadRequest)
}
