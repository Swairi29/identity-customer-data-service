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

// Package handler serves the source endpoints.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	adminConfigService "github.com/wso2/identity-customer-data-service/internal/admin_config/service"
	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	orgService "github.com/wso2/identity-customer-data-service/internal/organization/service"
	"github.com/wso2/identity-customer-data-service/internal/source/model"
	"github.com/wso2/identity-customer-data-service/internal/source/provider"
	"github.com/wso2/identity-customer-data-service/internal/system/audit"
	"github.com/wso2/identity-customer-data-service/internal/system/config"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/security"
	"github.com/wso2/identity-customer-data-service/internal/system/utils"
)

// SourceHandler handles the source endpoints.
type SourceHandler struct{}

// NewSourceHandler returns a new SourceHandler instance.
func NewSourceHandler() *SourceHandler {
	return &SourceHandler{}
}

// AddSource handles POST /sources. It answers 201 with the source, its first API key and a Location header.
func (h *SourceHandler) AddSource(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "source:create")
	if !ok {
		return
	}

	var req model.SourceRequest
	if !decodeBody(w, r, &req) {
		return
	}

	created, err := provider.NewSourceProvider().GetSourceService().AddSource(r.Context(), org, req)
	if err != nil {
		utils.HandleError(w, err)
		return
	}

	audit.SetTargetID(r.Context(), created.SourceID)
	w.Header().Set("Location", sourceLocation(r, created.SourceID))
	utils.RespondJSON(w, http.StatusCreated, created, "source")
}

// GetSource handles GET /sources/{sourceId}.
func (h *SourceHandler) GetSource(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "source:view")
	if !ok {
		return
	}

	sourceID, ok := sourceIDOf(w, r)
	if !ok {
		return
	}

	source, err := provider.NewSourceProvider().GetSourceService().GetSource(r.Context(), org, sourceID)
	if err != nil {
		utils.HandleError(w, err)
		return
	}
	utils.RespondJSON(w, http.StatusOK, source, "source")
}

// GetAllSources handles GET /sources. It answers 200 with the sources of the organization, newest first, or [].
func (h *SourceHandler) GetAllSources(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "source:view")
	if !ok {
		return
	}

	sources, err := provider.NewSourceProvider().GetSourceService().GetAllSources(r.Context(), org)
	if err != nil {
		utils.HandleError(w, err)
		return
	}
	utils.RespondJSON(w, http.StatusOK, sources, "source")
}

// DeleteSource handles DELETE /sources/{sourceId}. It answers 204 with no body, also when the source does not
// exist.
func (h *SourceHandler) DeleteSource(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "source:delete")
	if !ok {
		return
	}

	sourceID, ok := sourceIDOf(w, r)
	if !ok {
		return
	}

	if err := provider.NewSourceProvider().GetSourceService().DeleteSource(r.Context(), org, sourceID); err != nil {
		utils.HandleError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PatchSource handles PATCH /sources/{sourceId}. It answers 200 with the whole source after the change.
func (h *SourceHandler) PatchSource(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "source:update")
	if !ok {
		return
	}

	sourceID, ok := sourceIDOf(w, r)
	if !ok {
		return
	}

	// source_id, type, created_at and updated_at are not fields of SourcePatch, so sending one is refused here as
	// an unknown field.
	var patch model.SourcePatch
	if !decodeBody(w, r, &patch) {
		return
	}

	updated, err := provider.NewSourceProvider().GetSourceService().PatchSource(r.Context(), org, sourceID, patch)
	if err != nil {
		utils.HandleError(w, err)
		return
	}
	utils.RespondJSON(w, http.StatusOK, updated, "source")
}

