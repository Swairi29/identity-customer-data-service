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
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wso2/identity-customer-data-service/internal/destination/model"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

// The checks of the Destinations contract. Two codes tell apart two kinds of mistake:
//
//   - invalidRequest (400, CDS-18101): a field that is allowed here has a wrong value: a format, a length, a range,
//     an enum value, or null.
//   - invalidEndpoint (400, CDS-18105): the endpoint or its auth does not fit the destination's type: a field of
//     another type or auth type, a missing field the shape requires, or an auth type the type does not allow.
//
// Every description names the field.

// invalidRequest is the 400 of a field that breaks a field rule.
func invalidRequest(description string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.InvalidDestinationRequest.Code,
		Message:     errors2.InvalidDestinationRequest.Message,
		Description: description,
	}, http.StatusBadRequest)
}

// invalidEndpoint is the 400 of an endpoint or auth whose shape does not fit the destination's type.
func invalidEndpoint(description string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.InvalidDestinationEndpoint.Code,
		Message:     errors2.InvalidDestinationEndpoint.Message,
		Description: description,
	}, http.StatusBadRequest)
}

// trimLength trims the spaces around s and reports whether what remains is 1 to maxLength characters long. It
// counts characters, not bytes, and returns the trimmed value, which is the one to store.
func trimLength(s string, maxLength int) (string, bool) {
	trimmed := strings.TrimSpace(s)
	length := utf8.RuneCountInString(trimmed)
	return trimmed, length >= 1 && length <= maxLength
}

// validHTTPSURL reports whether s is an absolute https URL of at most model.URLMaxLength characters.
func validHTTPSURL(s string) bool {
	if s == "" || utf8.RuneCountInString(s) > model.URLMaxLength {
		return false
	}
	parsed, err := url.Parse(s)
	if err != nil {
		return false
	}
	// url.Parse lowercases the scheme, so HTTPS:// is accepted as https, as URL schemes are case-insensitive.
	return parsed.Scheme == "https" && parsed.Host != ""
}

// The descriptions of the 400s that POST and PATCH share, so both name a field the same way.
const (
	nameRule        = "The name must be 1 to 255 characters long, not counting spaces around it."
	descriptionRule = "The description must be 1 to 1024 characters long, not counting spaces around it."
	iconURLRule     = "The icon_url must be an absolute https URL of at most 2048 characters."
	urlRule         = "The endpoint.url must be an absolute https URL of at most 2048 characters."
	timeoutRule     = "The endpoint.timeout_ms must be a whole number from 1000 to 30000."
	deploymentRule  = "The endpoint.deployment must be DEVANT, MI_CLOUD or ON_PREM."
	authTypeRule    = "The endpoint.auth type must be NONE, API_KEY, BEARER, BASIC or OAUTH2_CLIENT_CREDENTIALS."
	permissionsNull = "The permissions must be a list, not null."
)

// validateDestinationRequest checks the body of POST /destinations and returns the destination to store, with the
// name and the description trimmed and the defaults filled in, and the plaintext secret of its auth, "" for NONE.
// The caller seals the secret and sets the IDs and times.
func validateDestinationRequest(req model.DestinationRequest) (model.DestinationRecord, string, error) {
	name, ok := trimLength(req.Name, model.NameMaxLength)
	if !ok {
		return model.DestinationRecord{}, "", invalidRequest(nameRule)
	}
	if !req.Type.Valid() {
		return model.DestinationRecord{}, "", invalidRequest("The type must be WEBHOOK or MI_INTEGRATOR.")
	}
	description, ok := trimLength(req.Description, model.DescriptionMaxLength)
	if !ok {
		return model.DestinationRecord{}, "", invalidRequest(descriptionRule)
	}

	iconURL := ""
	if req.IconURL.Set {
		if req.IconURL.Null || !validHTTPSURL(req.IconURL.Value) {
			return model.DestinationRecord{}, "", invalidRequest(iconURLRule)
		}
		iconURL = req.IconURL.Value
	}

	enabled := true
	if req.Enabled.Set {
		if req.Enabled.Null {
			return model.DestinationRecord{}, "", invalidRequest("The enabled field must be true or false, not null.")
		}
		enabled = req.Enabled.Value
	}

	if !req.Endpoint.Set || req.Endpoint.Null {
		return model.DestinationRecord{}, "", invalidRequest("The endpoint is required.")
	}
	endpoint, err := validateEndpoint(req.Type, req.Endpoint.Value, false)
	if err != nil {
		return model.DestinationRecord{}, "", err
	}

	if req.Permissions.Set && req.Permissions.Null {
		return model.DestinationRecord{}, "", invalidRequest(permissionsNull)
	}

	return model.DestinationRecord{
		Name:        name,
		Type:        req.Type,
		Description: description,
		IconURL:     iconURL,
		Enabled:     enabled,
		Endpoint:    endpoint.stored,
		AuthType:    endpoint.authType,
		AuthConfig:  endpoint.authConfig,
	}, endpoint.secret, nil
}

