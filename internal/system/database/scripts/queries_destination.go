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

// Statements for destinations. The domain is CDS-DST (destinations, destination_attribute_permissions).

// InsertDestination stores a new destination. endpoint and auth_config are JSON text; auth_secret is the sealed
// secret of the auth type, and auth_secret_key_id the key it was sealed under. Both are NULL for NONE.
var InsertDestination = newQuery("CDS-DST-01",
	`INSERT INTO destinations (destination_id, org_id, name, type, description, icon_url, enabled, endpoint,
	auth_type, auth_config, auth_secret, auth_secret_key_id, created_at, updated_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`)

// GetDestination returns a destination of an organization that is not deleted. It does not read the sealed
// secret: no response returns it, and nothing sends data to a destination yet.
var GetDestination = newQuery("CDS-DST-02",
	`SELECT destination_id, org_id, name, type, description, icon_url, enabled, endpoint, auth_type, auth_config,
	created_at, updated_at
	FROM destinations WHERE destination_id = $1 AND org_id = $2 AND deleted_at IS NULL`)

// GetDestinationPermissions returns the permissions of a destination of an organization, with the name,
// application, scope and mutability of each schema attribute as the schema holds them now, so the store builds the
// path and leaves out what a destination can no longer receive from the current attribute.
var GetDestinationPermissions = newQuery("CDS-DST-03",
	`SELECT p.attribute_id, s.attribute_name, s.application_identifier, s.scope, s.mutability
	FROM destination_attribute_permissions p JOIN profile_schema s ON s.attribute_id = p.attribute_id
	WHERE p.destination_id = $1 AND p.org_id = $2`)

// GetAllDestinations returns the destinations of an organization that are not deleted, newest first.
// destination_id breaks a tie between two destinations created in the same microsecond, so the order is the same
// on every call and every database.
var GetAllDestinations = newQuery("CDS-DST-04",
	`SELECT destination_id, name, type, description, icon_url, enabled FROM destinations
	WHERE org_id = $1 AND deleted_at IS NULL ORDER BY created_at DESC, destination_id`)

// LockDestination reads a destination of an organization that is not deleted and locks its row until the
// transaction ends, so two changes of the same destination wait for each other. Every write to a destination or its
// permissions takes this lock first, so they never deadlock. It also reads the sealed secret, so an update that
// keeps the secret writes it back as it is. The inbuilt database takes its write lock when the transaction begins,
// so it needs no row lock. SQL Server takes the lock with a table hint, in queries_mssql.go.
var LockDestination = newQuery("CDS-DST-05",
	`SELECT destination_id, org_id, name, type, description, icon_url, enabled, endpoint, auth_type, auth_config,
	auth_secret, auth_secret_key_id, created_at, updated_at
	FROM destinations WHERE destination_id = $1 AND org_id = $2 AND deleted_at IS NULL
	FOR UPDATE`,
	`SELECT destination_id, org_id, name, type, description, icon_url, enabled, endpoint, auth_type, auth_config,
	auth_secret, auth_secret_key_id, created_at, updated_at
	FROM destinations WHERE destination_id = $1 AND org_id = $2 AND deleted_at IS NULL`)

// UpdateDestination writes the fields of a destination that a PATCH can change, the sealed secret included.
// destination_id, org_id, type and created_at never change.
var UpdateDestination = newQuery("CDS-DST-08",
	`UPDATE destinations SET name = $1, description = $2, icon_url = $3, enabled = $4, endpoint = $5,
	auth_type = $6, auth_config = $7, auth_secret = $8, auth_secret_key_id = $9, updated_at = $10
	WHERE destination_id = $11 AND org_id = $12`)

// The permission statements take no org_id: they run only in a transaction that has found and locked the
// destination in its organization with LockDestination.

// DeleteDestinationPermissions deletes every permission of a destination.
var DeleteDestinationPermissions = newQuery("CDS-DST-06",
	`DELETE FROM destination_attribute_permissions WHERE destination_id = $1`)

// SoftDeleteDestination marks a destination of an organization as deleted and wipes its sealed secret. Its row is
// kept, with the settings that are not secret, and its name is free again: the unique index on the name covers only
// the destinations that are not deleted.
var SoftDeleteDestination = newQuery("CDS-DST-07",
	`UPDATE destinations SET deleted_at = $1, auth_secret = NULL, auth_secret_key_id = NULL
	WHERE destination_id = $2 AND org_id = $3 AND deleted_at IS NULL`)
