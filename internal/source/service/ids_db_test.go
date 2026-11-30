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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/source/model"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

// Every entry point takes an uppercase UUID and works with its lowercase form.
func TestEveryEntryPointAcceptsAnUppercaseUUID(t *testing.T) {
	env := newSourceEnv(t)
	env.withTransformations(transformA)
	added := env.add(t, env.org, "Mobile App")
	upper := strings.ToUpper(added.SourceID)

	t.Run("sourceId path parameter", func(t *testing.T) {
		got, err := env.svc.GetSource(env.ctx, env.org, upper)
		require.NoError(t, err)
		assert.Equal(t, added.SourceID, got.SourceID)

		updated, err := env.svc.UpdateSource(env.ctx, env.org, upper, describe("by uppercase ID"))
		require.NoError(t, err)
		assert.Equal(t, added.SourceID, updated.SourceID)
	})

	t.Run("?source=", func(t *testing.T) {
		got, err := env.svc.ResolveRequestSource(env.ctx, env.org, upper)
		require.NoError(t, err)
		assert.Equal(t, added.SourceID, got.SourceID)
	})

	t.Run("transformation_id on PATCH is stored lowercase", func(t *testing.T) {
		_, err := env.svc.UpdateSource(env.ctx, env.org, added.SourceID, linkTo(ptr(strings.ToUpper(transformA))))
		require.NoError(t, err)
		stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
		require.NoError(t, err)
		require.NotNil(t, stored.TransformationID)
		assert.Equal(t, transformA, *stored.TransformationID)
	})

	t.Run("DELETE", func(t *testing.T) {
		require.NoError(t, env.svc.DeleteSource(env.ctx, env.org, upper))
		_, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
		requireClientError(t, err, http.StatusNotFound, errors2.SourceNotFound)
	})
}

// Every entry point rejects what is not a UUID in the 8-4-4-4-12 form, each with its own code.
func TestEveryEntryPointRejectsANonUUID(t *testing.T) {
	env := newSourceEnv(t)
	env.withTransformations(transformA)
	added := env.add(t, env.org, "Mobile App")

	for _, raw := range notUUIDs {
		_, err := env.svc.GetSource(env.ctx, env.org, raw)
		requireClientError(t, err, http.StatusBadRequest, errors2.SourceIDInvalid)
		_, err = env.svc.UpdateSource(env.ctx, env.org, raw, describe("x"))
		requireClientError(t, err, http.StatusBadRequest, errors2.SourceIDInvalid)
		err = env.svc.DeleteSource(env.ctx, env.org, raw)
		requireClientError(t, err, http.StatusBadRequest, errors2.SourceIDInvalid)

		_, err = env.svc.ResolveRequestSource(env.ctx, env.org, raw)
		requireClientError(t, err, http.StatusBadRequest, errors2.SourceNotRegistered)

		input := source("Booking App")
		input.TransformationID = ptr(raw)
		_, err = env.svc.AddSource(env.ctx, env.org, input)
		requireClientError(t, err, http.StatusBadRequest, errors2.SourceTransformationInvalid)
		_, err = env.svc.UpdateSource(env.ctx, env.org, added.SourceID, linkTo(ptr(raw)))
		requireClientError(t, err, http.StatusBadRequest, errors2.SourceTransformationInvalid)
	}
}

// The limits count characters, not bytes, for every field: a value of multi-byte characters at the limit
// is accepted and stored whole, and one character more is rejected.
func TestTheLimitsCountCharacters(t *testing.T) {
	env := newSourceEnv(t)
	const iconPrefix = "https://cdn.example.com/"
	input := model.Source{
		Name:        strings.Repeat("é", model.MaxNameLength),
		Type:        model.SourceTypeIdentityProvider,
		Description: strings.Repeat("説", model.MaxDescriptionLength),
		IconURL:     iconPrefix + strings.Repeat("é", model.MaxIconURLLength-len(iconPrefix)),
	}
	require.Greater(t, len(input.IconURL), model.MaxIconURLLength, "the icon URL is longer in bytes")

	added, err := env.svc.AddSource(env.ctx, env.org, input)
	require.NoError(t, err)
	stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, input.Name, stored.Name)
	assert.Equal(t, input.Description, stored.Description)
	assert.Equal(t, input.IconURL, stored.IconURL)

	_, err = env.svc.UpdateSource(env.ctx, env.org, added.SourceID, model.SourcePatch{IconURL: set(input.IconURL + "é")})
	requireClientError(t, err, http.StatusBadRequest, errors2.SourceIconURLInvalid)
	_, err = env.svc.UpdateSource(env.ctx, env.org, added.SourceID, model.SourcePatch{Name: set(input.Name + "é")})
	requireClientError(t, err, http.StatusBadRequest, errors2.SourceNameInvalid)
	_, err = env.svc.UpdateSource(env.ctx, env.org, added.SourceID, describe(input.Description+"説"))
	requireClientError(t, err, http.StatusBadRequest, errors2.SourceDescriptionTooLong)
}
