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

package model

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// The checks of the Sources contract. Each answers only whether a value is valid; the caller builds the client
// error, with the Sources error code and a description naming the field.

// uuidLength is the length of the 8-4-4-4-12 form of a UUID.
const uuidLength = 36

// ParseUUID accepts a UUID in its 8-4-4-4-12 form, in any case, and returns it in lower case. uuid.Parse also
// accepts the {…}, urn:uuid:… and 32-digit forms, which the contract's format: uuid does not, so the length is
// checked first.
func ParseUUID(s string) (string, bool) {
	if len(s) != uuidLength {
		return "", false
	}
	parsed, err := uuid.Parse(s)
	if err != nil {
		return "", false
	}
	return parsed.String(), true
}

// TrimLength trims the spaces around s and reports whether what remains is between minLength and maxLength
// characters long. It counts characters, not bytes: "é" is one character in two bytes. It returns the trimmed
// value, which is the one to store.
func TrimLength(s string, minLength, maxLength int) (string, bool) {
	trimmed := strings.TrimSpace(s)
	length := utf8.RuneCountInString(trimmed)
	return trimmed, length >= minLength && length <= maxLength
}

// ValidIconURL reports whether s is an absolute https URL of at most IconURLMaxLength characters.
func ValidIconURL(s string) bool {
	if s == "" || utf8.RuneCountInString(s) > IconURLMaxLength {
		return false
	}
	parsed, err := url.Parse(s)
	if err != nil {
		return false
	}
	// url.Parse lowercases the scheme, so HTTPS:// is accepted as https, as URL schemes are case-insensitive.
	return parsed.Scheme == "https" && parsed.Host != ""
}
