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

package database

import (
	"errors"

	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/sijms/go-ora/v2/network"
)

// IsUniqueViolation reports whether err is a database failure because a row would repeat the value of a primary
// key, a unique constraint or a unique index. A store uses it to turn an insert that lost a race for a unique
// value into a conflict for the client, instead of checking first with a SELECT, which two requests can both
// pass. It reports false for every other error, a foreign-key failure included.
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}

	// SQLite: the extended codes SQLITE_CONSTRAINT_UNIQUE and SQLITE_CONSTRAINT_PRIMARYKEY. The other
	// constraint failures share the primary code 19, so the full code is compared.
	var sqliteErr interface{ Code() int }
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() {
		case 2067, // SQLITE_CONSTRAINT_UNIQUE
			1555: // SQLITE_CONSTRAINT_PRIMARYKEY
			return true
		}
		return false
	}

	// PostgreSQL
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		return pqErr.Code == "23505" // unique_violation
	}

	// MySQL
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062 // ER_DUP_ENTRY
	}

	// SQL Server
	var mssqlErr mssql.Error
	if errors.As(err, &mssqlErr) {
		switch mssqlErr.Number {
		case 2627, // violation of a PRIMARY KEY or UNIQUE constraint
			2601: // duplicate key row in a unique index
			return true
		}
		return false
	}

	// Oracle
	var oraErr *network.OracleError
	if errors.As(err, &oraErr) {
		return oraErr.ErrCode == 1 // ORA-00001: unique constraint violated
	}
	return false
}
