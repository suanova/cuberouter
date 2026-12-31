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

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadOptionsFromDatabaseSkipsCompletionRatioMeta(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	previousMap := common.OptionMap
	t.Cleanup(func() { common.OptionMap = previousMap })
	common.OptionMap = map[string]string{
		CompletionRatioMetaOptionKey: "stale",
	}
	require.NoError(t, db.Create(&[]Option{
		{Key: CompletionRatioMetaOptionKey, Value: `{"stale":true}`},
		{Key: "CustomLoadedOption", Value: "ok"},
	}).Error)

	loadOptionsFromDatabase()

	assert.NotContains(t, common.OptionMap, CompletionRatioMetaOptionKey)
	assert.Equal(t, "ok", common.OptionMap["CustomLoadedOption"])
}

func TestUpdateOptionRejectsCompletionRatioMeta(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	previousMap := common.OptionMap
	t.Cleanup(func() { common.OptionMap = previousMap })
	common.OptionMap = map[string]string{}
	require.NoError(t, db.Create(&Option{Key: CompletionRatioMetaOptionKey, Value: "legacy"}).Error)

	require.Error(t, UpdateOption(CompletionRatioMetaOptionKey, `{"new":true}`))
	assert.Equal(t, "legacy", requireOptionValue(t, db, CompletionRatioMetaOptionKey))
	assert.NotContains(t, common.OptionMap, CompletionRatioMetaOptionKey)

	require.Error(t, UpdateOptionsBulk(map[string]string{CompletionRatioMetaOptionKey: `{"new":true}`}))
	assert.Equal(t, "legacy", requireOptionValue(t, db, CompletionRatioMetaOptionKey))
}
