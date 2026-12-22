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

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/destination/model"
	destinationService "github.com/wso2/identity-customer-data-service/internal/destination/service"
	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

// Test_Destination runs the Destinations rules that depend on the database: the JSON and secret text columns,
// the booleans, each driver's unique-violation code and the collations. The rules themselves are tested on SQLite
// in internal/destination; here they run on the database CDS_TEST_DB names. TestMain sets the destination key.
func Test_Destination(t *testing.T) {
	ctx := context.Background()
	svc := destinationService.GetDestinationService()

	t.Run("CreateAndRead", func(t *testing.T) {
		org := destinationTestOrg(t)
		// 255 and 1024 two-byte characters: the limits count characters, which NVARCHAR and VARCHAR2(n CHAR) keep.
		// enabled false checks the booleans of MSSQL and Oracle, which store it as a number.
		webhook, err := svc.AddDestination(ctx, org, destinationRequest(t, fmt.Sprintf(`{
			"name": %q, "type": "WEBHOOK", "description": %q, "enabled": false,
			"icon_url": "https://cdn.example.com/icons/loyalty.png",
			"endpoint": {"url": "https://rewards.example.com/cds/events", "headers": {"X-Tenant": "acme"},
				"timeout_ms": 5000, "auth": {"type": "API_KEY", "header": "X-Key", "value": "example-api-key-1"}}}`,
			strings.Repeat("é", model.NameMaxLength), strings.Repeat("é", model.DescriptionMaxLength))))
		require.NoError(t, err)
		got, err := svc.GetDestination(ctx, org, webhook.DestinationID)
		require.NoError(t, err)
		assert.Equal(t, webhook.DestinationDetails, *got, "every column, the times to the microsecond")
		assert.False(t, got.Enabled)

		// The longest client secret: its sealed form is longer than Oracle's 4000-byte VARCHAR2.
		mi, err := svc.AddDestination(ctx, org, destinationRequest(t, fmt.Sprintf(`{
			"name": "Devant CRM sync", "type": "MI_INTEGRATOR", "description": "Sends profiles to the CRM",
			"endpoint": {"url": "https://crm-sync.example.devant.dev/profiles", "deployment": "DEVANT",
				"auth": {"type": "OAUTH2_CLIENT_CREDENTIALS",
					"token_url": "https://sts.example.devant.dev/oauth2/token", "client_id": "cds-crm-sync",
					"client_secret": %q, "scope": "profiles:write"}}}`,
			strings.Repeat("s", model.SecretMaxLength))))
		require.NoError(t, err)
		got, err = svc.GetDestination(ctx, org, mi.DestinationID)
		require.NoError(t, err)
		assert.Equal(t, mi.DestinationDetails, *got)
		assert.Equal(t, model.AuthResponse{Type: model.AuthOAuth2ClientCredentials,
			TokenURL: "https://sts.example.devant.dev/oauth2/token", ClientID: "cds-crm-sync",
			Scope: "profiles:write"}, got.Endpoint.Auth, "no secret is returned")
	})

	t.Run("LongEndpoint", func(t *testing.T) {
		org := destinationTestOrg(t)
		// 20 headers of 2000 characters: the endpoint JSON is over 32 KB, which Oracle binds as a CLOB and which
		// MySQL keeps only in LONGTEXT.
		headers := map[string]string{}
		for i := range model.MaxHeaders {
			headers[fmt.Sprintf("X-Header-%d", i)] = strings.Repeat("v", 2000)
		}
		headersJSON, err := json.Marshal(headers)
		require.NoError(t, err)
		created, err := svc.AddDestination(ctx, org, destinationRequest(t, fmt.Sprintf(`{
			"name": "Wide webhook", "type": "WEBHOOK", "description": "d",
			"endpoint": {"url": "https://hooks.example.com/cds", "headers": %s}}`, headersJSON)))
		require.NoError(t, err)
		got, err := svc.GetDestination(ctx, org, created.DestinationID)
		require.NoError(t, err)
		assert.Equal(t, headers, got.Endpoint.Headers)
	})

	t.Run("ListNewestFirst", func(t *testing.T) {
		org := destinationTestOrg(t)
		body := `{"name": %q, "type": "WEBHOOK", "description": "d", "endpoint": {"url": "https://a.example"}}`
		older, err := svc.AddDestination(ctx, org, destinationRequest(t, fmt.Sprintf(body, "Older")))
		require.NoError(t, err)
		time.Sleep(2 * time.Millisecond)
		newer, err := svc.AddDestination(ctx, org, destinationRequest(t, fmt.Sprintf(body, "Newer")))
		require.NoError(t, err)

		list, err := svc.GetAllDestinations(ctx, org)
		require.NoError(t, err)
		require.Len(t, list, 2)
		assert.Equal(t, []string{newer.DestinationID, older.DestinationID},
			[]string{list[0].DestinationID, list[1].DestinationID})
		assert.True(t, list[0].Enabled, "a true boolean reads back as true")
	})

	t.Run("SoftDelete", func(t *testing.T) {
		org := destinationTestOrg(t)
		body := `{"name": "Loyalty webhook", "type": "WEBHOOK", "description": "d",
			"endpoint": {"url": "https://a.example", "auth": {"type": "BEARER", "token": "example-token"}}}`
		destination, err := svc.AddDestination(ctx, org, destinationRequest(t, body))
		require.NoError(t, err)

		require.NoError(t, svc.DeleteDestination(ctx, org, destination.DestinationID))
		assert.Equal(t, 1, destinationRows(t, "deleted_at IS NOT NULL AND auth_secret IS NULL",
			destination.DestinationID), "its row is kept, marked as deleted, with its secret wiped")
		require.NoError(t, svc.DeleteDestination(ctx, org, destination.DestinationID), "deleting again is fine")

		// The unique index on the name covers only the destinations that are not deleted, on every database:
		// a partial index on PostgreSQL, SQLite and SQL Server, an expression index on MySQL and Oracle.
		_, err = svc.AddDestination(ctx, org, destinationRequest(t, body))
		require.NoError(t, err, "the name of a deleted destination can be used again")
		_, err = svc.AddDestination(ctx, org, destinationRequest(t, body))
		requireSourceError(t, err, errors2.DestinationAlreadyExists.Code)
	})

	t.Run("Update", func(t *testing.T) {
		org := destinationTestOrg(t)
		body := `{"name": %q, "type": "WEBHOOK", "description": "d", "enabled": false,
			"icon_url": "https://cdn.example.com/icons/loyalty.png",
			"endpoint": {"url": "https://a.example", "auth": {"type": "BEARER", "token": "example-token-1"}}}`
		destination, err := svc.AddDestination(ctx, org, destinationRequest(t, fmt.Sprintf(body, "Loyalty webhook")))
		require.NoError(t, err)
		_, err = svc.AddDestination(ctx, org, destinationRequest(t, fmt.Sprintf(body, "Taken")))
		require.NoError(t, err)

		// The rename fails on the unique index after the other fields are written: the whole update rolls back.
		_, err = svc.PatchDestination(ctx, org, destination.DestinationID,
			destinationPatch(t, `{"name": "Taken", "enabled": true}`))
		requireSourceError(t, err, errors2.DestinationAlreadyExists.Code)
		got, err := svc.GetDestination(ctx, org, destination.DestinationID)
		require.NoError(t, err)
		assert.Equal(t, destination.DestinationDetails, *got, "nothing changed")

		before := destinationSecret(t, destination.DestinationID)
		updated, err := svc.PatchDestination(ctx, org, destination.DestinationID, destinationPatch(t,
			`{"enabled": true, "icon_url": null,
			"endpoint": {"auth": {"type": "BEARER", "token": "example-token-2"}}}`))
		require.NoError(t, err)
		got, err = svc.GetDestination(ctx, org, destination.DestinationID)
		require.NoError(t, err)
		assert.Equal(t, updated.DestinationDetails, *got, "every column, the times to the microsecond")
		assert.True(t, got.Enabled, "a boolean changed from false to true")
		assert.Equal(t, 1, destinationRows(t, "icon_url IS NULL", destination.DestinationID), "null removes the icon")
		assert.NotEqual(t, before, destinationSecret(t, destination.DestinationID), "the secret is sealed again")
	})

	t.Run("Names", func(t *testing.T) {
		org := destinationTestOrg(t)
		body := `{"name": %q, "type": "WEBHOOK", "description": "d", "endpoint": {"url": "https://a.example"}}`
		_, err := svc.AddDestination(ctx, org, destinationRequest(t, fmt.Sprintf(body, "Loyalty webhook")))
		require.NoError(t, err)

		_, err = svc.AddDestination(ctx, org, destinationRequest(t, fmt.Sprintf(body, "Loyalty webhook")))
		requireSourceError(t, err, errors2.DestinationAlreadyExists.Code)
		_, err = svc.AddDestination(ctx, org, destinationRequest(t, fmt.Sprintf(body, "loyalty webhook")))
		assert.NoError(t, err, "names are case-sensitive")
	})
}

