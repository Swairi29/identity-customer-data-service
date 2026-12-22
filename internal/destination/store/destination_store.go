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

// Package store persists destinations and their attribute permissions.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/wso2/identity-customer-data-service/internal/destination/model"
	profileStore "github.com/wso2/identity-customer-data-service/internal/profile/store"
	sourcemodel "github.com/wso2/identity-customer-data-service/internal/source/model"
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
	// ErrNameTaken is returned when the organization already has a destination with the name.
	ErrNameTaken = errors.New("the organization already has a destination with this name")
)

// serverError builds the error of a failed statement. The description is for the log; it never holds a secret.
func serverError(message errors2.ErrorMessage, description string, err error) error {
	return errors2.NewServerError(errors2.ErrorMessage{
		Code:        message.Code,
		Message:     message.Message,
		Description: description,
	}, err)
}

// query runs one statement outside a transaction, or inside the one in ctx.
func query(ctx context.Context, message errors2.ErrorMessage, description string, q dbmodel.DBQuery,
	args ...interface{}) ([]map[string]interface{}, error) {
	dbClient, err := provider.NewDBProvider().GetDBClient()
	if err != nil {
		return nil, serverError(message, "Failed to get a database client for destinations.", err)
	}
	defer func() { _ = dbClient.Close() }()

	results, err := dbClient.ExecuteQueryContext(ctx, q, args...)
	if err != nil {
		return nil, serverError(message, description, err)
	}
	return results, nil
}

// InTransaction runs work in one transaction, through the shared profileStore.RunInTransaction: all its
// statements are kept, or none, and a panic rolls back too. An error of work is returned as it is; an error of the
// transaction itself (begin or commit) becomes a server error.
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

// AddDestination stores a destination in one transaction. When the organization already has a destination with
// the name, ErrNameTaken is returned, also when two requests race for it: the unique index decides.
func AddDestination(ctx context.Context, d model.DestinationRecord) error {
	endpoint, authConfig, err := encodeSettings(d)
	if err != nil {
		return serverError(errors2.AddDestination, "Failed to encode the destination's settings.", err)
	}
	return inTx(ctx, errors2.AddDestination, "add a destination", func(tx *dbmodel.Tx) error {
		if _, err := tx.ExecContext(ctx, scripts.InsertDestination, d.DestinationID, d.OrgID, d.Name,
			string(d.Type), d.Description, database.NullIfEmpty(d.IconURL), d.Enabled, endpoint,
			string(d.AuthType), database.NullIfEmpty(authConfig), database.NullIfEmpty(d.AuthSecret),
			database.NullIfEmpty(d.AuthSecretKeyID), d.CreatedAt, d.UpdatedAt); err != nil {
			// The destination_id is a new random UUID, so the only unique value the insert can repeat is the name.
			if database.IsUniqueViolation(err) {
				return ErrNameTaken
			}
			return serverError(errors2.AddDestination, "Failed to store the destination.", err)
		}
		return nil
	})
}

// encodeSettings returns the endpoint and the auth config as JSON text. The auth config is "" when the auth type
// has no setting that is not secret (NONE, BEARER), and is then stored as NULL. Both are passed to the database as
// strings, not []byte: on Oracle a []byte is bound as a JSON document, and these columns are CLOB text.
func encodeSettings(d model.DestinationRecord) (endpoint, authConfig string, err error) {
	endpointJSON, err := json.Marshal(d.Endpoint)
	if err != nil {
		return "", "", err
	}
	if d.AuthConfig != (model.StoredAuthConfig{}) {
		authJSON, err := json.Marshal(d.AuthConfig)
		if err != nil {
			return "", "", err
		}
		authConfig = string(authJSON)
	}
	return string(endpointJSON), authConfig, nil
}

// GetDestination returns a destination of the organization, or nil when it has none with this ID or it is
// deleted. The sealed secret is not read.
func GetDestination(ctx context.Context, destinationID, orgID string) (*model.DestinationRecord, error) {
	results, err := query(ctx, errors2.GetDestination, "Failed to fetch the destination.", scripts.GetDestination,
		destinationID, orgID)
	if err != nil {
		return nil, err
	}
	if len(results) == 0 {
		return nil, nil
	}
	return recordOf(results[0])
}

