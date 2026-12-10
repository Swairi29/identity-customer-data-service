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
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	"github.com/wso2/identity-customer-data-service/internal/organization/suborg"
	"github.com/wso2/identity-customer-data-service/internal/source/apikey"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/source/store"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

// SourceServiceInterface is what the handlers call.
type SourceServiceInterface interface {
	AddSource(ctx context.Context, org orgModel.Ref, req model.SourceRequest) (*model.SourceCreated, error)
	GetSource(ctx context.Context, org orgModel.Ref, sourceID string) (*model.SourceDetails, error)
	GetAllSources(ctx context.Context, org orgModel.Ref) ([]model.Source, error)
	DeleteSource(ctx context.Context, org orgModel.Ref, sourceID string) error
	PatchSource(ctx context.Context, org orgModel.Ref, sourceID string,
		patch model.SourcePatch) (*model.SourceUpdated, error)
	CreateSourceAPIKey(ctx context.Context, org orgModel.Ref, sourceID string) (*model.SourceAPIKeyList, error)
	GetSourceAPIKeys(ctx context.Context, org orgModel.Ref, sourceID string) (*model.SourceAPIKeyList, error)
	DeleteSourceAPIKey(ctx context.Context, org orgModel.Ref, keyID string) error
	GetSourcePermissions(ctx context.Context, org orgModel.Ref, sourceID string) (*model.SourcePermissionList, error)
	PutSourcePermissions(ctx context.Context, org orgModel.Ref, sourceID string,
		req model.SourcePermissionList) (*model.SourcePermissionList, error)
	PatchSourcePermissions(ctx context.Context, org orgModel.Ref, sourceID string,
		req model.SourcePermissionList) (*model.SourcePermissionList, error)
}

// SourceService is the default implementation.
type SourceService struct{}

// GetSourceService returns a new instance.
func GetSourceService() SourceServiceInterface {
	return &SourceService{}
}

// now is the time a source or a key is created, in UTC and cut to microseconds. The databases keep microseconds,
// so the time in the response to a create is the same as the time a later read returns.
func now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

// AddSource creates a source with its first API key and its permissions, in one transaction. A child organization
// cannot add one. The key value is in the response and nowhere else: only its hash is stored.
func (s *SourceService) AddSource(ctx context.Context, org orgModel.Ref,
	req model.SourceRequest) (*model.SourceCreated, error) {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return nil, err
	}
	source, err := validateSourceRequest(req)
	if err != nil {
		return nil, err
	}
	// The permissions are checked after the body and before the insert, so a body with a bad permission and a
	// taken name is a 400: nothing is compared with other sources until the request itself is valid.
	var permissions permissionChanges
	if req.Permissions.Set {
		if permissions, err = resolvePermissions(ctx, org.ID, req.Permissions.Value, replaceList); err != nil {
			return nil, err
		}
	}

	createdAt := now()
	key, keyValue, err := newKey(createdAt)
	if err != nil {
		return nil, err
	}
	source.SourceID = uuid.New().String()
	source.OrgID = org.ID
	source.CreatedAt = createdAt
	source.UpdatedAt = createdAt

	// Only the grants are stored: an entry with read: false and write: false is not stored.
	if err := store.AddSource(ctx, source, key, permissions.grants); err != nil {
		if errors.Is(err, store.ErrNameTaken) {
			return nil, nameTaken(source.Name)
		}
		return nil, err
	}

	return &model.SourceCreated{
		SourceID:      source.SourceID,
		SourceDetails: detailsOf(source, permissionsOf(permissions.grants)),
		APIKeys:       keyEntries([]string{key.KeyID}, keyValue),
	}, nil
}

// GetSource returns a source of the organization with its permissions. A child organization sees only its own
// sources: one of its parent is not found.
func (s *SourceService) GetSource(ctx context.Context, org orgModel.Ref,
	sourceID string) (*model.SourceDetails, error) {
	source, err := store.GetSource(ctx, sourceID, org.ID)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, sourceNotFound(org, sourceID)
	}
	permissions, err := store.GetSourcePermissions(ctx, sourceID, org.ID)
	if err != nil {
		return nil, err
	}
	details := detailsOf(*source, permissions)
	return &details, nil
}

