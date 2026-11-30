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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/source/store"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

func TestUpdateSourceNameAndIcon(t *testing.T) {
	env := newSourceEnv(t)
	created := time.Date(2026, 11, 25, 6, 0, 0, 0, time.UTC)
	setClock(t, created)
	added := env.add(t, env.org, "Mobile App")

	updatedAt := created.Add(time.Hour)
	setClock(t, updatedAt)
	updated, err := env.svc.UpdateSource(env.ctx, env.org, added.SourceID, model.SourcePatch{
		Name:    set("  Mobile Apps  "),
		IconURL: set("https://cdn.example.com/icons/mobile-v2.png"),
	})
	require.NoError(t, err)
	assert.Equal(t, "Mobile Apps", updated.Name, "the name is trimmed as on POST")
	assert.Equal(t, "https://cdn.example.com/icons/mobile-v2.png", updated.IconURL)
	assert.Equal(t, added.Description, updated.Description, "fields not sent do not change")
	assert.Equal(t, added.SourceID, updated.SourceID)
	assert.Equal(t, created, updated.CreatedAt)
	assert.Equal(t, updatedAt, updated.UpdatedAt)

	stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, updated.ToResponse(), stored.ToResponse(), "a read returns what the write returned")

	// The old name is free again.
	env.add(t, env.org, "Mobile App")
}

func TestUpdateSourceKeepingItsOwnNameIsNotAConflict(t *testing.T) {
	env := newSourceEnv(t)
	added := env.add(t, env.org, "Mobile App")

	updated, err := env.svc.UpdateSource(env.ctx, env.org, added.SourceID, model.SourcePatch{
		Name: set("Mobile App"), Description: set("Same name, new description"),
	})
	require.NoError(t, err)
	assert.Equal(t, "Mobile App", updated.Name)
	assert.Equal(t, "Same name, new description", updated.Description)
}

func TestUpdateSourceRejectsANameAnotherSourceHas(t *testing.T) {
	env := newSourceEnv(t)
	env.add(t, env.org, "Salesforce CRM")
	added := env.add(t, env.org, "Mobile App")

	_, err := env.svc.UpdateSource(env.ctx, env.org, added.SourceID, model.SourcePatch{
		Name: set(" Salesforce CRM "), Description: set("should not be stored"),
	})
	clientErr := asClientError(t, err, http.StatusConflict, errors2.SourceAlreadyExists)
	assert.Equal(t, "A source named 'Salesforce CRM' already exists in this organization.", clientErr.Description)

	stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, added.ToResponse(), stored.ToResponse(), "a rejected patch changes nothing")

	// A name used only in another organization is free.
	other := env.newOrg(t)
	env.add(t, other, "Booking App")
	_, err = env.svc.UpdateSource(env.ctx, env.org, added.SourceID, model.SourcePatch{Name: set("Booking App")})
	assert.NoError(t, err)
}

func TestUpdateSourceValidatesNameAndIconAsOnPost(t *testing.T) {
	env := newSourceEnv(t)
	added := env.add(t, env.org, "Mobile App")

	cases := []struct {
		name  string
		patch model.SourcePatch
		code  errors2.ErrorMessage
	}{
		{"empty name", model.SourcePatch{Name: set("")}, errors2.SourceNameInvalid},
		{"blank name", model.SourcePatch{Name: set("   ")}, errors2.SourceNameInvalid},
		{"name too long", model.SourcePatch{Name: set(strings.Repeat("n", model.MaxNameLength+1))},
			errors2.SourceNameInvalid},
		{"http icon", model.SourcePatch{IconURL: set("http://cdn.example.com/a.png")}, errors2.SourceIconURLInvalid},
		{"relative icon", model.SourcePatch{IconURL: set("/icons/a.png")}, errors2.SourceIconURLInvalid},
		{"empty icon", model.SourcePatch{IconURL: set("")}, errors2.SourceIconURLInvalid},
		{"icon too long", model.SourcePatch{IconURL: set("https://cdn.example.com/" +
			strings.Repeat("a", model.MaxIconURLLength))}, errors2.SourceIconURLInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := env.svc.UpdateSource(env.ctx, env.org, added.SourceID, c.patch)
			requireClientError(t, err, http.StatusBadRequest, c.code)
		})
	}

	// The limits themselves are accepted.
	_, err := env.svc.UpdateSource(env.ctx, env.org, added.SourceID, model.SourcePatch{
		Name: set(strings.Repeat("n", model.MaxNameLength)),
	})
	assert.NoError(t, err)
}

func TestUpdateSourceRejectsNull(t *testing.T) {
	env := newSourceEnv(t)
	added := env.add(t, env.org, "Mobile App")
	null := model.OptionalString{Set: true}

	for field, patch := range map[string]model.SourcePatch{
		"name":        {Name: null},
		"description": {Description: null},
		"icon_url":    {IconURL: null},
	} {
		_, err := env.svc.UpdateSource(env.ctx, env.org, added.SourceID, patch)
		clientErr := asClientError(t, err, http.StatusBadRequest, errors2.UpdateSourceBadRequest)
		assert.Equal(t, "'"+field+"' cannot be null.", clientErr.Description)
	}

	stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, added.ToResponse(), stored.ToResponse())
}

// The service checks the name before writing, but two requests can race past that check. The datasource's
// (org_id, name) constraint then refuses the second write, and the store reports it as ErrNameTaken.
func TestTheNameConstraintIsReportedAsErrNameTaken(t *testing.T) {
	env := newSourceEnv(t)
	taken := env.add(t, env.org, "Salesforce CRM")
	added := env.add(t, env.org, "Mobile App")

	renamed := added.Source
	renamed.Name = taken.Name
	assert.ErrorIs(t, store.UpdateSource(env.ctx, renamed), store.ErrNameTaken)

	duplicate := source(taken.Name)
	duplicate.SourceID = "0f1e2d3c-4b5a-4968-8776-655443322110"
	duplicate.OrgID = env.org.ID
	duplicate.CreatedAt = now()
	duplicate.UpdatedAt = duplicate.CreatedAt
	_, credential, err := newAPIKey(duplicate.SourceID, env.org.ID)
	require.NoError(t, err)
	assert.ErrorIs(t, store.AddSource(env.ctx, duplicate, credential), store.ErrNameTaken)
	var keys int
	require.NoError(t, env.db.QueryRow(`SELECT COUNT(*) FROM source_credentials WHERE source_id = ?`,
		duplicate.SourceID).Scan(&keys))
	assert.Zero(t, keys, "the refused source's key is rolled back with it")

	stored, err := env.svc.GetSource(env.ctx, env.org, added.SourceID)
	require.NoError(t, err)
	assert.Equal(t, "Mobile App", stored.Name)
}
