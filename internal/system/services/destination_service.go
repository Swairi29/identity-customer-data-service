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

package services

import (
	"net/http"
	"strings"

	"github.com/wso2/identity-customer-data-service/internal/destination/handler"
	"github.com/wso2/identity-customer-data-service/internal/system/audit"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
)

// DestinationService registers the destination endpoints.
type DestinationService struct {
	handler *handler.DestinationHandler
	mux     *http.ServeMux
}

// NewDestinationService registers the destination routes on mux and returns the service.
func NewDestinationService(mux *http.ServeMux) *DestinationService {
	s := &DestinationService{
		handler: handler.NewDestinationHandler(),
		mux:     mux,
	}

	const base = constants.APIBasePath + "/v1"
	// Writes are audited; reads are not. The ID of a new destination is not in the path, so its handler sets it.
	s.mux.HandleFunc("POST "+base+"/destinations", audit.Wrap(audit.DestinationCreate, s.handler.AddDestination))
	s.mux.HandleFunc("GET "+base+"/destinations", s.handler.GetAllDestinations)
	s.mux.HandleFunc("GET "+base+"/destinations/{destinationId}", s.handler.GetDestination)
	s.mux.HandleFunc("PATCH "+base+"/destinations/{destinationId}",
		audit.Wrap(audit.DestinationUpdate, s.handler.PatchDestination))
	s.mux.HandleFunc("DELETE "+base+"/destinations/{destinationId}",
		audit.Wrap(audit.DestinationDelete, s.handler.DeleteDestination))

	return s
}

// Route handles tenant-aware routing for destinations, without a trailing slash.
func (s *DestinationService) Route(w http.ResponseWriter, r *http.Request) {
	if trimmed := strings.TrimSuffix(r.URL.Path, "/"); trimmed != "" {
		r.URL.Path = trimmed
	}
	s.mux.ServeHTTP(w, r)
}
