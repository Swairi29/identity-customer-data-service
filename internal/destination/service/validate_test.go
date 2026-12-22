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
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/destination/model"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

// The endpoints of the tests, as JSON. %s is the auth object, or nothing.
const (
	webhookEndpoint = `{"url":"https://hooks.example.com/cds"%s}`
	miEndpoint      = `{"url":"https://mi.example.com/cds","deployment":"%s"%s}`
)

// requestBody is a POST body with the endpoint given as JSON.
func requestBody(destinationType, endpoint string) string {
	return fmt.Sprintf(`{"name":" Loyalty webhook ","type":"%s","description":"Sends loyalty changes",`+
		`"endpoint":%s}`, destinationType, endpoint)
}

// decodeRequest decodes a body as the handler does, so null and missing fields are what a client sends.
func decodeRequest(t *testing.T, body string) model.DestinationRequest {
	t.Helper()
	var req model.DestinationRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req), body)
	return req
}

// codeOf returns the code of a client error, or "" for nil.
func codeOf(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return ""
	}
	var clientErr *errors2.ClientError
	require.True(t, errors.As(err, &clientErr), "want a client error, got %v", err)
	return clientErr.Code
}

var (
	fieldRule = errors2.InvalidDestinationRequest.Code  // 18101
	shapeRule = errors2.InvalidDestinationEndpoint.Code // 18105
)

func TestValidateDestinationRequestDefaults(t *testing.T) {
	record, secret, err := validateDestinationRequest(decodeRequest(t, requestBody("WEBHOOK",
		fmt.Sprintf(webhookEndpoint, `,"auth":{"type":"API_KEY","value":"example-api-key-1"}`))))
	require.NoError(t, err)
	assert.Equal(t, "Loyalty webhook", record.Name, "the name is trimmed")
	assert.True(t, record.Enabled, "enabled defaults to true")
	assert.Equal(t, model.TimeoutDefaultMS, record.Endpoint.TimeoutMS)
	assert.Equal(t, model.AuthAPIKey, record.AuthType)
	assert.Equal(t, model.DefaultAPIKeyHeaderWebhook, record.AuthConfig.Header)
	assert.Equal(t, "example-api-key-1", secret)

	record, secret, err = validateDestinationRequest(decodeRequest(t, requestBody("MI_INTEGRATOR",
		fmt.Sprintf(miEndpoint, "DEVANT", `,"auth":{"type":"API_KEY","value":"k"}`))))
	require.NoError(t, err)
	assert.Equal(t, model.DefaultAPIKeyHeaderMI, record.AuthConfig.Header)
	assert.Zero(t, record.Endpoint.TimeoutMS, "an MI endpoint has no timeout")
	assert.Equal(t, "k", secret)

	record, secret, err = validateDestinationRequest(decodeRequest(t, requestBody("WEBHOOK",
		fmt.Sprintf(webhookEndpoint, ""))))
	require.NoError(t, err)
	assert.Equal(t, model.AuthNone, record.AuthType, "auth left out is NONE")
	assert.Empty(t, secret)
	assert.Equal(t, model.StoredAuthConfig{}, record.AuthConfig)
}

// minimal is the smallest valid POST body, with extra fields added at the top level.
func minimal(extra string) string {
	return `{"name":"n","type":"WEBHOOK","description":"d","endpoint":{"url":"https://a.example"}` + extra + `}`
}

// webhook is a WEBHOOK body with extra endpoint fields; mi is an MI_INTEGRATOR on DEVANT.
func webhook(extra string) string {
	return requestBody("WEBHOOK", `{"url":"https://a.example"`+extra+`}`)
}

func mi(extra string) string {
	return requestBody("MI_INTEGRATOR", `{"url":"https://a.example","deployment":"DEVANT"`+extra+`}`)
}

// oauth2 is an MI_INTEGRATOR with OAuth2 auth and the fields given.
func oauth2(fields string) string {
	return mi(`,"auth":{"type":"OAUTH2_CLIENT_CREDENTIALS",` + fields + `}`)
}

