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

// Package store persists sources, their API keys and their attribute permissions.
package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	profileStore "github.com/wso2/identity-customer-data-service/internal/profile/store"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	dbmodel "github.com/wso2/identity-customer-data-service/internal/system/database/model"
	"github.com/wso2/identity-customer-data-service/internal/system/database/provider"
	"github.com/wso2/identity-customer-data-service/internal/system/database/rows"
	"github.com/wso2/identity-customer-data-service/internal/system/database/scripts"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

// Errors the service turns into client errors.
var (
	// ErrNameTaken is returned when the organization already has a source with the name.
	ErrNameTaken = errors.New("the organization already has a source with this name")
)

// KeyRecord is an API key as CDS stores it. It holds the hash of the key, never the key itself.
type KeyRecord struct {
	KeyID     string
	Hash      string
	CreatedAt time.Time
}

// PermissionRecord is a permission to store: the ID of the schema attribute it is on, whose delete removes the
// permission, and its grants. Attribute is the path the request sent, for the response; it is not stored, so a
// rename of the schema attribute never leaves a stale path.
type PermissionRecord struct {
	Attribute   string
	AttributeID string
	Read        bool
	Write       bool
}

// serverError builds the error of a failed statement. The description is for the log; it never holds a key value
// or a key hash.
func serverError(message errors2.ErrorMessage, description string, err error) error {
	return errors2.NewServerError(errors2.ErrorMessage{
		Code:        message.Code,
		Message:     message.Message,
		Description: description,
	}, err)
}

// query runs one statement outside a transaction.
func query(ctx context.Context, message errors2.ErrorMessage, description string, q dbmodel.DBQuery,
	args ...interface{}) ([]map[string]interface{}, error) {
	dbClient, err := provider.NewDBProvider().GetDBClient()
	if err != nil {
		return nil, serverError(message, "Failed to get a database client for sources.", err)
	}
	defer func() { _ = dbClient.Close() }()

	results, err := dbClient.ExecuteQueryContext(ctx, q, args...)
	if err != nil {
		return nil, serverError(message, description, err)
	}
	return results, nil
}

// InTransaction runs work in one transaction, through the shared profileStore.RunInTransaction: all its
// statements are kept, or none, and a panic rolls back too. Every store call that work makes with the context it
// is given joins the transaction, so the service can hold a lock and apply its rules before it writes. An error
// of work is returned as it is; an error of the transaction itself (begin or commit) becomes a server error.
func InTransaction(ctx context.Context, message errors2.ErrorMessage, description string,
	work func(ctx context.Context) error) error {
	var workErr error
	err := profileStore.RunInTransaction(ctx, func(txCtx context.Context) error {
		workErr = work(txCtx)
		return workErr
	})
	if workErr != nil {
		return workErr
	}
	if err != nil {
		return serverError(message, "Failed to run the transaction to "+description+".", err)
	}
	return nil
}

// inTx runs the statements of fn in one transaction, as InTransaction does, giving fn the transaction itself.
func inTx(ctx context.Context, message errors2.ErrorMessage, description string,
	fn func(tx *dbmodel.Tx) error) error {
	return InTransaction(ctx, message, description, func(txCtx context.Context) error {
		return fn(dbmodel.TxFromContext(txCtx))
	})
}

// AddSource stores a source, its first API key and its permissions in one transaction: if any of them fails,
// nothing is stored. When the organization already has a source with the name, ErrNameTaken is returned.
func AddSource(ctx context.Context, source model.SourceRecord, key KeyRecord, grants []PermissionRecord) error {
	return inTx(ctx, errors2.AddSource, "add a source", func(tx *dbmodel.Tx) error {
		if _, err := tx.ExecContext(ctx, scripts.InsertSource, source.SourceID, source.OrgID, source.Name,
			string(source.Type), source.Description, database.NullIfEmpty(source.IconURL), source.CreatedAt,
			source.UpdatedAt); err != nil {
			// The source_id is a new random UUID, so the only unique value the insert can repeat is the name.
			if database.IsUniqueViolation(err) {
				return ErrNameTaken
			}
			return serverError(errors2.AddSource, "Failed to store the source.", err)
		}
		if _, err := tx.ExecContext(ctx, scripts.InsertSourceAPIKey, key.KeyID, source.SourceID, source.OrgID,
			key.Hash, key.CreatedAt); err != nil {
			return serverError(errors2.SourceAPIKey, "Failed to store the API key of the source.", err)
		}
		return insertPermissions(ctx, tx, source.SourceID, source.OrgID, grants)
	})
}