// destinationChanges holds the top-level fields of a PATCH that passed validatePatch. A nil field is not changed.
type destinationChanges struct {
	Name        *string
	Description *string
	// IconURL is "" when the patch removes the icon.
	IconURL  *string
	Enabled  *bool
	Endpoint *model.EndpointRequest
}

// validatePatch checks the top-level fields of the body of PATCH /destinations/{destinationId}, with the name and
// the description trimmed. It runs before the destination is looked up. The endpoint is checked only for null and
// {} here: its other rules need the stored destination, so mergeEndpoint checks them after the lock.
func validatePatch(patch model.DestinationPatch) (destinationChanges, error) {
	var changes destinationChanges
	// "{}" decodes without an error, so the contract's minProperties: 1 is checked here.
	if patch.IsEmpty() {
		return changes, invalidRequest("The body must change at least one field.")
	}

	if patch.Name.Set {
		if patch.Name.Null {
			return changes, invalidRequest("The name cannot be null.")
		}
		name, ok := trimLength(patch.Name.Value, model.NameMaxLength)
		if !ok {
			return changes, invalidRequest(nameRule)
		}
		changes.Name = &name
	}

	if patch.Description.Set {
		if patch.Description.Null {
			return changes, invalidRequest("The description cannot be null.")
		}
		description, ok := trimLength(patch.Description.Value, model.DescriptionMaxLength)
		if !ok {
			return changes, invalidRequest(descriptionRule)
		}
		changes.Description = &description
	}

	if patch.IconURL.Set {
		iconURL := "" // null removes the icon
		if !patch.IconURL.Null {
			if !validHTTPSURL(patch.IconURL.Value) {
				return changes, invalidRequest(iconURLRule)
			}
			iconURL = patch.IconURL.Value
		}
		changes.IconURL = &iconURL
	}

	if patch.Enabled.Set {
		if patch.Enabled.Null {
			return changes, invalidRequest("The enabled field must be true or false, not null.")
		}
		changes.Enabled = &patch.Enabled.Value
	}

	if patch.Endpoint.Set {
		if patch.Endpoint.Null {
			return changes, invalidRequest("The endpoint must be an object, not null.")
		}
		if patch.Endpoint.Value.IsEmpty() {
			return changes, invalidRequest("The endpoint must change at least one field.")
		}
		changes.Endpoint = &patch.Endpoint.Value
	}

	if patch.Permissions.Set && patch.Permissions.Null {
		return changes, invalidRequest(permissionsNull)
	}
	return changes, nil
}

// secretAction says what a PATCH of the endpoint does to the stored sealed secret.
type secretAction int

const (
	// secretKeep leaves the stored secret as it is.
	secretKeep secretAction = iota
	// secretReplace stores the secret of the patch, sealed.
	secretReplace
	// secretClear removes the stored secret: the new auth type has none.
	secretClear
)

// mergeEndpoint lays the endpoint fields of a PATCH over the stored endpoint of d, checks the result as POST
// checks an endpoint, and says what happens to the stored secret. Each field sent replaces the stored one; headers
// replaces the whole map. auth left out keeps the stored auth and its secret. auth sent replaces the stored auth as
// it is sent; with the stored auth type it may leave out the secret, which is then kept; with another auth type it
// must carry its secret, as on POST.
func mergeEndpoint(d model.DestinationRecord, patch model.EndpointRequest) (checkedEndpoint, secretAction, error) {
	merged := storedEndpointRequest(d)
	if patch.URL.Set {
		merged.URL = patch.URL
	}
	if patch.Headers.Set {
		merged.Headers = patch.Headers
	}
	if patch.TimeoutMS.Set {
		merged.TimeoutMS = patch.TimeoutMS
	}
	if patch.Deployment.Set {
		merged.Deployment = patch.Deployment
	}
	keepSecret := true
	if patch.Auth.Set {
		merged.Auth = patch.Auth
		keepSecret = !patch.Auth.Null && patch.Auth.Value.Type == d.AuthType
	}

	checked, err := validateEndpoint(d.Type, merged, keepSecret)
	if err != nil {
		return checked, secretKeep, err
	}
	switch {
	case checked.secret != "":
		return checked, secretReplace, nil
	case keepSecret:
		return checked, secretKeep, nil
	default:
		return checked, secretClear, nil
	}
}

