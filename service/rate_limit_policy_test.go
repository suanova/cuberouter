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
package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/ratelimit"
	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const testRatePolicy = `{"mode":"rules","output_budget":512,"rules":[{"id":7,"user_id":15,"model":"chat","metric":"tokens","limit":2048,"window_seconds":90,"enabled":true}]}`

func TestSaveAndReloadRateLimitPolicyFence(t *testing.T) {
	srv := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer client.Close()
	ctx := context.Background()
	owner := publishingPrefix + "first"
	competitor := publishingPrefix + "second"
	start := func(marker string) error {
		return beginPolicySave.Run(ctx, client, []string{policyKey}, publishingPrefix, marker, 90).Err()
	}
	require.NoError(t, start(owner))
	srv.FastForward(60 * time.Second)
	owned, err := renewPolicySave(ctx, client, owner, 90)
	require.NoError(t, err)
	require.True(t, owned)
	srv.FastForward(40 * time.Second)
	require.ErrorContains(t, start(competitor), "in progress")
	srv.FastForward(51 * time.Second)
	require.NoError(t, start(competitor))
	owned, err = renewPolicySave(ctx, client, owner, 90)
	require.NoError(t, err)
	assert.False(t, owned)
	current, err := srv.Get(policyKey)
	require.NoError(t, err)
	assert.Equal(t, competitor, current)
}

func TestSaveAndReloadRateLimitPolicy(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"))
	require.NoError(t, err)
	var version string
	require.NoError(t, db.Raw("select sqlite_version()").Scan(&version).Error)
	t.Log(version)
	testRatePolicyPersistence(t, db)
}

