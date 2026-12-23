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

const errorMetricMySQLBinaryCollation = "utf8mb4_bin"

type errorMetricMySQLBinaryColumn struct {
	Table      string
	Column     string
	ColumnType string
	Default    string
}

// errorMetricMySQLBinaryColumns lists the string columns that participate in
// the unique metric keys or exact-match filters. Go treats their values as
// case-sensitive keys; MySQL's default case-insensitive collation would merge
// case variants on upsert and match them in filters.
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

// ensureErrorMetricMySQLBinaryCollation aligns MySQL string column collations
// with the Go map keys used for error metric buckets and filters. It is a
// no-op on SQLite and PostgreSQL, whose equality comparisons are already
// case-sensitive, and skips ALTERs once every column uses the binary collation.
func ensureErrorMetricMySQLBinaryCollation(db *gorm.DB) error {
	if db == nil || db.Dialector.Name() != "mysql" {
		return nil
	}
	if !db.Migrator().HasTable(&ErrorMetric{}) || !db.Migrator().HasTable(&ErrorMetricAttempts{}) {
		return nil
	}
	for _, spec := range errorMetricMySQLBinaryColumns {
		var collation string
		if err := db.Raw(
			"SELECT COLLATION_NAME FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?",
			spec.Table, spec.Column,
		).Scan(&collation).Error; err != nil {
			return err
		}
		if collation == "" || strings.EqualFold(collation, errorMetricMySQLBinaryCollation) {
			continue
		}
		statement := fmt.Sprintf("ALTER TABLE ? MODIFY COLUMN ? %s CHARACTER SET utf8mb4 COLLATE %s", spec.ColumnType, errorMetricMySQLBinaryCollation)
		if spec.Default != "" {
			statement += " " + spec.Default
		}
		if err := db.Exec(statement, clause.Table{Name: spec.Table}, clause.Column{Name: spec.Column}).Error; err != nil {
			return err
		}
	}
	return nil
}
