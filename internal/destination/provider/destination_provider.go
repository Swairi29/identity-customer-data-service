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

// Package provider supplies the destination service.
package provider

import (
	"github.com/wso2/identity-customer-data-service/internal/destination/service"
)

// DestinationProviderInterface defines the interface for the destination provider.
type DestinationProviderInterface interface {
	GetDestinationService() service.DestinationServiceInterface
}

// DestinationProvider is the default implementation of the DestinationProviderInterface.
type DestinationProvider struct{}

// NewDestinationProvider creates a new instance of DestinationProvider.
func NewDestinationProvider() DestinationProviderInterface {
	return &DestinationProvider{}
}

// GetDestinationService returns the destination service instance.
func (dp *DestinationProvider) GetDestinationService() service.DestinationServiceInterface {
	return service.GetDestinationService()
}
