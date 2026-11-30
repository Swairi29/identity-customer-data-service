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
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/source/model"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

func TestAddSourceStoresEachType(t *testing.T) {
	env := newSourceEnv(t)

	for _, sourceType := range model.SourceTypes {
		t.Run(string(sourceType), func(t *testing.T) {
			input := source("Source " + string(sourceType))
			input.Type = sourceType

			added, err := env.svc.AddSource(env.ctx, env.org, input)
			require.NoError(t, err)
			assert.Equal(t, sourceType, added.Type)

			stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
			require.NoError(t, err)
			assert.Equal(t, sourceType, stored.Type, "GET by ID reads the type back")

			var column string
			require.NoError(t, env.db.QueryRow(`SELECT type FROM sources WHERE source_id = ?`,
				added.SourceID).Scan(&column))
			assert.Equal(t, string(sourceType), column, "the column holds the type as sent")
		})
	}

	listed, err := env.svc.GetSources(env.ctx, env.org)
	require.NoError(t, err)
	require.Len(t, listed, len(model.SourceTypes))
	for _, listedSource := range listed {
		assert.Equal(t, "Source "+string(listedSource.Type), listedSource.Name, "the list reads each type back")
	}
}

func TestAddSourceRejectsAMissingOrUnknownTypeAndStoresNothing(t *testing.T) {
	env := newSourceEnv(t)

	for _, sourceType := range []model.SourceType{"", "webhook", "Application", "OTHER", "WEBHOOK "} {
		input := source("Mobile App")
		input.Type = sourceType

		_, err := env.svc.AddSource(env.ctx, env.org, input)
		clientErr := asClientError(t, err, http.StatusBadRequest, errors2.SourceTypeInvalid)
		assert.Equal(t, "'type' is required and must be one of WEBHOOK, APPLICATION or IDENTITY_PROVIDER.",
			clientErr.ErrorMessage.Description, "%q", sourceType)
	}

	listed, err := env.svc.GetSources(env.ctx, env.org)
	require.NoError(t, err)
	assert.Empty(t, listed)
}

func TestUpdateSourceKeepsTheType(t *testing.T) {
	env := newSourceEnv(t)
	input := source("Salesforce CRM")
	input.Type = model.SourceTypeWebhook
	added, err := env.svc.AddSource(env.ctx, env.org, input)
	require.NoError(t, err)

	updated, err := env.svc.UpdateSource(env.ctx, env.org, added.SourceID, model.SourcePatch{
		Name: set("Salesforce"), Description: set("Contacts"),
	})
	require.NoError(t, err)
	assert.Equal(t, model.SourceTypeWebhook, updated.Type)

	stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, model.SourceTypeWebhook, stored.Type, "an update does not write the type")
}
