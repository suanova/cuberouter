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
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/clickhouse"
	"gorm.io/gorm"
)

// Exercise the public list and statistics queries on the same records and dialect.
func runLogTextSearchAssertions(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.AutoMigrate(&Log{}, &Midjourney{}))
	originalDB, originalLogs := DB, LOG_DB
	tx := DB.Begin()
	require.NoError(t, tx.Error)
	DB, LOG_DB = tx, tx
	t.Cleanup(func() {
		DB, LOG_DB = originalDB, originalLogs
		require.NoError(t, tx.Rollback().Error)
	})
	assertLogTextSearch(t)
	const user = 354
	require.NoError(t, DB.Create(&[]Midjourney{
		{MjId: "MJ-Art_354", UserId: user, ChannelId: 1},
		{MjId: "MJ-Art_354-B", UserId: user + 1, ChannelId: 11},
		{MjId: "MJ-ArtX354", UserId: user, ChannelId: 1},
	}).Error)
	q := TaskQueryParams{MjID: "aRT_35"}
	assert.Len(t, GetAllTasks(0, 1, q), 1)
	assert.EqualValues(t, 2, CountAllTasks(q))
	drawings := GetAllUserTask(user, 0, 10, q)
	require.Len(t, drawings, 1)
	assert.Equal(t, "MJ-Art_354", drawings[0].MjId)
	assert.EqualValues(t, 1, CountAllUserTask(user, q))
	q.ChannelID = "1"
	assert.EqualValues(t, 1, CountAllTasks(q))
	require.Len(t, GetAllTasks(0, 10, q), 1)
	q = TaskQueryParams{MjID: " J "}
	require.Error(t, q.ValidateTextFilters())
	assert.Zero(t, CountAllTasks(q))
}

