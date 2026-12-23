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
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskBillingPrechargeExact(t *testing.T) {
	cases := []struct {
		name      string
		bc        *model.TaskBillingContext
		want      string
		wantFound bool
	}{
		{
			name:      "stored exact string wins",
			bc:        &model.TaskBillingContext{ExactQuota: "51000.4", ModelPrice: 1, GroupRatio: 1},
			want:      "51000.4",
			wantFound: true,
		},
		{
			name: "invalid stored exact falls back to reconstruction",
			bc: &model.TaskBillingContext{
				ExactQuota:      "not-a-decimal",
				ModelPrice:      0.02,
				GroupRatio:      1,
				OriginModelName: "test-model",
			},
			want:      "10000",
			wantFound: true,
		},
		{
			name: "tiered snapshot reconstruction multiplies before-group estimate by group ratio",
			bc: &model.TaskBillingContext{
				GroupRatio: 1.3,
				TieredSnapshot: &billingexpr.BillingSnapshot{
					EstimatedQuotaBeforeGroup: 1000,
					GroupRatio:                1.3,
				},
			},
			want:      "1300",
			wantFound: true,
		},
		{
			name: "tiered snapshot zero group ratio stays zero",
			bc: &model.TaskBillingContext{
				GroupRatio: 1.3,
				TieredSnapshot: &billingexpr.BillingSnapshot{
					EstimatedQuotaBeforeGroup: 1000,
					GroupRatio:                0,
				},
			},
			want:      "0",
			wantFound: true,
		},
		{
			name: "per-call price reconstruction applies other ratios",
			bc: &model.TaskBillingContext{
				ModelPrice:  0.1000012,
				GroupRatio:  1,
				OtherRatios: map[string]float64{"seconds": 5, "size": 0.5},
			},
			want:      "125001.5",
			wantFound: true,
		},
		{
			name: "ratio fallback reconstruction uses half model ratio",
			bc: &model.TaskBillingContext{
				ModelPrice:  -1,
				ModelRatio:  2,
				GroupRatio:  1.5,
				OtherRatios: map[string]float64{"seconds": 2},
			},
			want:      "1500000",
			wantFound: true,
		},
		{
			name: "clamped submit marker blocks stored exact and reconstruction",
			bc: &model.TaskBillingContext{
				ExactQuota:            "100",
				ExactQuotaUnavailable: true,
				ModelPrice:            0.02,
				GroupRatio:            1,
				OriginModelName:       "test-model",
			},
			wantFound: false,
		},
		{
			name:      "missing billing context",
			bc:        nil,
			wantFound: false,
		},
		{
			name:      "billing context without price inputs",
			bc:        &model.TaskBillingContext{GroupRatio: 1, OriginModelName: "test-model"},
			wantFound: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := &model.Task{PrivateData: model.TaskPrivateData{BillingContext: tc.bc}}
			got, ok := taskBillingPrechargeExact(task)
			require.Equal(t, tc.wantFound, ok)
			if tc.wantFound {
				assert.Equal(t, tc.want, common.FormatExactQuota(got))
			}
		})
	}
}

func TestTaskBillingRuleVersion(t *testing.T) {
	cases := []struct {
		name string
		bc   *model.TaskBillingContext
		want string
	}{
		{name: "nil context is legacy", bc: nil, want: common.BillingRuleVersionLegacy},
		{name: "empty version is legacy", bc: &model.TaskBillingContext{}, want: common.BillingRuleVersionLegacy},
		{name: "explicit legacy", bc: &model.TaskBillingContext{BillingRuleVersion: common.BillingRuleVersionLegacy}, want: common.BillingRuleVersionLegacy},
		{name: "unknown version is legacy", bc: &model.TaskBillingContext{BillingRuleVersion: "a2"}, want: common.BillingRuleVersionLegacy},
		{name: "a1 is a1", bc: &model.TaskBillingContext{BillingRuleVersion: common.BillingRuleVersionA1}, want: common.BillingRuleVersionA1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := &model.Task{PrivateData: model.TaskPrivateData{BillingContext: tc.bc}}
			assert.Equal(t, tc.want, taskBillingRuleVersion(task))
		})
	}
}

