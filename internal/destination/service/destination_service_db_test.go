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
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/destination/model"
	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	"github.com/wso2/identity-customer-data-service/internal/system/database/provider"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

var destinationOrgCounter atomic.Int64

type destinationEnv struct {
	ctx context.Context
	db  *sql.DB
	org orgModel.Ref
	svc DestinationServiceInterface
}

// newDestinationEnv gives the test a fresh SQLite database with one primary organization, and the test key.
func newDestinationEnv(t *testing.T) *destinationEnv {
	t.Helper()
	require.NoError(t, log.Init("ERROR"))
	setup.EnableOrganizationManagement()
	testDB, err := setup.SetupTestSQLite()
	require.NoError(t, err)
	provider.SetTestDB(testDB.DB, database.TypeSQLite)
	t.Cleanup(func() {
		provider.SetTestDB(nil, "")
		testDB.Terminate()
	})
	useKey(t, testKey)

	env := &destinationEnv{ctx: context.Background(), db: testDB.DB, svc: GetDestinationService()}
	handle := fmt.Sprintf("acme-%d", destinationOrgCounter.Add(1))
	env.org = orgModel.Ref{ID: setup.TestOrgID(handle), Handle: handle}
	require.NoError(t, setup.InsertTestOrganization(env.db, env.org.ID, env.org.Handle))
	return env
}

func (e *destinationEnv) addChildOrg(t *testing.T) orgModel.Ref {
	t.Helper()
	handle := fmt.Sprintf("child-%d", destinationOrgCounter.Add(1))
	child := orgModel.Ref{ID: setup.TestOrgID(handle), Handle: handle}
	_, err := e.db.Exec(`INSERT INTO organizations (org_id, org_handle, parent_org_id, primary_org_id, status)
		VALUES ($1, $2, $3, $3, 'ACTIVE')`, child.ID, child.Handle, e.org.ID)
	require.NoError(t, err)
	return child
}

func (e *destinationEnv) count(t *testing.T) int {
	t.Helper()
	var n int
	require.NoError(t, e.db.QueryRow("SELECT COUNT(*) FROM destinations").Scan(&n))
	return n
}

// apiKeyRequest is a WEBHOOK with an API key.
func apiKeyRequest(t *testing.T) model.DestinationRequest {
	return decodeRequest(t, requestBody("WEBHOOK",
		fmt.Sprintf(webhookEndpoint, `,"auth":{"type":"API_KEY","value":"example-api-key-1"}`)))
}

// requireClientError checks that err is a client error with the status and the code, and returns its description.
func requireClientError(t *testing.T, err error, status int, code string) string {
	t.Helper()
	var clientErr *errors2.ClientError
	require.True(t, errors.As(err, &clientErr), "want a client error, got %v", err)
	assert.Equal(t, status, clientErr.StatusCode)
	assert.Equal(t, code, clientErr.Code)
	return clientErr.Description
}

// TestAddAndGetDestination checks that the secret is stored sealed, under the configured key, and that neither the
// create nor the read returns it.
func TestAddAndGetDestination(t *testing.T) {
	env := newDestinationEnv(t)
	created, err := env.svc.AddDestination(env.ctx, env.org, apiKeyRequest(t))
	require.NoError(t, err)
	_, err = uuid.Parse(created.DestinationID)
	require.NoError(t, err)
	assert.Equal(t, []string{}, created.Permissions)
	assert.Equal(t, model.AuthResponse{Type: model.AuthAPIKey, Header: "X-API-Key"}, created.Endpoint.Auth)

	var sealed, keyID string
	require.NoError(t, env.db.QueryRow(`SELECT auth_secret, auth_secret_key_id FROM destinations
		WHERE destination_id = ?`, created.DestinationID).Scan(&sealed, &keyID))
	assert.NotContains(t, sealed, "example-api-key-1")
	opened, err := openSecret(sealed, keyID)
	require.NoError(t, err)
	assert.Equal(t, "example-api-key-1", opened)

	got, err := env.svc.GetDestination(env.ctx, env.org, created.DestinationID)
	require.NoError(t, err)
	assert.Equal(t, created.DestinationDetails, *got)
}

