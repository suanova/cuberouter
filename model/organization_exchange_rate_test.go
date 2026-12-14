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
	"testing"

	"github.com/stretchr/testify/require"
)

// seedOrganizationExchangeRates 写入组织 1 的三段汇率历史（含一段跟随站点汇率）
// 以及组织 2 的一条独立汇率，用于解析与隔离用例。
func seedOrganizationExchangeRates(t *testing.T) {
	t.Helper()
	rate := func(v float64) *float64 { return &v }
	rows := []OrganizationExchangeRate{
		{OrganizationId: 1, EffectiveAt: 100, Rate: rate(8.0), CreatedBy: 1, CreatedAt: 10, UpdatedAt: 10},
		{OrganizationId: 1, EffectiveAt: 200, Rate: nil, CreatedBy: 1, CreatedAt: 10, UpdatedAt: 10},
		{OrganizationId: 1, EffectiveAt: 300, Rate: rate(8.2), CreatedBy: 1, CreatedAt: 10, UpdatedAt: 10},
		{OrganizationId: 2, EffectiveAt: 100, Rate: rate(9.0), CreatedBy: 1, CreatedAt: 10, UpdatedAt: 10},
	}
	for i := range rows {
		require.NoError(t, DB.Create(&rows[i]).Error)
	}
}

func TestGetOrganizationExchangeRateAt(t *testing.T) {
	setupModelTestDB(t)
	seedOrganizationExchangeRates(t)

	row, err := GetOrganizationExchangeRateAt(1, 50)
	require.NoError(t, err)
	require.Nil(t, row, "没有生效行时返回 nil，由调用方回落站点汇率")

	row, err = GetOrganizationExchangeRateAt(1, 100)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Equal(t, 8.0, *row.Rate)

	row, err = GetOrganizationExchangeRateAt(1, 250)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Nil(t, row.Rate, "rate 为 NULL 表示从该时刻起跟随站点汇率")

	row, err = GetOrganizationExchangeRateAt(1, 300)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Equal(t, 8.2, *row.Rate)

	row, err = GetOrganizationExchangeRateAt(2, 100)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Equal(t, 9.0, *row.Rate, "汇率按组织隔离")
}

func TestListOrganizationExchangeRatesOrdersNewestFirst(t *testing.T) {
	setupModelTestDB(t)
	seedOrganizationExchangeRates(t)

	rows, err := ListOrganizationExchangeRates(1, 100)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	require.Equal(t, []int64{300, 200, 100}, []int64{rows[0].EffectiveAt, rows[1].EffectiveAt, rows[2].EffectiveAt})

	limited, err := ListOrganizationExchangeRates(1, 2)
	require.NoError(t, err)
	require.Len(t, limited, 2)
	require.Equal(t, int64(300), limited[0].EffectiveAt)
	require.Equal(t, int64(200), limited[1].EffectiveAt)
}

func TestFindOrganizationExchangeRateByEffectiveAt(t *testing.T) {
	setupModelTestDB(t)
	seedOrganizationExchangeRates(t)

	row, err := FindOrganizationExchangeRateByEffectiveAt(1, 200)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Nil(t, row.Rate)

	row, err = FindOrganizationExchangeRateByEffectiveAt(1, 250)
	require.NoError(t, err)
	require.Nil(t, row, "精确查找未命中的生效时间返回 nil，供 upsert 判断新增")

	row, err = FindOrganizationExchangeRateByEffectiveAt(2, 100)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Equal(t, 9.0, *row.Rate)
}

// (organization_id, effective_at) 唯一索引必须真的存在于库上：Task 3 的写入
// 路径依赖它把同一生效时间的重复提交收敛成一行。
func TestOrganizationExchangeRateEffectiveAtIsUniquePerOrganization(t *testing.T) {
	setupModelTestDB(t)
	seedOrganizationExchangeRates(t)

	duplicate := OrganizationExchangeRate{
		OrganizationId: 1,
		EffectiveAt:    100,
		Rate:           nil,
		CreatedBy:      1,
		CreatedAt:      20,
		UpdatedAt:      20,
	}
	err := DB.Create(&duplicate).Error
	require.Error(t, err, "同一组织的同一生效时间不允许多行")
}