func TestTaskBillingContextExactFieldsPersistAdditively(t *testing.T) {
	truncate(t)

	task := &model.Task{
		TaskID: "task_exact_fields_snapshot",
		UserId: 1,
		Quota:  51001,
		Data:   json.RawMessage(`{}`),
		PrivateData: model.TaskPrivateData{
			BillingContext: &model.TaskBillingContext{
				ModelPrice:         0.1,
				GroupRatio:         1,
				OriginModelName:    "test-model",
				ExactQuota:         "51000.4",
				BillingRuleVersion: common.BillingRuleVersionA1,
			},
		},
	}
	require.NoError(t, model.DB.Create(task).Error)

	stored := reloadTask(t, task.ID)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "51000.4", stored.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, common.BillingRuleVersionA1, stored.PrivateData.BillingContext.BillingRuleVersion)
	assert.Equal(t, common.BillingRuleVersionA1, taskBillingRuleVersion(&stored))

	legacyTask := &model.Task{
		TaskID:      "task_exact_fields_legacy",
		UserId:      1,
		Quota:       100,
		Data:        json.RawMessage(`{}`),
		PrivateData: model.TaskPrivateData{BillingContext: &model.TaskBillingContext{ModelPrice: 0.02, GroupRatio: 1}},
	}
	require.NoError(t, model.DB.Create(legacyTask).Error)

	storedLegacy := reloadTask(t, legacyTask.ID)
	require.NotNil(t, storedLegacy.PrivateData.BillingContext)
	assert.Equal(t, "", storedLegacy.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, "", storedLegacy.PrivateData.BillingContext.BillingRuleVersion)
	assert.Equal(t, common.BillingRuleVersionLegacy, taskBillingRuleVersion(&storedLegacy))
}

func TestTaskQuotaChargeExactUsableDistinguishesUnknownZero(t *testing.T) {
	require.True(t, taskQuotaChargeExactUsable(TaskQuotaCharge{Quota: 0, Exact: decimal.Zero}, nil))
	require.False(t, taskQuotaChargeExactUsable(TaskQuotaCharge{Quota: 0, Exact: decimal.Zero, ExactUnavailable: true}, nil))
	require.False(t, taskQuotaChargeExactUsable(TaskQuotaCharge{Quota: 1, Exact: decimal.Zero}, nil))
}

func TestRecalculateTaskQuotaExactUnavailableZeroDoesNotPersistFakeExact(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID = 84
	seedUser(t, userID, 10000)

	task := makeTask(userID, 0, 0, 0, BillingSourceWallet, 0)
	task.TaskID = "task_unavailable_zero_exact"
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		GroupRatio:      1,
		OriginModelName: "test-model",
	}
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{Quota: 0, Exact: decimal.Zero, ExactUnavailable: true}, "unknown zero exact")

	assert.Equal(t, int64(0), countLogs(t))
	stored := reloadTask(t, task.ID)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "", stored.PrivateData.BillingContext.ExactQuota)
	assert.True(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)
}

