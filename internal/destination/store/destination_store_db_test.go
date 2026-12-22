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

package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/destination/model"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	"github.com/wso2/identity-customer-data-service/internal/system/database/provider"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

const testOrgID = "org-1"

// newTestDB gives the test a fresh SQLite database with the CDS schema.
func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	require.NoError(t, log.Init("ERROR"))
	testDB, err := setup.SetupTestSQLite()
	require.NoError(t, err)
	provider.SetTestDB(testDB.DB, database.TypeSQLite)
	t.Cleanup(func() {
		provider.SetTestDB(nil, "")
		testDB.Terminate()
	})
	return testDB.DB
}

// newDestination is a WEBHOOK with headers and API key auth, sealed secret included.
func newDestination(orgID, name string) model.DestinationRecord {
	now := time.Now().UTC().Truncate(time.Microsecond)
	return model.DestinationRecord{
		DestinationID: uuid.New().String(),
		OrgID:         orgID,
		Name:          name,
		Type:          model.TypeWebhook,
		Description:   "Sends loyalty changes",
		Enabled:       true,
		Endpoint: model.StoredEndpoint{URL: "https://hooks.example.com/cds",
			Headers: map[string]string{"X-Tenant": "acme"}, TimeoutMS: 5000},
		AuthType:        model.AuthAPIKey,
		AuthConfig:      model.StoredAuthConfig{Header: "X-API-Key"},
		AuthSecret:      "sealed-value",
		AuthSecretKeyID: "key-1",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
}

// TestAddAndGetDestination checks a round trip: the JSON columns, a false enabled, and no icon. The sealed secret
// is stored but not read back.
func TestAddAndGetDestination(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	destination := newDestination(testOrgID, "Loyalty webhook")
	destination.Enabled = false
	require.NoError(t, AddDestination(ctx, destination))

	got, err := GetDestination(ctx, destination.DestinationID, testOrgID)
	require.NoError(t, err)
	require.NotNil(t, got)
	want := destination
	want.AuthSecret, want.AuthSecretKeyID = "", ""
	assert.Equal(t, want, *got)

	var iconURL, secret, keyID sql.NullString
	require.NoError(t, db.QueryRow(`SELECT icon_url, auth_secret, auth_secret_key_id FROM destinations
		WHERE destination_id = ?`, destination.DestinationID).Scan(&iconURL, &secret, &keyID))
	assert.False(t, iconURL.Valid, "no icon is stored as NULL")
	assert.Equal(t, "sealed-value", secret.String)
	assert.Equal(t, "key-1", keyID.String)
}

// TestAddDestinationWithoutAuthStoresNull checks that NONE stores no auth config and no secret.
func TestAddDestinationWithoutAuthStoresNull(t *testing.T) {
	db := newTestDB(t)
	destination := newDestination(testOrgID, "Open webhook")
	destination.AuthType, destination.AuthConfig = model.AuthNone, model.StoredAuthConfig{}
	destination.AuthSecret, destination.AuthSecretKeyID = "", ""
	require.NoError(t, AddDestination(context.Background(), destination))

	var authConfig, secret, keyID sql.NullString
	require.NoError(t, db.QueryRow(`SELECT auth_config, auth_secret, auth_secret_key_id FROM destinations
		WHERE destination_id = ?`, destination.DestinationID).Scan(&authConfig, &secret, &keyID))
	assert.False(t, authConfig.Valid || secret.Valid || keyID.Valid, "NONE stores NULLs")
}

// TestAddDestinationNameTaken checks that a name is unique within an organization, and only there.
func TestAddDestinationNameTaken(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	require.NoError(t, AddDestination(ctx, newDestination(testOrgID, "Loyalty webhook")))

	assert.ErrorIs(t, AddDestination(ctx, newDestination(testOrgID, "Loyalty webhook")), ErrNameTaken)
	assert.NoError(t, AddDestination(ctx, newDestination(testOrgID, "loyalty webhook")), "names are case-sensitive")
	assert.NoError(t, AddDestination(ctx, newDestination("org-2", "Loyalty webhook")), "another organization")
}

// TestGetDestinationNotFound checks that a destination of another organization, or an unknown ID, is nil.
func TestGetDestinationNotFound(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	destination := newDestination(testOrgID, "Loyalty webhook")
	require.NoError(t, AddDestination(ctx, destination))

	got, err := GetDestination(ctx, destination.DestinationID, "org-2")
	require.NoError(t, err)
	assert.Nil(t, got, "another organization's destination")

	got, err = GetDestination(ctx, uuid.New().String(), testOrgID)
	require.NoError(t, err)
	assert.Nil(t, got)
}

// addPermission stores a traits attribute and a permission of the destination on it, inserting the rows directly:
// no store call writes permissions yet.
func addPermission(t *testing.T, db *sql.DB, destinationID, attributeID, attribute string) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO profile_schema (attribute_id, scope, attribute_name, display_name, value_type,
		merge_strategy, application_identifier, mutability, org_id)
		VALUES (?, 'traits', ?, ?, 'string', 'overwrite', '', 'readWrite', ?)`,
		attributeID, attribute, attribute, testOrgID)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO destination_attribute_permissions (destination_id, attribute_id, org_id)
		VALUES (?, ?, ?)`, destinationID, attributeID, testOrgID)
	require.NoError(t, err)
}

