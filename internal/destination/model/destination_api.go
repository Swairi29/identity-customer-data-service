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
	"slices"
	"time"
)

// The request and response bodies of the Destinations API. The stored row and the type constants are in
// destination.go.

// DestinationRequest is the body of POST /destinations. The handler decodes it with unknown fields rejected, as
// the contract's additionalProperties: false asks. A required string that is missing arrives empty and is refused
// by the validation. Endpoint is Optional so that a missing endpoint and null can both be refused by name.
type DestinationRequest struct {
	Name        string                    `json:"name"`
	Type        DestinationType           `json:"type"`
	Description string                    `json:"description"`
	IconURL     Optional[string]          `json:"icon_url"`
	Enabled     Optional[bool]            `json:"enabled"`
	Endpoint    Optional[EndpointRequest] `json:"endpoint"`
	Permissions Optional[[]string]        `json:"permissions"`
}

// DestinationPatch is the body of PATCH /destinations/{destinationId}. Only the fields sent change.
// destination_id, type, created_at and updated_at are not fields of it, so sending one fails as an unknown field.
type DestinationPatch struct {
	Name        Optional[string] `json:"name"`
	Description Optional[string] `json:"description"`
	// IconURL sent as null removes the icon.
	IconURL Optional[string] `json:"icon_url"`
	Enabled Optional[bool]   `json:"enabled"`
	// Endpoint changes field by field: the fields it leaves out keep their stored values.
	Endpoint Optional[EndpointRequest] `json:"endpoint"`
	// Permissions replaces the whole list; an empty list removes every permission.
	Permissions Optional[[]string] `json:"permissions"`
}

// IsEmpty reports whether the body sent no field, which the contract refuses (minProperties: 1).
func (p DestinationPatch) IsEmpty() bool {
	return !p.Name.Set && !p.Description.Set && !p.IconURL.Set && !p.Enabled.Set && !p.Endpoint.Set &&
		!p.Permissions.Set
}

// EndpointRequest is the endpoint of a POST or PATCH body. It holds the fields of both endpoint shapes, so that a
// field of the other destination type decodes, and the service refuses it with the contract's code for an
// endpoint that does not fit the type (CDS-18105). A field of neither shape is an unknown field (CDS-18101).
type EndpointRequest struct {
	URL Optional[string] `json:"url"`
	// Headers, for WEBHOOK, replaces the whole map on PATCH; {} removes every header.
	Headers Optional[map[string]string] `json:"headers"`
	// TimeoutMS is for WEBHOOK.
	TimeoutMS Optional[int] `json:"timeout_ms"`
	// Deployment is for MI_INTEGRATOR.
	Deployment Optional[Deployment]  `json:"deployment"`
	Auth       Optional[AuthRequest] `json:"auth"`
}

// UnmarshalJSON decodes an endpoint and refuses a field it does not have. The handler's decoder refuses unknown
// fields only in the objects it decodes itself; an object inside an Optional is decoded by Optional with
// json.Unmarshal, which would accept them, so the nested types refuse them here.
func (e *EndpointRequest) UnmarshalJSON(data []byte) error {
	type plain EndpointRequest // the same fields, without this method, so decoding it does not recurse
	var p plain
	if err := decodeStrict(data, &p); err != nil {
		return err
	}
	*e = EndpointRequest(p)
	return nil
}

// IsEmpty reports whether the endpoint sent no field, which the contract refuses on PATCH (minProperties: 1).
func (e EndpointRequest) IsEmpty() bool {
	return !e.URL.Set && !e.Headers.Set && !e.TimeoutMS.Set && !e.Deployment.Set && !e.Auth.Set
}

// AuthRequest is the auth of an endpoint in a POST or PATCH body. It holds the fields of every auth type, for the
// same reason as EndpointRequest: a field of another auth type is refused by the service (CDS-18105). Value,
// Token, Password and ClientSecret are the secrets; they are sealed before they are stored and never returned.
type AuthRequest struct {
	Type         AuthType         `json:"type"`
	Header       Optional[string] `json:"header"`
	Value        Optional[string] `json:"value"`
	Token        Optional[string] `json:"token"`
	Username     Optional[string] `json:"username"`
	Password     Optional[string] `json:"password"`
	TokenURL     Optional[string] `json:"token_url"`
	ClientID     Optional[string] `json:"client_id"`
	ClientSecret Optional[string] `json:"client_secret"`
	Scope        Optional[string] `json:"scope"`
}