// storedEndpointRequest is the stored endpoint of d as a request: every stored field set, with the auth's settings
// that are not secret. The secret itself is not in it; mergeEndpoint keeps it apart.
func storedEndpointRequest(d model.DestinationRecord) model.EndpointRequest {
	set := func(v string) model.Optional[string] { return model.Optional[string]{Set: v != "", Value: v} }
	e := model.EndpointRequest{
		URL: model.Optional[string]{Set: true, Value: d.Endpoint.URL},
		Auth: model.Optional[model.AuthRequest]{Set: true, Value: model.AuthRequest{
			Type:     d.AuthType,
			Header:   set(d.AuthConfig.Header),
			Username: set(d.AuthConfig.Username),
			TokenURL: set(d.AuthConfig.TokenURL),
			ClientID: set(d.AuthConfig.ClientID),
			Scope:    set(d.AuthConfig.Scope),
		}},
	}
	if len(d.Endpoint.Headers) > 0 {
		e.Headers = model.Optional[map[string]string]{Set: true, Value: d.Endpoint.Headers}
	}
	if d.Type == model.TypeWebhook {
		e.TimeoutMS = model.Optional[int]{Set: true, Value: d.Endpoint.TimeoutMS}
	} else {
		e.Deployment = model.Optional[model.Deployment]{Set: true, Value: d.Endpoint.Deployment}
	}
	return e
}

// checkedEndpoint is an endpoint that passed validateEndpoint: what is stored, and the plaintext secret.
type checkedEndpoint struct {
	stored     model.StoredEndpoint
	authType   model.AuthType
	authConfig model.StoredAuthConfig
	secret     string
}

// validateEndpoint checks the endpoint of a destination of type t and fills in its defaults: timeout_ms 10000 for a
// WEBHOOK, auth NONE when it is left out, and the API key header of the type. keepSecret lets the secret of the
// auth be left out, for a PATCH that keeps the stored one; the secret returned is then "".
func validateEndpoint(t model.DestinationType, e model.EndpointRequest, keepSecret bool) (checkedEndpoint, error) {
	var checked checkedEndpoint
	// The fields of the other type first: they say the client sent the wrong shape, whatever their values.
	if t == model.TypeWebhook && e.Deployment.Set {
		return checked, invalidEndpoint("The endpoint.deployment is not a field of a WEBHOOK endpoint.")
	}
	if t == model.TypeMIIntegrator && e.Headers.Set {
		return checked, invalidEndpoint("The endpoint.headers is not a field of an MI_INTEGRATOR endpoint.")
	}
	if t == model.TypeMIIntegrator && e.TimeoutMS.Set {
		return checked, invalidEndpoint("The endpoint.timeout_ms is not a field of an MI_INTEGRATOR endpoint.")
	}

	if !e.URL.Set {
		return checked, invalidEndpoint("The endpoint.url is required.")
	}
	if e.URL.Null || !validHTTPSURL(e.URL.Value) {
		return checked, invalidRequest(urlRule)
	}
	checked.stored.URL = e.URL.Value

	if t == model.TypeWebhook {
		checked.stored.TimeoutMS = model.TimeoutDefaultMS
		if e.TimeoutMS.Set {
			if e.TimeoutMS.Null || e.TimeoutMS.Value < model.TimeoutMinMS || e.TimeoutMS.Value > model.TimeoutMaxMS {
				return checked, invalidRequest(timeoutRule)
			}
			checked.stored.TimeoutMS = e.TimeoutMS.Value
		}
	} else {
		if !e.Deployment.Set {
			return checked, invalidEndpoint("The endpoint.deployment is required for an MI_INTEGRATOR endpoint.")
		}
		if e.Deployment.Null || !e.Deployment.Value.Valid() {
			return checked, invalidRequest(deploymentRule)
		}
		checked.stored.Deployment = e.Deployment.Value
	}

	auth := model.AuthRequest{Type: model.AuthNone}
	if e.Auth.Set {
		if e.Auth.Null {
			return checked, invalidRequest("The endpoint.auth must be an object, not null.")
		}
		auth = e.Auth.Value
	}
	var err error
	if checked.authConfig, checked.secret, err = validateAuth(t, checked.stored.Deployment, auth,
		keepSecret); err != nil {
		return checked, err
	}
	checked.authType = auth.Type

	if e.Headers.Set {
		if e.Headers.Null {
			return checked, invalidRequest("The endpoint.headers must be an object, not null.")
		}
		if err := validateHeaders(e.Headers.Value, checked.authConfig.Header); err != nil {
			return checked, err
		}
		// {} stores no headers, so a response leaves the field out.
		if len(e.Headers.Value) > 0 {
			checked.stored.Headers = e.Headers.Value
		}
	}
	return checked, nil
}

