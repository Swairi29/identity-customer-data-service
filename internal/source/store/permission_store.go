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

package store

import (
	"context"
	"fmt"

	"github.com/wso2/identity-customer-data-service/internal/source/model"
	dbModel "github.com/wso2/identity-customer-data-service/internal/system/database/model"
	"github.com/wso2/identity-customer-data-service/internal/system/database/rows"
	"github.com/wso2/identity-customer-data-service/internal/system/database/scripts"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
)

// GetSourcePermissions returns the permissions of a source of the org, in the order of the datasource.
// A source without permissions, or one that does not exist, gets an empty list.
func GetSourcePermissions(ctx context.Context, sourceID, orgID string) ([]model.AttributePermission, error) {
	results, err := execute(ctx, errors2.FetchSourcePermissions,
		fmt.Sprintf("fetching the permissions of source %s", sourceID), scripts.GetSourcePermissions, sourceID, orgID)
	if err != nil {
		return nil, err
	}
	permissions := make([]model.AttributePermission, 0, len(results))
	for _, row := range results {
		permissions = append(permissions, model.AttributePermission{
			Attribute: rows.String(row, "attribute_path"),
			Permission: model.Permission{
				Read:  rows.Bool(row, "can_read"),
				Write: rows.Bool(row, "can_write"),
			},
		})
	}
	return permissions, nil
}

// ReplaceSourcePermissions replaces every permission of a source of the org with the given ones, in one
// transaction: on any failure the old permissions stay. An empty list removes them all.
func ReplaceSourcePermissions(ctx context.Context, sourceID, orgID string,
	permissions []model.AttributePermission) error {
	err := inTx(ctx, errors2.UpdateSourcePermissions, fmt.Sprintf("replacing the permissions of source %s", sourceID),
		func(tx *dbModel.Tx) error {
			if _, err := tx.ExecContext(ctx, scripts.DeleteSourcePermissions, sourceID, orgID); err != nil {
				return err
			}
			for _, p := range permissions {
				if _, err := tx.ExecContext(ctx, scripts.InsertSourcePermission, sourceID, orgID, p.Attribute,
					p.Read, p.Write); err != nil {
					return fmt.Errorf("insert the permission of %s: %w", p.Attribute, err)
				}
			}
			return nil
		})
	if err == nil {
		log.GetLogger().Info(fmt.Sprintf("Successfully replaced the permissions of source %s: %d attribute(s)",
			sourceID, len(permissions)))
	}
	return err
}
