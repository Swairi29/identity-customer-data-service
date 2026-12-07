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

package scripts

// Statements for sources. The domain is CDS-SRC (sources, source_api_keys, source_attribute_permissions).

// InsertSource stores a new source.
var InsertSource = newQuery("CDS-SRC-01",
	`INSERT INTO sources (source_id, org_id, name, type, description, icon_url, created_at, updated_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`)

// InsertSourceAPIKey stores the hash of a new API key of a source. The key value itself is never stored.
var InsertSourceAPIKey = newQuery("CDS-SRC-02",
	`INSERT INTO source_api_keys (key_id, source_id, org_id, key_hash, created_at) VALUES ($1, $2, $3, $4, $5)`)

// GetSource returns a source of an organization.
var GetSource = newQuery("CDS-SRC-03",
	`SELECT source_id, org_id, name, type, description, icon_url, created_at, updated_at
	FROM sources WHERE source_id = $1 AND org_id = $2`)

// GetSourcePermissions returns the permissions of a source, sorted by attribute.
var GetSourcePermissions = newQuery("CDS-SRC-04",
	`SELECT attribute, can_read, can_write FROM source_attribute_permissions
	WHERE source_id = $1 ORDER BY attribute`)

// GetAllSources returns the sources of an organization, newest first. source_id breaks a tie between two sources
// created in the same microsecond, so the order is the same on every call and every database.
var GetAllSources = newQuery("CDS-SRC-05",
	`SELECT source_id, name, type, description, icon_url FROM sources
	WHERE org_id = $1 ORDER BY created_at DESC, source_id`)

// DeleteSource deletes a source of an organization. Its API keys and permissions go with it, by ON DELETE CASCADE.
var DeleteSource = newQuery("CDS-SRC-06", `DELETE FROM sources WHERE source_id = $1 AND org_id = $2`)
