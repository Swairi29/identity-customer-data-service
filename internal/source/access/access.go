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

// Package access enforces the attribute permissions of a source on the profile API. A profile request with
// ?source= carries the source's permissions in its context, next to the source itself (lineage.WithSource),
// so the profile writes under it are checked where their attribute history is computed. Requests without
// ?source=, and the work CDS does itself, such as merges, carry no source and are not checked.
//
// Permissions use CDS attribute names (traits.email), per top-level attribute of identity_attributes and
// traits, and deny by default: an attribute without an entry can be neither read nor written.
package access

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/wso2/identity-customer-data-service/internal/source/lineage"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
)

type permissionsKey struct{}

// WithPermissions returns a context that carries the permissions of the request's source, by attribute. A
// nil map is no permissions: it denies everything.
func WithPermissions(ctx context.Context, permissions map[string]model.Permission) context.Context {
	copied := make(map[string]model.Permission, len(permissions))
	for attribute, permission := range permissions {
		copied[attribute] = permission
	}
	return context.WithValue(ctx, permissionsKey{}, copied)
}

// PermissionsFrom returns the permissions the context carries, and false when it carries none.
func PermissionsFrom(ctx context.Context) (map[string]model.Permission, bool) {
	permissions, ok := ctx.Value(permissionsKey{}).(map[string]model.Permission)
	return permissions, ok
}

// CheckWrite checks that the source of the request may write every attribute the changes add, change or
// remove. A context without a source allows everything. A context with a source but no permissions denies
// everything, so a request that forgot to load them fails closed. The 403 (CDS-18022) lists every refused
// attribute, in the order of the changes.
func CheckWrite(ctx context.Context, changes []lineage.Change) error {
	permissions, ok := PermissionsFrom(ctx)
	if !ok && lineage.SourceFrom(ctx) == nil {
		return nil
	}
	var refused []string
	for _, change := range changes {
		if !permissions[change.Attribute].Write {
			refused = append(refused, change.Attribute)
		}
	}
	if len(refused) == 0 {
		return nil
	}
	sourceID := ""
	if source := lineage.SourceFrom(ctx); source != nil {
		sourceID = source.SourceID
	}
	log.GetLogger().Debug(fmt.Sprintf("Refused a write of source %s to: %s", sourceID, strings.Join(refused, ", ")))
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.SourceWriteNotPermitted.Code,
		Message:     errors2.SourceWriteNotPermitted.Message,
		Description: fmt.Sprintf("The source may not write: %s.", strings.Join(refused, ", ")),
	}, http.StatusForbidden)
}

// Readable returns the attributes of one group (lineage.IdentityAttributes or lineage.Traits) the source may
// read, as a new map; the values are not copied. It returns nil when there are none.
func Readable(permissions map[string]model.Permission, group string, attributes map[string]any) map[string]any {
	var readable map[string]any
	for name, value := range attributes {
		if permissions[group+"."+name].Read {
			if readable == nil {
				readable = make(map[string]any, len(attributes))
			}
			readable[name] = value
		}
	}
	return readable
}