// CreateSourceAPIKey handles POST /sources/rotate-key?source_id=. It answers 201 with every key of the source, the
// new one first with its value. The call takes no body; one sent anyway is not read.
func (h *SourceHandler) CreateSourceAPIKey(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "source:update")
	if !ok {
		return
	}

	sourceID, ok := sourceIDOfQuery(w, r)
	if !ok {
		return
	}
	// Added before the call, so a refused attempt also records which source it was for.
	audit.AddDetail(r.Context(), "source_id", sourceID)

	keys, err := provider.NewSourceProvider().GetSourceService().CreateSourceAPIKey(r.Context(), org, sourceID)
	if err != nil {
		utils.HandleError(w, err)
		return
	}

	audit.SetTargetID(r.Context(), keys.APIKeys[0].KeyID)
	utils.RespondJSON(w, http.StatusCreated, keys, "source")
}

// GetSourceAPIKeys handles GET /sources/rotate-key?source_id=. It answers 200 with the keys of the source, the
// latest first, without their values.
func (h *SourceHandler) GetSourceAPIKeys(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "source:view")
	if !ok {
		return
	}

	sourceID, ok := sourceIDOfQuery(w, r)
	if !ok {
		return
	}

	keys, err := provider.NewSourceProvider().GetSourceService().GetSourceAPIKeys(r.Context(), org, sourceID)
	if err != nil {
		utils.HandleError(w, err)
		return
	}
	utils.RespondJSON(w, http.StatusOK, keys, "source")
}

// DeleteSourceAPIKey handles DELETE /sources/rotate-key/{keyId}. It answers 204 with no body. The source is found
// from the key, so no source_id is taken.
func (h *SourceHandler) DeleteSourceAPIKey(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "source:update")
	if !ok {
		return
	}

	keyID, ok := utils.ParseUUID(r.PathValue("keyId"))
	if !ok {
		utils.HandleError(w, errors2.NewClientError(errors2.InvalidSourceKeyID, http.StatusBadRequest))
		return
	}

	if err := provider.NewSourceProvider().GetSourceService().DeleteSourceAPIKey(r.Context(), org,
		keyID); err != nil {
		utils.HandleError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetSourcePermissions handles GET /sources/{sourceId}/permissions. It answers 200 with the permissions of the
// source, sorted by attribute, or {"permissions": []}.
func (h *SourceHandler) GetSourcePermissions(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "source:view")
	if !ok {
		return
	}

	sourceID, ok := sourceIDOf(w, r)
	if !ok {
		return
	}

	permissions, err := provider.NewSourceProvider().GetSourceService().GetSourcePermissions(r.Context(), org,
		sourceID)
	if err != nil {
		utils.HandleError(w, err)
		return
	}
	utils.RespondJSON(w, http.StatusOK, permissions, "source")
}

// PutSourcePermissions handles PUT /sources/{sourceId}/permissions. It answers 200 with the stored list.
func (h *SourceHandler) PutSourcePermissions(w http.ResponseWriter, r *http.Request) {
	changePermissions(w, r, provider.NewSourceProvider().GetSourceService().PutSourcePermissions)
}

// PatchSourcePermissions handles PATCH /sources/{sourceId}/permissions. It answers 200 with the full stored list.
func (h *SourceHandler) PatchSourcePermissions(w http.ResponseWriter, r *http.Request) {
	changePermissions(w, r, provider.NewSourceProvider().GetSourceService().PatchSourcePermissions)
}

// GetSourceTemplates handles GET /templates/sources. It answers 200 with the source templates, one per source
// type. They are the same for every organization, but the call is checked like the other source reads.
func (h *SourceHandler) GetSourceTemplates(w http.ResponseWriter, r *http.Request) {
	if _, ok := organizationOf(w, r, "source:view"); !ok {
		return
	}
	utils.RespondJSON(w, http.StatusOK, model.SourceTemplates(), "source")
}