func TestRecalculateTaskQuotaExactDeltaPersists(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 61, 61, 61
	const initQuota, preConsumed = 100000, 50001
	const tokenRemain = 50000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-task-exact-delta", tokenRemain)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, tokenID, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task_exact_delta"
	task.PrivateData.BillingContext.ExactQuota = "50000.5"
	task.PrivateData.BillingContext.BillingRuleVersion = common.BillingRuleVersionA1
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{
		Quota: 51000,
		Exact: decimal.RequireFromString("51000.4"),
	}, "exact delta")

	assert.Equal(t, 51000, task.Quota)
	assert.Equal(t, "51000.4", task.PrivateData.BillingContext.ExactQuota)

	stored := reloadTask(t, task.ID)
	assert.Equal(t, 51000, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "51000.4", stored.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, common.BillingRuleVersionA1, stored.PrivateData.BillingContext.BillingRuleVersion)
	assert.EqualValues(t, model.TaskStatusInProgress, stored.Status)

	assert.Equal(t, initQuota-999, getUserQuota(t, userID))
	assert.Equal(t, 51000, getTokenUsedQuota(t, tokenID))
	assert.Equal(t, int64(51000), getChannelUsedQuota(t, channelID))

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	assert.Equal(t, 999, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.Equal(t, "999.9", other[common.BillingExactQuotaKey])
	assert.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
	assert.NotContains(t, other, common.BillingQuotaRuleVersionKey)
	assert.Equal(t, float64(preConsumed), other["pre_consumed_quota"])
	assert.Equal(t, float64(51000), other["actual_quota"])
}

func TestRecalculateTaskQuotaExactRefundDeltaIsPositiveMagnitude(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 62, 62, 62
	const initQuota, preConsumed = 100000, 5000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-task-exact-refund-delta", 50000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, tokenID, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task_exact_refund_delta"
	task.PrivateData.BillingContext.ExactQuota = "5000.4"
	task.PrivateData.BillingContext.BillingRuleVersion = common.BillingRuleVersionA1
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{
		Quota: 3000,
		Exact: decimal.RequireFromString("3000.2"),
	}, "exact refund delta")

	assert.Equal(t, 3000, task.Quota)
	assert.Equal(t, "3000.2", task.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, initQuota+2000, getUserQuota(t, userID))

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
	assert.Equal(t, 2000, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.Equal(t, "2000.2", other[common.BillingExactQuotaKey])
	assert.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
}

func TestRecalculateTaskQuotaZeroQuotaDeltaUpdatesExactWithoutLog(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 63, 63
	const initQuota, preConsumed = 10000, 100

	seedUser(t, userID, initQuota)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, 0, BillingSourceWallet, 0)
	task.TaskID = "task_exact_zero_delta"
	task.PrivateData.BillingContext.ExactQuota = "100.2"
	task.PrivateData.BillingContext.BillingRuleVersion = common.BillingRuleVersionA1
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{
		Quota: 100,
		Exact: decimal.RequireFromString("100.4"),
	}, "exact moves without quota delta")

	assert.Equal(t, int64(0), countLogs(t))
	assert.Equal(t, initQuota, getUserQuota(t, userID))
	assert.Equal(t, 100, task.Quota)
	assert.Equal(t, "100.4", task.PrivateData.BillingContext.ExactQuota)

	stored := reloadTask(t, task.ID)
	assert.Equal(t, 100, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "100.4", stored.PrivateData.BillingContext.ExactQuota)
	assert.EqualValues(t, model.TaskStatusInProgress, stored.Status)
}

func TestRecalculateTaskQuotaLegacyBoundaryUsesReconstructedBaseline(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 64, 64, 64
	const initQuota = 1_000_000
	const oldQuota, actualQuota = 499992, 600000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-task-legacy-boundary", 1_000_000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, tokenID, oldQuota, 1)

	// Legacy task: BillingRuleVersion and ExactQuota were never persisted.
	// Reconstructed a1 precharge: 0.1 × 500000 × 1 × 10 = 500000.
	task := makeTask(userID, channelID, oldQuota, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task_legacy_boundary"
	task.PrivateData.BillingContext.ModelPrice = 0.1
	task.PrivateData.BillingContext.GroupRatio = 1
	task.PrivateData.BillingContext.OtherRatios = map[string]float64{"seconds": 10}
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{
		Quota: actualQuota,
		Exact: decimal.RequireFromString("600000.75"),
	}, "legacy boundary settle")

	assert.Equal(t, actualQuota, task.Quota)
	require.NotNil(t, task.PrivateData.BillingContext)
	assert.Equal(t, "600000.75", task.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, "", task.PrivateData.BillingContext.BillingRuleVersion)

	stored := reloadTask(t, task.ID)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "600000.75", stored.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, "", stored.PrivateData.BillingContext.BillingRuleVersion)

	// Wallet settlement remains the actual integer delta (600000 - 499992).
	assert.Equal(t, initQuota-(actualQuota-oldQuota), getUserQuota(t, userID))

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	assert.Equal(t, actualQuota-oldQuota, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	// Exact delta uses the reconstructed a1 baseline (600000.75 - 500000).
	assert.Equal(t, "100000.75", other[common.BillingExactQuotaKey])
	assert.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
	assert.Equal(t, common.BillingRuleVersionLegacy, other[common.BillingQuotaRuleVersionKey])
}

