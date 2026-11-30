/*
 * Copyright (c) 2026, WSO2 LLC. (http://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
	mssql "github.com/microsoft/go-mssqldb"
	oranetwork "github.com/sijms/go-ora/v2/network"
	"modernc.org/sqlite"
)

// Driver codes for a unique or primary key constraint violation.
const (
	postgresUniqueViolation  = "23505"
	mysqlDuplicateEntry      = 1062
	mssqlUniqueConstraint    = 2627 // a UNIQUE or PRIMARY KEY constraint
	mssqlUniqueIndex         = 2601 // a unique index
	oracleUniqueConstraint   = 1    // ORA-00001
	sqliteConstraintUnique   = 2067 // SQLITE_CONSTRAINT_UNIQUE
	sqliteConstraintPrimeKey = 1555 // SQLITE_CONSTRAINT_PRIMARYKEY
)

// IsUniqueViolation reports whether err, or an error it wraps, is a datasource refusing a write because it
// would break a unique or primary key constraint. Every supported datasource is recognised by its driver's
// error type and code, so a store can tell a lost race on a unique column apart from any other failure.
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		return pqErr.Code == postgresUniqueViolation
	}
	var mysqlErr *mysqldriver.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == mysqlDuplicateEntry
	}
	var mssqlErr mssql.Error
	if errors.As(err, &mssqlErr) {
		return mssqlErr.Number == mssqlUniqueConstraint || mssqlErr.Number == mssqlUniqueIndex
	}
	var oraErr *oranetwork.OracleError
	if errors.As(err, &oraErr) {
		return oraErr.ErrCode == oracleUniqueConstraint
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		return sqliteErr.Code() == sqliteConstraintUnique || sqliteErr.Code() == sqliteConstraintPrimeKey
	}
	return false
}