// GetAllSources returns the sources of the organization, newest first. A child organization sees only its own
// sources, and it cannot add any, so its list is empty.
func (s *SourceService) GetAllSources(ctx context.Context, org orgModel.Ref) ([]model.Source, error) {
	return store.GetAllSources(ctx, org.ID)
}

// DeleteSource soft deletes a source of the organization: its API keys and permissions are deleted, its row is
// kept as deleted and its name can be used again. A child organization
// cannot delete one. The call is idempotent: a source that does not exist is not an error, so there is no lookup
// first.
func (s *SourceService) DeleteSource(ctx context.Context, org orgModel.Ref, sourceID string) error {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return err
	}
	return store.DeleteSource(ctx, sourceID, org.ID, now())
}

// PatchSource changes the fields of a source that the patch sends, in one transaction, and returns the whole
// source. A child organization cannot change one. permissions, when sent, replaces the whole list; [] removes
// every permission. updated_at is set on every successful patch; source_id, type, created_at and the API keys
// never change. The body, permissions included, is checked before the source is looked up, so a bad body is a
// 400 even for a source that does not exist.
func (s *SourceService) PatchSource(ctx context.Context, org orgModel.Ref, sourceID string,
	patch model.SourcePatch) (*model.SourceUpdated, error) {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return nil, err
	}
	changes, err := validatePatch(patch)
	if err != nil {
		return nil, err
	}
	// nil leaves the stored permissions; a list, empty or not, replaces them. Only the grants are stored: an
	// entry with read: false and write: false is not stored, as on POST and PUT.
	var grants *[]store.PermissionRecord
	if patch.Permissions.Set {
		resolved, err := resolvePermissions(ctx, org.ID, patch.Permissions.Value, replaceList)
		if err != nil {
			return nil, err
		}
		grants = &resolved.grants
	}

	updatedAt := now()
	source, err := store.UpdateSource(ctx, sourceID, org.ID, grants, func(source *model.SourceRecord) {
		if changes.Name != nil {
			source.Name = *changes.Name
		}
		if changes.Description != nil {
			source.Description = *changes.Description
		}
		if changes.IconURL != nil {
			source.IconURL = *changes.IconURL
		}
		source.UpdatedAt = updatedAt
	})
	if err != nil {
		// Only a new name can clash: a source that keeps its name writes back a name no other source has.
		if errors.Is(err, store.ErrNameTaken) {
			return nil, nameTaken(*changes.Name)
		}
		return nil, err
	}
	if source == nil {
		return nil, sourceNotFound(org, sourceID)
	}

	permissions, err := store.GetSourcePermissions(ctx, sourceID, org.ID)
	if err != nil {
		return nil, err
	}
	return &model.SourceUpdated{SourceID: source.SourceID, SourceDetails: detailsOf(*source, permissions)}, nil
}

