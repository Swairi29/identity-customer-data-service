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

// Package service holds the business rules of Sources: validation, IDs, timestamps, API keys, permission rules and
// the child-organization block.
package service

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/wso2/identity-customer-data-service/internal/source/model"
)

// The field checks of the Sources contract. Each answers only whether a value is valid; the caller builds the
// client error, with the Sources error code and a description naming the field. A path or query ID is checked
// with utils.ParseUUID.

// trimLength trims the spaces around s and reports whether what remains is between minLength and maxLength
// characters long. It counts characters, not bytes: "é" is one character in two bytes. It returns the trimmed
// value, which is the one to store.
func trimLength(s string, minLength, maxLength int) (string, bool) {
	trimmed := strings.TrimSpace(s)
	length := utf8.RuneCountInString(trimmed)
	return trimmed, length >= minLength && length <= maxLength
}

// validIconURL reports whether s is an absolute https URL of at most model.IconURLMaxLength characters.
func validIconURL(s string) bool {
	if s == "" || utf8.RuneCountInString(s) > model.IconURLMaxLength {
		return false
	}
	parsed, err := url.Parse(s)
	if err != nil {
		return false
	}
	// url.Parse lowercases the scheme, so HTTPS:// is accepted as https, as URL schemes are case-insensitive.
	return parsed.Scheme == "https" && parsed.Host != ""
}