func TestRecalculateTaskQuotaPersistsFullPrecisionExactState(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 80, 80, 80
	const initQuota, preConsumed = 10000, 100

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-task-exact-full-state", 50000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, tokenID, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task_exact_full_state"
	task.PrivateData.BillingContext.ExactQuota = "100.4"
	task.PrivateData.BillingContext.BillingRuleVersion = common.BillingRuleVersionA1
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{
		Quota: 101,
		Exact: decimal.RequireFromString("101.123456789012345"),
	}, "full precision state")

	assert.Equal(t, 101, task.Quota)
	require.NotNil(t, task.PrivateData.BillingContext)
	assert.Equal(t, "101.123456789012345", task.PrivateData.BillingContext.ExactQuota)

	stored := reloadTask(t, task.ID)
	assert.Equal(t, 101, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "101.123456789012345", stored.PrivateData.BillingContext.ExactQuota)

	log := getLastLog(t)
	require.NotNil(t, log)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	// 日志仍按 12 位小数格式输出取整前精确差额。
	assert.Equal(t, "0.723456789012", other[common.BillingExactQuotaKey])
}

func TestRecalculateTaskQuotaZeroDeltaUnusableExactClearsStored(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 82, 82
	const initQuota, preConsumed = 10000, 100

	seedUser(t, userID, initQuota)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, 0, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, 0, BillingSourceWallet, 0)
	task.TaskID = "task_zero_delta_unusable_exact"
	task.PrivateData.BillingContext.ExactQuota = "100.4"
	task.PrivateData.BillingContext.BillingRuleVersion = common.BillingRuleVersionA1
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{Quota: 100, ExactUnavailable: true}, "zero delta unusable exact")

	assert.Equal(t, int64(0), countLogs(t))
	assert.Equal(t, 100, task.Quota)
	require.NotNil(t, task.PrivateData.BillingContext)
	assert.Equal(t, "", task.PrivateData.BillingContext.ExactQuota)
	assert.True(t, task.PrivateData.BillingContext.ExactQuotaUnavailable)

	stored := reloadTask(t, task.ID)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "", stored.PrivateData.BillingContext.ExactQuota)
	assert.True(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)

	assert.True(t, RefundTaskQuota(ctx, task, "refund after unusable exact"))
	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	assert.NotContains(t, other, common.BillingRuleVersionKey)
}

func TestRecalculateTaskQuotaLegacyTieredReconstructionMarksLegacy(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 83, 83, 83
	const initQuota, preConsumed = 10000, 1300

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-task-legacy-tiered", 50000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, tokenID, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task_legacy_tiered_boundary"
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		GroupRatio: 1.3,
		TieredSnapshot: &billingexpr.BillingSnapshot{
			EstimatedQuotaBeforeGroup: 1000,
			GroupRatio:                1.3,
		},
	}
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{
		Quota: 2000,
		Exact: decimal.RequireFromString("2000.5"),
	}, "legacy tiered boundary settle")

	assert.Equal(t, 2000, task.Quota)
	stored := reloadTask(t, task.ID)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "2000.5", stored.PrivateData.BillingContext.ExactQuota)

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	assert.Equal(t, 700, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.Equal(t, "700.5", other[common.BillingExactQuotaKey])
	assert.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
	assert.Equal(t, common.BillingRuleVersionLegacy, other[common.BillingQuotaRuleVersionKey])
}