// TestGetAllDestinations checks the order and what is left out: deleted destinations and those of another
// organization.
func TestGetAllDestinations(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	empty, err := GetAllDestinations(ctx, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, []model.Destination{}, empty, "[] when there are none")

	older := newDestination(testOrgID, "Older")
	older.IconURL = "https://cdn.example.com/icon.png"
	newer := newDestination(testOrgID, "Newer")
	newer.Enabled = false
	newer.CreatedAt = older.CreatedAt.Add(time.Second)
	deleted := newDestination(testOrgID, "Deleted")
	for _, d := range []model.DestinationRecord{older, newer, deleted, newDestination("org-2", "Other")} {
		require.NoError(t, AddDestination(ctx, d))
	}
	require.NoError(t, DeleteDestination(ctx, deleted.DestinationID, testOrgID, time.Now()))

	list, err := GetAllDestinations(ctx, testOrgID)
	require.NoError(t, err)
	assert.Equal(t, []model.Destination{
		{DestinationID: newer.DestinationID, Name: "Newer", Type: model.TypeWebhook,
			Description: newer.Description, Enabled: false},
		{DestinationID: older.DestinationID, Name: "Older", Type: model.TypeWebhook,
			Description: older.Description, IconURL: older.IconURL, Enabled: true},
	}, list)
}

// TestGetAllDestinationsTieBreak checks that two destinations created in the same microsecond come in the order
// of their IDs, so the list is the same on every call.
func TestGetAllDestinationsTieBreak(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	first, second := newDestination(testOrgID, "First"), newDestination(testOrgID, "Second")
	second.CreatedAt = first.CreatedAt
	first.DestinationID, second.DestinationID = "00000000-0000-4000-8000-000000000002",
		"00000000-0000-4000-8000-000000000001"
	require.NoError(t, AddDestination(ctx, first))
	require.NoError(t, AddDestination(ctx, second))

	list, err := GetAllDestinations(ctx, testOrgID)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, []string{second.DestinationID, first.DestinationID},
		[]string{list[0].DestinationID, list[1].DestinationID})
}

// TestDeleteDestinationSoftDeletes checks what a delete keeps and what it removes, and that the name is free again.
func TestDeleteDestinationSoftDeletes(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	destination := newDestination(testOrgID, "Loyalty webhook")
	require.NoError(t, AddDestination(ctx, destination))
	addPermission(t, db, destination.DestinationID, "attr-1", "traits.loyalty_tier")
	deletedAt := time.Now().UTC().Truncate(time.Microsecond)

	require.NoError(t, DeleteDestination(ctx, destination.DestinationID, testOrgID, deletedAt))

	var deletedAtStored sql.NullTime
	var secret, keyID, endpoint sql.NullString
	require.NoError(t, db.QueryRow(`SELECT deleted_at, auth_secret, auth_secret_key_id, endpoint FROM destinations
		WHERE destination_id = ?`, destination.DestinationID).Scan(&deletedAtStored, &secret, &keyID, &endpoint))
	assert.True(t, deletedAtStored.Valid, "the row is kept, marked as deleted")
	assert.False(t, secret.Valid || keyID.Valid, "the secret and its key ID are wiped")
	assert.True(t, endpoint.Valid, "the settings that are not secret are kept")
	var permissions int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM destination_attribute_permissions`).Scan(&permissions))
	assert.Zero(t, permissions, "its permissions go")

	got, err := GetDestination(ctx, destination.DestinationID, testOrgID)
	require.NoError(t, err)
	assert.Nil(t, got, "a deleted destination is not found")
	assert.NoError(t, AddDestination(ctx, newDestination(testOrgID, "Loyalty webhook")), "the name is free again")
}

// TestDeleteDestinationIsIdempotentAndScoped checks that a second delete, or a delete from another organization,
// changes nothing and is not an error.
func TestDeleteDestinationIsIdempotentAndScoped(t *testing.T) {
	newTestDB(t)
	ctx := context.Background()
	destination := newDestination(testOrgID, "Loyalty webhook")
	require.NoError(t, AddDestination(ctx, destination))

	require.NoError(t, DeleteDestination(ctx, destination.DestinationID, "org-2", time.Now()))
	got, err := GetDestination(ctx, destination.DestinationID, testOrgID)
	require.NoError(t, err)
	assert.NotNil(t, got, "another organization cannot delete it")

	require.NoError(t, DeleteDestination(ctx, destination.DestinationID, testOrgID, time.Now()))
	require.NoError(t, DeleteDestination(ctx, destination.DestinationID, testOrgID, time.Now()), "twice is fine")
	require.NoError(t, DeleteDestination(ctx, uuid.New().String(), testOrgID, time.Now()), "unknown is fine")
}

// TestDestinationStoreServerErrors runs every store call on a database that is closed, and checks each returns a
// server error with the code of its operation.
func TestDestinationStoreServerErrors(t *testing.T) {
	db := newTestDB(t)
	require.NoError(t, db.Close())
	ctx := context.Background()
	destination := newDestination(testOrgID, "Loyalty webhook")

	for name, tc := range map[string]struct {
		call func() error
		code string
	}{
		"AddDestination": {func() error { return AddDestination(ctx, destination) }, errors2.AddDestination.Code},
		"GetDestination": {func() error {
			_, err := GetDestination(ctx, destination.DestinationID, testOrgID)
			return err
		}, errors2.GetDestination.Code},
		"GetDestinationPermissions": {func() error {
			_, err := GetDestinationPermissions(ctx, destination.DestinationID, testOrgID)
			return err
		}, errors2.GetDestination.Code},
		"GetAllDestinations": {func() error { _, err := GetAllDestinations(ctx, testOrgID); return err },
			errors2.ListDestinations.Code},
		"DeleteDestination": {func() error {
			return DeleteDestination(ctx, destination.DestinationID, testOrgID, time.Now())
		}, errors2.DeleteDestination.Code},
	} {
		t.Run(name, func(t *testing.T) {
			var serverErr *errors2.ServerError
			err := tc.call()
			require.True(t, errors.As(err, &serverErr), "want a server error %s, got %v", tc.code, err)
			assert.Equal(t, tc.code, serverErr.Code)
		})
	}
}
