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

// SourceRequest is the body of POST /sources. The handler decodes it with unknown fields rejected, as the
// contract's additionalProperties: false asks. A required field that is missing arrives as an empty value and is
// refused by the validation.
type SourceRequest struct {
	Name        string             `json:"name"`
	Type        SourceType         `json:"type"`
	Description string             `json:"description"`
	IconURL     string             `json:"icon_url,omitempty"`
	Permissions []SourcePermission `json:"permissions,omitempty"`
}

// SourcePatch is the body of PATCH /sources/{sourceId}. Only the fields sent change. source_id, type, created_at
// and updated_at are not fields of it, so sending one fails as an unknown field.
type SourcePatch struct {
	Name        Optional[string] `json:"name"`
	Description Optional[string] `json:"description"`
	// IconURL sent as null removes the icon.
	IconURL Optional[string] `json:"icon_url"`
	// Permissions replaces the whole list; an empty list removes every permission.
	Permissions Optional[[]SourcePermission] `json:"permissions"`
}

// IsEmpty reports whether the body sent no field, which the contract refuses (minProperties: 1).
func (p SourcePatch) IsEmpty() bool {
	return !p.Name.Set && !p.Description.Set && !p.IconURL.Set && !p.Permissions.Set
}

// SourcePermission is what a source may do with one top-level attribute of the profile schema. It is used in
// requests and responses.
type SourcePermission struct {
	// Attribute is the full path, such as traits.loyalty_tier or application_data.mobile_app.theme.
	Attribute string `json:"attribute"`
	Read      bool   `json:"read"`
	Write     bool   `json:"write"`
}

// SourcePermissionList is the body and the response of /sources/{sourceId}/permissions.
type SourcePermissionList struct {
	Permissions []SourcePermission `json:"permissions"`
}
