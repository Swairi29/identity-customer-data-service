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
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/sijms/go-ora/v2/network"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	errors2 "github.com/wso2/identity-customer-data-service/internal/system/errors"
)

func TestIsUniqueViolation(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		unique bool
	}{
		"nil":                        {nil, false},
		"other error":                {errors.New("boom"), false},
		"postgres unique violation":  {&pq.Error{Code: "23505"}, true},
		"postgres foreign key":       {&pq.Error{Code: "23503"}, false},
		"postgres deadlock":          {&pq.Error{Code: "40P01"}, false},
		"mysql duplicate entry":      {&mysql.MySQLError{Number: 1062}, true},
		"mysql foreign key":          {&mysql.MySQLError{Number: 1452}, false},
		"mssql unique constraint":    {mssql.Error{Number: 2627}, true},
		"mssql unique index":         {mssql.Error{Number: 2601}, true},
		"mssql foreign key":          {mssql.Error{Number: 547}, false},
		"oracle unique constraint":   {&network.OracleError{ErrCode: 1}, true},
		"oracle foreign key":         {&network.OracleError{ErrCode: 2291}, false},
		"wrapped by a store":         {fmt.Errorf("query CDS-SRC-01 failed: %w", &pq.Error{Code: "23505"}), true},
		"wrapped in a server error":  {errors2.NewServerError(errors2.ErrorMessage{}, &pq.Error{Code: "23505"}), true},
		"server error of other kind": {errors2.NewServerError(errors2.ErrorMessage{}, errors.New("boom")), false},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.unique, IsUniqueViolation(tc.err))
		})
	}
}

// TestIsUniqueViolationSQLite runs real statements, so the codes are the ones the SQLite driver returns.
func TestIsUniqueViolationSQLite(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "unique.db") + "?_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	_, err = db.Exec(`CREATE TABLE parent (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE child (id TEXT PRIMARY KEY, parent_id TEXT NOT NULL REFERENCES parent (id))`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO parent (id, name) VALUES ('p1', 'Mobile App')`)
	require.NoError(t, err)

	_, err = db.Exec(`INSERT INTO parent (id, name) VALUES ('p2', 'Mobile App')`)
	require.Error(t, err)
	require.True(t, IsUniqueViolation(err), "repeated unique value: %v", err)

	_, err = db.Exec(`INSERT INTO parent (id, name) VALUES ('p1', 'Web App')`)
	require.Error(t, err)
	require.True(t, IsUniqueViolation(err), "repeated primary key: %v", err)

	_, err = db.Exec(`INSERT INTO child (id, parent_id) VALUES ('c1', 'missing')`)
	require.Error(t, err)
	require.False(t, IsUniqueViolation(err), "a foreign-key failure is not a duplicate: %v", err)

	_, err = db.Exec(`INSERT INTO parent (id) VALUES ('p3')`)
	require.Error(t, err)
	require.False(t, IsUniqueViolation(err), "a NOT NULL failure is not a duplicate: %v", err)

	_, err = db.Exec(`INSERT INTO parent (id, name) VALUES ('p4', 'mobile app')`)
	require.NoError(t, err, "names differing only in case are different values")
}