func TestRecalculateTaskQuotaUnreconstructableBaselineOmitsExact(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 65, 65
	const preConsumed = 5000

	seedUser(t, userID, 10000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, 0, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, 0, BillingSourceWallet, 0)
	task.TaskID = "task_legacy_unreconstructable"
	task.PrivateData.BillingContext = nil
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{
		Quota: 6000,
		Exact: decimal.RequireFromString("6000.5"),
	}, "legacy missing snapshot")

	assert.Equal(t, 6000, task.Quota)
	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	assert.Equal(t, 1000, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	assert.NotContains(t, other, common.BillingRuleVersionKey)
	assert.Equal(t, common.BillingRuleVersionLegacy, other[common.BillingQuotaRuleVersionKey])
}

func TestRecalculateTaskQuotaClampOmitsExactAndKeepsAudit(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 66, 66
	const preConsumed = 100

	seedUser(t, userID, 10000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, 0, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, 0, BillingSourceWallet, 0)
	task.TaskID = "task_exact_clamp"
	task.PrivateData.BillingContext.ExactQuota = "100"
	task.PrivateData.BillingContext.BillingRuleVersion = common.BillingRuleVersionA1
	require.NoError(t, model.DB.Create(task).Error)

	clamp := &common.QuotaClamp{
		Op:       "QuotaFromDecimal",
		Kind:     common.QuotaClampOverflow,
		Original: 5_000_000_000,
		Clamped:  common.MaxQuota,
	}
	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{
		Quota: 5000,
		Exact: decimal.RequireFromString("5000.5"),
	}, "clamped settle", clamp)

	assert.Equal(t, 5000, task.Quota)
	require.NotNil(t, task.PrivateData.BillingContext)
	assert.Equal(t, "", task.PrivateData.BillingContext.ExactQuota)
	assert.True(t, task.PrivateData.BillingContext.ExactQuotaUnavailable)

	stored := reloadTask(t, task.ID)
	assert.Equal(t, 5000, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "", stored.PrivateData.BillingContext.ExactQuota)
	assert.True(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	assert.Equal(t, 4900, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	assert.NotContains(t, other, common.BillingRuleVersionKey)
	assert.NotContains(t, other, common.BillingQuotaRuleVersionKey)
	adminInfo, ok := other["admin_info"].(map[string]any)
	require.True(t, ok)
	assert.Contains(t, adminInfo, "quota_saturation")
}

func TestRecalculateTaskQuotaExactQuotaUnavailableOmitsExact(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 73, 73
	const initQuota, preConsumed = 10000, 5000

	seedUser(t, userID, initQuota)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, 0, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, 0, BillingSourceWallet, 0)
	task.TaskID = "task_clamped_submit_settle"
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		ModelPrice:            0.02,
		GroupRatio:            1,
		OriginModelName:       "test-model",
		BillingRuleVersion:    common.BillingRuleVersionA1,
		ExactQuotaUnavailable: true,
	}
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{
		Quota: 6000,
		Exact: decimal.RequireFromString("6000.5"),
	}, "clamped submit settle")

	assert.Equal(t, 6000, task.Quota)
	require.NotNil(t, task.PrivateData.BillingContext)
	assert.Equal(t, "", task.PrivateData.BillingContext.ExactQuota)
	assert.True(t, task.PrivateData.BillingContext.ExactQuotaUnavailable)

	stored := reloadTask(t, task.ID)
	assert.Equal(t, 6000, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "", stored.PrivateData.BillingContext.ExactQuota)
	assert.True(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	assert.Equal(t, 1000, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	assert.NotContains(t, other, common.BillingRuleVersionKey)
	assert.NotContains(t, other, common.BillingQuotaRuleVersionKey)
}

func TestRecalculateTaskQuotaExactQuotaUnavailableZeroDeltaKeepsNoExact(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 74, 74
	const initQuota, preConsumed = 10000, 100

	seedUser(t, userID, initQuota)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, 0, BillingSourceWallet, 0)
	task.TaskID = "task_clamped_submit_zero_delta"
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		ModelPrice:            0.02,
		GroupRatio:            1,
		OriginModelName:       "test-model",
		BillingRuleVersion:    common.BillingRuleVersionA1,
		ExactQuotaUnavailable: true,
	}
	require.NoError(t, model.DB.Create(task).Error)

	RecalculateTaskQuota(ctx, task, TaskQuotaCharge{
		Quota: 100,
		Exact: decimal.RequireFromString("100.4"),
	}, "clamped submit zero delta")

	assert.Equal(t, int64(0), countLogs(t))
	assert.Equal(t, int64(0), getChannelUsedQuota(t, channelID))
	assert.Equal(t, preConsumed, task.Quota)
	stored := reloadTask(t, task.ID)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "", stored.PrivateData.BillingContext.ExactQuota)
	assert.True(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)
}