// CreateSourceAPIKey creates a new API key for a source of the organization and returns all its keys, the new one
// first with its value. A child organization cannot create one. The value is in the response and nowhere else:
// only its hash is stored. The source itself, updated_at included, does not change.
func (s *SourceService) CreateSourceAPIKey(ctx context.Context, org orgModel.Ref,
	sourceID string) (*model.SourceAPIKeyList, error) {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return nil, err
	}
	key, keyValue, err := newKey(now())
	if err != nil {
		return nil, err
	}
	// The lock on the source makes parallel rotations count one after another, so a source never gets a third key.
	var keyIDs []string
	err = store.InTransaction(ctx, errors2.SourceAPIKey, "add an API key", func(ctx context.Context) error {
		found, err := store.LockSource(ctx, sourceID, org.ID)
		if err != nil {
			return err
		}
		if !found {
			return sourceNotFound(org, sourceID)
		}
		existing, err := store.LockSourceAPIKeys(ctx, sourceID, org.ID)
		if err != nil {
			return err
		}
		if len(existing) >= model.MaxAPIKeys {
			return errors2.NewClientError(errors2.SourceAPIKeyLimitReached, http.StatusConflict)
		}
		if err := store.InsertSourceAPIKey(ctx, sourceID, org.ID, key); err != nil {
			return err
		}
		keyIDs = append([]string{key.KeyID}, existing...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &model.SourceAPIKeyList{APIKeys: keyEntries(keyIDs, keyValue)}, nil
}

// GetSourceAPIKeys returns the API keys of a source of the organization, the latest first, without their values.
// Every source has at least one key, so no keys means the organization has no source with this ID.
func (s *SourceService) GetSourceAPIKeys(ctx context.Context, org orgModel.Ref,
	sourceID string) (*model.SourceAPIKeyList, error) {
	keyIDs, err := store.GetSourceAPIKeys(ctx, sourceID, org.ID)
	if err != nil {
		return nil, err
	}
	if len(keyIDs) == 0 {
		return nil, sourceNotFound(org, sourceID)
	}
	return &model.SourceAPIKeyList{APIKeys: keyEntries(keyIDs, "")}, nil
}

// DeleteSourceAPIKey deletes an API key of the organization; the source is found from the key. A child
// organization cannot delete one. The only key of a source is never deleted. After the delete, the other key is
// the latest, because latest is worked out from the keys that are left.
func (s *SourceService) DeleteSourceAPIKey(ctx context.Context, org orgModel.Ref, keyID string) error {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return err
	}
	// The source is locked before its keys, as a source delete locks them, so the two wait for each other instead
	// of deadlocking; and two deletes of the keys of one source cannot both pass the count.
	return store.InTransaction(ctx, errors2.SourceAPIKey, "delete an API key", func(ctx context.Context) error {
		sourceID, err := store.GetSourceOfAPIKey(ctx, keyID, org.ID)
		if err != nil {
			return err
		}
		if sourceID == "" {
			return keyNotFound(org, keyID)
		}
		found, err := store.LockSource(ctx, sourceID, org.ID)
		if err != nil {
			return err
		}
		if !found {
			return keyNotFound(org, keyID) // the source, and its keys with it, was deleted after the first read
		}
		keys, err := store.LockSourceAPIKeys(ctx, sourceID, org.ID)
		if err != nil {
			return err
		}
		if !slices.Contains(keys, keyID) {
			return keyNotFound(org, keyID) // another delete removed the key after the first read
		}
		if len(keys) == 1 {
			return errors2.NewClientError(errors2.SourceLastAPIKey, http.StatusConflict)
		}
		return store.DeleteSourceAPIKey(ctx, keyID, org.ID)
	})
}

// keyNotFound is the 404 of an API key the organization does not have.
func keyNotFound(org orgModel.Ref, keyID string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.SourceAPIKeyNotFound.Code,
		Message:     errors2.SourceAPIKeyNotFound.Message,
		Description: fmt.Sprintf("No API key with ID '%s' exists in organization '%s'.", keyID, org.Handle),
	}, http.StatusNotFound)
}

// GetSourcePermissions returns the permissions of a source of the organization, sorted by attribute. A child
// organization sees only its own sources: one of its parent is not found.
func (s *SourceService) GetSourcePermissions(ctx context.Context, org orgModel.Ref,
	sourceID string) (*model.SourcePermissionList, error) {
	source, err := store.GetSource(ctx, sourceID, org.ID)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, sourceNotFound(org, sourceID)
	}
	permissions, err := store.GetSourcePermissions(ctx, sourceID, org.ID)
	if err != nil {
		return nil, err
	}
	return &model.SourcePermissionList{Permissions: permissions}, nil
}

// PutSourcePermissions replaces every permission of a source of the organization with the list sent, in one
// transaction, and returns the stored list. A child organization cannot change one. An entry with read: false and
// write: false grants nothing and is not stored, so an empty list removes every permission. The body is checked
// before the source is looked up, so a bad body is a 400 even for a source that does not exist.
func (s *SourceService) PutSourcePermissions(ctx context.Context, org orgModel.Ref, sourceID string,
	req model.SourcePermissionList) (*model.SourcePermissionList, error) {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return nil, err
	}
	if req.Permissions == nil {
		return nil, invalidRequest(permissionsRequired)
	}
	changes, err := resolvePermissions(ctx, org.ID, req.Permissions, replaceList)
	if err != nil {
		return nil, err
	}
	stored, err := store.ReplaceSourcePermissions(ctx, sourceID, org.ID, changes.grants, now())
	return permissionListOf(org, sourceID, stored, err)
}