// TestValidateFieldRules has one row per field rule: each gives 400 CDS-18101.
func TestValidateFieldRules(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	withAuth := func(auth string) string { return webhook(`,"auth":` + auth) }
	cases := map[string]string{
		"blank name":        strings.Replace(minimal(""), `"name":"n"`, `"name":"  "`, 1),
		"name too long":     strings.Replace(minimal(""), `"name":"n"`, `"name":"`+long(256)+`"`, 1),
		"unknown type":      strings.Replace(minimal(""), `"WEBHOOK"`, `"webhook"`, 1),
		"no description":    strings.Replace(minimal(""), `"description":"d",`, ``, 1),
		"http icon":         minimal(`,"icon_url":"http://a.example/i.png"`),
		"null icon":         minimal(`,"icon_url":null`),
		"null enabled":      minimal(`,"enabled":null`),
		"no endpoint":       `{"name":"n","type":"WEBHOOK","description":"d"}`,
		"null endpoint":     `{"name":"n","type":"WEBHOOK","description":"d","endpoint":null}`,
		"null permissions":  minimal(`,"permissions":null`),
		"http url":          requestBody("WEBHOOK", `{"url":"http://hooks.example.com"}`),
		"relative url":      requestBody("WEBHOOK", `{"url":"/cds"}`),
		"url too long":      requestBody("WEBHOOK", `{"url":"https://a.example/`+long(2040)+`"}`),
		"timeout too low":   webhook(`,"timeout_ms":999`),
		"timeout too high":  webhook(`,"timeout_ms":30001`),
		"null timeout":      webhook(`,"timeout_ms":null`),
		"null headers":      webhook(`,"headers":null`),
		"bad deployment":    requestBody("MI_INTEGRATOR", `{"url":"https://a.example","deployment":"CLOUD"}`),
		"null auth":         webhook(`,"auth":null`),
		"unknown auth":      withAuth(`{"type":"OAUTH2"}`),
		"null secret":       withAuth(`{"type":"BEARER","token":null}`),
		"empty secret":      withAuth(`{"type":"BEARER","token":""}`),
		"secret too long":   withAuth(`{"type":"BEARER","token":"` + long(4097) + `"}`),
		"password too long": withAuth(`{"type":"BASIC","username":"u","password":"` + long(1025) + `"}`),
		"empty header":      withAuth(`{"type":"API_KEY","header":"","value":"k"}`),
		"http token_url":    oauth2(`"token_url":"http://sts.example","client_id":"c","client_secret":"s"`),
		"scope too long": oauth2(`"token_url":"https://sts.example","client_id":"c","client_secret":"s",` +
			`"scope":"` + long(1025) + `"`),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := validateDestinationRequest(decodeRequest(t, body))
			assert.Equal(t, fieldRule, codeOf(t, err), "%v", err)
		})
	}
}

// TestValidateShapeRules has one row per shape rule: each gives 400 CDS-18105.
func TestValidateShapeRules(t *testing.T) {
	onPrem := func(extra string) string {
		return requestBody("MI_INTEGRATOR", `{"url":"https://a.example","deployment":"ON_PREM"`+extra+`}`)
	}
	cases := map[string]string{
		"deployment on a webhook": webhook(`,"deployment":"ON_PREM"`),
		"headers on an MI":        onPrem(`,"headers":{}`),
		"timeout on an MI":        onPrem(`,"timeout_ms":5000`),
		"no url":                  requestBody("WEBHOOK", `{"timeout_ms":5000}`),
		"no deployment":           requestBody("MI_INTEGRATOR", `{"url":"https://a.example","auth":{"type":"NONE"}}`),
		"auth without a type":     webhook(`,"auth":{"token":"t"}`),
		"field of another auth":   webhook(`,"auth":{"type":"API_KEY","value":"k","token":"t"}`),
		"missing secret":          webhook(`,"auth":{"type":"API_KEY"}`),
		"missing username":        webhook(`,"auth":{"type":"BASIC","password":"p"}`),
		"field of NONE":           webhook(`,"auth":{"type":"NONE","header":"X-Key"}`),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := validateDestinationRequest(decodeRequest(t, body))
			assert.Equal(t, shapeRule, codeOf(t, err), "%v", err)
		})
	}
}

