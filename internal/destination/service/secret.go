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

// Package service holds the business rules of Destinations: validation, sealing of the secrets, IDs, timestamps,
// permission rules and the child-organization block.
package service

import (
	"errors"
	"fmt"
	"sync"

	"github.com/wso2/identity-customer-data-service/internal/system/config"
	"github.com/wso2/identity-customer-data-service/internal/system/secrets"
)

// ErrNoEncryptionKey is returned when a secret has to be sealed or opened but destination.secrets.encryption_key
// is empty. The caller turns it into a 500 and logs it, so the operator sees which setting is missing.
var ErrNoEncryptionKey = errors.New("destination.secrets.encryption_key is empty, so CDS cannot seal or open " +
	"destination secrets; set DESTINATION_SECRETS_ENCRYPTION_KEY to the output of `openssl rand -base64 32`")

// The sealer is built once, the first time a secret is sealed or opened. The configuration is fixed for the life
// of the process, so the key is read and the AES key schedule is built only once. The variables are reset by the
// tests, which change the key.
var (
	sealerOnce   sync.Once
	cachedSealer *secrets.Sealer
	sealerErr    error
)

// sealer returns the sealer built from destination.secrets.encryption_key, or ErrNoEncryptionKey when the key is
// empty.
func sealer() (*secrets.Sealer, error) {
	sealerOnce.Do(func() {
		key := config.GetCDSRuntime().Config.Destination.Secrets.EncryptionKey
		if key == "" {
			sealerErr = ErrNoEncryptionKey
			return
		}
		cachedSealer, sealerErr = secrets.NewSealer(key)
	})
	return cachedSealer, sealerErr
}

// ValidateConfig checks destination.secrets.encryption_key at start. An empty key is allowed: destinations
// without a secret still work, and the server logs a warning. A key that is set but cannot build a sealer (not
// base64, or not 32 bytes) is an error, so the server stops at start rather than at the first destination saved.
func ValidateConfig(cfg config.Config) error {
	key := cfg.Destination.Secrets.EncryptionKey
	if key == "" {
		return nil
	}
	if _, err := secrets.NewSealer(key); err != nil {
		return fmt.Errorf("destination.secrets.encryption_key is set but not usable: %w", err)
	}
	return nil
}

// sealSecret seals a secret for storage. It returns the sealed value and the ID of the key it was sealed under;
// both are stored, in auth_secret and auth_secret_key_id.
func sealSecret(secret string) (sealed, keyID string, err error) {
	s, err := sealer()
	if err != nil {
		return "", "", err
	}
	sealed, err = s.Seal(secret)
	if err != nil {
		return "", "", fmt.Errorf("failed to seal the destination secret: %w", err)
	}
	return sealed, s.KeyID(), nil
}

// openSecret returns the secret that sealSecret sealed. keyID is the stored auth_secret_key_id; a value sealed
// under another key fails with secrets.ErrSealedUnderAnotherKey. No response ever returns a secret: this is for
// sending data to the destination, which comes later.
func openSecret(sealed, keyID string) (string, error) {
	s, err := sealer()
	if err != nil {
		return "", err
	}
	return s.Open(sealed, keyID)
}
