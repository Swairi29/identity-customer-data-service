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

package model

import "fmt"

// MaxAttributePathLength is the maxLength of SourceAttributePermission.attribute and the size of
// source_attribute_permissions.attribute_path. Change them together.
const MaxAttributePathLength = 255

// Permission is what a source may do with one attribute. Write implies Read. An attribute without a
// Permission is denied both.
type Permission struct {
	Read  bool
	Write bool
}

// AttributePermission is the Permission of a source for one attribute, such as traits.email.
type AttributePermission struct {
	Attribute string
	Permission
}

// SourcePermissionsRequest is the body of PUT /sources/{sourceId}/permissions. Its fields are pointers, so a
// missing or null field can be told apart from false or an empty list.
type SourcePermissionsRequest struct {
	Attributes *[]AttributePermissionRequest `json:"attributes"`
}

// AttributePermissionRequest is one entry of a SourcePermissionsRequest.
type AttributePermissionRequest struct {
	Attribute *string `json:"attribute"`
	Read      *bool   `json:"read"`
	Write     *bool   `json:"write"`
}

// ToPermissions returns the permissions of the request, or a description of the first field that is missing
// or null. The values themselves are checked by the service.
func (r SourcePermissionsRequest) ToPermissions() ([]AttributePermission, string) {
	if r.Attributes == nil {
		return nil, "'attributes' is required; send [] to remove every permission."
	}
	permissions := make([]AttributePermission, 0, len(*r.Attributes))
	for i, entry := range *r.Attributes {
		for _, field := range []struct {
			name    string
			missing bool
		}{{"attribute", entry.Attribute == nil}, {"read", entry.Read == nil}, {"write", entry.Write == nil}} {
			if field.missing {
				return nil, fmt.Sprintf("Entry %d of 'attributes' has no '%s'.", i, field.name)
			}
		}
		permissions = append(permissions, AttributePermission{
			Attribute:  *entry.Attribute,
			Permission: Permission{Read: *entry.Read, Write: *entry.Write},
		})
	}
	return permissions, ""
}

// SourcePermissionsResponse is the response of GET and PUT /sources/{sourceId}/permissions.
type SourcePermissionsResponse struct {
	// Attributes is never nil, so a source without permissions gets [] rather than null.
	Attributes []AttributePermissionResponse `json:"attributes"`
}

// AttributePermissionResponse is one entry of a SourcePermissionsResponse.
type AttributePermissionResponse struct {
	Attribute string `json:"attribute"`
	Read      bool   `json:"read"`
	Write     bool   `json:"write"`
}

// ToPermissionsResponse converts permissions to their API representation, in the order given.
func ToPermissionsResponse(permissions []AttributePermission) SourcePermissionsResponse {
	response := SourcePermissionsResponse{Attributes: make([]AttributePermissionResponse, 0, len(permissions))}
	for _, p := range permissions {
		response.Attributes = append(response.Attributes, AttributePermissionResponse{
			Attribute: p.Attribute, Read: p.Read, Write: p.Write,
		})
	}
	return response
}
