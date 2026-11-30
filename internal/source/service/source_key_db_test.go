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

package service

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

// credentialRow is the stored row of the key of a source.
type credentialRow struct {
	orgID, hash, hint string
}

func (e *sourceEnv) credential(t *testing.T, sourceID string) (credentialRow, bool) {
	t.Helper()
	rows, err := e.db.Query(`SELECT org_id, key_hash, key_hint FROM source_credentials WHERE source_id = ?`,
		sourceID)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return credentialRow{}, false
	}
	var row credentialRow
	require.NoError(t, rows.Scan(&row.orgID, &row.hash, &row.hint))
	require.False(t, rows.Next(), "a source has at most one key")
	return row, true
}

func (e *sourceEnv) dropKey(t *testing.T, sourceID string) {
	t.Helper()
	_, err := e.db.Exec(`DELETE FROM source_credentials WHERE source_id = ?`, sourceID)
	require.NoError(t, err)
}

func requireKeyFormat(t *testing.T, key model.SourceKey) {
	t.Helper()
	require.True(t, strings.HasPrefix(key.APIKey, model.APIKeyPrefix), key.Hint)
	assert.Len(t, key.APIKey, model.APIKeyLength)
	random, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(key.APIKey, model.APIKeyPrefix))
	require.NoError(t, err, "the key is unpadded base64url")
	assert.Len(t, random, 32)
	assert.Equal(t, "cds_sk_…"+key.APIKey[len(key.APIKey)-4:], key.Hint)
	assert.LessOrEqual(t, utf8.RuneCountInString(key.Hint), model.MaxKeyHintLength)
}

// failingReader stands in for crypto/rand when the system cannot give randomness.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("no entropy") }

func failRandomness(t *testing.T) {
	t.Helper()
	previous := randomSource
	randomSource = failingReader{}
	t.Cleanup(func() { randomSource = previous })
}