// changePermissions runs what PUT and PATCH of the permissions share: the checks, the body, and change, which is
// the service method of the one or the other. Body is the body type of that method: the list of PUT, or the add
// and remove lists of PATCH.
func changePermissions[Body any](w http.ResponseWriter, r *http.Request,
	change func(ctx context.Context, org orgModel.Ref, sourceID string,
		req Body) (*model.SourcePermissionList, error)) {
	org, ok := organizationOf(w, r, "source:update")
	if !ok {
		return
	}

	sourceID, ok := sourceIDOf(w, r)
	if !ok {
		return
	}

	var req Body
	if !decodeBody(w, r, &req) {
		return
	}

	permissions, err := change(r.Context(), org, sourceID, req)
	if err != nil {
		utils.HandleError(w, err)
		return
	}
	utils.RespondJSON(w, http.StatusOK, permissions, "source")
}

// maxBodyBytes is the largest request body a source endpoint reads, far above any real request: a permission
// list for hundreds of attributes is a few tens of KB.
const maxBodyBytes = 1 << 20

// decodeBody reads the JSON body of a request into v, refusing a field v does not have and a body over
// maxBodyBytes. When the body cannot be read, it writes the 400 and returns false.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		description := utils.HandleDecodeError(err, "source")
		var missing *model.MissingPermissionField
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &missing):
			description = missing.Error()
		case errors.As(err, &tooLarge):
			description = "The request body must be at most 1 MiB."
		}
		utils.HandleError(w, errors2.NewClientError(errors2.ErrorMessage{
			Code:        errors2.InvalidSourceRequest.Code,
			Message:     errors2.InvalidSourceRequest.Message,
			Description: description,
		}, http.StatusBadRequest))
		return false
	}
	return true
}

// sourceIDOf returns the source ID of the path in lower case. When it is not a UUID, it writes the 400 and returns
// false.
func sourceIDOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	sourceID, ok := utils.ParseUUID(r.PathValue("sourceId"))
	if !ok {
		utils.HandleError(w, errors2.NewClientError(errors2.InvalidSourceID, http.StatusBadRequest))
	}
	return sourceID, ok
}

// sourceIDOfQuery returns the source_id of the query in lower case. When it is missing or not a UUID, it writes the
// 400 and returns false. A source_id sent twice is read from its first value.
func sourceIDOfQuery(w http.ResponseWriter, r *http.Request) (string, bool) {
	sourceID, ok := utils.ParseUUID(r.URL.Query().Get("source_id"))
	if !ok {
		utils.HandleError(w, errors2.NewClientError(errors2.InvalidSourceID, http.StatusBadRequest))
	}
	return sourceID, ok
}

// organizationOf runs the checks every source endpoint starts with: the token and its scope, the organization of
// the path, and whether CDS is enabled for it. It writes the error response and returns false when one fails.
func organizationOf(w http.ResponseWriter, r *http.Request, scope string) (orgModel.Ref, bool) {
	if err := security.AuthnAndAuthz(r, scope); err != nil {
		utils.HandleError(w, err)
		return orgModel.Ref{}, false
	}
	org, err := orgService.ResolveOrganization(r.Context(), utils.ExtractOrgHandleFromPath(r))
	if err != nil {
		utils.HandleError(w, err)
		return orgModel.Ref{}, false
	}
	if !adminConfigService.GetAdminConfigService().IsCDSEnabled(r.Context(), org.ID) {
		utils.HandleError(w, errors2.NewClientError(errors2.CDSNotEnabled, http.StatusBadRequest))
		return orgModel.Ref{}, false
	}
	return org, true
}

// sourceLocation is the URL of a source under the path of the organization of the request, for example
// https://localhost:8900/t/acme/cds/api/v1/sources/{id}, or .../t/{primary}/o/{orgId}/cds/... for a child.
func sourceLocation(r *http.Request, sourceID string) string {
	return strings.TrimSuffix(config.GetCDSRuntime().Config.ServerURL, "/") + utils.ExtractOrgBasePath(r) +
		constants.APIBasePath + "/v1/sources/" + sourceID
}
