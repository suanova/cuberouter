/*
Copyright (C) 2023-2026 QuantumNous
Copyright (C) 2026 CubeRouter

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package model

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	errorMetricMySQLNoPadCollation  = "utf8mb4_0900_bin"
	errorMetricMySQLLegacyCollation = "utf8mb4_bin"
)

type errorMetricMySQLBinaryColumn struct {
	Table      string
	Column     string
	ColumnType string
	Default    string
}

// errorMetricMySQLBinaryColumns lists the string columns that participate in
// the unique metric keys or exact-match filters. Go treats their values as
// case- and byte-exact keys; MySQL VARCHAR comparison can merge case variants
// under its default collation and trailing spaces under PAD SPACE collations.
// MySQL 8+ has the NO PAD binary collation utf8mb4_0900_bin; older versions
// fall back to case-sensitive utf8mb4_bin.
var errorMetricMySQLBinaryColumns = []errorMetricMySQLBinaryColumn{
	{Table: "error_metrics", Column: "node_name", ColumnType: "varchar(64)", Default: "DEFAULT ''"},
	{Table: "error_metrics", Column: "model_name", ColumnType: "varchar(255)", Default: "DEFAULT ''"},
	{Table: "error_metrics", Column: "source", ColumnType: "varchar(16)"},
	{Table: "error_metrics", Column: "category", ColumnType: "varchar(32)"},
	{Table: "error_metrics", Column: "code", ColumnType: "varchar(64)"},
	{Table: "error_metrics", Column: "writer_id", ColumnType: "varchar(64)", Default: "DEFAULT ''"},
	{Table: "error_metric_attempts", Column: "node_name", ColumnType: "varchar(64)", Default: "DEFAULT ''"},
	{Table: "error_metric_attempts", Column: "writer_id", ColumnType: "varchar(64)", Default: "DEFAULT ''"},
}

func errorMetricMySQLBinaryCollation(db *gorm.DB) (string, error) {
	var count int64
	if err := db.Raw(
		"SELECT COUNT(*) FROM information_schema.collations WHERE collation_name = ?",
		errorMetricMySQLNoPadCollation,
	).Scan(&count).Error; err != nil {
		return "", err
	}
	if count > 0 {
		return errorMetricMySQLNoPadCollation, nil
	}
	return errorMetricMySQLLegacyCollation, nil
}

// ensureErrorMetricMySQLBinaryCollation aligns MySQL string column collations
// with the Go map keys used for error metric buckets and filters. SQLite and
// PostgreSQL already compare these columns byte-exactly. Columns already using
// the selected binary collation are skipped, keeping restarts idempotent.
func ensureErrorMetricMySQLBinaryCollation(db *gorm.DB) error {
	if db == nil || db.Dialector.Name() != "mysql" {
		return nil
	}
	if !db.Migrator().HasTable(&ErrorMetric{}) || !db.Migrator().HasTable(&ErrorMetricAttempts{}) {
		return nil
	}
	collation, err := errorMetricMySQLBinaryCollation(db)
	if err != nil {
		return err
	}
	for _, spec := range errorMetricMySQLBinaryColumns {
		var current string
		if err := db.Raw(
			"SELECT COLLATION_NAME FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?",
			spec.Table, spec.Column,
		).Scan(&current).Error; err != nil {
			return err
		}
		if current == "" || strings.EqualFold(current, collation) {
			continue
		}
		statement := fmt.Sprintf("ALTER TABLE ? MODIFY COLUMN ? %s CHARACTER SET utf8mb4 COLLATE %s %s", spec.ColumnType, collation, spec.Default)
		if err := db.Exec(statement, clause.Table{Name: spec.Table}, clause.Column{Name: spec.Column}).Error; err != nil {
			return err
		}
	}
	return nil
}
