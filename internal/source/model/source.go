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

// Package model defines the sources of an organization, the systems that send data to CDS, and their API
// requests and responses.
package model

import "time"

// SourceType is the kind of a source, fixed when the source is created.
type SourceType string

// The source types the API accepts.
const (
	// TypeWebhook is a system that pushes data over HTTP, such as a CRM.
	TypeWebhook SourceType = "WEBHOOK"
	// TypeApplication is a web or mobile application of the organization.
	TypeApplication SourceType = "APPLICATION"
	// TypeIdentityProvider is an identity provider.
	TypeIdentityProvider SourceType = "IDENTITY_PROVIDER"
)

// Valid reports whether t is one of the source types. The comparison is exact, so "webhook" is not valid.
func (t SourceType) Valid() bool {
	switch t {
	case TypeWebhook, TypeApplication, TypeIdentityProvider:
		return true
	default:
		return false
	}
}

// The limits of the contract. Lengths are counted in characters, not bytes.
const (
	// NameMaxLength is the longest name, after trimming.
	NameMaxLength = 255
	// DescriptionMaxLength is the longest description, after trimming.
	DescriptionMaxLength = 1024
	// IconURLMaxLength is the longest icon URL.
	IconURLMaxLength = 2048
	// AttributeMaxLength is the longest attribute path in a permission.
	AttributeMaxLength = 255
	// MaxAPIKeys is the most API keys a source has at the same time.
	MaxAPIKeys = 2
)

// SourceRecord is a source as CDS stores it, one row of the sources table. It is never written to a response:
// the handlers build the response types from it.
type SourceRecord struct {
	SourceID    string
	OrgID       string
	Name        string
	Type        SourceType
	Description string
	// IconURL is empty when the source has no icon.
	IconURL   string
	CreatedAt time.Time
	UpdatedAt time.Time
}
