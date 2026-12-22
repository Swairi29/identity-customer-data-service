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

// Package handler serves the destination endpoints.
package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	adminConfigService "github.com/wso2/identity-customer-data-service/internal/admin_config/service"
	"github.com/wso2/identity-customer-data-service/internal/destination/model"
	"github.com/wso2/identity-customer-data-service/internal/destination/provider"
	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	orgService "github.com/wso2/identity-customer-data-service/internal/organization/service"
	"github.com/wso2/identity-customer-data-service/internal/system/audit"
	"github.com/wso2/identity-customer-data-service/internal/system/config"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
	"github.com/wso2/identity-customer-data-service/internal/system/security"
	"github.com/wso2/identity-customer-data-service/internal/system/utils"
)

// DestinationHandler handles the destination endpoints.
type DestinationHandler struct{}

// NewDestinationHandler returns a new DestinationHandler instance.
func NewDestinationHandler() *DestinationHandler {
	return &DestinationHandler{}
}

// AddDestination handles POST /destinations. It answers 201 with the destination and a Location header.
func (h *DestinationHandler) AddDestination(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "destination:create")
	if !ok {
		return
	}

	var req model.DestinationRequest
	if !decodeBody(w, r, &req) {
		return
	}

	created, err := provider.NewDestinationProvider().GetDestinationService().AddDestination(r.Context(), org, req)
	if err != nil {
		utils.HandleError(w, err)
		return
	}

	audit.SetTargetID(r.Context(), created.DestinationID)
	w.Header().Set("Location", destinationLocation(r, created.DestinationID))
	utils.RespondJSON(w, http.StatusCreated, created, "destination")
}

// GetDestination handles GET /destinations/{destinationId}.
func (h *DestinationHandler) GetDestination(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "destination:view")
	if !ok {
		return
	}

	destinationID, ok := destinationIDOf(w, r)
	if !ok {
		return
	}

	destination, err := provider.NewDestinationProvider().GetDestinationService().GetDestination(r.Context(), org,
		destinationID)
	if err != nil {
		utils.HandleError(w, err)
		return
	}
	utils.RespondJSON(w, http.StatusOK, destination, "destination")
}

// GetAllDestinations handles GET /destinations. It answers 200 with the destinations of the organization, newest
// first, or [].
func (h *DestinationHandler) GetAllDestinations(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "destination:view")
	if !ok {
		return
	}

	destinations, err := provider.NewDestinationProvider().GetDestinationService().GetAllDestinations(r.Context(),
		org)
	if err != nil {
		utils.HandleError(w, err)
		return
	}
	utils.RespondJSON(w, http.StatusOK, destinations, "destination")
}

// DeleteDestination handles DELETE /destinations/{destinationId}. It answers 204 with no body, also when the
// destination does not exist or is already deleted.
func (h *DestinationHandler) DeleteDestination(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "destination:delete")
	if !ok {
		return
	}

	destinationID, ok := destinationIDOf(w, r)
	if !ok {
		return
	}

	if err := provider.NewDestinationProvider().GetDestinationService().DeleteDestination(r.Context(), org,
		destinationID); err != nil {
		utils.HandleError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PatchDestination handles PATCH /destinations/{destinationId}. It answers 200 with the whole destination after
// the change, without its secret.
func (h *DestinationHandler) PatchDestination(w http.ResponseWriter, r *http.Request) {
	org, ok := organizationOf(w, r, "destination:update")
	if !ok {
		return
	}

	destinationID, ok := destinationIDOf(w, r)
	if !ok {
		return
	}

	// destination_id, type, created_at and updated_at are not fields of DestinationPatch, so sending one is refused
	// here as an unknown field.
	var patch model.DestinationPatch
	if !decodeBody(w, r, &patch) {
		return
	}

	updated, err := provider.NewDestinationProvider().GetDestinationService().PatchDestination(r.Context(), org,
		destinationID, patch)
	if err != nil {
		utils.HandleError(w, err)
		return
	}
	utils.RespondJSON(w, http.StatusOK, updated, "destination")
}

// maxBodyBytes is the largest request body a destination endpoint reads, far above any real request.
const maxBodyBytes = 1 << 20

// decodeBody reads the JSON body of a request into v, refusing a field v does not have and a body over
// maxBodyBytes. When the body cannot be read, it writes the 400 and returns false.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		description := utils.HandleDecodeError(err, "destination")
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			description = "The request body must be at most 1 MiB."
		}
		utils.HandleError(w, errors2.NewClientError(errors2.ErrorMessage{
			Code:        errors2.InvalidDestinationRequest.Code,
			Message:     errors2.InvalidDestinationRequest.Message,
			Description: description,
		}, http.StatusBadRequest))
		return false
	}
	return true
}

// destinationIDOf returns the destination ID of the path in lower case. When it is not a UUID, it writes the 400
// and returns false.
func destinationIDOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	destinationID, ok := utils.ParseUUID(r.PathValue("destinationId"))
	if !ok {
		utils.HandleError(w, errors2.NewClientError(errors2.InvalidDestinationID, http.StatusBadRequest))
	}
	return destinationID, ok
}

// organizationOf runs the checks every destination endpoint starts with: the token and its scope, the
// organization of the path, and whether CDS is enabled for it. It writes the error response and returns false when
// one fails. In a child organization the token needs the org: form of the scope.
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

// destinationLocation is the URL of a destination under the path of the organization of the request, for example
// https://localhost:8900/t/acme/cds/api/v1/destinations/{id}, or .../t/{primary}/o/{orgId}/cds/... for a child.
func destinationLocation(r *http.Request, destinationID string) string {
	return strings.TrimSuffix(config.GetCDSRuntime().Config.ServerURL, "/") + utils.ExtractOrgBasePath(r) +
		constants.APIBasePath + "/v1/destinations/" + destinationID
}