// recordOf reads a row of GetDestination. A row whose JSON does not decode was changed outside CDS, and is a
// server error.
func recordOf(row map[string]interface{}) (*model.DestinationRecord, error) {
	record := &model.DestinationRecord{
		DestinationID: rows.String(row, "destination_id"),
		OrgID:         rows.String(row, "org_id"),
		Name:          rows.String(row, "name"),
		Type:          model.DestinationType(rows.String(row, "type")),
		Description:   rows.String(row, "description"),
		IconURL:       rows.String(row, "icon_url"),
		Enabled:       rows.Bool(row, "enabled"),
		AuthType:      model.AuthType(rows.String(row, "auth_type")),
		CreatedAt:     rows.Time(row, "created_at").UTC(),
		UpdatedAt:     rows.Time(row, "updated_at").UTC(),
	}
	if err := json.Unmarshal([]byte(rows.String(row, "endpoint")), &record.Endpoint); err != nil {
		return nil, serverError(errors2.GetDestination, "Failed to read the endpoint of the destination.", err)
	}
	if authConfig := rows.String(row, "auth_config"); authConfig != "" {
		if err := json.Unmarshal([]byte(authConfig), &record.AuthConfig); err != nil {
			return nil, serverError(errors2.GetDestination, "Failed to read the auth of the destination.", err)
		}
	}
	return record, nil
}

// GetDestinationPermissions returns the permissions of a destination of the organization, sorted, or [] when it has
// none. Each one takes its path from the schema attribute as it is now, so a renamed attribute shows its new name.
// One the destination can no longer receive (a writeOnly attribute) is left out, so a change of the attribute's
// mutability takes effect at once; so is one whose attribute was renamed to a path a permission cannot have. It
// sorts in Go, not in SQL: the path is built here, and a database collation can skip "_" and "." when it compares.
func GetDestinationPermissions(ctx context.Context, destinationID, orgID string) ([]string, error) {
	results, err := query(ctx, errors2.GetDestination, "Failed to fetch the permissions of the destination.",
		scripts.GetDestinationPermissions, destinationID, orgID)
	if err != nil {
		return nil, err
	}
	permissions := make([]string, 0, len(results))
	for _, row := range results {
		scope, name := rows.String(row, "scope"), rows.String(row, "attribute_name")
		path := pathOf(scope, name, rows.String(row, "application_identifier"))
		if !strings.HasPrefix(name, scope+".") || !sourcemodel.ValidAttributePath(path) {
			continue
		}
		if rows.String(row, "mutability") == constants.MutabilityWriteOnly {
			continue
		}
		permissions = append(permissions, path)
	}
	model.SortPermissions(permissions)
	return permissions, nil
}

// pathOf builds the contract path of a schema attribute. The schema stores application_data.mobile_app.theme as
// the name application_data.theme with the application mobile_app.
func pathOf(scope, name, app string) string {
	if scope == constants.ApplicationData {
		return constants.ApplicationData + "." + app + "." + strings.TrimPrefix(name, constants.ApplicationData+".")
	}
	return name
}

