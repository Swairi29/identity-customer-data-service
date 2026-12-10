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

// GetSourcePermissions returns the permissions of a source of an organization, sorted by attribute.
var GetSourcePermissions = newQuery("CDS-SRC-04",
	`SELECT attribute, can_read, can_write FROM source_attribute_permissions
	WHERE source_id = $1 AND org_id = $2 ORDER BY attribute`)

// GetAllSources returns the sources of an organization, newest first. source_id breaks a tie between two sources
// created in the same microsecond, so the order is the same on every call and every database.
var GetAllSources = newQuery("CDS-SRC-05",
	`SELECT source_id, name, type, description, icon_url FROM sources
	WHERE org_id = $1 ORDER BY created_at DESC, source_id`)

// DeleteSource deletes a source of an organization. Its API keys and permissions go with it, by ON DELETE CASCADE.
var DeleteSource = newQuery("CDS-SRC-06", `DELETE FROM sources WHERE source_id = $1 AND org_id = $2`)

// LockSource reads a source of an organization and locks its row until the transaction ends, so two changes of the
// same source wait for each other. The inbuilt database takes its write lock when the transaction begins, so it
// needs no row lock. SQL Server takes the lock with a table hint, in queries_mssql.go.
var LockSource = newQuery("CDS-SRC-07",
	`SELECT source_id, org_id, name, type, description, icon_url, created_at, updated_at
	FROM sources WHERE source_id = $1 AND org_id = $2
	FOR UPDATE`,
	`SELECT source_id, org_id, name, type, description, icon_url, created_at, updated_at
	FROM sources WHERE source_id = $1 AND org_id = $2`)

// UpdateSource writes the fields of a source that a PATCH can change. source_id, type and created_at never change.
var UpdateSource = newQuery("CDS-SRC-08",
	`UPDATE sources SET name = $1, description = $2, icon_url = $3, updated_at = $4
	WHERE source_id = $5 AND org_id = $6`)

// GetSourceAPIKeys returns the key IDs of a source of an organization, the latest first. key_id breaks a tie between
// two keys created in the same microsecond, so the order is the same on every call and every database.
var GetSourceAPIKeys = newQuery("CDS-SRC-09",
	`SELECT key_id FROM source_api_keys WHERE source_id = $1 AND org_id = $2 ORDER BY created_at DESC, key_id`)

// CDS-SRC-10 (LockSourceAPIKey) is retired: a key delete locked the key before its source, the reverse of a
// source delete, and the two could deadlock.

// DeleteSourceAPIKey deletes an API key of an organization.
var DeleteSourceAPIKey = newQuery("CDS-SRC-11", `DELETE FROM source_api_keys WHERE key_id = $1 AND org_id = $2`)

// The permission statements take no org_id: they run only in a transaction that has found and locked the source in
// its organization with LockSource.

// DeleteSourcePermissions deletes every permission of a source.
var DeleteSourcePermissions = newQuery("CDS-SRC-12",
	`DELETE FROM source_attribute_permissions WHERE source_id = $1`)

// CDS-SRC-13 (InsertSourcePermission) and CDS-SRC-14 (DeleteSourcePermission) are retired: they wrote one
// permission per statement. InsertSourcePermissions and DeleteSourcePermissionsOn write a batch.

// TouchSource sets the updated_at of a source of an organization, for a change of its permissions.
var TouchSource = newQuery("CDS-SRC-15", `UPDATE sources SET updated_at = $1 WHERE source_id = $2 AND org_id = $3`)

// GetSourceOfAPIKey returns the source of an API key of an organization, without a lock. A key delete runs it to
// find which source to lock: every write to a source's keys locks the source first, as a source delete does.
var GetSourceOfAPIKey = newQuery("CDS-SRC-16",
	`SELECT source_id FROM source_api_keys WHERE key_id = $1 AND org_id = $2`)

// LockSourceAPIKeys returns the key IDs of a source of an organization, the latest first, and locks their rows
// until the transaction ends. A key change runs it after it locks the source, to count the keys. It is a locking
// read so that it sees the latest keys: on MySQL a plain read would return the view of the transaction's first
// plain read (GetSourceOfAPIKey), and could miss a key deleted in the meantime. The inbuilt database takes its
// write lock when the transaction begins, so it needs no row lock. SQL Server takes the lock with a table hint, in
// queries_mssql.go.
var LockSourceAPIKeys = newQuery("CDS-SRC-17",
	`SELECT key_id FROM source_api_keys WHERE source_id = $1 AND org_id = $2 ORDER BY created_at DESC, key_id
	FOR UPDATE`,
	`SELECT key_id FROM source_api_keys WHERE source_id = $1 AND org_id = $2 ORDER BY created_at DESC, key_id`)

// InsertSourcePermissions stores what a source may do with some attributes. The %s is the VALUES list, six
// parameters a row: source_id, attribute, attribute_id, org_id, can_read, can_write.
var InsertSourcePermissions = newQuery("CDS-SRC-18",
	`INSERT INTO source_attribute_permissions (source_id, attribute, attribute_id, org_id, can_read, can_write)
	VALUES %s`)

// DeleteSourcePermissionsOn deletes the permissions of a source on some attributes. $1 is the source; the %s is
// the IN list of attributes, from $2.
var DeleteSourcePermissionsOn = newQuery("CDS-SRC-19",
	`DELETE FROM source_attribute_permissions WHERE source_id = $1 AND attribute IN (%s)`)