// PatchSourcePermissions changes only the attributes sent, in one transaction, and returns the full stored list:
// an entry that grants something is added or replaces the stored one, and an entry with read: false and
// write: false removes the attribute. A child organization cannot change one. The list must not be empty.
func (s *SourceService) PatchSourcePermissions(ctx context.Context, org orgModel.Ref, sourceID string,
	req model.SourcePermissionList) (*model.SourcePermissionList, error) {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return nil, err
	}
	if req.Permissions == nil {
		return nil, invalidRequest(permissionsRequired)
	}
	if len(req.Permissions) == 0 {
		return nil, invalidRequest(permissionsEmpty)
	}
	changes, err := resolvePermissions(ctx, org.ID, req.Permissions, patchList)
	if err != nil {
		return nil, err
	}
	stored, err := store.PatchSourcePermissions(ctx, sourceID, org.ID, changes.grants, changes.removes, now())
	return permissionListOf(org, sourceID, stored, err)
}

// permissionListOf builds the response of a permission change from what the store returned: nil permissions
// mean the organization has no source with this ID.
func permissionListOf(org orgModel.Ref, sourceID string, stored []model.SourcePermission,
	err error) (*model.SourcePermissionList, error) {
	if err != nil {
		return nil, err
	}
	if stored == nil {
		return nil, sourceNotFound(org, sourceID)
	}
	return &model.SourcePermissionList{Permissions: stored}, nil
}

// newKey makes a new API key created at createdAt. It returns the record to store, which holds only the hash, and
// the value, which goes only into the response that creates the key.
func newKey(createdAt time.Time) (store.KeyRecord, string, error) {
	value, hash, err := apikey.Generate()
	if err != nil {
		return store.KeyRecord{}, "", errors2.NewServerError(errors2.ErrorMessage{
			Code:        errors2.SourceAPIKey.Code,
			Message:     errors2.SourceAPIKey.Message,
			Description: "Failed to generate an API key.",
		}, err)
	}
	return store.KeyRecord{KeyID: uuid.New().String(), Hash: hash, CreatedAt: createdAt}, value, nil
}

// keyEntries builds the response entries of the key IDs of a source, which come the latest first. The first is the
// latest: latest is worked out here, in one place, and never stored. newValue, when set, is the value of the key
// just created, which is the first.
func keyEntries(keyIDs []string, newValue string) []model.SourceAPIKeyEntry {
	entries := make([]model.SourceAPIKeyEntry, 0, len(keyIDs))
	for i, keyID := range keyIDs {
		entry := model.SourceAPIKeyEntry{KeyID: keyID, Latest: i == 0}
		if i == 0 {
			entry.KeyValue = newValue
		}
		entries = append(entries, entry)
	}
	return entries
}

// sourceNotFound is the 404 of a source the organization does not have. It names the organization by its handle,
// as the contract example does.
func sourceNotFound(org orgModel.Ref, sourceID string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.SourceNotFound.Code,
		Message:     errors2.SourceNotFound.Message,
		Description: fmt.Sprintf("No source with ID '%s' exists in organization '%s'.", sourceID, org.Handle),
	}, http.StatusNotFound)
}

// nameTaken is the 409 of a name that another source of the organization already has.
func nameTaken(name string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.SourceAlreadyExists.Code,
		Message:     errors2.SourceAlreadyExists.Message,
		Description: fmt.Sprintf("A source named '%s' already exists in this organization.", name),
	}, http.StatusConflict)
}

// detailsOf builds the response details of a stored source.
func detailsOf(source model.SourceRecord, permissions []model.SourcePermission) model.SourceDetails {
	return model.SourceDetails{
		Name:        source.Name,
		Type:        source.Type,
		Description: source.Description,
		IconURL:     source.IconURL,
		Permissions: permissions,
		CreatedAt:   source.CreatedAt,
		UpdatedAt:   source.UpdatedAt,
	}
}

// permissionsOf builds the response list of stored grants, sorted as a read of the database returns them. It is
// never nil, so a response shows "permissions": [] when there are none.
func permissionsOf(grants []store.PermissionRecord) []model.SourcePermission {
	permissions := make([]model.SourcePermission, 0, len(grants))
	for _, grant := range grants {
		permissions = append(permissions, model.SourcePermission{
			Attribute: grant.Attribute, Read: grant.Read, Write: grant.Write,
		})
	}
	model.SortPermissions(permissions)
	return permissions
}