func TestRecalculateTaskQuotaByTokensRoundsExactDecimalOnce(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const (
		modelName    = "task-token-exact-model"
		userID       = 70
		tokenID      = 70
		channelID    = 70
		initQuota    = 10000
		preConsumed  = 1
		totalTokens  = 1
		expectedQuot = 2
	)

	previousModelRatios := ratio_setting.ModelRatio2JSONString()
	previousGroupRatios := ratio_setting.GroupRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"`+modelName+`":1}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1.5}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousModelRatios))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroupRatios))
	})

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-token-recalc-exact", 8000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, tokenID, preConsumed, 1)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task_token_recalc_exact"
	task.Group = "default"
	task.PrivateData.BillingContext.OriginModelName = modelName
	task.PrivateData.BillingContext.ModelRatio = 1
	task.PrivateData.BillingContext.GroupRatio = 1.5
	task.PrivateData.BillingContext.OtherRatios = nil
	task.PrivateData.BillingContext.ExactQuota = "1"
	task.PrivateData.BillingContext.BillingRuleVersion = common.BillingRuleVersionA1
	require.NoError(t, model.DB.Create(task).Error)

	require.True(t, RecalculateTaskQuotaByTokens(ctx, task, totalTokens))

	// 1 × 1 × 1.5 = 1.5 → 单次 round 为 2（旧 truncate 为 1）。
	assert.Equal(t, expectedQuot, task.Quota)
	assert.Equal(t, "1.5", task.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, initQuota-(expectedQuot-preConsumed), getUserQuota(t, userID))

	stored := reloadTask(t, task.ID)
	assert.Equal(t, expectedQuot, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "1.5", stored.PrivateData.BillingContext.ExactQuota)

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeConsume, log.Type)
	assert.Equal(t, expectedQuot-preConsumed, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.Equal(t, "0.5", other[common.BillingExactQuotaKey])
	assert.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
}

func TestRefundTaskQuotaExactQuotaClearsSnapshot(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 67, 67, 67
	const initQuota, chargedQuota = 10000, 3000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-task-refund-exact", 5000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, tokenID, chargedQuota, 1)

	task := makeTask(userID, channelID, chargedQuota, tokenID, BillingSourceWallet, 0)
	task.TaskID = "task_refund_exact"
	task.PrivateData.BillingContext.ExactQuota = "3000.4"
	task.PrivateData.BillingContext.BillingRuleVersion = common.BillingRuleVersionA1
	require.NoError(t, model.DB.Create(task).Error)

	assert.True(t, RefundTaskQuota(ctx, task, "upstream failed"))

	assert.Zero(t, task.Quota)
	require.NotNil(t, task.PrivateData.BillingContext)
	assert.Equal(t, "", task.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, common.BillingRuleVersionA1, task.PrivateData.BillingContext.BillingRuleVersion)

	stored := reloadTask(t, task.ID)
	assert.Zero(t, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "", stored.PrivateData.BillingContext.ExactQuota)
	assert.Equal(t, initQuota+chargedQuota, getUserQuota(t, userID))

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
	assert.Equal(t, chargedQuota, log.Quota)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.Equal(t, "3000.4", other[common.BillingExactQuotaKey])
	assert.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
	assert.NotContains(t, other, common.BillingQuotaRuleVersionKey)
	assert.Equal(t, "upstream failed", other["reason"])
}

