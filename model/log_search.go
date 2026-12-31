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
	"errors"
	"strings"
	"unicode/utf8"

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
	// SQLite LIKE stops at NUL, which can reduce a contains pattern to just "%".
	if strings.IndexByte(input, 0) >= 0 {
		return "", errors.New("搜索模式中不允许包含 NUL 字符")
	}
	value := strings.TrimSpace(input)
	if value == "" {
		return "", nil
	}
	if !strings.Contains(value, "%") {
		value = "%" + value + "%"
	}
	if err := validateLikePattern(value); err != nil {
		return "", err
	}
	// The shared validator checks bytes. A single multibyte character is still one search character.
	if utf8.RuneCountInString(value)-strings.Count(value, "%") < 2 {
		return "", errors.New("使用模糊搜索时，关键词长度至少为 2 个字符")
	}
	return value, nil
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
}

func (f LogTextFilters) Apply(tx *gorm.DB) (*gorm.DB, error) {
	dialect := common.LogDatabaseType()
	return applyTextFilters(tx, dialect,
		textFilter{"logs.model_name", f.ModelName},
		textFilter{"logs.username", f.Username},
		textFilter{"logs.token_name", f.TokenName},
		textFilter{"logs." + logGroupCol, f.Group},
		textFilter{"logs.request_id", f.RequestID},
		textFilter{"logs.upstream_request_id", f.UpstreamRequestID},
	)
}

// ForEachResponsibleLogBatch visits disjoint ranges in list order, so callers can
// page and aggregate without materializing every matching user from a separate DB.
func ForEachResponsibleLogBatch(tx *gorm.DB, name string, visit func(*gorm.DB) error) error {
	if strings.TrimSpace(name) == "" {
		return visit(tx)
	}

	live, pattern, err := (textFilter{"username", name}).condition(common.MainDatabaseType())
	if err != nil {
		return err
	}
	display := textMatchSQL("display_name", common.MainDatabaseType())
	users := DB.Model(&User{}).Where(live+" OR "+display, pattern, pattern).Session(&gorm.Session{})
	dialect := common.LogDatabaseType()
	username, snapshotPattern, err := (textFilter{"logs.username", name}).condition(dialect)
	if err != nil {
		return err
	}
	snapshot := textMatchSQL("logs.responsible_name", dialect)
	names := tx.Session(&gorm.Session{NewDB: true}).Where(username, snapshotPattern).Or(snapshot, snapshotPattern).Session(&gorm.Session{})
	if DB == LOG_DB {
		return visit(tx.Where(names.Or("logs.responsible_user_id IN (?)", users.Select("id"))))
	}

	// Most names match few users. Probe one beyond the bound so we can push
	// the full predicate to the log DB without walking every log in the scope.
	const batchSize = 500
	var matchingIDs []int
	if err := users.Limit(batchSize+1).Pluck("id", &matchingIDs).Error; err != nil {
		return err
	}
	const owner = "COALESCE(logs.responsible_user_id, 0)"
	if len(matchingIDs) > batchSize {
		// A common name across the site can still have very few owners in this
		// organization and time window. Resolve those owners once, not per log page.
		var scoped []int
		err := tx.Session(&gorm.Session{}).Select("DISTINCT " + owner).Limit(batchSize + 1).Find(&scoped).Error
		if err != nil || len(scoped) == 0 {
			return err
		}
		if len(scoped) <= batchSize {
			// Keep snapshot-only rows (including owner 0), but exclude any owners
			// arriving after discovery, whose live names we have not checked.
			tx = tx.Where(owner+" IN ?", scoped)
			if err := users.Where("id IN ?", scoped).Pluck("id", &matchingIDs).Error; err != nil {
				return err
			}
		}
	}
	if len(matchingIDs) <= batchSize {
		if len(matchingIDs) > 0 {
			names = names.Or("logs.responsible_user_id IN ?", matchingIDs)
		}
		return visit(tx.Where(names))
	}

	// For broad names only look up owners in the caller's filtered scope. ClickHouse
	// rows can share ID 0, so page those by time. Keep ties for the same user together.
	sortKey := "logs.id"
	if dialect == common.DatabaseTypeClickHouse {
		sortKey = "logs.created_at"
	}
	base := tx.Session(&gorm.Session{})
	var beforeKey int64
	var beforeOwner int
	for first := true; ; first = false {
		batch := base
		if !first {
			batch = base.Where("("+sortKey+" < ? OR ("+sortKey+" = ? AND "+owner+" < ?))", beforeKey, beforeKey, beforeOwner).Session(&gorm.Session{})
		}
		var keys []struct {
			SortKey int64
			Owner   int
		}
		err := batch.Select(sortKey + " AS sort_key, " + owner + " AS owner").Order(sortKey + " DESC, " + owner + " DESC").Limit(batchSize).Find(&keys).Error
		if err != nil || len(keys) == 0 {
			return err
		}

		candidates := make([]int, 0, len(keys))
		seen := make(map[int]bool)
		for _, key := range keys {
			if key.Owner > 0 && !seen[key.Owner] {
				seen[key.Owner] = true
				candidates = append(candidates, key.Owner)
			}
		}
		var ids []int
		if len(candidates) > 0 {
			if err := users.Where("id IN ?", candidates).Pluck("id", &ids).Error; err != nil {
				return err
			}
		}
		matches := names
		if len(ids) > 0 {
			matches = names.Or("logs.responsible_user_id IN ?", ids)
		}
		last := keys[len(keys)-1]
		beforeKey, beforeOwner = last.SortKey, last.Owner
		// Only visit keys whose owners we checked. A range alone can pick up
		// a newly inserted owner between two ClickHouse rows in the same second.
		if dialect == common.DatabaseTypeClickHouse {
			pairs := make([][]any, 0, len(keys))
			for i, key := range keys {
				if i == 0 || key != keys[i-1] {
					pairs = append(pairs, []any{key.SortKey, key.Owner})
				}
			}
			// Include the entire last tie even when it exceeds the discovery limit.
			batch = base.Where("("+sortKey+", "+owner+") IN ?", pairs)
		} else {
			logIDs := make([]int64, len(keys))
			for i, key := range keys {
				logIDs[i] = key.SortKey
			}
			batch = base.Where("logs.id IN ?", logIDs)
		}
		if err := visit(batch.Where(matches)); err != nil {
			return err
		}
		if len(keys) < batchSize {
			return nil
		}
	}
}