// TestAddDestinationKey checks the encryption key rules: NONE needs no key, a secret without a key is a 500.
func TestAddDestinationKey(t *testing.T) {
	env := newDestinationEnv(t)
	useKey(t, "")

	_, err := env.svc.AddDestination(env.ctx, env.org, decodeRequest(t, requestBody("WEBHOOK",
		fmt.Sprintf(webhookEndpoint, ""))))
	require.NoError(t, err, "NONE needs no key")

	_, err = env.svc.AddDestination(env.ctx, env.org, apiKeyRequest(t))
	var serverErr *errors2.ServerError
	require.True(t, errors.As(err, &serverErr), "want a server error, got %v", err)
	assert.Equal(t, errors2.AddDestination.Code, serverErr.Code)
	assert.ErrorIs(t, err, ErrNoEncryptionKey)
	assert.Equal(t, 1, env.count(t), "nothing stored for the refused one")
}

// TestAddDestinationRefusesPermissions checks the temporary rule until permissions on POST are built: [] is taken,
// a list is refused.
func TestAddDestinationRefusesPermissions(t *testing.T) {
	env := newDestinationEnv(t)
	req := apiKeyRequest(t)
	req.Permissions = model.Optional[[]string]{Set: true, Value: []string{}}
	_, err := env.svc.AddDestination(env.ctx, env.org, req)
	require.NoError(t, err)

	req = apiKeyRequest(t)
	req.Name = "Another webhook"
	req.Permissions = model.Optional[[]string]{Set: true, Value: []string{"traits.loyalty_tier"}}
	_, err = env.svc.AddDestination(env.ctx, env.org, req)
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidDestinationPermission.Code)
}

func TestAddDestinationNameRace(t *testing.T) {
	env := newDestinationEnv(t)
	const attempts = 8
	var wg sync.WaitGroup
	errs := make([]error, attempts)
	for i := range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = env.svc.AddDestination(env.ctx, env.org, apiKeyRequest(t))
		}()
	}
	wg.Wait()

	created := 0
	for _, err := range errs {
		if err == nil {
			created++
			continue
		}
		description := requireClientError(t, err, http.StatusConflict, errors2.DestinationAlreadyExists.Code)
		assert.Equal(t, "A destination named 'Loyalty webhook' already exists in this organization.", description)
	}
	assert.Equal(t, 1, created)
	assert.Equal(t, 1, env.count(t))
}

func TestGetDestinationNotFound(t *testing.T) {
	env := newDestinationEnv(t)
	unknown := uuid.New().String()
	_, err := env.svc.GetDestination(env.ctx, env.org, unknown)
	description := requireClientError(t, err, http.StatusNotFound, errors2.DestinationNotFound.Code)
	assert.Equal(t, fmt.Sprintf("No destination with ID '%s' exists in organization '%s'.", unknown, env.org.Handle),
		description)
}

// TestChildOrganization checks that a child organization cannot add a destination, and does not see its parent's.
func TestChildOrganization(t *testing.T) {
	env := newDestinationEnv(t)
	parent, err := env.svc.AddDestination(env.ctx, env.org, apiKeyRequest(t))
	require.NoError(t, err)
	child := env.addChildOrg(t)

	_, err = env.svc.AddDestination(env.ctx, child, apiKeyRequest(t))
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)
	assert.Equal(t, 1, env.count(t), "the child organization stored nothing")

	_, err = env.svc.GetDestination(env.ctx, child, parent.DestinationID)
	requireClientError(t, err, http.StatusNotFound, errors2.DestinationNotFound.Code)

	list, err := env.svc.GetAllDestinations(env.ctx, child)
	require.NoError(t, err)
	assert.Empty(t, list, "the child organization lists only its own destinations")

	err = env.svc.DeleteDestination(env.ctx, child, parent.DestinationID)
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)
	_, err = env.svc.GetDestination(env.ctx, env.org, parent.DestinationID)
	assert.NoError(t, err, "the parent's destination is still there")
}

// sealedSecretOf returns the plaintext of the stored secret of a destination, or "" when it has none.
func (e *destinationEnv) sealedSecretOf(t *testing.T, destinationID string) string {
	t.Helper()
	var sealed, keyID sql.NullString
	require.NoError(t, e.db.QueryRow(`SELECT auth_secret, auth_secret_key_id FROM destinations
		WHERE destination_id = ?`, destinationID).Scan(&sealed, &keyID))
	if !sealed.Valid {
		assert.False(t, keyID.Valid, "no key ID without a secret")
		return ""
	}
	opened, err := openSecret(sealed.String, keyID.String)
	require.NoError(t, err)
	return opened
}