func TestRefundTaskQuotaLegacyReconstructsExactAndMarksLegacy(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 68, 68
	const chargedQuota = 2000

	seedUser(t, userID, 10000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, 0, chargedQuota, 1)

	// Legacy task with no stored ExactQuota: 0.004 × 500000 × 1 = 2000.
	task := makeTask(userID, channelID, chargedQuota, 0, BillingSourceWallet, 0)
	task.TaskID = "task_refund_legacy_exact"
	task.PrivateData.BillingContext.ModelPrice = 0.004
	task.PrivateData.BillingContext.GroupRatio = 1
	task.PrivateData.BillingContext.OtherRatios = nil
	require.NoError(t, model.DB.Create(task).Error)

	assert.True(t, RefundTaskQuota(ctx, task, "legacy failed"))

	stored := reloadTask(t, task.ID)
	assert.Zero(t, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "", stored.PrivateData.BillingContext.ExactQuota)

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.Equal(t, "2000", other[common.BillingExactQuotaKey])
	assert.Equal(t, common.BillingRuleVersionA1, other[common.BillingRuleVersionKey])
	assert.Equal(t, common.BillingRuleVersionLegacy, other[common.BillingQuotaRuleVersionKey])
}

func TestRefundTaskQuotaExactQuotaUnavailableOmitsFields(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 75, 75
	const chargedQuota = 3000

	seedUser(t, userID, 10000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, 0, chargedQuota, 1)

	task := makeTask(userID, channelID, chargedQuota, 0, BillingSourceWallet, 0)
	task.TaskID = "task_refund_clamped_submit"
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		ModelPrice:            0.02,
		GroupRatio:            1,
		OriginModelName:       "test-model",
		ExactQuota:            "3000.4",
		BillingRuleVersion:    common.BillingRuleVersionA1,
		ExactQuotaUnavailable: true,
	}
	require.NoError(t, model.DB.Create(task).Error)

	assert.True(t, RefundTaskQuota(ctx, task, "clamped submit failed"))

	stored := reloadTask(t, task.ID)
	assert.Zero(t, stored.Quota)
	require.NotNil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, "", stored.PrivateData.BillingContext.ExactQuota)
	assert.True(t, stored.PrivateData.BillingContext.ExactQuotaUnavailable)

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	assert.NotContains(t, other, common.BillingRuleVersionKey)
	assert.NotContains(t, other, common.BillingQuotaRuleVersionKey)
}

func TestRefundTaskQuotaUnreconstructableExactOmitsFields(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, channelID = 69, 69
	const chargedQuota = 500

	seedUser(t, userID, 10000)
	seedChannel(t, channelID)
	seedChargedAccounting(t, userID, channelID, 0, chargedQuota, 1)

	task := makeTask(userID, channelID, chargedQuota, 0, BillingSourceWallet, 0)
	task.TaskID = "task_refund_unreconstructable"
	task.PrivateData.BillingContext = nil
	require.NoError(t, model.DB.Create(task).Error)

	assert.True(t, RefundTaskQuota(ctx, task, "missing snapshot"))

	log := getLastLog(t)
	require.NotNil(t, log)
	assert.Equal(t, model.LogTypeRefund, log.Type)
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
	assert.NotContains(t, other, common.BillingExactQuotaKey)
	assert.NotContains(t, other, common.BillingRuleVersionKey)
	assert.Equal(t, common.BillingRuleVersionLegacy, other[common.BillingQuotaRuleVersionKey])
}
