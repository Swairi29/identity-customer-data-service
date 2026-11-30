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
	"fmt"
	"testing"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
	mssql "github.com/microsoft/go-mssqldb"
	oranetwork "github.com/sijms/go-ora/v2/network"
)

func TestIsUniqueViolation(t *testing.T) {
	// The DB client wraps driver errors with %w, so each case is also checked wrapped.
	wrap := func(err error) error { return fmt.Errorf("query CDS-SRC-05 failed: %w", err) }

	violations := map[string]error{
		"postgres":    &pq.Error{Code: "23505"},
		"mysql":       &mysqldriver.MySQLError{Number: 1062},
		"mssql":       mssql.Error{Number: 2627},
		"mssql index": mssql.Error{Number: 2601},
		"oracle":      &oranetwork.OracleError{ErrCode: 1},
	}
	for name, err := range violations {
		if !IsUniqueViolation(err) || !IsUniqueViolation(wrap(err)) {
			t.Errorf("%s: want a unique violation", name)
		}
	}

	others := map[string]error{
		"nil":             nil,
		"plain":           errors.New("connection refused"),
		"postgres fk":     &pq.Error{Code: "23503"},
		"mysql deadlock":  &mysqldriver.MySQLError{Number: 1213},
		"mssql deadlock":  mssql.Error{Number: 1205},
		"oracle not null": &oranetwork.OracleError{ErrCode: 1400},
	}
	for name, err := range others {
		if IsUniqueViolation(err) || (err != nil && IsUniqueViolation(wrap(err))) {
			t.Errorf("%s: want no unique violation", name)
		}
	}
}
