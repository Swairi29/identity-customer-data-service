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

package apikey

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	base64URLPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	hexPattern       = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func TestGenerateValueFormat(t *testing.T) {
	value, hash, err := Generate()
	require.NoError(t, err)

	assert.Len(t, value, 50)
	assert.True(t, strings.HasPrefix(value, Prefix))

	encoded := strings.TrimPrefix(value, Prefix)
	assert.Len(t, encoded, 43)
	assert.Regexp(t, base64URLPattern, encoded, "only the unpadded base64url alphabet")
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	require.NoError(t, err)
	assert.Len(t, raw, randomBytes)

	assert.Equal(t, Hash(value), hash, "the hash returned is the hash of the value")
}

func TestGenerateValuesAreUnique(t *testing.T) {
	seen := make(map[string]bool, 1000)
	for range 1000 {
		value, _, err := Generate()
		require.NoError(t, err)
		require.False(t, seen[value], "a value was generated twice")
		seen[value] = true
	}
}

func TestHash(t *testing.T) {
	const value = "cds_sk_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	hash := Hash(value)

	assert.Regexp(t, hexPattern, hash, "64 lowercase hex characters")
	assert.Equal(t, hash, Hash(value), "the same value always gives the same hash")

	sum := sha256.Sum256([]byte(value))
	assert.Equal(t, hex.EncodeToString(sum[:]), hash, "the SHA-256 of the whole value, prefix included")

	assert.NotEqual(t, hash, Hash(value+"B"), "different values give different hashes")
	assert.NotEqual(t, hash, Hash(strings.TrimPrefix(value, Prefix)), "the prefix is part of what is hashed")
}
