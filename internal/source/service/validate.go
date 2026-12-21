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
	"fmt"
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

// trimLength trims the spaces around s and reports whether what remains is 1 to maxLength characters long: the
// contract's name and description are both "1 to n characters after trimming". It counts characters, not bytes:
// "é" is one character in two bytes. It returns the trimmed value, which is the one to store.
func trimLength(s string, maxLength int) (string, bool) {
	trimmed := strings.TrimSpace(s)
	length := utf8.RuneCountInString(trimmed)
	return trimmed, length >= 1 && length <= maxLength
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

// The descriptions of the 400s that POST and PATCH share, so both name a field the same way.
const (
	nameRule        = "The name must be 1 to 255 characters long, not counting spaces around it."
	descriptionRule = "The description must be 1 to 1024 characters long, not counting spaces around it."
	iconURLRule     = "The icon_url must be an absolute https URL of at most 2048 characters."
	permissionsNull = "The permissions must be a list, not null."
)

// The descriptions of the 400s of a /sources/{sourceId}/permissions body.
const (
	permissionsRequired = "The body must have a permissions list."
	operationsRequired  = "The body must have an operations list with at least one operation."
	operationOpInvalid  = "Operation %d must have an op of 'add' or 'remove'."
	operationValueEmpty = "Operation %d must have a value list with at least one attribute path."
)

// invalidRequest is the 400 of a body that breaks the contract. The description names the field.
func invalidRequest(description string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.InvalidSourceRequest.Code,
		Message:     errors2.InvalidSourceRequest.Message,
		Description: description,
	}, http.StatusBadRequest)
}

// checkPermissions applies the permissions rule that POST and PATCH share: a list that was sent cannot be null.
// The entries themselves are checked against the profile schema by resolvePermissions.
func checkPermissions(permissions model.Optional[[]string]) error {
	if permissions.Set && permissions.Null {
		return invalidRequest(permissionsNull)
	}
	return nil
}

// validateSourceRequest checks the body of POST /sources and returns the source to store, with the name and the
// description trimmed. The IDs and times are left for the caller to set.
func validateSourceRequest(req model.SourceRequest) (model.SourceRecord, error) {
	name, ok := trimLength(req.Name, model.NameMaxLength)
	if !ok {
		return model.SourceRecord{}, invalidRequest(nameRule)
	}
	if !req.Type.Valid() {
		return model.SourceRecord{}, invalidRequest(
			"The type must be WEBHOOK or APPLICATION.")
	}
	description, ok := trimLength(req.Description, model.DescriptionMaxLength)
	if !ok {
		return model.SourceRecord{}, invalidRequest(descriptionRule)
	}

	iconURL := ""
	if req.IconURL.Set {
		if req.IconURL.Null || !validIconURL(req.IconURL.Value) {
			return model.SourceRecord{}, invalidRequest(iconURLRule)
		}
		iconURL = req.IconURL.Value
	}

	if err := checkPermissions(req.Permissions); err != nil {
		return model.SourceRecord{}, err
	}

	return model.SourceRecord{Name: name, Type: req.Type, Description: description, IconURL: iconURL}, nil
}

// sourceChanges is what a valid PATCH changes. A nil field is left as it is.
type sourceChanges struct {
	// Name is the new name, trimmed.
	Name *string
	// Description is the new description, trimmed.
	Description *string
	// IconURL is the new icon URL; "" removes the icon.
	IconURL *string
}

// validatePatch checks the body of PATCH /sources/{sourceId} and returns what it changes. A field left out stays
// as it is; null removes the icon and is refused for the name, the description and the permissions.
func validatePatch(patch model.SourcePatch) (sourceChanges, error) {
	var changes sourceChanges
	// "{}" decodes without an error, so the contract's minProperties: 1 is checked here.
	if patch.IsEmpty() {
		return changes, invalidRequest("The body must change at least one field.")
	}

	if patch.Name.Set {
		if patch.Name.Null {
			return changes, invalidRequest("The name cannot be null.")
		}
		name, ok := trimLength(patch.Name.Value, model.NameMaxLength)
		if !ok {
			return changes, invalidRequest(nameRule)
		}
		changes.Name = &name
	}

	if patch.Description.Set {
		if patch.Description.Null {
			return changes, invalidRequest("The description cannot be null.")
		}
		description, ok := trimLength(patch.Description.Value, model.DescriptionMaxLength)
		if !ok {
			return changes, invalidRequest(descriptionRule)
		}
		changes.Description = &description
	}

	if patch.IconURL.Set {
		iconURL := "" // null removes the icon
		if !patch.IconURL.Null {
			if !validIconURL(patch.IconURL.Value) {
				return changes, invalidRequest(iconURLRule)
			}
			iconURL = patch.IconURL.Value
		}
		changes.IconURL = &iconURL
	}

	if err := checkPermissions(patch.Permissions); err != nil {
		return changes, err
	}
	return changes, nil
}

// validatePermissionPatch checks the shape of a PATCH /sources/{sourceId}/permissions body: an operations list of
// at least one operation, each with an op of add or remove and a value of at least one path. It returns the paths
// of the add operations and those of the remove operations, in the order sent; resolvePatch checks the paths.
func validatePermissionPatch(req model.SourcePermissionPatch) (add, remove []string, err error) {
	if !req.Operations.Set || req.Operations.Null || len(req.Operations.Value) == 0 {
		return nil, nil, invalidRequest(operationsRequired)
	}
	for i, operation := range req.Operations.Value {
		// Operations are counted from 1 in the descriptions.
		if operation.Op != model.PermissionOpAdd && operation.Op != model.PermissionOpRemove {
			return nil, nil, invalidRequest(fmt.Sprintf(operationOpInvalid, i+1))
		}
		if !operation.Value.Set || operation.Value.Null || len(operation.Value.Value) == 0 {
			return nil, nil, invalidRequest(fmt.Sprintf(operationValueEmpty, i+1))
		}
		if operation.Op == model.PermissionOpAdd {
			add = append(add, operation.Value.Value...)
		} else {
			remove = append(remove, operation.Value.Value...)
		}
	}
	return add, remove, nil
}
