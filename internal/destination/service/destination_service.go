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

package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/identity-customer-data-service/internal/destination/model"
	"github.com/wso2/identity-customer-data-service/internal/destination/store"
	orgModel "github.com/wso2/identity-customer-data-service/internal/organization/model"
	"github.com/wso2/identity-customer-data-service/internal/organization/suborg"
	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

// DestinationServiceInterface is what the handlers call.
type DestinationServiceInterface interface {
	AddDestination(ctx context.Context, org orgModel.Ref,
		req model.DestinationRequest) (*model.DestinationCreated, error)
	GetDestination(ctx context.Context, org orgModel.Ref, destinationID string) (*model.DestinationDetails, error)
	GetAllDestinations(ctx context.Context, org orgModel.Ref) ([]model.Destination, error)
	DeleteDestination(ctx context.Context, org orgModel.Ref, destinationID string) error
}

// DestinationService is the default implementation.
type DestinationService struct{}

// GetDestinationService returns a new instance.
func GetDestinationService() DestinationServiceInterface {
	return &DestinationService{}
}

// now is the time a destination is created or changed, in UTC and cut to microseconds. The databases keep
// microseconds, so the time in the response to a create is the same as the time a later read returns.
func now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

// AddDestination creates a destination. A child organization cannot add one. The secret of its auth is sealed
// before it is stored, and no response returns it.
func (s *DestinationService) AddDestination(ctx context.Context, org orgModel.Ref,
	req model.DestinationRequest) (*model.DestinationCreated, error) {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return nil, err
	}
	destination, secret, err := validateDestinationRequest(req)
	if err != nil {
		return nil, err
	}
	// Permissions on POST come with the permission rules. Until then, only an empty list is taken, so a list is
	// never dropped without a word.
	if len(req.Permissions.Value) > 0 {
		return nil, errors2.NewClientError(errors2.ErrorMessage{
			Code:        errors2.InvalidDestinationPermission.Code,
			Message:     errors2.InvalidDestinationPermission.Message,
			Description: "Permissions cannot be set when a destination is added yet.",
		}, http.StatusBadRequest)
	}

	if secret != "" {
		if destination.AuthSecret, destination.AuthSecretKeyID, err = sealSecret(secret); err != nil {
			return nil, errors2.NewServerError(errors2.ErrorMessage{
				Code:        errors2.AddDestination.Code,
				Message:     errors2.AddDestination.Message,
				Description: "Failed to seal the secret of the destination.",
			}, err)
		}
	}

	createdAt := now()
	destination.DestinationID = uuid.New().String()
	destination.OrgID = org.ID
	destination.CreatedAt = createdAt
	destination.UpdatedAt = createdAt

	if err := store.AddDestination(ctx, destination); err != nil {
		if errors.Is(err, store.ErrNameTaken) {
			return nil, nameTaken(destination.Name)
		}
		return nil, err
	}

	return &model.DestinationCreated{
		DestinationID:      destination.DestinationID,
		DestinationDetails: detailsOf(destination, []string{}),
	}, nil
}

// GetDestination returns a destination of the organization with its permissions. A child organization sees only
// its own destinations: one of its parent is not found.
func (s *DestinationService) GetDestination(ctx context.Context, org orgModel.Ref,
	destinationID string) (*model.DestinationDetails, error) {
	destination, err := store.GetDestination(ctx, destinationID, org.ID)
	if err != nil {
		return nil, err
	}
	if destination == nil {
		return nil, destinationNotFound(org, destinationID)
	}
	permissions, err := store.GetDestinationPermissions(ctx, destinationID, org.ID)
	if err != nil {
		return nil, err
	}
	details := detailsOf(*destination, permissions)
	return &details, nil
}

// GetAllDestinations returns the destinations of the organization, newest first. A child organization sees only its
// own destinations, and it cannot add any, so its list is empty.
func (s *DestinationService) GetAllDestinations(ctx context.Context, org orgModel.Ref) ([]model.Destination, error) {
	return store.GetAllDestinations(ctx, org.ID)
}

// DeleteDestination soft deletes a destination of the organization: its permissions are deleted, its secret is
// wiped, its row is kept as deleted and its name can be used again. A child organization cannot delete one. The
// call is idempotent: a destination that does not exist is not an error, so there is no lookup first.
func (s *DestinationService) DeleteDestination(ctx context.Context, org orgModel.Ref, destinationID string) error {
	if err := suborg.RejectWrite(ctx, org.ID); err != nil {
		return err
	}
	return store.DeleteDestination(ctx, destinationID, org.ID, now())
}

// destinationNotFound is the 404 of a destination the organization does not have, or a deleted one. It names the
// organization by its handle, as the contract example does.
func destinationNotFound(org orgModel.Ref, destinationID string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.DestinationNotFound.Code,
		Message:     errors2.DestinationNotFound.Message,
		Description: fmt.Sprintf("No destination with ID '%s' exists in organization '%s'.", destinationID, org.Handle),
	}, http.StatusNotFound)
}

// nameTaken is the 409 of a name that another destination of the organization already has.
func nameTaken(name string) error {
	return errors2.NewClientError(errors2.ErrorMessage{
		Code:        errors2.DestinationAlreadyExists.Code,
		Message:     errors2.DestinationAlreadyExists.Message,
		Description: fmt.Sprintf("A destination named '%s' already exists in this organization.", name),
	}, http.StatusConflict)
}

// detailsOf builds the response details of a stored destination. permissions must not be nil, so a response shows
// "permissions": [] when there are none.
func detailsOf(d model.DestinationRecord, permissions []string) model.DestinationDetails {
	return model.DestinationDetails{
		Name:        d.Name,
		Type:        d.Type,
		Description: d.Description,
		IconURL:     d.IconURL,
		Enabled:     d.Enabled,
		Endpoint:    endpointOf(d),
		Permissions: permissions,
		CreatedAt:   d.CreatedAt,
		UpdatedAt:   d.UpdatedAt,
	}
}

// endpointOf builds the response endpoint of a stored destination. It takes only the settings that are not
// secret: model.AuthResponse has no field a secret could go in.
func endpointOf(d model.DestinationRecord) model.EndpointResponse {
	return model.EndpointResponse{
		URL:        d.Endpoint.URL,
		Headers:    d.Endpoint.Headers,
		TimeoutMS:  d.Endpoint.TimeoutMS,
		Deployment: d.Endpoint.Deployment,
		Auth: model.AuthResponse{
			Type:     d.AuthType,
			Header:   d.AuthConfig.Header,
			Username: d.AuthConfig.Username,
			TokenURL: d.AuthConfig.TokenURL,
			ClientID: d.AuthConfig.ClientID,
			Scope:    d.AuthConfig.Scope,
		},
	}
}
