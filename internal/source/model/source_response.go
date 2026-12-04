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

package model

import "time"

// Source is an item of GET /sources. icon_url is left out when the source has none.
type Source struct {
	SourceID    string     `json:"source_id"`
	Name        string     `json:"name"`
	Type        SourceType `json:"type"`
	Description string     `json:"description"`
	IconURL     string     `json:"icon_url,omitempty"`
}

// SourceDetails is the response of GET /sources/{sourceId}. It has no source_id, because the path names the
// source already. Permissions is always written: the service sets an empty list, not nil, so a source without
// permissions shows "permissions": [] rather than null.
type SourceDetails struct {
	Name        string             `json:"name"`
	Type        SourceType         `json:"type"`
	Description string             `json:"description"`
	IconURL     string             `json:"icon_url,omitempty"`
	Permissions []SourcePermission `json:"permissions"`
	// CreatedAt and UpdatedAt are in UTC, so they are written in RFC 3339 with a Z.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SourceCreated is the response of POST /sources: the details with the source_id and the first API key, which
// is the only response that carries its key_value. SourceDetails is embedded, so its fields are written at the
// top level, as the contract's allOf asks.
type SourceCreated struct {
	SourceID string `json:"source_id"`
	SourceDetails
	APIKeys []SourceAPIKeyEntry `json:"api_keys"`
}

// SourceUpdated is the response of PATCH /sources/{sourceId}: the details with the source_id.
type SourceUpdated struct {
	SourceID string `json:"source_id"`
	SourceDetails
}

// SourceAPIKeyEntry is one API key of a source. When the key was created is kept for CDS's own use and is not
// part of the response.
type SourceAPIKeyEntry struct {
	KeyID string `json:"key_id"`
	// Latest is true for the most recently created key of the source.
	Latest bool `json:"latest"`
	// KeyValue is set only on the key the response just created, and left out everywhere else.
	KeyValue string `json:"key_value,omitempty"`
}

// SourceAPIKeyList is the response of POST and GET /sources/rotate-key, the latest key first.
type SourceAPIKeyList struct {
	APIKeys []SourceAPIKeyEntry `json:"api_keys"`
}
