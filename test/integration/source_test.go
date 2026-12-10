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

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	profileSchemaModel "github.com/wso2/identity-customer-data-service/internal/profile_schema/model"
	schemaService "github.com/wso2/identity-customer-data-service/internal/profile_schema/service"
	"github.com/wso2/identity-customer-data-service/internal/source/apikey"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	sourceService "github.com/wso2/identity-customer-data-service/internal/source/service"
	sourceStore "github.com/wso2/identity-customer-data-service/internal/source/store"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	"github.com/wso2/identity-customer-data-service/internal/system/database"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/test/setup"
)

// Test_Source runs the Sources rules that depend on the database: the dialect SQL, each driver's unique-violation
// code, the collations, the booleans, the cascades and the row locks. The rules themselves are tested on SQLite in
// internal/source; here they run on the database CDS_TEST_DB names.
func Test_Source(t *testing.T) {
	ctx := context.Background()
	svc := sourceService.GetSourceService()
	restore := schemaService.OverrideValidateApplicationIdentifierForTest(
		func(context.Context, string, string) (error, bool) { return nil, true })
	defer restore()

	t.Run("CreateAndRead", func(t *testing.T) {
		org := sourceTestOrg(t)
		addSourceAttribute(t, org, constants.Traits, "traits.tier", "")
		addSourceAttribute(t, org, constants.ApplicationData, "application_data.theme", "mobile_app")

		// 255 and 1024 two-byte characters: the limits count characters, which NVARCHAR and VARCHAR2(n CHAR) keep.
		created, err := svc.AddSource(ctx, org, sourceRequest(t, strings.Repeat("é", model.NameMaxLength),
			strings.Repeat("é", model.DescriptionMaxLength), `[
			{"attribute": "traits.tier", "read": true, "write": false},
			{"attribute": "application_data.mobile_app.theme", "read": true, "write": true}]`))
		require.NoError(t, err)
		assert.Equal(t, []model.SourcePermission{
			{Attribute: "application_data.mobile_app.theme", Read: true, Write: true},
			{Attribute: "traits.tier", Read: true},
		}, created.Permissions)

		got, err := svc.GetSource(ctx, org, created.SourceID)
		require.NoError(t, err)
		assert.Equal(t, created.SourceDetails, *got,
			"the whole name and description, the times to the microsecond, no icon, true booleans, sorted")
	})

	t.Run("Names", func(t *testing.T) {
		org := sourceTestOrg(t)
		_, err := svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d", ""))
		require.NoError(t, err)

		_, err = svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d", ""))
		requireSourceError(t, err, errors2.SourceAlreadyExists.Code)
		_, err = svc.AddSource(ctx, org, sourceRequest(t, "mobile app", "d", ""))
		assert.NoError(t, err, "names are case-sensitive")
	})

	t.Run("ListNewestFirst", func(t *testing.T) {
		org := sourceTestOrg(t)
		older, err := svc.AddSource(ctx, org, sourceRequest(t, "Older", "d", ""))
		require.NoError(t, err)
		time.Sleep(2 * time.Millisecond)
		newer, err := svc.AddSource(ctx, org, sourceRequest(t, "Newer", "d", ""))
		require.NoError(t, err)

		list, err := svc.GetAllSources(ctx, org)
		require.NoError(t, err)
		require.Len(t, list, 2)
		assert.Equal(t, []string{newer.SourceID, older.SourceID}, []string{list[0].SourceID, list[1].SourceID})
	})

	t.Run("PatchPermissions", func(t *testing.T) {
		org := sourceTestOrg(t)
		addSourceAttribute(t, org, constants.Traits, "traits.tier", "")
		addSourceAttribute(t, org, constants.Traits, "traits.age", "")
		_, err := svc.AddSource(ctx, org, sourceRequest(t, "Taken", "d", ""))
		require.NoError(t, err)
		source, err := svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d",
			`[{"attribute": "traits.tier", "read": true, "write": true}]`))
		require.NoError(t, err)

		_, err = svc.PatchSource(ctx, org, source.SourceID, sourcePatch(t, `{"name": "Taken", "permissions": []}`))
		requireSourceError(t, err, errors2.SourceAlreadyExists.Code)
		got, err := svc.GetSource(ctx, org, source.SourceID)
		require.NoError(t, err)
		assert.Equal(t, source.SourceDetails, *got, "the rename and the permissions are rolled back together")

		updated, err := svc.PatchSource(ctx, org, source.SourceID,
			sourcePatch(t, `{"permissions": [{"attribute": "traits.age", "read": true, "write": false}]}`))
		require.NoError(t, err)
		assert.Equal(t, []model.SourcePermission{{Attribute: "traits.age", Read: true}}, updated.Permissions)
	})

	t.Run("SoftDelete", func(t *testing.T) {
		org := sourceTestOrg(t)
		addSourceAttribute(t, org, constants.Traits, "traits.tier", "")
		source, err := svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d",
			`[{"attribute": "traits.tier", "read": true, "write": false}]`))
		require.NoError(t, err)

		require.NoError(t, svc.DeleteSource(ctx, org, source.SourceID))
		assert.Equal(t, 1, sourceRows(t, "sources", source.SourceID), "its row is kept, marked as deleted")
		assert.Zero(t, sourceRows(t, "source_api_keys", source.SourceID), "its key goes")
		assert.Zero(t, sourceRows(t, "source_attribute_permissions", source.SourceID), "its permission goes")

		// The unique index on the name covers only the sources that are not deleted, on every database.
		_, err = svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d", ""))
		require.NoError(t, err, "the name of a deleted source can be used again")
		_, err = svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d", ""))
		requireSourceError(t, err, errors2.SourceAlreadyExists.Code)
	})

	t.Run("SchemaAttributeDeleteCascades", func(t *testing.T) {
		org := sourceTestOrg(t)
		// Two applications with a theme: the permission must hold mobile_app's, so deleting web_app's keeps it.
		// web_app's is added first, so a lookup by name alone would find it.
		webTheme := addSourceAttribute(t, org, constants.ApplicationData, "application_data.theme", "web_app")
		mobileTheme := addSourceAttribute(t, org, constants.ApplicationData, "application_data.theme", "mobile_app")
		source, err := svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d",
			`[{"attribute": "application_data.mobile_app.theme", "read": true, "write": true}]`))
		require.NoError(t, err)
		schema := schemaService.GetProfileSchemaService()

		require.NoError(t, schema.DeleteProfileSchemaAttributeByID(ctx, org.ID, webTheme))
		assert.Equal(t, 1, sourceRows(t, "source_attribute_permissions", source.SourceID),
			"the permission names mobile_app's theme")
		require.NoError(t, schema.DeleteProfileSchemaAttributeByID(ctx, org.ID, mobileTheme))
		assert.Zero(t, sourceRows(t, "source_attribute_permissions", source.SourceID),
			"deleting the attribute removes its permission")
	})

	// A permission takes its path and its limits from the schema attribute as it is now (#2): after a rename and
	// a change to readOnly, it shows the new path and no longer grants write.
	t.Run("SchemaAttributeChange", func(t *testing.T) {
		org := sourceTestOrg(t)
		theme := addSourceAttribute(t, org, constants.ApplicationData, "application_data.theme", "mobile_app")
		source, err := svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d",
			`[{"attribute": "application_data.mobile_app.theme", "read": true, "write": true}]`))
		require.NoError(t, err)

		name, app, valueType, merge, mutability := "application_data.color", "web_app", constants.StringDataType,
			"overwrite", constants.MutabilityReadOnly
		require.NoError(t, schemaService.GetProfileSchemaService().UpdateProfileSchemaAttributeByID(ctx, org.ID, theme,
			profileSchemaModel.ProfileSchemaAttributeUpdate{AttributeName: &name, ApplicationIdentifier: &app,
				ValueType: &valueType, MergeStrategy: &merge, Mutability: &mutability}, constants.ApplicationData))

		got, err := svc.GetSourcePermissions(ctx, org, source.SourceID)
		require.NoError(t, err)
		assert.Equal(t, []model.SourcePermission{{Attribute: "application_data.web_app.color", Read: true}},
			got.Permissions)
	})

	t.Run("APIKeys", func(t *testing.T) {
		org := sourceTestOrg(t)
		source, err := svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d", ""))
		require.NoError(t, err)
		first := source.APIKeys[0].KeyID

		rotated, err := svc.CreateSourceAPIKey(ctx, org, source.SourceID)
		require.NoError(t, err)
		require.Len(t, rotated.APIKeys, 2)
		second := rotated.APIKeys[0].KeyID
		assert.Equal(t, first, rotated.APIKeys[1].KeyID, "the new key is first")
		_, err = svc.CreateSourceAPIKey(ctx, org, source.SourceID)
		requireSourceError(t, err, errors2.SourceAPIKeyLimitReached.Code)

		require.NoError(t, svc.DeleteSourceAPIKey(ctx, org, second))
		keys, err := svc.GetSourceAPIKeys(ctx, org, source.SourceID)
		require.NoError(t, err)
		assert.Equal(t, []model.SourceAPIKeyEntry{{KeyID: first, Latest: true}}, keys.APIKeys,
			"the other key is latest")
		requireSourceError(t, svc.DeleteSourceAPIKey(ctx, org, first), errors2.SourceLastAPIKey.Code)
	})

	t.Run("RotationRace", func(t *testing.T) {
		org := sourceTestOrg(t)
		source, err := svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d", ""))
		require.NoError(t, err)

		errs := inParallel(10, func(int) error {
			_, err := svc.CreateSourceAPIKey(ctx, org, source.SourceID)
			return err
		})
		assertOneSucceeds(t, errs, errors2.SourceAPIKeyLimitReached.Code)
		assert.Equal(t, 2, sourceRows(t, "source_api_keys", source.SourceID), "never a third key")
	})

	// Two deletes of a source's two keys. On MySQL a plain read before the lock would let both pass.
	t.Run("KeyDeleteRace", func(t *testing.T) {
		org := sourceTestOrg(t)
		source, err := svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d", ""))
		require.NoError(t, err)
		rotated, err := svc.CreateSourceAPIKey(ctx, org, source.SourceID)
		require.NoError(t, err)

		errs := inParallel(2, func(i int) error {
			return svc.DeleteSourceAPIKey(ctx, org, rotated.APIKeys[i].KeyID)
		})
		assertOneSucceeds(t, errs, errors2.SourceLastAPIKey.Code)
		assert.Equal(t, 1, sourceRows(t, "source_api_keys", source.SourceID), "never no key")
	})

	// A key delete and a delete of its source take their locks in the same order (the source, then the keys), so
	// they never deadlock. Repeated, because one run may not overlap.
	t.Run("KeyAndSourceDeleteRace", func(t *testing.T) {
		org := sourceTestOrg(t)
		for i := 0; i < 10; i++ {
			source, err := svc.AddSource(ctx, org, sourceRequest(t, fmt.Sprintf("Mobile App %d", i), "d", ""))
			require.NoError(t, err)
			rotated, err := svc.CreateSourceAPIKey(ctx, org, source.SourceID)
			require.NoError(t, err)

			errs := inParallel(2, func(call int) error {
				if call == 0 {
					return svc.DeleteSourceAPIKey(ctx, org, rotated.APIKeys[0].KeyID)
				}
				return svc.DeleteSource(ctx, org, source.SourceID)
			})
			if errs[0] != nil { // the source went first, and its keys with it
				requireSourceError(t, errs[0], errors2.SourceAPIKeyNotFound.Code)
			}
			require.NoError(t, errs[1])
			assert.Zero(t, sourceRows(t, "source_api_keys", source.SourceID), "the keys go with the source")
		}
	})

	t.Run("RenameRace", func(t *testing.T) {
		org := sourceTestOrg(t)
		ids := make([]string, 4)
		for i := range ids {
			source, err := svc.AddSource(ctx, org, sourceRequest(t, fmt.Sprintf("Source %d", i), "d", ""))
			require.NoError(t, err)
			ids[i] = source.SourceID
		}
		patch := sourcePatch(t, `{"name": "Same Name"}`)

		errs := inParallel(len(ids), func(i int) error {
			_, err := svc.PatchSource(ctx, org, ids[i], patch)
			return err
		})
		assertOneSucceeds(t, errs, errors2.SourceAlreadyExists.Code)
	})

	// Each update adds a character to the description it read; the row lock makes every addition stay.
	t.Run("UpdateLosesNoChange", func(t *testing.T) {
		org := sourceTestOrg(t)
		source, err := svc.AddSource(ctx, org, sourceRequest(t, "Mobile App", "d", ""))
		require.NoError(t, err)

		const updates = 10
		errs := inParallel(updates, func(int) error {
			_, err := sourceStore.UpdateSource(ctx, source.SourceID, org.ID, nil, func(r *model.SourceRecord) {
				r.Description += "+"
			})
			return err
		})
		for _, err := range errs {
			require.NoError(t, err)
		}
		got, err := svc.GetSource(ctx, org, source.SourceID)
		require.NoError(t, err)
		assert.Equal(t, "d"+strings.Repeat("+", updates), got.Description)
	})

	// A permission whose schema attribute is gone fails its foreign key inside the insert: nothing is kept.
	t.Run("CreateRollsBack", func(t *testing.T) {
		org := sourceTestOrg(t)
		now := time.Now().UTC().Truncate(time.Microsecond)
		source := model.SourceRecord{SourceID: uuid.New().String(), OrgID: org.ID, Name: "Mobile App",
			Type: model.TypeApplication, Description: "d", CreatedAt: now, UpdatedAt: now}
		_, hash, err := apikey.Generate()
		require.NoError(t, err)
		key := sourceStore.KeyRecord{KeyID: uuid.New().String(), Hash: hash, CreatedAt: now}

		err = sourceStore.AddSource(ctx, source, key, []sourceStore.PermissionRecord{
			{Attribute: "traits.gone", AttributeID: uuid.New().String(), Read: true}})
		require.Error(t, err)
		assert.Zero(t, sourceRows(t, "sources", source.SourceID), "no source")
		assert.Zero(t, sourceRows(t, "source_api_keys", source.SourceID), "no key")
	})
}