func testRatePolicyPersistence(t *testing.T, db *gorm.DB) {
	t.Helper()
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	previousDB, previousOptions := model.DB, common.OptionMap
	previousRedis, previousClient := common.RedisEnabled, common.RDB
	previousPolicy := cachedPolicy.Load()
	srv := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() {
		client.Close()
		model.DB, common.OptionMap = previousDB, previousOptions
		common.RedisEnabled, common.RDB = previousRedis, previousClient
		cachedPolicy.Store(previousPolicy)
	})
	model.DB = db
	common.OptionMap = map[string]string{}
	common.RedisEnabled, common.RDB = true, client
	ctx := context.Background()
	legacy := `{"vip":[60,30]}`
	require.NoError(t, db.Create(&model.Option{Key: "ModelRequestRateLimitGroup", Value: legacy}).Error)
	require.NoError(t, SaveRateLimitPolicy(ctx, testRatePolicy))
	for _, invalid := range []string{
		`{"mode":"rules","rules":[],"extra":true}`,
		`{"mode":"rules","rules":[],"output_budget":null}`,
		`{"Mode":"legacy","rules":[]}`,
	} {
		assert.Error(t, SaveRateLimitPolicy(ctx, invalid), invalid)
	}
	unchanged, err := RateLimitPolicyValue(ctx)
	require.NoError(t, err)
	require.Equal(t, testRatePolicy, unchanged)
	srv.SetError("ERR shared policy unavailable")
	require.Error(t, SaveRateLimitPolicy(ctx, `{"mode":"legacy","rules":[]}`))
	srv.SetError("")
	assert.Equal(t, testRatePolicy, common.OptionMap[RateLimitOption])
	require.NoError(t, srv.Set(policyKey, publishingPrefix+"another-writer"))
	_, err = CurrentRateLimits(ctx)
	require.Error(t, err)
	require.Error(t, SaveRateLimitPolicy(ctx, `{"mode":"legacy","rules":[]}`))
	require.NoError(t, srv.Set(policyKey, testRatePolicy))
	// Simulate a second instance whose standard option sync has not run yet.
	common.OptionMap = map[string]string{}
	cachedPolicy.Store(nil)
	policy, err := CurrentRateLimits(ctx)
	require.NoError(t, err)
	require.NotNil(t, policy)
	assert.Equal(t, int64(512), policy.OutputBudget)
	matches := policy.Rules.Match(15, "chat")
	require.Len(t, matches, 1)
	assert.Equal(t, 90*time.Second, matches[0].Window)
	assert.Equal(t, ratelimit.Tokens, matches[0].Metric)
	require.Error(t, SaveRateLimitPolicy(ctx, `{"mode":"rules","rules":[{"group":"vip"}]}`))
	var saved model.Option
	require.NoError(t, db.First(&saved, &model.Option{Key: RateLimitOption}).Error)
	assert.Equal(t, testRatePolicy, saved.Value)
	common.RedisEnabled = false
	cachedPolicy.Store(nil)
	common.OptionMap[RateLimitOption] = saved.Value
	reloaded, err := CurrentRateLimits(ctx)
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, matches, reloaded.Rules.Match(15, "chat"))

	// A policy accepted by an older writer must still protect traffic on reload.
	common.OptionMap[RateLimitOption] = `{"mode":"rules","extra":true,"output_budget":null,"rules":[{"id":1,"user_id":15,"metric":"requests","limit":3,"window_seconds":60,"enabled":true}]}`
	reloaded, err = CurrentRateLimits(ctx)
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.NotNil(t, reloaded.Rules)
	assert.Len(t, reloaded.Rules.Match(15, "chat"), 1)

	require.NoError(t, SaveRateLimitPolicy(ctx, `{"mode":"legacy","rules":[]}`))
	fallback, err := CurrentRateLimits(ctx)
	require.NoError(t, err)
	require.NotNil(t, fallback)
	assert.Nil(t, fallback.Rules)
	var existing model.Option
	require.NoError(t, db.First(&existing, &model.Option{Key: "ModelRequestRateLimitGroup"}).Error)
	assert.Equal(t, legacy, existing.Value)

	common.RedisEnabled = true
	const oldPolicy = `{"mode":"legacy","rules":[]}`
	require.NoError(t, SaveRateLimitPolicy(ctx, oldPolicy))
	// Simulate a database failure, then an outage after the database
	// has accepted the write but before publication.
	dbFailure := errors.New("policy write rejected")
	reject := true
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:policy-publish", func(tx *gorm.DB) {
		if reject {
			tx.AddError(dbFailure)
			return
		}
		srv.SetError("ERR publication unavailable")
	}))
	require.ErrorIs(t, SaveRateLimitPolicy(ctx, testRatePolicy), dbFailure)
	published, err := RateLimitPolicyValue(ctx)
	require.NoError(t, err)
	assert.Equal(t, oldPolicy, published)
	reject = false
	require.ErrorContains(t, SaveRateLimitPolicy(ctx, testRatePolicy), "policy saved")
	srv.SetError("")
	_, err = RateLimitPolicyValue(ctx)
	require.Error(t, err, "must not fall back to the previous shared policy")
	srv.FastForward(time.Duration(max(60, common.SyncFrequency)*3+1) * time.Second)
	published, err = RateLimitPolicyValue(ctx)
	require.NoError(t, err)
	assert.Equal(t, testRatePolicy, published)
}

func TestPolicyRejectsAmbiguousOrUnboundedConfiguration(t *testing.T) {
	for _, invalid := range []string{
		`{"mode":"rules","output_budget":1073741824,"rules":[]}`,
		`{"mode":"rules","rules":[{"id":1,"group":"vip","model":"a","limit":5,"window_seconds":1,"metric":"requests","enabled":true}]}`,
		`{"mode":"rules","rules":[{"id":1,"model":"a","limit":5,"window_seconds":1,"metric":"tokens","enabled":true}]}`,
		`{"mode":"rules","rules":[{"id":1,"limit":5,"window_seconds":1,"metric":"requests","enabled":true}]}`,
		`{"mode":"rules","rules":[{"id":1,"user_id":1,"limit":5,"window_seconds":9223372036854775807,"metric":"requests","enabled":true}]}`,
		`{"mode":"rules","rules":[{"id":1,"model":"x","limit":5,"window_seconds":1,"metric":"requests"}]}`,
		`{"mode":"unknown","rules":[]}`,
	} {
		_, err := ParseRateLimitPolicy(invalid)
		assert.Error(t, err, invalid)
	}
}
