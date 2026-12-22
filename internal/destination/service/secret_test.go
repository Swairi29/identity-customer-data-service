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
	"errors"
	"sync"
	"testing"

	"github.com/wso2/identity-customer-data-service/internal/system/config"
)

// testKey is 32 zero bytes, base64 encoded.
const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// useKey sets destination.secrets.encryption_key for one test, and forgets the cached sealer before and after it.
func useKey(t *testing.T, key string) {
	t.Helper()
	_ = config.InitializeCDSRuntime(t.TempDir(), &config.Config{})
	saved := config.GetCDSRuntime().Config
	reset := func() { sealerOnce, cachedSealer, sealerErr = sync.Once{}, nil, nil }
	t.Cleanup(func() {
		config.GetCDSRuntime().Config = saved
		reset()
	})
	config.GetCDSRuntime().Config.Destination.Secrets.EncryptionKey = key
	reset()
}

func TestSealSecretRoundTrip(t *testing.T) {
	useKey(t, testKey)

	sealed, keyID, err := sealSecret("example-api-key-1")
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if sealed == "example-api-key-1" || keyID == "" {
		t.Fatalf("expected a sealed value and a key ID, got %q and %q", sealed, keyID)
	}
	opened, err := openSecret(sealed, keyID)
	if err != nil || opened != "example-api-key-1" {
		t.Fatalf("expected the secret back, got %q, %v", opened, err)
	}
}

func TestSealSecretWithoutKey(t *testing.T) {
	useKey(t, "")

	if _, _, err := sealSecret("example-api-key-1"); !errors.Is(err, ErrNoEncryptionKey) {
		t.Fatalf("expected ErrNoEncryptionKey, got %v", err)
	}
}

func TestValidateConfig(t *testing.T) {
	cases := map[string]struct {
		key     string
		wantErr bool
	}{
		"empty key is allowed": {key: ""},
		"valid key":            {key: testKey},
		"not base64":           {key: "not base64!", wantErr: true},
		"wrong length":         {key: "AAAA", wantErr: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var cfg config.Config
			cfg.Destination.Secrets.EncryptionKey = tc.key
			if err := ValidateConfig(cfg); (err != nil) != tc.wantErr {
				t.Fatalf("wantErr %v, got %v", tc.wantErr, err)
			}
		})
	}
}
