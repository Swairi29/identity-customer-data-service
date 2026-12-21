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

// Package apikey makes the API keys of sources and hashes them. A key value is shown to the client once, in the
// response that creates it; CDS stores only its hash.
package apikey

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

// Prefix starts every key value, so a leaked key is easy to recognize as a CDS source key.
const Prefix = "cds_sk_"

// randomBytes is the number of random bytes in a key: 256 bits, too many to guess.
const randomBytes = 32

// Generate returns a new key value and its hash. The value is 50 characters: the prefix and 32 random bytes in
// unpadded base64url (43 characters). Only the hash is to be stored.
func Generate() (value, hash string, err error) {
	raw := make([]byte, randomBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	value = Prefix + base64.RawURLEncoding.EncodeToString(raw)
	return value, Hash(value), nil
}

// Hash returns the SHA-256 of the whole value, prefix included, as 64 lowercase hex characters. A key has 256
// random bits, so a fast hash without a salt is enough: nobody can try every value.
func Hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
