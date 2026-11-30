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

// Package store persists the sources of an organization. Every statement filters by org_id, so one
// organization can never read or change the sources of another.
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	dbModel "github.com/wso2/identity-customer-data-service/internal/system/database/model"
	"github.com/wso2/identity-customer-data-service/internal/system/database/provider"
	"github.com/wso2/identity-customer-data-service/internal/system/database/rows"
	"github.com/wso2/identity-customer-data-service/internal/system/database/scripts"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
)

// ErrNameTaken is returned by a write that the datasource refused because another source of the org has
// the name, which happens when two requests race for it. The (org_id, name) constraint is the only one a
// write can break: source_id is a fresh UUID on insert, and an update does not change it.
var ErrNameTaken = errors.New("another source of the organization has this name")

// AddSource inserts a new source and its API key in one transaction, so a source is never stored without its
// key. A name the org already uses gives ErrNameTaken; any other failure a server error, and nothing is stored.
func AddSource(ctx context.Context, source model.Source, credential model.SourceCredential) error {
	action := fmt.Sprintf("inserting source %s", source.SourceID)
	dbClient, err := provider.NewDBProvider().GetDBClient()
	if err != nil {
		return serverError(errors2.AddSource, "Failed to get db client for "+action, err)
	}
	defer func() { _ = dbClient.Close() }()

	tx, err := dbClient.BeginTxContext(ctx)
	if err != nil {
		return serverError(errors2.AddSource, "Failed to begin transaction for "+action, err)
	}
	rollback := func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			log.GetLogger().Debug("Failed to roll back "+action, log.Error(rollbackErr))
		}
	}
	if _, err := tx.ExecContext(ctx, scripts.InsertSource, source.SourceID, source.OrgID, source.Name,
		string(source.Type), source.Description, source.IconURL, source.TransformationID, source.CreatedAt,
		source.UpdatedAt); err != nil {
		rollback()
		if database.IsUniqueViolation(err) {
			log.GetLogger().Debug("Name already taken while "+action, log.Error(err))
			return ErrNameTaken
		}
		return serverError(errors2.AddSource, "Failed to execute query for "+action, err)
	}
	if err := insertCredential(ctx, tx, credential); err != nil {
		rollback()
		return serverError(errors2.AddSource, "Failed to store the API key while "+action, err)
	}
	if err := tx.Commit(); err != nil {
		return serverError(errors2.AddSource, "Failed to commit "+action, err)
	}
	log.GetLogger().Info("Successfully inserted source: " + source.SourceID)
	return nil
}

// ReplaceSourceCredential replaces the API key of a source of the org, or gives a source without a key its
// first one. The old row is removed and the new one stored in one transaction, so the old key stops working
// when the new one starts. A failure gives a server error and leaves the old key in place.
func ReplaceSourceCredential(ctx context.Context, credential model.SourceCredential) error {
	err := inTx(ctx, errors2.RotateSourceKey, fmt.Sprintf("rotating the API key of source %s", credential.SourceID),
		func(tx *dbModel.Tx) error {
			if _, err := tx.ExecContext(ctx, scripts.DeleteSourceCredential, credential.SourceID,
				credential.OrgID); err != nil {
				return err
			}
			return insertCredential(ctx, tx, credential)
		})
	if err == nil {
		log.GetLogger().Info("Successfully rotated the API key of source: " + credential.SourceID)
	}
	return err
}

// GetSourceKeyHash returns the hash of the API key of a source of the org, and false when it has no key.
func GetSourceKeyHash(ctx context.Context, sourceID, orgID string) (string, bool, error) {
	results, err := execute(ctx, errors2.FetchSourceKey, fmt.Sprintf("fetching the API key of source %s", sourceID),
		scripts.GetSourceKeyHash, sourceID, orgID)
	if err != nil {
		return "", false, err
	}
	if len(results) == 0 {
		return "", false, nil
	}
	return rows.String(results[0], "key_hash"), true, nil
}

// insertCredential stores the hash and hint of a key inside tx. key_hash has no constraint, so a constraint
// error names at most the source_id, never the hash.
func insertCredential(ctx context.Context, tx *dbModel.Tx, credential model.SourceCredential) error {
	_, err := tx.ExecContext(ctx, scripts.InsertSourceCredential, credential.SourceID, credential.OrgID,
		credential.KeyHash, credential.KeyHint, credential.CreatedAt.UTC())
	return err
}

// GetSources returns every source of the org, newest first.
func GetSources(ctx context.Context, orgID string) ([]model.Source, error) {
	results, err := execute(ctx, errors2.FetchSources, "fetching sources", scripts.GetSourcesByOrg, orgID)
	if err != nil {
		return nil, err
	}
	sources := make([]model.Source, 0, len(results))
	for _, row := range results {
		sources = append(sources, scanSource(row))
	}
	return sources, nil
}

// GetSourceByID returns the source of the org with the given ID, or nil when there is none.
func GetSourceByID(ctx context.Context, sourceID, orgID string) (*model.Source, error) {
	return getOne(ctx, fmt.Sprintf("fetching source %s", sourceID), scripts.GetSourceByID, sourceID, orgID)
}