// TestValidateAuthGrid checks every auth type on every type and deployment against the contract's table.
func TestValidateAuthGrid(t *testing.T) {
	auths := map[model.AuthType]string{
		model.AuthNone:   `,"auth":{"type":"NONE"}`,
		model.AuthAPIKey: `,"auth":{"type":"API_KEY","value":"k"}`,
		model.AuthBearer: `,"auth":{"type":"BEARER","token":"t"}`,
		model.AuthBasic:  `,"auth":{"type":"BASIC","username":"u","password":"p"}`,
		model.AuthOAuth2ClientCredentials: `,"auth":{"type":"OAUTH2_CLIENT_CREDENTIALS",` +
			`"token_url":"https://sts.example","client_id":"c","client_secret":"s"}`,
	}
	allowed := map[string][]model.AuthType{
		"WEBHOOK":  {model.AuthNone, model.AuthAPIKey, model.AuthBearer, model.AuthBasic},
		"DEVANT":   {model.AuthAPIKey, model.AuthOAuth2ClientCredentials},
		"MI_CLOUD": {model.AuthAPIKey, model.AuthOAuth2ClientCredentials},
		"ON_PREM":  {model.AuthNone, model.AuthAPIKey, model.AuthOAuth2ClientCredentials},
	}
	for target, allowedAuths := range allowed {
		for authType, auth := range auths {
			body := requestBody("WEBHOOK", fmt.Sprintf(webhookEndpoint, auth))
			if target != "WEBHOOK" {
				body = requestBody("MI_INTEGRATOR", fmt.Sprintf(miEndpoint, target, auth))
			}
			_, _, err := validateDestinationRequest(decodeRequest(t, body))
			want := shapeRule
			for _, a := range allowedAuths {
				if a == authType {
					want = ""
				}
			}
			assert.Equal(t, want, codeOf(t, err), "%s with %s: %v", target, authType, err)
		}
	}

	// Auth left out is NONE, so it is refused where NONE is.
	_, _, err := validateDestinationRequest(decodeRequest(t, requestBody("MI_INTEGRATOR",
		fmt.Sprintf(miEndpoint, "DEVANT", ""))))
	assert.Equal(t, shapeRule, codeOf(t, err))
}

func TestValidateHeaders(t *testing.T) {
	cases := map[string]struct {
		headers string
		auth    string
		valid   bool
	}{
		"extra headers":             {headers: `{"X-Tenant":"acme","X-Trace":"1"}`, valid: true},
		"empty map":                 {headers: `{}`, valid: true},
		"refused name":              {headers: `{"Authorization":"x"}`},
		"refused name in lowercase": {headers: `{"content-type":"x"}`},
		"the API key header":        {headers: `{"x-api-key":"x"}`, auth: `,"auth":{"type":"API_KEY","value":"k"}`},
		"a named API key header": {headers: `{"X-Key":"x"}`,
			auth: `,"auth":{"type":"API_KEY","header":"x-key","value":"k"}`},
		"same name in two cases":  {headers: `{"X-Tenant":"a","x-tenant":"b"}`},
		"name with a space":       {headers: `{"X Tenant":"a"}`},
		"name with a colon":       {headers: `{"X-Tenant:":"a"}`},
		"value with a line break": {headers: `{"X-Tenant":"a\r\nX-Injected: 1"}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			body := requestBody("WEBHOOK", fmt.Sprintf(webhookEndpoint, `,"headers":`+tc.headers+tc.auth))
			_, _, err := validateDestinationRequest(decodeRequest(t, body))
			want := fieldRule
			if tc.valid {
				want = ""
			}
			assert.Equal(t, want, codeOf(t, err), "%v", err)
		})
	}

	tooMany := make([]string, 0, model.MaxHeaders+1)
	for i := range model.MaxHeaders + 1 {
		tooMany = append(tooMany, fmt.Sprintf(`"X-H%d":"v"`, i))
	}
	body := requestBody("WEBHOOK", fmt.Sprintf(webhookEndpoint, `,"headers":{`+strings.Join(tooMany, ",")+`}`))
	_, _, err := validateDestinationRequest(decodeRequest(t, body))
	assert.Equal(t, fieldRule, codeOf(t, err), "21 headers")
}