// sourceTestOrg is a new primary organization, so each subtest starts with no sources.
func sourceTestOrg(t *testing.T) orgModel.Ref {
	t.Helper()
	return setup.TestOrg(t, fmt.Sprintf("source-org-%d", time.Now().UnixNano()))
}

// addSourceAttribute stores a readWrite attribute in the profile schema of the organization and returns its ID.
func addSourceAttribute(t *testing.T, org orgModel.Ref, scope, name, app string) string {
	t.Helper()
	attribute := profileSchemaModel.ProfileSchemaAttribute{OrgID: org.ID, AttributeID: uuid.New().String(),
		AttributeName: name, DisplayName: name, ValueType: constants.StringDataType, MergeStrategy: "combine",
		Mutability: constants.MutabilityReadWrite, ApplicationIdentifier: app}
	_, err := schemaService.GetProfileSchemaService().AddProfileSchemaAttributesForScope(context.Background(),
		[]profileSchemaModel.ProfileSchemaAttribute{attribute}, scope, org.ID)
	require.NoError(t, err)
	return attribute.AttributeID
}

// sourceRequest is a POST /sources body, decoded from JSON as the handler does; permissions is a JSON list or "".
func sourceRequest(t *testing.T, name, description, permissions string) model.SourceRequest {
	t.Helper()
	body := fmt.Sprintf(`{"name": %q, "type": "APPLICATION", "description": %q`, name, description)
	if permissions != "" {
		body += `, "permissions": ` + permissions
	}
	var req model.SourceRequest
	require.NoError(t, json.Unmarshal([]byte(body+"}"), &req))
	return req
}

