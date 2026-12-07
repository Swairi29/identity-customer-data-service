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
	"encoding/json"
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

// decodeBody reads the JSON body of a request into v, refusing a field v does not have. When the body cannot be
// read, it writes the 400 and returns false.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		utils.HandleError(w, errors2.NewClientError(errors2.ErrorMessage{
			Code:        errors2.InvalidSourceRequest.Code,
			Message:     errors2.InvalidSourceRequest.Message,
			Description: utils.HandleDecodeError(err, "source"),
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
