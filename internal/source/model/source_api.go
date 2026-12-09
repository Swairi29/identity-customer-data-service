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

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The request and response bodies of the Sources API. The stored row and the type constants are in source.go.

// SourceRequest is the body of POST /sources. The handler decodes it with unknown fields rejected, as the
// contract's additionalProperties: false asks. A required field that is missing arrives as an empty value and is
// refused by the validation. The optional fields are Optional so that null, which the contract does not allow on
// POST, can be told apart from leaving the field out.
type SourceRequest struct {
	Name        string                       `json:"name"`
	Type        SourceType                   `json:"type"`
	Description string                       `json:"description"`
	IconURL     Optional[string]             `json:"icon_url,omitempty"`
	Permissions Optional[[]SourcePermission] `json:"permissions,omitempty"`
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

// SortPermissions sorts a permission list by attribute, comparing bytes, so a list is in the same order on every
// database and in every response.
func SortPermissions(permissions []SourcePermission) {
	slices.SortFunc(permissions, func(a, b SourcePermission) int {
		return strings.Compare(a.Attribute, b.Attribute)
	})
}

// MissingPermissionField is the error of a permission entry that leaves out attribute, read or write, or sends one
// as null. The contract makes all three required, and a bool left out would otherwise read as false.
type MissingPermissionField struct {
	Field string
}

func (e *MissingPermissionField) Error() string {
	return fmt.Sprintf("Each permission must have attribute, read and write; '%s' is missing.", e.Field)
}

// UnmarshalJSON reads a permission entry and refuses one that is missing a field. It refuses an unknown field
// itself, because the DisallowUnknownFields of the decoder of the whole body does not reach a type with its own
// UnmarshalJSON.
func (p *SourcePermission) UnmarshalJSON(data []byte) error {
	var fields struct {
		Attribute *string `json:"attribute"`
		Read      *bool   `json:"read"`
		Write     *bool   `json:"write"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fields); err != nil {
		return err
	}
	switch {
	case fields.Attribute == nil:
		return &MissingPermissionField{Field: "attribute"}
	case fields.Read == nil:
		return &MissingPermissionField{Field: "read"}
	case fields.Write == nil:
		return &MissingPermissionField{Field: "write"}
	}
	*p = SourcePermission{Attribute: *fields.Attribute, Read: *fields.Read, Write: *fields.Write}
	return nil
}

// SourcePermissionList is the body and the response of /sources/{sourceId}/permissions.
type SourcePermissionList struct {
	Permissions []SourcePermission `json:"permissions"`
}

// Source is an item of GET /sources. icon_url is left out when the source has none.
type Source struct {
	SourceID    string     `json:"source_id"`
	Name        string     `json:"name"`
	Type        SourceType `json:"type"`
	Description string     `json:"description"`
	IconURL     string     `json:"icon_url,omitempty"`
}

// SourceDetails is the response of GET /sources/{sourceId}. It has no source_id, because the path names the
// source already. Permissions is always written: the service sets an empty list, not nil, so a source without
// permissions shows "permissions": [] rather than null.
type SourceDetails struct {
	Name        string             `json:"name"`
	Type        SourceType         `json:"type"`
	Description string             `json:"description"`
	IconURL     string             `json:"icon_url,omitempty"`
	Permissions []SourcePermission `json:"permissions"`
	// CreatedAt and UpdatedAt are in UTC, so they are written in RFC 3339 with a Z.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SourceCreated is the response of POST /sources: the details with the source_id and the first API key, which
// is the only response that carries its key_value. SourceDetails is embedded, so its fields are written at the
// top level, as the contract's allOf asks.
type SourceCreated struct {
	SourceID string `json:"source_id"`
	SourceDetails
	APIKeys []SourceAPIKeyEntry `json:"api_keys"`
}

// SourceUpdated is the response of PATCH /sources/{sourceId}: the details with the source_id.
type SourceUpdated struct {
	SourceID string `json:"source_id"`
	SourceDetails
}

// SourceAPIKeyEntry is one API key of a source. When the key was created is kept for CDS's own use and is not
// part of the response.
type SourceAPIKeyEntry struct {
	KeyID string `json:"key_id"`
	// Latest is true for the most recently created key of the source.
	Latest bool `json:"latest"`
	// KeyValue is set only on the key the response just created, and left out everywhere else.
	KeyValue string `json:"key_value,omitempty"`
}

// SourceAPIKeyList is the response of POST and GET /sources/rotate-key, the latest key first.
type SourceAPIKeyList struct {
	APIKeys []SourceAPIKeyEntry `json:"api_keys"`
}
