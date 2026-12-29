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
	"database/sql/driver"
	"strings"

	"github.com/QuantumNous/new-api/common"
	sqlite "github.com/glebarez/go-sqlite"
	"gorm.io/gorm"
)

// SQLite's built-in lower() only handles ASCII. Keep Unicode folding local to
// log searches, including names read from task JSON and the users table.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("log_lower", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if s, ok := args[0].(string); ok {
			return strings.ToLower(s), nil
		}
		return args[0], nil
	})
}

type textFilter struct {
	expression string // fixed SQL column or expression, never request input
	value      string
}

// The driver binds the pattern separately. Only fixed, internal expressions
// are interpolated here, including the JSON extraction for task models.
func textMatchSQL(expression string, dialect common.DatabaseType) string {
	switch dialect {
	case common.DatabaseTypeClickHouse:
		return "lowerUTF8(" + expression + ") LIKE lowerUTF8(?)"
	case common.DatabaseTypeSQLite:
		return "log_lower(" + expression + ") LIKE log_lower(?) ESCAPE '!'"
	default:
		return "LOWER(" + expression + ") LIKE LOWER(?) ESCAPE '!'"
	}
}

// Implicit and explicit wildcards share the same minimum keyword length.
func logSearchPattern(input string) (string, error) {
	value := strings.TrimSpace(input)
	if value != "" && !strings.Contains(value, "%") {
		value = "%" + value + "%"
	}
	return value, validateLikePattern(value)
}

func (filter textFilter) condition(dialect common.DatabaseType) (string, string, error) {
	value, err := logSearchPattern(filter.value)
	if err != nil || value == "" {
		return "", "", err
	}
	if dialect == common.DatabaseTypeClickHouse {
		value = strings.NewReplacer(`\`, `\\`, "_", `\_`).Replace(value)
	} else {
		value = strings.NewReplacer("!", "!!", "_", "!_").Replace(value)
	}
	return textMatchSQL(filter.expression, dialect), value, nil
}

func applyTextFilters(tx *gorm.DB, dialect common.DatabaseType, filters ...textFilter) (*gorm.DB, error) {
	for _, filter := range filters {
		condition, pattern, err := filter.condition(dialect)
		if err != nil {
			return nil, err
		}
		if condition != "" {
			tx = tx.Where(condition, pattern)
		}
	}
	return tx, nil
}

type LogTextFilters struct {
	ModelName         string
	Username          string
	TokenName         string
	Group             string
	RequestID         string
	UpstreamRequestID string
	ResponsibleName   string
}

func (f LogTextFilters) Apply(tx *gorm.DB) (*gorm.DB, error) {
	dialect := common.LogDatabaseType()
	tx, err := applyTextFilters(tx, dialect,
		textFilter{"logs.model_name", f.ModelName},
		textFilter{"logs.username", f.Username},
		textFilter{"logs.token_name", f.TokenName},
		textFilter{"logs." + logGroupCol, f.Group},
		textFilter{"logs.request_id", f.RequestID},
		textFilter{"logs.upstream_request_id", f.UpstreamRequestID},
	)
	if err != nil || strings.TrimSpace(f.ResponsibleName) == "" {
		return tx, err
	}

	// Match snapshots as well as current names. A separate log database has no users table.
	live, pattern, err := (textFilter{"username", f.ResponsibleName}).condition(common.MainDatabaseType())
	if err != nil {
		return nil, err
	}
	display := textMatchSQL("display_name", common.MainDatabaseType())
	users := DB.Model(&User{}).Where(live+" OR "+display, pattern, pattern)
	username, snapshotPattern, err := (textFilter{"logs.username", f.ResponsibleName}).condition(dialect)
	if err != nil {
		return nil, err
	}
	snapshot := textMatchSQL("logs.responsible_name", dialect)
	names := tx.Session(&gorm.Session{NewDB: true}).Where(username, snapshotPattern).Or(snapshot, snapshotPattern)
	if DB == LOG_DB {
		names = names.Or("logs.responsible_user_id IN (?)", users.Select("id"))
	} else {
		var ids []int
		if err := users.Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		if len(ids) > 0 {
			names = names.Or("logs.responsible_user_id IN ?", ids)
		}
	}
	return tx.Where(names), nil
}
