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

package access

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/identity-customer-data-service/internal/source/lineage"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/log"
)

var source = &model.Source{SourceID: "3f6c2a1e-8b4d-4c7a-9e2f-1d5b6a7c8e90", Name: "Booking App"}

func changes(attributes ...string) []lineage.Change {
	out := make([]lineage.Change, 0, len(attributes))
	for _, attribute := range attributes {
		out = append(out, lineage.Change{Attribute: attribute, Kind: model.ActionSet})
	}
	return out
}

func requireRefused(t *testing.T, err error, description string) {
	t.Helper()
	var clientErr *errors2.ClientError
	require.True(t, errors.As(err, &clientErr), "got %v", err)
	assert.Equal(t, http.StatusForbidden, clientErr.StatusCode)
	assert.Equal(t, errors2.SourceWriteNotPermitted.Code, clientErr.Code)
	assert.Equal(t, description, clientErr.Description)
}

func TestCheckWrite(t *testing.T) {
	require.NoError(t, log.Init("ERROR"))
	ctx := WithPermissions(lineage.WithSource(context.Background(), source), map[string]model.Permission{
		"traits.city":                      {Read: true, Write: true},
		"identity_attributes.phone_number": {Read: true},
	})

	assert.NoError(t, CheckWrite(ctx, changes("traits.city")))
	assert.NoError(t, CheckWrite(ctx, nil), "no change needs no permission")
	requireRefused(t, CheckWrite(ctx, changes("identity_attributes.phone_number", "traits.city", "traits.tier")),
		"The source may not write: identity_attributes.phone_number, traits.tier.")

	assert.NoError(t, CheckWrite(context.Background(), changes("traits.tier")), "no source is not checked")

	onlySource := lineage.WithSource(context.Background(), source)
	requireRefused(t, CheckWrite(onlySource, changes("traits.city")), "The source may not write: traits.city.")
	requireRefused(t, CheckWrite(WithPermissions(onlySource, nil), changes("traits.city")),
		"The source may not write: traits.city.")
}

func TestWithPermissionsCopiesTheMap(t *testing.T) {
	permissions := map[string]model.Permission{"traits.city": {Read: true, Write: true}}
	ctx := WithPermissions(context.Background(), permissions)
	permissions["traits.tier"] = model.Permission{Read: true, Write: true}

	carried, ok := PermissionsFrom(ctx)
	require.True(t, ok)
	assert.NotContains(t, carried, "traits.tier", "a later change to the caller's map does not leak in")

	_, ok = PermissionsFrom(context.Background())
	assert.False(t, ok)
}

func TestReadable(t *testing.T) {
	permissions := map[string]model.Permission{
		"traits.city": {Read: true, Write: true}, "traits.age": {}, "identity_attributes.email": {Read: true}}
	traits := map[string]any{"city": "Colombo", "age": 30, "tier": "gold"}

	assert.Equal(t, map[string]any{"city": "Colombo"}, Readable(permissions, lineage.Traits, traits))
	assert.Equal(t, map[string]any{"city": "Colombo", "age": 30, "tier": "gold"}, traits, "the input is unchanged")
	assert.Nil(t, Readable(permissions, lineage.IdentityAttributes, map[string]any{"phone_number": "1"}))
	assert.Nil(t, Readable(nil, lineage.Traits, traits), "no permissions read nothing")
	assert.Equal(t, map[string]any{"email": "a@b.c"},
		Readable(permissions, lineage.IdentityAttributes, map[string]any{"email": "a@b.c"}))
	assert.Nil(t, Readable(permissions, lineage.Traits, nil))
}