func destinationTestOrg(t *testing.T) orgModel.Ref {
	t.Helper()
	return setup.TestOrg(t, fmt.Sprintf("destination-org-%d", time.Now().UnixNano()))
}

// destinationRequest is a POST /destinations body, decoded from JSON as the handler does.
func destinationRequest(t *testing.T, body string) model.DestinationRequest {
	t.Helper()
	var req model.DestinationRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req), body)
	return req
}

// destinationPatch is a PATCH /destinations/{destinationId} body, decoded from JSON as the handler does.
func destinationPatch(t *testing.T, body string) model.DestinationPatch {
	t.Helper()
	var patch model.DestinationPatch
	require.NoError(t, json.Unmarshal([]byte(body), &patch), body)
	return patch
}

// destinationSecret returns the sealed secret of the destination as stored.
func destinationSecret(t *testing.T, destinationID string) string {
	t.Helper()
	query, args, err := database.Rebind(suiteDBType,
		"SELECT auth_secret FROM destinations WHERE destination_id = $1", []interface{}{destinationID})
	require.NoError(t, err)
	var secret string
	require.NoError(t, suiteDB.QueryRow(query, args...).Scan(&secret))
	return secret
}

// destinationRows counts the rows of the destination that match the condition.
func destinationRows(t *testing.T, condition, destinationID string) int {
	t.Helper()
	query, args, err := database.Rebind(suiteDBType,
		"SELECT COUNT(*) FROM destinations WHERE destination_id = $1 AND "+condition, []interface{}{destinationID})
	require.NoError(t, err)
	var n int
	require.NoError(t, suiteDB.QueryRow(query, args...).Scan(&n))
	return n
}