// GetSourceByName returns the source of the org with the given name, or nil when there is none.
func GetSourceByName(ctx context.Context, name, orgID string) (*model.Source, error) {
	return getOne(ctx, "fetching source by name", scripts.GetSourceByName, name, orgID)
}

// UpdateSource writes the name, description, icon URL and transformation of a source and sets its
// updated_at. A nil transformation ID stores NULL.
func UpdateSource(ctx context.Context, source model.Source) error {
	return writeSource(ctx, errors2.UpdateSource, fmt.Sprintf("updating source %s", source.SourceID),
		scripts.UpdateSource, source.Name, source.Description, source.IconURL, source.TransformationID,
		source.UpdatedAt, source.SourceID, source.OrgID)
}

// writeSource runs an insert or update of a source. A unique constraint violation gives ErrNameTaken; any
// other failure gives a server error with the given code.
func writeSource(ctx context.Context, code errors2.ErrorMessage, action string, query dbModel.DBQuery,
	args ...interface{}) error {
	dbClient, err := provider.NewDBProvider().GetDBClient()
	if err != nil {
		return serverError(code, "Failed to get db client for "+action, err)
	}
	defer func() { _ = dbClient.Close() }()

	if _, err := dbClient.ExecuteQueryContext(ctx, query, args...); err != nil {
		if database.IsUniqueViolation(err) {
			log.GetLogger().Debug("Name already taken while "+action, log.Error(err))
			return ErrNameTaken
		}
		return serverError(code, "Failed to execute query for "+action, err)
	}
	return nil
}

// DeleteSource removes the source of the org with the given ID. A missing source is not an error.
func DeleteSource(ctx context.Context, sourceID, orgID string) error {
	_, err := execute(ctx, errors2.DeleteSource, fmt.Sprintf("deleting source %s", sourceID),
		scripts.DeleteSource, sourceID, orgID)
	if err == nil {
		log.GetLogger().Info("Successfully deleted source: " + sourceID)
	}
	return err
}

func getOne(ctx context.Context, action string, query dbModel.DBQuery, args ...interface{}) (*model.Source, error) {
	results, err := execute(ctx, errors2.FetchSources, action, query, args...)
	if err != nil {
		return nil, err
	}
	if len(results) == 0 {
		return nil, nil
	}
	source := scanSource(results[0])
	return &source, nil
}

// inTx runs fn in a transaction, and rolls it back and returns a server error with the given code when
// any step fails.
func inTx(ctx context.Context, code errors2.ErrorMessage, action string, fn func(tx *dbModel.Tx) error) error {
	dbClient, err := provider.NewDBProvider().GetDBClient()
	if err != nil {
		return serverError(code, "Failed to get db client for "+action, err)
	}
	defer func() { _ = dbClient.Close() }()

	tx, err := dbClient.BeginTxContext(ctx)
	if err != nil {
		return serverError(code, "Failed to begin transaction for "+action, err)
	}
	if err := fn(tx); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			log.GetLogger().Debug("Failed to roll back "+action, log.Error(rollbackErr))
		}
		return serverError(code, "Failed to execute query for "+action, err)
	}
	if err := tx.Commit(); err != nil {
		return serverError(code, "Failed to commit "+action, err)
	}
	return nil
}

// execute runs one statement and turns a failure into a server error with the given code.
func execute(ctx context.Context, code errors2.ErrorMessage, action string, query dbModel.DBQuery,
	args ...interface{}) ([]map[string]interface{}, error) {
	logger := log.GetLogger()
	dbClient, err := provider.NewDBProvider().GetDBClient()
	if err != nil {
		return nil, serverError(code, "Failed to get db client for "+action, err)
	}
	defer func() { _ = dbClient.Close() }()

	results, err := dbClient.ExecuteQueryContext(ctx, query, args...)
	if err != nil {
		logger.Debug("Failed to execute query for "+action, log.Error(err))
		return nil, serverError(code, "Failed to execute query for "+action, err)
	}
	return results, nil
}

func serverError(code errors2.ErrorMessage, description string, err error) error {
	log.GetLogger().Debug(description, log.Error(err))
	return errors2.NewServerError(errors2.ErrorMessage{
		Code:        code.Code,
		Message:     code.Message,
		Description: description,
	}, err)
}

// scanSource reads one row without asserting column types, because each datasource returns its own types,
// and Oracle returns an empty description as NULL.
func scanSource(row map[string]interface{}) model.Source {
	return model.Source{
		SourceID:         rows.String(row, "source_id"),
		OrgID:            rows.String(row, "org_id"),
		Name:             rows.String(row, "name"),
		Type:             model.SourceType(rows.String(row, "type")),
		Description:      rows.String(row, "description"),
		IconURL:          rows.String(row, "icon_url"),
		TransformationID: nullableString(row, "transformation_id"),
		KeyHint:          rows.String(row, "key_hint"),
		CreatedAt:        rows.Time(row, "created_at"),
		UpdatedAt:        rows.Time(row, "updated_at"),
	}
}

// nullableString returns the column as a string, or nil when it is NULL or empty.
func nullableString(row map[string]interface{}, column string) *string {
	value := rows.String(row, column)
	if value == "" {
		return nil
	}
	return &value
}
