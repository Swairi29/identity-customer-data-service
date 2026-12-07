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
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/wso2/identity-customer-data-service/internal/source/model"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

// The checks of the Sources contract. trimLength and validIconURL answer only whether a value is valid;
// validateSourceRequest uses them and builds the client error, with the Sources error code and a description
// naming the field. A path or query ID is checked with utils.ParseUUID.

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

// invalidRequest is the 400 of a body that breaks the contract. The description names the field.
func invalidRequest(description string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.InvalidSourceRequest.Code,
		Message:     errors2.InvalidSourceRequest.Message,
		Description: description,
	}, http.StatusBadRequest)
}

// validateSourceRequest checks the body of POST /sources and returns the source to store, with the name and the
// description trimmed. The IDs and times are left for the caller to set.
func validateSourceRequest(req model.SourceRequest) (model.SourceRecord, error) {
	name, ok := trimLength(req.Name, 1, model.NameMaxLength)
	if !ok {
		return model.SourceRecord{}, invalidRequest(
			"The name must be 1 to 255 characters long, not counting spaces around it.")
	}
	if !req.Type.Valid() {
		return model.SourceRecord{}, invalidRequest(
			"The type must be one of WEBHOOK, APPLICATION or IDENTITY_PROVIDER.")
	}
	description, ok := trimLength(req.Description, 1, model.DescriptionMaxLength)
	if !ok {
		return model.SourceRecord{}, invalidRequest(
			"The description must be 1 to 1024 characters long, not counting spaces around it.")
	}

	iconURL := ""
	if req.IconURL.Set {
		if req.IconURL.Null || !validIconURL(req.IconURL.Value) {
			return model.SourceRecord{}, invalidRequest(
				"The icon_url must be an absolute https URL of at most 2048 characters.")
		}
		iconURL = req.IconURL.Value
	}

	if req.Permissions.Set {
		if req.Permissions.Null {
			return model.SourceRecord{}, invalidRequest("The permissions must be a list, not null.")
		}
		// Permissions are stored from Part 7 on. Until then a list with items is refused rather than dropped.
		if len(req.Permissions.Value) > 0 {
			return model.SourceRecord{}, errors2.NewClientError(errors2.ErrorMessage{
				Code:        errors2.InvalidSourcePermission.Code,
				Message:     errors2.InvalidSourcePermission.Message,
				Description: "Permissions are not supported yet.",
			}, http.StatusBadRequest)
		}
	}

	return model.SourceRecord{Name: name, Type: req.Type, Description: description, IconURL: iconURL}, nil
}
