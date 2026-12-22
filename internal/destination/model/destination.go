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

// Package model defines the destinations of an organization, the systems CDS sends profile data to, and their
// API requests and responses.
package model

import (
	"time"

	sourcemodel "github.com/wso2/identity-customer-data-service/internal/source/model"
)

// Optional is a field of a request body that tells apart a field left out, sent as null, and sent with a value.
// It is the Sources type, shared while the Sources pull request is open; it moves to a shared package later.
type Optional[T any] = sourcemodel.Optional[T]

// DestinationType is the kind of a destination, fixed when the destination is created.
type DestinationType string

// The destination types the API accepts.
const (
	// TypeWebhook is an HTTPS endpoint of the organization's own app or service.
	TypeWebhook DestinationType = "WEBHOOK"
	// TypeMIIntegrator is an integration in Devant, the MI cloud component or an on-premises Micro Integrator.
	TypeMIIntegrator DestinationType = "MI_INTEGRATOR"
)

// Valid reports whether t is one of the destination types. The comparison is exact, so "webhook" is not valid.
func (t DestinationType) Valid() bool {
	return t == TypeWebhook || t == TypeMIIntegrator
}

// Deployment is where the integration of an MI_INTEGRATOR destination runs.
type Deployment string

// The deployments the API accepts.
const (
	DeploymentDevant  Deployment = "DEVANT"
	DeploymentMICloud Deployment = "MI_CLOUD"
	DeploymentOnPrem  Deployment = "ON_PREM"
)

// Valid reports whether d is one of the deployments, compared exactly.
func (d Deployment) Valid() bool {
	switch d {
	case DeploymentDevant, DeploymentMICloud, DeploymentOnPrem:
		return true
	default:
		return false
	}
}

// AuthType is how CDS authenticates to a destination.
type AuthType string

// The auth types the API accepts. Which of them a destination may use depends on its type (and, for
// MI_INTEGRATOR, its deployment); the service checks that.
const (
	// AuthNone sends no credentials.
	AuthNone AuthType = "NONE"
	// AuthAPIKey sends an API key in a header. Its secret is the key.
	AuthAPIKey AuthType = "API_KEY"
	// AuthBearer sends a fixed token as Authorization: Bearer. Its secret is the token.
	AuthBearer AuthType = "BEARER"
	// AuthBasic sends HTTP basic authentication. Its secret is the password.
	AuthBasic AuthType = "BASIC"
	// AuthOAuth2ClientCredentials fetches a token with the client credentials grant. Its secret is the client
	// secret.
	AuthOAuth2ClientCredentials AuthType = "OAUTH2_CLIENT_CREDENTIALS" //nolint:gosec // an enum value, not a credential
)

// Valid reports whether a is one of the auth types, compared exactly.
func (a AuthType) Valid() bool {
	switch a {
	case AuthNone, AuthAPIKey, AuthBearer, AuthBasic, AuthOAuth2ClientCredentials:
		return true
	default:
		return false
	}
}

// The limits of the contract. Lengths are counted in characters, not bytes.
const (
	// NameMaxLength is the longest name, after trimming.
	NameMaxLength = 255
	// DescriptionMaxLength is the longest description, after trimming.
	DescriptionMaxLength = 1024
	// URLMaxLength is the longest icon_url, endpoint url and token_url.
	URLMaxLength = 2048
	// MaxHeaders is the most extra headers a WEBHOOK endpoint has.
	MaxHeaders = 20
	// TimeoutMinMS, TimeoutMaxMS and TimeoutDefaultMS bound a WEBHOOK endpoint's timeout_ms.
	TimeoutMinMS     = 1000
	TimeoutMaxMS     = 30000
	TimeoutDefaultMS = 10000
	// AuthFieldMaxLength is the longest auth header name, username and client_id.
	AuthFieldMaxLength = 255
	// SecretMaxLength is the longest API key value, bearer token and client secret.
	SecretMaxLength = 4096
	// PasswordMaxLength is the longest basic auth password.
	PasswordMaxLength = 1024
	// ScopeMaxLength is the longest OAuth2 scope string.
	ScopeMaxLength = 1024
)

// The header an API key is sent in when auth.header is left out, per destination type.
const (
	DefaultAPIKeyHeaderWebhook = "X-API-Key" //nolint:gosec // a header name, not a credential
	DefaultAPIKeyHeaderMI      = "api-key"
)

// StoredEndpoint is the part of an endpoint that is not secret, as CDS stores it: JSON in the endpoint column.
// A WEBHOOK has url, headers and timeout_ms; an MI_INTEGRATOR has url and deployment.
type StoredEndpoint struct {
	URL        string            `json:"url"`
	Headers    map[string]string `json:"headers,omitempty"`
	TimeoutMS  int               `json:"timeout_ms,omitempty"`
	Deployment Deployment        `json:"deployment,omitempty"`
}

// StoredAuthConfig is the part of an auth that is not secret, as CDS stores it: JSON in the auth_config column.
// Each auth type uses only its own fields; NONE and BEARER use none, and store NULL.
type StoredAuthConfig struct {
	Header   string `json:"header,omitempty"`
	Username string `json:"username,omitempty"`
	TokenURL string `json:"token_url,omitempty"`
	ClientID string `json:"client_id,omitempty"`
	Scope    string `json:"scope,omitempty"`
}

// DestinationRecord is a destination as CDS stores it, one row of the destinations table. It is never written to
// a response: the handlers build the response types from it, and those have no field for the secret.
type DestinationRecord struct {
	DestinationID string
	OrgID         string
	Name          string
	Type          DestinationType
	Description   string
	// IconURL is empty when the destination has no icon.
	IconURL    string
	Enabled    bool
	Endpoint   StoredEndpoint
	AuthType   AuthType
	AuthConfig StoredAuthConfig
	// AuthSecret is the sealed secret of the auth type, empty for NONE. AuthSecretKeyID names the key it was
	// sealed under.
	AuthSecret      string
	AuthSecretKeyID string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}
