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
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	"github.com/wso2/identity-customer-data-service/internal/organization/suborg"
	schemaStore "github.com/wso2/identity-customer-data-service/internal/profile_schema/store"
	"github.com/wso2/identity-customer-data-service/internal/source/lineage"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/source/store"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

// A source's attribute permissions say what it may read and write through ?source=, per top-level attribute
// of identity_attributes and traits: the granularity of the attribute history. They deny by default: an
// attribute without an entry can be neither read nor written. Write implies read.

// GetPermissions returns the permissions of a source of the org, sorted by attribute. An ID that is not a
// UUID gives a 400, an unknown one a 404. A child organization can read them.
func (s *SourceService) GetPermissions(ctx context.Context, org orgModel.Ref, sourceID string) (
	[]model.AttributePermission, error) {
	source, err := s.GetSource(ctx, org, sourceID)
	if err != nil {
		return nil, err
	}
	permissions, err := store.GetSourcePermissions(ctx, source.SourceID, org.ID)
	if err != nil {
		return nil, err
	}
	sortPermissions(permissions)
	return permissions, nil
}

// ReplacePermissions replaces every permission of a source of the org with the given ones and returns them,
// sorted by attribute. An empty list removes them all. Each attribute must be a top-level attribute of
// identity_attributes or traits in the org's profile schema, listed once, and write needs read; a list that
// fails any check changes nothing. A child organization cannot change permissions.
func (s *SourceService) ReplacePermissions(ctx context.Context, org orgModel.Ref, sourceID string,
	permissions []model.AttributePermission) ([]model.AttributePermission, error) {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return nil, err
	}
	id, err := parseSourceID(sourceID)
	if err != nil {
		return nil, err
	}
	if err := validatePermissions(permissions); err != nil {
		return nil, err
	}
	source, err := store.GetSourceByID(ctx, id, org.ID)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, notFound(org, id)
	}
	if err := requireSchemaAttributes(ctx, org.ID, permissions); err != nil {
		return nil, err
	}

	if err := store.ReplaceSourcePermissions(ctx, source.SourceID, org.ID, permissions); err != nil {
		return nil, err
	}
	stored := append([]model.AttributePermission(nil), permissions...)
	sortPermissions(stored)
	return stored, nil
}

// Permissions returns the permissions of a source of the org by attribute, in one query, for the profile API
// to enforce. An attribute that is not in the map is denied both. It does not check that the source exists:
// an unknown source has no permissions, so it gets an empty map.
func (s *SourceService) Permissions(ctx context.Context, org orgModel.Ref, sourceID string) (
	map[string]model.Permission, error) {
	id, err := parseSourceID(sourceID)
	if err != nil {
		return nil, err
	}
	permissions, err := store.GetSourcePermissions(ctx, id, org.ID)
	if err != nil {
		return nil, err
	}
	byAttribute := make(map[string]model.Permission, len(permissions))
	for _, p := range permissions {
		byAttribute[p.Attribute] = p.Permission
	}
	return byAttribute, nil
}

// validatePermissions runs the checks that need no datasource: the form of each attribute, duplicates, and
// write without read.
func validatePermissions(permissions []model.AttributePermission) error {
	seen := make(map[string]bool, len(permissions))
	for _, p := range permissions {
		if !isPermissionAttribute(p.Attribute) {
			return clientError(errors2.SourcePermissionAttributeInvalid, http.StatusBadRequest,
				fmt.Sprintf("'%s' is not an attribute permissions can cover: use %s.<name> or %s.<name> for a "+
					"top-level attribute, of at most %d characters.", p.Attribute, lineage.IdentityAttributes,
					lineage.Traits, model.MaxAttributePathLength))
		}
		if seen[p.Attribute] {
			return clientError(errors2.SourcePermissionAttributeDuplicate, http.StatusBadRequest,
				fmt.Sprintf("'%s' is listed more than once.", p.Attribute))
		}
		seen[p.Attribute] = true
		if p.Write && !p.Read {
			return clientError(errors2.SourcePermissionWriteWithoutRead, http.StatusBadRequest,
				fmt.Sprintf("'%s' has write: true and read: false; write needs read.", p.Attribute))
		}
	}
	return nil
}

// isPermissionAttribute reports whether the name is identity_attributes.<name> or traits.<name>, where
// <name> is a top-level attribute, the same rule as the attribute history.
func isPermissionAttribute(attribute string) bool {
	if utf8.RuneCountInString(attribute) > model.MaxAttributePathLength {
		return false
	}
	group, name, ok := strings.Cut(attribute, ".")
	if !ok || name == "" || strings.Contains(name, ".") {
		return false
	}
	return group == lineage.IdentityAttributes || group == lineage.Traits
}

// requireSchemaAttributes checks that every attribute is in the org's profile schema, which stores each
// attribute under its full name, such as traits.email. It reads the schema once.
func requireSchemaAttributes(ctx context.Context, orgID string, permissions []model.AttributePermission) error {
	if len(permissions) == 0 {
		return nil
	}
	schema, err := schemaStore.GetProfileSchemaAttributesForOrg(ctx, orgID)
	if err != nil {
		return err
	}
	inSchema := make(map[string]bool, len(schema))
	for _, attribute := range schema {
		inSchema[attribute.AttributeName] = true
	}
	for _, p := range permissions {
		if !inSchema[p.Attribute] {
			return clientError(errors2.SourcePermissionAttributeInvalid, http.StatusBadRequest,
				fmt.Sprintf("'%s' is not in the profile schema of the organization.", p.Attribute))
		}
	}
	return nil
}

// sortPermissions sorts by attribute, byte by byte, so the order does not depend on the datasource's collation.
func sortPermissions(permissions []model.AttributePermission) {
	sort.Slice(permissions, func(i, j int) bool { return permissions[i].Attribute < permissions[j].Attribute })
}
