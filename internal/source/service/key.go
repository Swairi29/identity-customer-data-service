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
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"

	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	"github.com/wso2/identity-customer-data-service/internal/organization/suborg"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/source/store"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

// A source authenticates its profile calls with an API key: APIKeyPrefix and 32 random bytes in unpadded
// base64url. CDS returns the key once, when it is generated, and stores only its SHA-256 in hex and a hint.
// Neither the key nor its hash is logged or put in an error.

const (
	apiKeyRandomBytes = 32
	keyHintSuffix     = 4
	keyHintEllipsis   = "…"
)

// randomSource is where keys get their randomness. Tests replace it to make the generation fail.
var randomSource io.Reader = rand.Reader

// newAPIKey generates a key and the credential to store for it.
func newAPIKey(sourceID, orgID string) (model.SourceKey, model.SourceCredential, error) {
	random := make([]byte, apiKeyRandomBytes)
	if _, err := io.ReadFull(randomSource, random); err != nil {
		return model.SourceKey{}, model.SourceCredential{}, err
	}
	key := model.APIKeyPrefix + base64.RawURLEncoding.EncodeToString(random)
	hint := keyHint(key)
	return model.SourceKey{APIKey: key, Hint: hint}, model.SourceCredential{
		SourceID:  sourceID,
		OrgID:     orgID,
		KeyHash:   hashAPIKey(key),
		KeyHint:   hint,
		CreatedAt: now(),
	}, nil
}

// hashAPIKey returns the SHA-256 of the key in lowercase hex, the form source_credentials.key_hash holds.
func hashAPIKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// keyHint returns APIKeyPrefix, an ellipsis and the last characters of the key. A key is ASCII, so the last
// bytes are the last characters.
func keyHint(key string) string {
	return model.APIKeyPrefix + keyHintEllipsis + key[len(key)-keyHintSuffix:]
}

// keyMatches reports whether the key hashes to the stored hash, in constant time.
func keyMatches(key, storedHash string) bool {
	return subtle.ConstantTimeCompare([]byte(hashAPIKey(key)), []byte(storedHash)) == 1
}

// RotateSourceKey generates a new API key for a source of the org and returns it; the old key stops working
// at once. A source without a key gets its first one. The source itself, updated_at included, does not
// change. An ID that is not a UUID gives a 400, an unknown one a 404, and a child organization a 403.
func (s *SourceService) RotateSourceKey(ctx context.Context, org orgModel.Ref, sourceID string) (
	*model.SourceKey, error) {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return nil, err
	}
	source, err := s.GetSource(ctx, org, sourceID)
	if err != nil {
		return nil, err
	}
	key, credential, err := newAPIKey(source.SourceID, org.ID)
	if err != nil {
		return nil, keyGenerationError(errors2.RotateSourceKey, err)
	}
	if err := store.ReplaceSourceCredential(ctx, credential); err != nil {
		return nil, err
	}
	return &key, nil
}

// VerifySourceKey checks the key a profile call sent for its ?source= source. A missing key, a wrong one, the
// key of another source, or a source without a key gives a 401 (CDS-18017). The message never repeats the
// key, and does not say which of the wrong cases it was.
func (s *SourceService) VerifySourceKey(ctx context.Context, org orgModel.Ref, source model.Source,
	key string) error {
	if key == "" {
		return clientError(errors2.SourceKeyInvalid, http.StatusUnauthorized,
			fmt.Sprintf("The '%s' header is required with ?source=.", model.SourceKeyHeader))
	}
	storedHash, found, err := store.GetSourceKeyHash(ctx, source.SourceID, org.ID)
	if err != nil {
		return err
	}
	if !found || !keyMatches(key, storedHash) {
		return clientError(errors2.SourceKeyInvalid, http.StatusUnauthorized,
			fmt.Sprintf("The '%s' header is not the key of source '%s'.", model.SourceKeyHeader, source.SourceID))
	}
	return nil
}

// keyGenerationError is the server error for a key that could not be generated.
func keyGenerationError(code errors2.ErrorMessage, cause error) error {
	return errors2.NewServerError(errors2.ErrorMessage{
		Code:        code.Code,
		Message:     code.Message,
		Description: "Failed to generate the API key of the source.",
	}, cause)
}