func TestLogTextSearchClickHouse(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_CLICKHOUSE_DSN"))
	if dsn == "" {
		t.Skip("TEST_CLICKHOUSE_DSN is not configured")
	}
	setupTaskQueryFilterTestDB(t)
	db, err := gorm.Open(clickhouse.Open(normalizeClickHouseDSN(dsn)), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	conn, err := sqlDB.Conn(t.Context())
	require.NoError(t, err)
	db.Statement.ConnPool = conn
	db.Config.ConnPool = conn
	original, originalType := LOG_DB, common.LogDatabaseType()
	LOG_DB = db
	common.SetLogDatabaseType(common.DatabaseTypeClickHouse)
	initCol()
	t.Cleanup(func() {
		LOG_DB = original
		common.SetLogDatabaseType(originalType)
		initCol()
		require.NoError(t, conn.Close())
		require.NoError(t, sqlDB.Close())
	})
	// A session-local Memory table shadows any permanent logs table.
	schema, _, found := strings.Cut(clickHouseLogCreateTableSQL(0), "ENGINE =")
	require.True(t, found)
	schema = strings.Replace(schema, "CREATE TABLE IF NOT EXISTS logs", "CREATE TEMPORARY TABLE logs", 1)
	require.NoError(t, db.Exec(schema).Error)
	assertLogTextSearch(t)
	t.Run("selective current name with many logs and a historical snapshot", func(t *testing.T) {
		owner := User{Username: "lunar-owner", DisplayName: "Lunar Member", AffCode: "ch-lunar"}
		require.NoError(t, DB.Create(&owner).Error)
		logs := make([]Log, 501)
		for i := range logs {
			logs[i] = Log{ResponsibleUserId: owner.Id, CreatedAt: int64(1000 + i), Quota: 1}
		}
		logs[0].ResponsibleName = "Lunar"
		logs[1].ResponsibleUserId, logs[1].ResponsibleName = 0, "Lunar Archive"
		logs[2].ResponsibleUserId = 0
		require.NoError(t, LOG_DB.Create(&logs).Error)
		var total int64
		err := ForEachResponsibleLogBatch(LOG_DB.Model(&Log{}).Where("created_at BETWEEN ? AND ?", 1000, 1500), "LuNaR", func(query *gorm.DB) error {
			var count int64
			if err := query.Count(&count).Error; err != nil {
				return err
			}
			total += count
			return nil
		})
		require.NoError(t, err)
		assert.EqualValues(t, 500, total)
	})
	// Both names below match more users than can fit into one bounded ID lookup.
	users := make([]User, 500)
	for i := range users {
		name := "ch-wide-" + strconv.Itoa(i)
		users[i] = User{Username: name, DisplayName: "Atlas Orbit", AffCode: name}
	}
	require.NoError(t, DB.CreateInBatches(&users, 50).Error)
	t.Run("separate users with a zero-ID tie larger than one lookup batch", func(t *testing.T) {
		owner := User{Username: "current-owner", DisplayName: "Atlas Member", AffCode: "ch-owner"}
		require.NoError(t, DB.Create(&owner).Error)
		// All 501 rows share (created_at, responsible_user_id). The count and
		// quota must include the whole tie as well as the older snapshot.
		tied := make([]Log, 501)
		for i := range tied {
			tied[i] = Log{ResponsibleUserId: owner.Id, CreatedAt: 200, Quota: 1}
		}
		require.NoError(t, LOG_DB.Create(&tied).Error)
		// Keep more than 500 distinct owners in scope so this exercises the
		// ordered fallback even when most rows share one owner and timestamp.
		others := make([]Log, 501)
		for i := range others {
			others[i] = Log{ResponsibleUserId: owner.Id + 1 + i, CreatedAt: 50, Quota: 80}
		}
		require.NoError(t, LOG_DB.Create(&others).Error)
		require.NoError(t, LOG_DB.Create(&[]Log{
			{ResponsibleName: "Atlas Archive", CreatedAt: 100, RequestId: "snapshot", Quota: 20},
			{ResponsibleUserId: owner.Id, CreatedAt: 100, ResponsibleName: "Atlas", RequestId: "both", Quota: 40},
			{ResponsibleName: "Unrelated", CreatedAt: 100, RequestId: "neither", Quota: 80},
		}).Error)
		var count, quota int
		tx := LOG_DB.Model(&Log{}).Where("created_at <= ?", 200)
		err := ForEachResponsibleLogBatch(tx, "TLaS", func(query *gorm.DB) error {
			var row struct{ Total, Amount int }
			if err := query.Select("COUNT(*) AS total, SUM(quota) AS amount").Scan(&row).Error; err != nil {
				return err
			}
			count += row.Total
			quota += row.Amount
			return nil
		})
		require.NoError(t, err)
		assert.Equal(t, 503, count)
		assert.Equal(t, 561, quota)
	})
	t.Run("same-second inserts wait for the next responsible name search", func(t *testing.T) {
		late := User{Username: "late-owner", DisplayName: "Orbit", AffCode: "ch-late"}
		require.NoError(t, DB.Create(&late).Error)
		require.NoError(t, LOG_DB.Create(&[]Log{
			{CreatedAt: 300, ResponsibleUserId: late.Id + 2, ResponsibleName: "Orbit", RequestId: "first"},
			{CreatedAt: 300, ResponsibleName: "Orbit", RequestId: "last"},
		}).Error)
		tx := LOG_DB.Model(&Log{}).Where("created_at = ?", 300).Session(&gorm.Session{})
		var requests []string
		err := ForEachResponsibleLogBatch(tx, "orbit", func(query *gorm.DB) error {
			// Both owners sort inside the discovered range. Only one has a matching snapshot.
			require.NoError(t, LOG_DB.Create(&[]Log{
				{CreatedAt: 300, ResponsibleUserId: late.Id, RequestId: "live"},
				{CreatedAt: 300, ResponsibleUserId: late.Id + 1, ResponsibleName: "Orbit", RequestId: "snapshot"},
			}).Error)
			return query.Pluck("request_id", &requests).Error
		})
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"first", "last"}, requests)
		require.NoError(t, ForEachResponsibleLogBatch(tx, "orbit", func(query *gorm.DB) error {
			return query.Pluck("request_id", &requests).Error
		}))
		assert.ElementsMatch(t, []string{"first", "last", "live", "snapshot"}, requests)
	})
}