// GetSource returns a source of the organization, or nil when it has none with this ID.
func GetSource(ctx context.Context, sourceID, orgID string) (*model.SourceRecord, error) {
	results, err := query(ctx, errors2.GetSource, "Failed to fetch the source.", scripts.GetSource, sourceID, orgID)
	if err != nil {
		return nil, err
	}
	if len(results) == 0 {
		return nil, nil
	}
	return sourceRecordOf(results[0]), nil
}

// sourceRecordOf reads a row of every sources column, as GetSource and LockSource select them.
func sourceRecordOf(row map[string]interface{}) *model.SourceRecord {
	return &model.SourceRecord{
		SourceID:    rows.String(row, "source_id"),
		OrgID:       rows.String(row, "org_id"),
		Name:        rows.String(row, "name"),
		Type:        model.SourceType(rows.String(row, "type")),
		Description: rows.String(row, "description"),
		IconURL:     rows.String(row, "icon_url"),
		CreatedAt:   rows.Time(row, "created_at").UTC(),
		UpdatedAt:   rows.Time(row, "updated_at").UTC(),
	}
}

// UpdateSource changes a source of the organization in one transaction: it locks the source's row, lets change
// set the new values on it, and writes them. The lock makes two changes of the same source wait for each other,
// so neither overwrites a field the other changed. permissions nil leaves the source's permissions as they are;
// a list, possibly empty, replaces them all in the same transaction. It returns the stored source; nil when the
// organization has no source with this ID, and then nothing is written; or ErrNameTaken when another source of
// the organization has the new name, and then nothing is changed, the permissions included.
func UpdateSource(ctx context.Context, sourceID, orgID string, permissions *[]PermissionRecord,
	change func(source *model.SourceRecord)) (*model.SourceRecord, error) {
	var updated *model.SourceRecord
	err := inTx(ctx, errors2.UpdateSource, "update a source", func(tx *dbmodel.Tx) error {
		// The lock is read through query, with the transaction in the context, so its row comes back in the
		// same form as every other read of this store.
		results, err := query(dbmodel.ContextWithTx(ctx, tx), errors2.UpdateSource, "Failed to lock the source.",
			scripts.LockSource, sourceID, orgID)
		if err != nil {
			return err
		}
		if len(results) == 0 {
			return nil
		}
		source := sourceRecordOf(results[0])
		change(source)
		if _, err := tx.ExecContext(ctx, scripts.UpdateSource, source.Name, source.Description,
			database.NullIfEmpty(source.IconURL), source.UpdatedAt, sourceID, orgID); err != nil {
			// source_id is not changed, so the only unique value the update can repeat is the name.
			if database.IsUniqueViolation(err) {
				return ErrNameTaken
			}
			return serverError(errors2.UpdateSource, "Failed to update the source.", err)
		}
		if permissions != nil {
			if _, err := tx.ExecContext(ctx, scripts.DeleteSourcePermissions, sourceID); err != nil {
				return serverError(errors2.SourcePermissions, "Failed to delete the permissions of the source.", err)
			}
			if err := insertPermissions(ctx, tx, sourceID, orgID, *permissions); err != nil {
				return err
			}
		}
		updated = source
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// GetAllSources returns the sources of the organization, newest first, as the short summaries the list shows.
// It returns an empty list, never nil, so the response is [] when there are none.
func GetAllSources(ctx context.Context, orgID string) ([]model.Source, error) {
	results, err := query(ctx, errors2.ListSources, "Failed to list the sources.", scripts.GetAllSources, orgID)
	if err != nil {
		return nil, err
	}
	sources := make([]model.Source, 0, len(results))
	for _, row := range results {
		sources = append(sources, model.Source{
			SourceID:    rows.String(row, "source_id"),
			Name:        rows.String(row, "name"),
			Type:        model.SourceType(rows.String(row, "type")),
			Description: rows.String(row, "description"),
			IconURL:     rows.String(row, "icon_url"),
		})
	}
	return sources, nil
}

// DeleteSource soft deletes a source of the organization in one transaction: it locks the source, deletes its
// permissions and API keys, so its keys stop working at once, and marks its row as deleted at deletedAt. The row is
// kept, and its name can be used again. The source is locked before its keys, as a key change does, so the two
// never deadlock. Deleting a source that does not exist, is already deleted, or belongs to another organization
// changes nothing and is not an error.
func DeleteSource(ctx context.Context, sourceID, orgID string, deletedAt time.Time) error {
	return inTx(ctx, errors2.DeleteSource, "delete a source", func(tx *dbmodel.Tx) error {
		locked, err := query(dbmodel.ContextWithTx(ctx, tx), errors2.DeleteSource, "Failed to lock the source.",
			scripts.LockSource, sourceID, orgID)
		if err != nil || len(locked) == 0 {
			return err
		}
		if _, err := tx.ExecContext(ctx, scripts.DeleteSourcePermissions, sourceID); err != nil {
			return serverError(errors2.DeleteSource, "Failed to delete the permissions of the source.", err)
		}
		if _, err := tx.ExecContext(ctx, scripts.DeleteSourceAPIKeys, sourceID, orgID); err != nil {
			return serverError(errors2.DeleteSource, "Failed to delete the API keys of the source.", err)
		}
		if _, err := tx.ExecContext(ctx, scripts.SoftDeleteSource, deletedAt, sourceID, orgID); err != nil {
			return serverError(errors2.DeleteSource, "Failed to delete the source.", err)
		}
		return nil
	})
}

// GetSourcePermissions returns the permissions of a source of the organization, sorted by attribute, as the
// schema attributes are now (see permissionsOf). It returns an empty list, never nil, when the source has none or
// belongs to another organization, so a response shows "permissions": [].
func GetSourcePermissions(ctx context.Context, sourceID, orgID string) ([]model.SourcePermission, error) {
	results, err := query(ctx, errors2.GetSource, "Failed to fetch the permissions of the source.",
		scripts.GetSourcePermissions, sourceID, orgID)
	if err != nil {
		return nil, err
	}
	return permissionsOf(results), nil
}

// permissionsOf reads the rows of GetSourcePermissions. Each permission takes its path from the schema attribute
// as it is now, so a renamed attribute shows its new name, and grants only what the attribute allows now (see
// currentGrants), so a change of its mutability takes effect at once. A permission whose attribute was renamed out
// of what a permission can be on (a name of another scope, a sub-attribute, or a path over 255 characters) grants
// nothing and is left out, as the contract allows only such paths. It sorts in Go, not in SQL: the path is built
// here, and a database collation can skip "_" and "." when it compares.
func permissionsOf(results []map[string]interface{}) []model.SourcePermission {
	permissions := make([]model.SourcePermission, 0, len(results))
	for _, row := range results {
		scope, name := rows.String(row, "scope"), rows.String(row, "attribute_name")
		path := pathOf(scope, name, rows.String(row, "application_identifier"))
		if !strings.HasPrefix(name, scope+".") || !model.ValidAttributePath(path) {
			continue
		}
		read, write := currentGrants(rows.Bool(row, "can_read"), rows.Bool(row, "can_write"), scope,
			rows.String(row, "mutability"))
		if !read && !write {
			continue
		}
		permissions = append(permissions, model.SourcePermission{Attribute: path, Read: read, Write: write})
	}
	model.SortPermissions(permissions)
	return permissions
}

// pathOf builds the contract path of a schema attribute. The schema stores application_data.mobile_app.theme as
// the name application_data.theme with the application mobile_app.
func pathOf(scope, name, app string) string {
	if scope == constants.ApplicationData {
		return constants.ApplicationData + "." + app + "." + strings.TrimPrefix(name, constants.ApplicationData+".")
	}
	return name
}

// currentGrants applies the write rules of a permission to its stored grants, with the schema attribute as it is
// now. A permission is checked against the rules when it is stored, but the attribute can change after: one made
// readOnly loses write, one made writeOnly loses read, and write without read is kept only on a writeOnly
// attribute. The stored row is not changed, so a permission never grants more than its attribute allows now.
func currentGrants(read, write bool, scope, mutability string) (bool, bool) {
	if mutability == constants.MutabilityWriteOnly {
		read = false
	}
	if scope == constants.IdentityAttributes || mutability == constants.MutabilityReadOnly ||
		(!read && mutability != constants.MutabilityWriteOnly) {
		write = false
	}
	return read, write
}

// ReplaceSourcePermissions replaces every permission of a source of the organization with grants, in one
// transaction, and sets the source's updated_at. It returns the stored permissions, sorted; nil when the
// organization has no source with this ID, and then nothing is changed.
func ReplaceSourcePermissions(ctx context.Context, sourceID, orgID string, grants []PermissionRecord,
	updatedAt time.Time) ([]model.SourcePermission, error) {
	return changePermissions(ctx, sourceID, orgID, updatedAt, func(tx *dbmodel.Tx) error {
		if _, err := tx.ExecContext(ctx, scripts.DeleteSourcePermissions, sourceID); err != nil {
			return serverError(errors2.SourcePermissions, "Failed to delete the permissions of the source.", err)
		}
		return insertPermissions(ctx, tx, sourceID, orgID, grants)
	})
}

// PatchSourcePermissions stores grants, removes the permissions on the schema attributes whose IDs are in removes
// and leaves the
// others, in one transaction, and sets the source's updated_at. A grant replaces a stored permission on the same
// attribute. Removing an attribute the source has no permission on is not an error. It returns the stored
// permissions, sorted; nil when the organization has no source with this ID, and then nothing is changed.
func PatchSourcePermissions(ctx context.Context, sourceID, orgID string, grants []PermissionRecord, removes []string,
	updatedAt time.Time) ([]model.SourcePermission, error) {
	return changePermissions(ctx, sourceID, orgID, updatedAt, func(tx *dbmodel.Tx) error {
		// A grant replaces a stored permission by a delete and an insert, which works the same on every
		// database. The lock on the source keeps another change from coming in between.
		attributeIDs := slices.Clone(removes)
		for _, grant := range grants {
			attributeIDs = append(attributeIDs, grant.AttributeID)
		}
		if err := deletePermissionsOn(ctx, tx, sourceID, attributeIDs); err != nil {
			return err
		}
		return insertPermissions(ctx, tx, sourceID, orgID, grants)
	})
}

// changePermissions runs change in one transaction that first locks the source's row, so two changes of the
// permissions of the same source wait for each other. Then it sets updated_at and reads the permissions back.
// It returns nil, and runs nothing more, when the organization has no source with this ID.
func changePermissions(ctx context.Context, sourceID, orgID string, updatedAt time.Time,
	change func(tx *dbmodel.Tx) error) ([]model.SourcePermission, error) {
	var stored []model.SourcePermission
	err := inTx(ctx, errors2.SourcePermissions, "change the permissions of a source", func(tx *dbmodel.Tx) error {
		txCtx := dbmodel.ContextWithTx(ctx, tx)
		locked, err := query(txCtx, errors2.SourcePermissions, "Failed to lock the source.", scripts.LockSource,
			sourceID, orgID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return nil
		}
		if err := change(tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, scripts.TouchSource, updatedAt, sourceID, orgID); err != nil {
			return serverError(errors2.SourcePermissions, "Failed to set the updated_at of the source.", err)
		}
		results, err := query(txCtx, errors2.SourcePermissions, "Failed to read the permissions of the source.",
			scripts.GetSourcePermissions, sourceID, orgID)
		if err != nil {
			return err
		}
		stored = permissionsOf(results)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return stored, nil
}

// permissionBatchSize is the most permissions one statement writes or deletes. It keeps an IN list under
// Oracle's 1000 expressions and a statement under SQL Server's 2100 parameters.
const permissionBatchSize = 500

// insertPermissions stores the grants of a source inside a transaction, a batch per statement. A schema attribute
// deleted after it was checked fails its foreign key here, and the whole transaction is rolled back.
func insertPermissions(ctx context.Context, tx *dbmodel.Tx, sourceID, orgID string, grants []PermissionRecord) error {
	batchSize := min(permissionBatchSize, database.MaxRowsPerStatement(tx.DBType(), 5))
	for batch := range slices.Chunk(grants, batchSize) {
		values := make([]string, len(batch))
		args := make([]interface{}, 0, 5*len(batch))
		for i, grant := range batch {
			values[i] = fmt.Sprintf("($%d, $%d, $%d, $%d, $%d)", 5*i+1, 5*i+2, 5*i+3, 5*i+4, 5*i+5)
			args = append(args, sourceID, grant.AttributeID, orgID, grant.Read, grant.Write)
		}
		query := scripts.InsertSourcePermissions.Format(strings.Join(values, ", "))
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return serverError(errors2.SourcePermissions, "Failed to store the permissions of the source.", err)
		}
	}
	return nil
}

// deletePermissionsOn deletes the permissions of a source on the schema attributes inside a transaction, a batch
// per statement. An attribute the source has no permission on is skipped.
func deletePermissionsOn(ctx context.Context, tx *dbmodel.Tx, sourceID string, attributeIDs []string) error {
	for batch := range slices.Chunk(attributeIDs, permissionBatchSize) {
		placeholders := make([]string, len(batch))
		args := make([]interface{}, 0, 1+len(batch))
		args = append(args, sourceID)
		for i, attributeID := range batch {
			placeholders[i] = fmt.Sprintf("$%d", i+2)
			args = append(args, attributeID)
		}
		query := scripts.DeleteSourcePermissionsOn.Format(strings.Join(placeholders, ", "))
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return serverError(errors2.SourcePermissions, "Failed to delete the permissions of the source.", err)
		}
	}
	return nil
}

// GetSourceAPIKeys returns the key IDs of a source of the organization, the latest first. It returns an empty list
// when the organization has no source with this ID: every source has at least one key.
func GetSourceAPIKeys(ctx context.Context, sourceID, orgID string) ([]string, error) {
	results, err := query(ctx, errors2.GetSource, "Failed to list the API keys of the source.",
		scripts.GetSourceAPIKeys, sourceID, orgID)
	if err != nil {
		return nil, err
	}
	return keyIDsOf(results), nil
}

// keyIDsOf reads the key IDs of the rows of GetSourceAPIKeys, in their order.
func keyIDsOf(results []map[string]interface{}) []string {
	keyIDs := make([]string, 0, len(results))
	for _, row := range results {
		keyIDs = append(keyIDs, rows.String(row, "key_id"))
	}
	return keyIDs
}

// The API key statements below are single steps. The service runs them in one InTransaction and applies the
// key rules between them: it locks the source first, then reads its keys with a lock, so two changes of the keys
// of one source wait for each other, and a key change and a source delete (the source row, then its keys)
// take their locks in the same order and never deadlock.

// LockSource locks the row of a source of the organization until the transaction in ctx ends. It returns false,
// and locks nothing, when the organization has no source with this ID.
func LockSource(ctx context.Context, sourceID, orgID string) (bool, error) {
	locked, err := query(ctx, errors2.SourceAPIKey, "Failed to lock the source.", scripts.LockSource, sourceID,
		orgID)
	if err != nil {
		return false, err
	}
	return len(locked) > 0, nil
}

// GetSourceOfAPIKey returns the source of an API key of the organization, without a lock, or "" when the
// organization has no key with this ID. A key delete reads it to know which source to lock.
func GetSourceOfAPIKey(ctx context.Context, keyID, orgID string) (string, error) {
	found, err := query(ctx, errors2.SourceAPIKey, "Failed to find the source of the API key.",
		scripts.GetSourceOfAPIKey, keyID, orgID)
	if err != nil || len(found) == 0 {
		return "", err
	}
	return rows.String(found[0], "source_id"), nil
}

// LockSourceAPIKeys returns the key IDs of a source of the organization, the latest first, and locks their rows
// until the transaction in ctx ends. It is a locking read so that it sees the latest keys, even on MySQL after a
// plain read in the same transaction.
func LockSourceAPIKeys(ctx context.Context, sourceID, orgID string) ([]string, error) {
	results, err := query(ctx, errors2.SourceAPIKey, "Failed to lock the API keys of the source.",
		scripts.LockSourceAPIKeys, sourceID, orgID)
	if err != nil {
		return nil, err
	}
	return keyIDsOf(results), nil
}

// InsertSourceAPIKey stores an API key of a source: its hash, never the key itself.
func InsertSourceAPIKey(ctx context.Context, sourceID, orgID string, key KeyRecord) error {
	_, err := query(ctx, errors2.SourceAPIKey, "Failed to store the API key of the source.",
		scripts.InsertSourceAPIKey, key.KeyID, sourceID, orgID, key.Hash, key.CreatedAt)
	return err
}

// DeleteSourceAPIKey deletes an API key of the organization.
func DeleteSourceAPIKey(ctx context.Context, keyID, orgID string) error {
	_, err := query(ctx, errors2.SourceAPIKey, "Failed to delete the API key.", scripts.DeleteSourceAPIKey, keyID,
		orgID)
	return err
}