// authAllowed reports whether a destination of type t, deployed at d (MI_INTEGRATOR only), may use auth type a.
// NONE is allowed for a WEBHOOK, and for an MI_INTEGRATOR only on premises.
func authAllowed(t model.DestinationType, d model.Deployment, a model.AuthType) bool {
	switch a {
	case model.AuthNone:
		return t == model.TypeWebhook || d == model.DeploymentOnPrem
	case model.AuthAPIKey:
		return true
	case model.AuthBearer, model.AuthBasic:
		return t == model.TypeWebhook
	case model.AuthOAuth2ClientCredentials:
		return t == model.TypeMIIntegrator
	default:
		return false
	}
}

// authField is one field of an auth: the auth type it belongs to, its limits, and where its value goes. A field
// with no set function is the secret of its auth type.
type authField struct {
	name     string
	owner    model.AuthType
	required bool
	// minLength and maxLength are in characters.
	minLength, maxLength int
	isURL                bool
	value                func(model.AuthRequest) model.Optional[string]
	set                  func(*model.StoredAuthConfig, string)
}

// authFields lists every auth field. Each auth type has at most one secret: value, token, password or
// client_secret.
var authFields = []authField{
	{name: "header", owner: model.AuthAPIKey, minLength: 1, maxLength: model.AuthFieldMaxLength,
		value: func(a model.AuthRequest) model.Optional[string] { return a.Header },
		set:   func(c *model.StoredAuthConfig, v string) { c.Header = v }},
	{name: "value", owner: model.AuthAPIKey, required: true, minLength: 1, maxLength: model.SecretMaxLength,
		value: func(a model.AuthRequest) model.Optional[string] { return a.Value }},
	{name: "token", owner: model.AuthBearer, required: true, minLength: 1, maxLength: model.SecretMaxLength,
		value: func(a model.AuthRequest) model.Optional[string] { return a.Token }},
	{name: "username", owner: model.AuthBasic, required: true, minLength: 1, maxLength: model.AuthFieldMaxLength,
		value: func(a model.AuthRequest) model.Optional[string] { return a.Username },
		set:   func(c *model.StoredAuthConfig, v string) { c.Username = v }},
	{name: "password", owner: model.AuthBasic, required: true, minLength: 1, maxLength: model.PasswordMaxLength,
		value: func(a model.AuthRequest) model.Optional[string] { return a.Password }},
	{name: "token_url", owner: model.AuthOAuth2ClientCredentials, required: true, isURL: true,
		value: func(a model.AuthRequest) model.Optional[string] { return a.TokenURL },
		set:   func(c *model.StoredAuthConfig, v string) { c.TokenURL = v }},
	{name: "client_id", owner: model.AuthOAuth2ClientCredentials, required: true, minLength: 1,
		maxLength: model.AuthFieldMaxLength,
		value:     func(a model.AuthRequest) model.Optional[string] { return a.ClientID },
		set:       func(c *model.StoredAuthConfig, v string) { c.ClientID = v }},
	{name: "client_secret", owner: model.AuthOAuth2ClientCredentials, required: true, minLength: 1,
		maxLength: model.SecretMaxLength,
		value:     func(a model.AuthRequest) model.Optional[string] { return a.ClientSecret }},
	{name: "scope", owner: model.AuthOAuth2ClientCredentials, minLength: 0, maxLength: model.ScopeMaxLength,
		value: func(a model.AuthRequest) model.Optional[string] { return a.Scope },
		set:   func(c *model.StoredAuthConfig, v string) { c.Scope = v }},
}