// TestPatchDestinationSecret checks the three things a PATCH can do to the secret: keep it (with no key
// configured, which proves keeping needs none), replace it, and clear it.
func TestPatchDestinationSecret(t *testing.T) {
	env := newDestinationEnv(t)
	created, err := env.svc.AddDestination(env.ctx, env.org, apiKeyRequest(t))
	require.NoError(t, err)

	useKey(t, "")
	updated, err := env.svc.PatchDestination(env.ctx, env.org, created.DestinationID,
		decodePatch(t, `{"endpoint":{"url":"https://new.example"}}`))
	require.NoError(t, err)
	assert.Equal(t, "https://new.example", updated.Endpoint.URL)
	useKey(t, testKey)
	assert.Equal(t, "example-api-key-1", env.sealedSecretOf(t, created.DestinationID), "kept")

	_, err = env.svc.PatchDestination(env.ctx, env.org, created.DestinationID, decodePatch(t,
		`{"endpoint":{"auth":{"type":"API_KEY","header":"X-API-Key","value":"example-api-key-2"}}}`))
	require.NoError(t, err)
	assert.Equal(t, "example-api-key-2", env.sealedSecretOf(t, created.DestinationID), "replaced")

	updated, err = env.svc.PatchDestination(env.ctx, env.org, created.DestinationID,
		decodePatch(t, `{"endpoint":{"auth":{"type":"NONE"}}}`))
	require.NoError(t, err)
	assert.Equal(t, model.AuthResponse{Type: model.AuthNone}, updated.Endpoint.Auth)
	assert.Empty(t, env.sealedSecretOf(t, created.DestinationID), "cleared")
}

// TestPatchDestinationRules checks the 404, a child organization, the permissions until they are built, and that a
// refused endpoint changes nothing.
func TestPatchDestinationRules(t *testing.T) {
	env := newDestinationEnv(t)
	created, err := env.svc.AddDestination(env.ctx, env.org, apiKeyRequest(t))
	require.NoError(t, err)

	unknown := uuid.New().String()
	_, err = env.svc.PatchDestination(env.ctx, env.org, unknown, decodePatch(t, `{"name":"n"}`))
	description := requireClientError(t, err, http.StatusNotFound, errors2.DestinationNotFound.Code)
	assert.Equal(t, fmt.Sprintf("No destination with ID '%s' exists in organization '%s'.", unknown, env.org.Handle),
		description)

	_, err = env.svc.PatchDestination(env.ctx, env.addChildOrg(t), created.DestinationID,
		decodePatch(t, `{"name":"n"}`))
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed.Code)

	_, err = env.svc.PatchDestination(env.ctx, env.org, created.DestinationID,
		decodePatch(t, `{"permissions":["traits.loyalty_tier"]}`))
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidDestinationPermission.Code)

	_, err = env.svc.PatchDestination(env.ctx, env.org, created.DestinationID,
		decodePatch(t, `{"name":"Renamed","endpoint":{"auth":{"type":"BEARER"}}}`))
	requireClientError(t, err, http.StatusBadRequest, errors2.InvalidDestinationEndpoint.Code)
	got, err := env.svc.GetDestination(env.ctx, env.org, created.DestinationID)
	require.NoError(t, err)
	assert.Equal(t, created.DestinationDetails, *got, "nothing changed, the name included")

	updated, err := env.svc.PatchDestination(env.ctx, env.org, created.DestinationID,
		decodePatch(t, `{"permissions":[]}`))
	require.NoError(t, err)
	assert.Equal(t, []string{}, updated.Permissions)
}

// TestPatchDestinationNameRace renames many destinations to one name at once: one wins, the others get 409.
func TestPatchDestinationNameRace(t *testing.T) {
	env := newDestinationEnv(t)
	const attempts = 8
	ids := make([]string, attempts)
	for i := range attempts {
		req := apiKeyRequest(t)
		req.Name = fmt.Sprintf("Webhook %d", i)
		created, err := env.svc.AddDestination(env.ctx, env.org, req)
		require.NoError(t, err)
		ids[i] = created.DestinationID
	}

	var wg sync.WaitGroup
	errs := make([]error, attempts)
	for i := range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = env.svc.PatchDestination(env.ctx, env.org, ids[i], decodePatch(t, `{"name":"Loyalty"}`))
		}()
	}
	wg.Wait()

	renamed := 0
	for _, err := range errs {
		if err == nil {
			renamed++
			continue
		}
		description := requireClientError(t, err, http.StatusConflict, errors2.DestinationAlreadyExists.Code)
		assert.Equal(t, "A destination named 'Loyalty' already exists in this organization.", description)
	}
	assert.Equal(t, 1, renamed)
}