func assertLogTextSearch(t *testing.T) {
	t.Helper()
	now := time.Now().Unix()
	const user = 354
	target := Log{UserId: user, CreatedAt: now, Type: LogTypeConsume, Username: "TQF-Álice",
		ModelName: "Gpt-6.2-Astra", TokenName: `team_!\A`, Group: "VIP-West",
		RequestId: "Req-354-Alpha", UpstreamRequestId: "Up-354-Blue",
		Quota: 30, PromptTokens: 11, CompletionTokens: 13}
	nearToken, nearRequest, nearUpstream, hidden := target, target, target, target
	nearToken.TokenName = `teamX!\A`
	nearRequest.RequestId = "请求-354-Beta"
	nearUpstream.UpstreamRequestId = "Up-354-Red"
	hidden.Type = LogTypeUsageFailure
	require.NoError(t, LOG_DB.Create(&[]Log{target, nearToken, nearRequest, nearUpstream, hidden}).Error)

	for _, tc := range []struct {
		name    string
		filters LogTextFilters
		want    int
	}{
		{"contains", LogTextFilters{ModelName: "  GPT-6 ", Username: "áLi", TokenName: `M_!\a`, Group: "P-We", RequestID: "Alp", UpstreamRequestID: "BLU"}, 1},
		{"explicit prefix", LogTextFilters{ModelName: "GpT%", TokenName: `team_!\a%`}, 3},
		{"explicit suffix", LogTextFilters{ModelName: "%ASTRA", RequestID: "%BETA"}, 1},
		{"two Unicode characters", LogTextFilters{RequestID: "请求"}, 1},
		{"anchor is significant", LogTextFilters{ModelName: "astra%"}, 0},
		{"literal underscore", LogTextFilters{ModelName: "astra", TokenName: "M_"}, 3},
		{"blank ignored", LogTextFilters{ModelName: "astra", Group: "  ", RequestID: "\t"}, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.filters
			rows, total, err := GetAllLogs(LogTypeUnknown, 0, 0, f.ModelName, f.Username, f.TokenName, 0, 10, 0, f.Group, f.RequestID, f.UpstreamRequestID, "", 0)
			require.NoError(t, err)
			assert.EqualValues(t, tc.want, total)
			assert.Len(t, rows, tc.want)
			stat, err := SumUsedQuota(LogTypeUnknown, 0, 0, f, 0, "", 0)
			require.NoError(t, err)
			assert.Equal(t, Stat{Quota: 30 * tc.want, Rpm: tc.want, Tpm: 24 * tc.want}, stat)
			rows, total, err = GetUserLogs(user, LogTypeUnknown, 0, 0, f.ModelName, f.TokenName, 0, 10, f.Group, f.RequestID, f.UpstreamRequestID, false, "", 0)
			require.NoError(t, err)
			assert.EqualValues(t, tc.want, total)
			assert.Len(t, rows, tc.want)
			self, err := GetUserLogStats(user, LogTypeUnknown, 0, 0, f.ModelName, f.TokenName, f.Group, f.RequestID, f.UpstreamRequestID, false, "", 0)
			require.NoError(t, err)
			assert.Equal(t, stat.Quota, self.PersonalQuota)
			assert.Equal(t, stat.Quota, self.Quota)
			assert.Equal(t, stat.Rpm, self.Rpm)
			assert.Equal(t, stat.Tpm, self.Tpm)
		})
	}
	for _, pattern := range []string{"%%", " % ", "a%", "a%b%c%d", "_%", " a ", "_", "请", "%请%", "é%", "\x00Alp", "Req%\x00Beta"} {
		_, _, err := GetAllLogs(LogTypeUnknown, 0, 0, "", "", "", 0, 10, 0, "", pattern, "", "", 0)
		require.Error(t, err, pattern)
		_, err = SumUsedQuota(LogTypeUnknown, 0, 0, LogTextFilters{RequestID: pattern}, 0, "", 0)
		require.Error(t, err, pattern)
	}

	t.Run("text filters split usage by responsibility across time windows", func(t *testing.T) {
		org := target
		org.UserId = user + 1
		org.ScopeType, org.BillingAccountType = AccountContextTypeOrganization, AccountContextTypeOrganization
		org.OrganizationId, org.BillingAccountId, org.ScopeId = 7, 7, 7
		org.ResponsibleUserId = user
		org.Quota = 70
		org.CreatedAt = now - 3600
		other := org
		other.UserId, other.ResponsibleUserId = user, user+1
		other.CreatedAt = now
		require.NoError(t, LOG_DB.Create(&[]Log{org, other}).Error)

		stat, err := GetUserLogStats(user, LogTypeConsume, 0, 0, "AsTrA", "team_", "", "Alp", "BLU", true, "", 0)
		require.NoError(t, err)
		assert.Equal(t, UserLogStat{Quota: 100, PersonalQuota: 30, OrganizationQuota: 70, Rpm: 1, Tpm: 24}, stat)

		stat, err = GetUserLogStats(user, LogTypeConsume, now-3700, now-3500, "AsTrA", "team_", "", "Alp", "BLU", true, "", 0)
		require.NoError(t, err)
		assert.Equal(t, UserLogStat{Quota: 70, OrganizationQuota: 70, Rpm: 1, Tpm: 24}, stat)
	})
}