// UnmarshalJSON decodes an auth and refuses a field it does not have, as EndpointRequest does.
func (a *AuthRequest) UnmarshalJSON(data []byte) error {
	type plain AuthRequest
	var p plain
	if err := decodeStrict(data, &p); err != nil {
		return err
	}
	*a = AuthRequest(p)
	return nil
}

// decodeStrict decodes one JSON value into v, refusing a field v does not have.
func decodeStrict(data []byte, v any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(v)
}

// Destination is an item of GET /destinations. icon_url is left out when the destination has none.
type Destination struct {
	DestinationID string          `json:"destination_id"`
	Name          string          `json:"name"`
	Type          DestinationType `json:"type"`
	Description   string          `json:"description"`
	IconURL       string          `json:"icon_url,omitempty"`
	Enabled       bool            `json:"enabled"`
}

// EndpointResponse is the endpoint in a response. The fields of the other destination type are empty and left
// out.
type EndpointResponse struct {
	URL        string            `json:"url"`
	Headers    map[string]string `json:"headers,omitempty"`
	TimeoutMS  int               `json:"timeout_ms,omitempty"`
	Deployment Deployment        `json:"deployment,omitempty"`
	Auth       AuthResponse      `json:"auth"`
}

// AuthResponse is the auth in a response. It has no field for a secret, so no response can carry one. header is
// always set for API_KEY: the stored header, or the default the service filled in.
type AuthResponse struct {
	Type     AuthType `json:"type"`
	Header   string   `json:"header,omitempty"`
	Username string   `json:"username,omitempty"`
	TokenURL string   `json:"token_url,omitempty"`
	ClientID string   `json:"client_id,omitempty"`
	Scope    string   `json:"scope,omitempty"`
}

// DestinationDetails is the response of GET /destinations/{destinationId}. It has no destination_id, because the
// path names the destination already. Permissions is always written: the service sets an empty list, not nil, so
// a destination without permissions shows "permissions": [] rather than null.
type DestinationDetails struct {
	Name        string           `json:"name"`
	Type        DestinationType  `json:"type"`
	Description string           `json:"description"`
	IconURL     string           `json:"icon_url,omitempty"`
	Enabled     bool             `json:"enabled"`
	Endpoint    EndpointResponse `json:"endpoint"`
	Permissions []string         `json:"permissions"`
	// CreatedAt and UpdatedAt are in UTC, so they are written in RFC 3339 with a Z.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// DestinationCreated is the response of POST /destinations: the details with the destination_id.
// DestinationDetails is embedded, so its fields are written at the top level, as the contract's allOf asks.
type DestinationCreated struct {
	DestinationID string `json:"destination_id"`
	DestinationDetails
}

// DestinationUpdated is the response of PATCH /destinations/{destinationId}: the details with the destination_id.
type DestinationUpdated struct {
	DestinationID string `json:"destination_id"`
	DestinationDetails
}

// SortPermissions sorts a list of permissions, each the full path of an attribute such as traits.loyalty_tier, by
// comparing bytes, so a list is in the same order on every database and in every response.
func SortPermissions(permissions []string) {
	slices.Sort(permissions)
}

// DestinationPermissionList is the body of PUT and the response of /destinations/{destinationId}/permissions.
type DestinationPermissionList struct {
	Permissions []string `json:"permissions"`
}

// DestinationPermissionPatch is the body of PATCH /destinations/{destinationId}/permissions. Operations is
// Optional so that the service can tell a list left out from one sent as null.
type DestinationPermissionPatch struct {
	Operations Optional[[]DestinationPermissionOperation] `json:"operations"`
}

// The values of DestinationPermissionOperation.Op.
const (
	PermissionOpAdd    = "add"
	PermissionOpRemove = "remove"
)

// DestinationPermissionOperation is one change in a PATCH of the permissions: Op is add or remove, and Value the
// attribute paths it applies to. Value is Optional so that the service can tell it left out from sent as null.
type DestinationPermissionOperation struct {
	Op    string             `json:"op"`
	Value Optional[[]string] `json:"value"`
}

// UnmarshalJSON decodes an operation and refuses a field it does not have, as EndpointRequest does.
func (o *DestinationPermissionOperation) UnmarshalJSON(data []byte) error {
	type plain DestinationPermissionOperation
	var p plain
	if err := decodeStrict(data, &p); err != nil {
		return err
	}
	*o = DestinationPermissionOperation(p)
	return nil
}
