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

	"github.com/wso2/identity-customer-data-service/internal/source/handler"
	"github.com/wso2/identity-customer-data-service/internal/system/audit"
	"github.com/wso2/identity-customer-data-service/internal/system/constants"
)

// SourceService registers the source endpoints.
type SourceService struct {
	handler *handler.SourceHandler
	mux     *http.ServeMux
}

// NewSourceService registers the source routes on mux and returns the service.
func NewSourceService(mux *http.ServeMux) *SourceService {
	s := &SourceService{
		handler: handler.NewSourceHandler(),
		mux:     mux,
	}

	const base = constants.APIBasePath + "/v1"
	// Writes are audited; reads are not. The ID of a new source or key is not in the path, so its handler sets it.
	// The literal rotate-key paths are more specific than {sourceId}, so the mux sends them to the key handlers.
	s.mux.HandleFunc("POST "+base+"/sources", audit.Wrap(audit.SourceCreate, s.handler.AddSource))
	s.mux.HandleFunc("GET "+base+"/sources", s.handler.GetAllSources)
	s.mux.HandleFunc("GET "+base+"/sources/{sourceId}", s.handler.GetSource)
	s.mux.HandleFunc("PATCH "+base+"/sources/{sourceId}", audit.Wrap(audit.SourceUpdate, s.handler.PatchSource))
	s.mux.HandleFunc("DELETE "+base+"/sources/{sourceId}", audit.Wrap(audit.SourceDelete, s.handler.DeleteSource))
	s.mux.HandleFunc("POST "+base+"/sources/rotate-key",
		audit.Wrap(audit.SourceAPIKeyCreate, s.handler.CreateSourceAPIKey))
	s.mux.HandleFunc("GET "+base+"/sources/rotate-key", s.handler.GetSourceAPIKeys)
	s.mux.HandleFunc("DELETE "+base+"/sources/rotate-key/{keyId}",
		audit.Wrap(audit.SourceAPIKeyDelete, s.handler.DeleteSourceAPIKey))
	s.mux.HandleFunc("GET "+base+"/sources/{sourceId}/permissions", s.handler.GetSourcePermissions)
	s.mux.HandleFunc("PUT "+base+"/sources/{sourceId}/permissions",
		audit.Wrap(audit.SourcePermissionUpdate, s.handler.PutSourcePermissions))
	s.mux.HandleFunc("PATCH "+base+"/sources/{sourceId}/permissions",
		audit.Wrap(audit.SourcePermissionUpdate, s.handler.PatchSourcePermissions))
	s.mux.HandleFunc("GET "+base+"/templates/sources", s.handler.GetSourceTemplates)

	return s
}

// Route handles tenant-aware routing for sources. - removing /
func (s *SourceService) Route(w http.ResponseWriter, r *http.Request) {
	// Normalize trailing slashes for consistent matching
	if trimmed := strings.TrimSuffix(r.URL.Path, "/"); trimmed != "" {
		r.URL.Path = trimmed
	}
	s.mux.ServeHTTP(w, r)
}
