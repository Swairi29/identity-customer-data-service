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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

const lowerUUID = "3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90"

// notUUIDs are IDs every entry point rejects, including the forms uuid.Parse accepts on its own.
var notUUIDs = []string{
	"",
	"abc123",
	"3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e9",   // one character short
	"3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e900", // one character long
	"3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e9g",  // not hex
	"3f6c2a1e8b4d4c7a9e2f1d5b6a7c8e90",      // no hyphens
	"{3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90}",
	"urn:uuid:3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90",
	" 3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e9",
}

func TestCanonicalUUID(t *testing.T) {
	for _, raw := range []string{lowerUUID, strings.ToUpper(lowerUUID), "3F6c2A1e-8B4d-4C7a-9E2f-1D5b6A7c8E90"} {
		id, ok := canonicalUUID(raw)
		assert.True(t, ok, raw)
		assert.Equal(t, lowerUUID, id, "%s is returned lowercase", raw)
	}
	for _, raw := range notUUIDs {
		id, ok := canonicalUUID(raw)
		assert.False(t, ok, "%q is not accepted", raw)
		assert.Empty(t, id, raw)
	}
}