func TestAddSourceGeneratesAKeyAndStoresOnlyItsHash(t *testing.T) {
	env := newSourceEnv(t)
	added := env.add(t, env.org, "Mobile App")

	requireKeyFormat(t, model.SourceKey{APIKey: added.APIKey, Hint: added.KeyHint})

	row, found := env.credential(t, added.SourceID)
	require.True(t, found, "the key is stored with the source")
	sum := sha256.Sum256([]byte(added.APIKey))
	assert.Equal(t, hex.EncodeToString(sum[:]), row.hash, "the SHA-256 of the key, in hex")
	assert.Len(t, row.hash, model.KeyHashLength)
	assert.Equal(t, added.KeyHint, row.hint)
	assert.Equal(t, env.org.ID, row.orgID)

	// The key is in no column of the database.
	for _, table := range []string{"sources", "source_credentials"} {
		var count int
		require.NoError(t, env.db.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE instr(
			coalesce(source_id, '') || '|' || coalesce(org_id, '') || '|' || coalesce(%s, ''), ?) > 0`,
			table, map[string]string{"sources": "name || description || icon_url",
				"source_credentials": "key_hash || key_hint"}[table]), added.APIKey).Scan(&count))
		assert.Zero(t, count, "%s does not hold the key", table)
	}

	stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, added.KeyHint, stored.KeyHint, "a read returns the hint")
	assert.Equal(t, added.ToResponse(), stored.ToResponse())

	other := env.add(t, env.org, "Web App")
	assert.NotEqual(t, added.APIKey, other.APIKey, "every source gets its own key")
}

func TestTheKeyIsNeverFormatted(t *testing.T) {
	env := newSourceEnv(t)
	added := env.add(t, env.org, "Mobile App")
	key, err := env.svc.RotateSourceKey(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)

	for _, formatted := range []string{fmt.Sprint(added), fmt.Sprintf("%v", *added), fmt.Sprintf("%+v", *key),
		fmt.Sprint(key)} {
		assert.NotContains(t, formatted, added.APIKey)
		assert.NotContains(t, formatted, key.APIKey)
	}
}

func TestVerifySourceKey(t *testing.T) {
	env := newSourceEnv(t)
	mobile := env.add(t, env.org, "Mobile App")
	web := env.add(t, env.org, "Web App")

	require.NoError(t, env.svc.VerifySourceKey(env.ctx, env.org, mobile.Source, mobile.APIKey))

	err := env.svc.VerifySourceKey(env.ctx, env.org, mobile.Source, "")
	clientErr := asClientError(t, err, http.StatusUnauthorized, errors2.SourceKeyInvalid)
	assert.Equal(t, "The 'X-Source-Key' header is required with ?source=.", clientErr.Description)

	for name, key := range map[string]string{
		"a wrong key":           mobile.APIKey[:len(mobile.APIKey)-1] + "x",
		"the key of another":    web.APIKey,
		"the hash of the key":   hashAPIKey(mobile.APIKey),
		"the hint of the key":   mobile.KeyHint,
		"the key with a suffix": mobile.APIKey + " ",
	} {
		err := env.svc.VerifySourceKey(env.ctx, env.org, mobile.Source, key)
		clientErr := asClientError(t, err, http.StatusUnauthorized, errors2.SourceKeyInvalid)
		assert.Equal(t, "The 'X-Source-Key' header is not the key of source '"+mobile.SourceID+"'.",
			clientErr.Description, name)
		assert.NotContains(t, clientErr.Error(), key, "the error does not repeat what was sent")
	}

	// A source with no key, such as one added before keys existed, is refused whatever is sent.
	env.dropKey(t, mobile.SourceID)
	err = env.svc.VerifySourceKey(env.ctx, env.org, mobile.Source, mobile.APIKey)
	requireClientError(t, err, http.StatusUnauthorized, errors2.SourceKeyInvalid)
}

func TestRotateSourceKeyInvalidatesTheOldKey(t *testing.T) {
	env := newSourceEnv(t)
	added := env.add(t, env.org, "Mobile App")
	setClock(t, added.UpdatedAt.Add(time.Hour))

	key, err := env.svc.RotateSourceKey(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	requireKeyFormat(t, *key)
	assert.NotEqual(t, added.APIKey, key.APIKey)

	err = env.svc.VerifySourceKey(env.ctx, env.org, added.Source, added.APIKey)
	requireClientError(t, err, http.StatusUnauthorized, errors2.SourceKeyInvalid)
	require.NoError(t, env.svc.VerifySourceKey(env.ctx, env.org, added.Source, key.APIKey))

	row, found := env.credential(t, added.SourceID)
	require.True(t, found)
	assert.Equal(t, hashAPIKey(key.APIKey), row.hash, "the row is replaced")
	assert.Equal(t, key.Hint, row.hint)

	stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, key.Hint, stored.KeyHint)
	assert.Equal(t, added.UpdatedAt, stored.UpdatedAt, "rotating the key does not change the source")
}

func TestRotateSourceKeyGivesASourceWithoutAKeyItsFirst(t *testing.T) {
	env := newSourceEnv(t)
	added := env.add(t, env.org, "Mobile App")
	env.dropKey(t, added.SourceID)

	stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Empty(t, stored.KeyHint)
	assert.NotContains(t, fmt.Sprintf("%+v", stored.ToDetailsResponse()), "cds_sk_")

	key, err := env.svc.RotateSourceKey(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	require.NoError(t, env.svc.VerifySourceKey(env.ctx, env.org, added.Source, key.APIKey))
}

func TestRotateSourceKeyChecksTheSource(t *testing.T) {
	env := newSourceEnv(t)
	added := env.add(t, env.org, "Mobile App")

	_, err := env.svc.RotateSourceKey(env.ctx, env.org, "abc123")
	requireClientError(t, err, http.StatusBadRequest, errors2.SourceIDInvalid)

	_, err = env.svc.RotateSourceKey(env.ctx, env.org, uuid.New().String())
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound)

	_, err = env.svc.RotateSourceKey(env.ctx, env.newOrg(t), added.SourceID)
	requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound)
	require.NoError(t, env.svc.VerifySourceKey(env.ctx, env.org, added.Source, added.APIKey),
		"another org cannot rotate the key")

	// An uppercase ID names the same source.
	_, err = env.svc.RotateSourceKey(env.ctx, env.org, strings.ToUpper(added.SourceID))
	require.NoError(t, err)
}

func TestAChildOrganizationCannotRotateAKey(t *testing.T) {
	env := newSourceEnv(t)
	handle := fmt.Sprintf("child-%d", sourceOrgCounter.Add(1))
	child := orgModel.Ref{ID: setup.TestOrgID(handle), Handle: handle}
	_, err := env.db.Exec(`INSERT INTO organizations (org_id, org_handle, parent_org_id, primary_org_id, status)
		VALUES ($1, $2, $3, $3, 'ACTIVE')`, child.ID, handle, env.org.ID)
	require.NoError(t, err)

	_, err = env.svc.RotateSourceKey(env.ctx, child, uuid.New().String())
	requireClientError(t, err, http.StatusForbidden, errors2.SubOrgWriteNotAllowed)
}

func TestDeletingASourceDeletesItsKey(t *testing.T) {
	env := newSourceEnv(t)
	added := env.add(t, env.org, "Mobile App")
	kept := env.add(t, env.org, "Web App")

	require.NoError(t, env.svc.DeleteSource(env.ctx, env.org, added.SourceID))

	_, found := env.credential(t, added.SourceID)
	assert.False(t, found, "the key is deleted with the source")
	_, found = env.credential(t, kept.SourceID)
	assert.True(t, found, "the keys of the other sources stay")
}

func TestAFailedKeyGenerationStoresNothing(t *testing.T) {
	env := newSourceEnv(t)
	added := env.add(t, env.org, "Mobile App")
	failRandomness(t)

	_, err := env.svc.AddSource(env.ctx, env.org, source("Web App"))
	var serverErr *errors2.ServerError
	require.True(t, errors.As(err, &serverErr), "got %v", err)
	assert.Equal(t, errors2.AddSource.Code, serverErr.Code)
	listed, err := env.svc.GetSources(env.ctx, env.org)
	require.NoError(t, err)
	assert.Len(t, listed, 1, "no source is stored without a key")

	_, err = env.svc.RotateSourceKey(env.ctx, env.org, added.SourceID)
	require.True(t, errors.As(err, &serverErr), "got %v", err)
	assert.Equal(t, errors2.RotateSourceKey.Code, serverErr.Code)
	require.NoError(t, env.svc.VerifySourceKey(env.ctx, env.org, added.Source, added.APIKey),
		"a failed rotation keeps the old key")
}

func TestKeyHelpers(t *testing.T) {
	key := model.APIKeyPrefix + strings.Repeat("A", 39) + "wxyz"
	assert.Equal(t, "cds_sk_…wxyz", keyHint(key))
	assert.True(t, keyMatches(key, hashAPIKey(key)))
	assert.False(t, keyMatches(key, strings.ToUpper(hashAPIKey(key))), "the hash is compared as stored")
	assert.False(t, keyMatches(key, ""))

	previous := randomSource
	t.Cleanup(func() { randomSource = previous })
	randomSource = io.LimitReader(strings.NewReader(strings.Repeat("x", 31)), 31)
	_, _, err := newAPIKey("s", "o")
	assert.Error(t, err, "a short read is a failure, not a shorter key")
}