// sourcePatch is a PATCH /sources/{sourceId} body, decoded from JSON as the handler does.
func sourcePatch(t *testing.T, body string) model.SourcePatch {
	t.Helper()
	var patch model.SourcePatch
	require.NoError(t, json.Unmarshal([]byte(body), &patch))
	return patch
}

// sourceRows counts the rows of a table that belong to a source.
func sourceRows(t *testing.T, table, sourceID string) int {
	t.Helper()
	query, args, err := database.Rebind(suiteDBType, "SELECT COUNT(*) FROM "+table+" WHERE source_id = $1",
		[]interface{}{sourceID})
	require.NoError(t, err)
	var n int
	require.NoError(t, suiteDB.QueryRow(query, args...).Scan(&n))
	return n
}

// requireSourceError checks that err is a client error with the code.
func requireSourceError(t *testing.T, err error, code string) {
	t.Helper()
	var clientErr *errors2.ClientError
	require.True(t, errors.As(err, &clientErr), "want a client error %s, got %v", code, err)
	assert.Equal(t, code, clientErr.Code)
}

// inParallel runs call n times at once and returns each call's error.
func inParallel(n int, call func(i int) error) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = call(i)
		}(i)
	}
	close(start)
	wg.Wait()
	return errs
}

// assertOneSucceeds checks that exactly one call succeeded and every other one got the client error code: no
// server error from a lock, a deadlock or a missed unique violation.
func assertOneSucceeds(t *testing.T, errs []error, code string) {
	t.Helper()
	succeeded := 0
	for _, err := range errs {
		if err == nil {
			succeeded++
			continue
		}
		requireSourceError(t, err, code)
	}
	assert.Equal(t, 1, succeeded)
}