// validateAuth checks the auth of an endpoint of a destination of type t, deployed at d, and returns the settings
// to store and the plaintext secret. An API key left without a header gets the default header of the type.
// keepSecret lets the secret be left out, as validateEndpoint says.
func validateAuth(t model.DestinationType, d model.Deployment, a model.AuthRequest, keepSecret bool) (
	model.StoredAuthConfig, string, error) {
	var config model.StoredAuthConfig
	if a.Type == "" {
		return config, "", invalidEndpoint("The endpoint.auth must have a type.")
	}
	if !a.Type.Valid() {
		return config, "", invalidRequest(authTypeRule)
	}
	if !authAllowed(t, d, a.Type) {
		if a.Type == model.AuthNone && t == model.TypeMIIntegrator {
			return config, "", invalidEndpoint("An MI_INTEGRATOR endpoint needs auth unless its deployment is " +
				"ON_PREM.")
		}
		return config, "", invalidEndpoint(fmt.Sprintf("The endpoint.auth type %s is not allowed for a %s "+
			"destination.", a.Type, t))
	}

	secret := ""
	for _, field := range authFields {
		value := field.value(a)
		if field.owner != a.Type {
			if value.Set {
				return config, "", invalidEndpoint(fmt.Sprintf("The endpoint.auth.%s is not a field of auth type %s.",
					field.name, a.Type))
			}
			continue
		}
		if !value.Set {
			// The secret is the field with no set function.
			if field.required && (field.set != nil || !keepSecret) {
				return config, "", invalidEndpoint(fmt.Sprintf("The endpoint.auth.%s is required for auth type %s.",
					field.name, a.Type))
			}
			continue
		}
		if err := checkAuthValue(field, value); err != nil {
			return config, "", err
		}
		if field.set == nil {
			secret = value.Value
		} else {
			field.set(&config, value.Value)
		}
	}

	if a.Type == model.AuthAPIKey && config.Header == "" {
		config.Header = model.DefaultAPIKeyHeaderWebhook
		if t == model.TypeMIIntegrator {
			config.Header = model.DefaultAPIKeyHeaderMI
		}
	}
	return config, secret, nil
}

// checkAuthValue checks the value of an auth field that was sent: not null, and within the field's limits.
func checkAuthValue(field authField, value model.Optional[string]) error {
	if value.Null {
		return invalidRequest(fmt.Sprintf("The endpoint.auth.%s cannot be null.", field.name))
	}
	if field.isURL {
		if !validHTTPSURL(value.Value) {
			return invalidRequest(fmt.Sprintf("The endpoint.auth.%s must be an absolute https URL of at most "+
				"2048 characters.", field.name))
		}
		return nil
	}
	if length := utf8.RuneCountInString(value.Value); length < field.minLength || length > field.maxLength {
		return invalidRequest(fmt.Sprintf("The endpoint.auth.%s must be %d to %d characters long.", field.name,
			field.minLength, field.maxLength))
	}
	return nil
}

// refusedHeaders are the header names CDS sets itself, in lower case. The API key header of the endpoint's auth is
// refused too.
var refusedHeaders = []string{"authorization", "content-type", "content-length", "host"}

// validateHeaders checks the extra headers of a WEBHOOK endpoint: at most model.MaxHeaders; each name a valid HTTP
// header name, not one CDS sets itself, and not given twice in another case, as header names are case-insensitive;
// each value without a line break, which would start another header. apiKeyHeader is the header of the endpoint's
// API key, "" when its auth is not API_KEY.
func validateHeaders(headers map[string]string, apiKeyHeader string) error {
	if len(headers) > model.MaxHeaders {
		return invalidRequest("The endpoint.headers can have at most 20 headers.")
	}
	// The names are checked in order, so the same body always gets the same description.
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	slices.Sort(names)

	seen := make(map[string]bool, len(names))
	for _, name := range names {
		lower := strings.ToLower(name)
		switch {
		case !validHeaderName(name):
			return invalidRequest(fmt.Sprintf("The endpoint.headers name '%s' is not a valid HTTP header name.",
				name))
		case slices.Contains(refusedHeaders, lower):
			return invalidRequest(fmt.Sprintf("The endpoint.headers cannot set '%s': CDS sets it.", name))
		case apiKeyHeader != "" && lower == strings.ToLower(apiKeyHeader):
			return invalidRequest(fmt.Sprintf("The endpoint.headers cannot set '%s': it carries the API key.", name))
		case seen[lower]:
			return invalidRequest(fmt.Sprintf("The endpoint.headers has '%s' more than once; header names are "+
				"case-insensitive.", name))
		case strings.ContainsAny(headers[name], "\r\n"):
			return invalidRequest(fmt.Sprintf("The endpoint.headers value of '%s' cannot have a line break.", name))
		}
		seen[lower] = true
	}
	return nil
}

// validHeaderName reports whether s is an HTTP header name: one or more token characters (RFC 9110, section 5.6.2).
func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		isToken := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.ContainsRune("!#$%&'*+-.^_`|~", c)
		if !isToken {
			return false
		}
	}
	return true
}