// UpdateDestination changes a destination of the organization in one transaction and returns it as stored after
// the change, or nil when the organization has no destination with this ID or it is deleted. It locks the
// destination, so two updates of it wait for each other and neither loses a change, then calls change on the
// stored destination, sealed secret included. change sets the new values; an error from it rolls everything back
// and is returned as it is. clearPermissions deletes every permission of the destination in the same transaction.
// When the new name is the name of another destination of the organization, ErrNameTaken is returned, also when
// two requests race for it: the unique index decides.
func UpdateDestination(ctx context.Context, destinationID, orgID string, clearPermissions bool,
	change func(destination *model.DestinationRecord) error) (*model.DestinationRecord, error) {
	var updated *model.DestinationRecord
	err := inTx(ctx, errors2.UpdateDestination, "update a destination", func(tx *dbmodel.Tx) error {
		// The lock is read through query, with the transaction in the context, so its row comes back in the same
		// form as every other read of this store.
		results, err := query(dbmodel.ContextWithTx(ctx, tx), errors2.UpdateDestination,
			"Failed to lock the destination.", scripts.LockDestination, destinationID, orgID)
		if err != nil || len(results) == 0 {
			return err
		}
		destination, err := recordOf(results[0])
		if err != nil {
			return err
		}
		destination.AuthSecret = rows.String(results[0], "auth_secret")
		destination.AuthSecretKeyID = rows.String(results[0], "auth_secret_key_id")
		if err := change(destination); err != nil {
			return err
		}

		endpoint, authConfig, err := encodeSettings(*destination)
		if err != nil {
			return serverError(errors2.UpdateDestination, "Failed to encode the destination's settings.", err)
		}
		if _, err := tx.ExecContext(ctx, scripts.UpdateDestination, destination.Name, destination.Description,
			database.NullIfEmpty(destination.IconURL), destination.Enabled, endpoint, string(destination.AuthType),
			database.NullIfEmpty(authConfig), database.NullIfEmpty(destination.AuthSecret),
			database.NullIfEmpty(destination.AuthSecretKeyID), destination.UpdatedAt, destinationID,
			orgID); err != nil {
			// destination_id is not changed, so the only unique value the update can repeat is the name.
			if database.IsUniqueViolation(err) {
				return ErrNameTaken
			}
			return serverError(errors2.UpdateDestination, "Failed to update the destination.", err)
		}
		if clearPermissions {
			if _, err := tx.ExecContext(ctx, scripts.DeleteDestinationPermissions, destinationID); err != nil {
				return serverError(errors2.DestinationPermissions,
					"Failed to delete the permissions of the destination.", err)
			}
		}
		updated = destination
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// GetAllDestinations returns the destinations of the organization, newest first, as the short summaries the list
// shows. It returns an empty list, never nil, so the response is [] when there are none.
func GetAllDestinations(ctx context.Context, orgID string) ([]model.Destination, error) {
	results, err := query(ctx, errors2.ListDestinations, "Failed to list the destinations.",
		scripts.GetAllDestinations, orgID)
	if err != nil {
		return nil, err
	}
	destinations := make([]model.Destination, 0, len(results))
	for _, row := range results {
		destinations = append(destinations, model.Destination{
			DestinationID: rows.String(row, "destination_id"),
			Name:          rows.String(row, "name"),
			Type:          model.DestinationType(rows.String(row, "type")),
			Description:   rows.String(row, "description"),
			IconURL:       rows.String(row, "icon_url"),
			Enabled:       rows.Bool(row, "enabled"),
		})
	}
	return destinations, nil
}

// DeleteDestination soft deletes a destination of the organization in one transaction: it locks the destination,
// deletes its permissions, and marks its row as deleted at deletedAt with its sealed secret wiped. The row is kept,
// and its name can be used again. The destination is locked before its permissions, as a permission change does,
// so the two never deadlock. Deleting a destination that does not exist, is already deleted, or belongs to another
// organization changes nothing and is not an error.
func DeleteDestination(ctx context.Context, destinationID, orgID string, deletedAt time.Time) error {
	return inTx(ctx, errors2.DeleteDestination, "delete a destination", func(tx *dbmodel.Tx) error {
		locked, err := query(dbmodel.ContextWithTx(ctx, tx), errors2.DeleteDestination,
			"Failed to lock the destination.", scripts.LockDestination, destinationID, orgID)
		if err != nil || len(locked) == 0 {
			return err
		}
		if _, err := tx.ExecContext(ctx, scripts.DeleteDestinationPermissions, destinationID); err != nil {
			return serverError(errors2.DeleteDestination, "Failed to delete the permissions of the destination.", err)
		}
		if _, err := tx.ExecContext(ctx, scripts.SoftDeleteDestination, deletedAt, destinationID, orgID); err != nil {
			return serverError(errors2.DeleteDestination, "Failed to delete the destination.", err)
		}
		return nil
	})
}
