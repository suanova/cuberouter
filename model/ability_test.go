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
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/require"
)

func cleanupAbilityTestChannel(t *testing.T, channelID int) {
	t.Helper()
	require.NoError(t, DB.Where("channel_id = ?", channelID).Delete(&Ability{}).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Where("channel_id = ?", channelID).Delete(&Ability{}).Error)
	})
}

func TestAddAbilitiesSkipsEmptyModel(t *testing.T) {
	channel := &Channel{
		Id:     99001,
		Type:   constant.ChannelTypeOpenAI,
		Name:   "asset-channel",
		Key:    "key",
		Models: "",
		Group:  "root,yiguang",
		Status: common.ChannelStatusEnabled,
	}
	cleanupAbilityTestChannel(t, channel.Id)

	require.NoError(t, channel.AddAbilities(nil))

	var abilities []Ability
	require.NoError(t, DB.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
	require.Empty(t, abilities)
}

func TestAddAbilitiesKeepsNonEmptyModels(t *testing.T) {
	channel := &Channel{
		Id:     99002,
		Type:   constant.ChannelTypeOpenAI,
		Name:   "multi-group-channel",
		Key:    "key",
		Models: "model-a,model-b",
		Group:  "root,yiguang",
		Status: common.ChannelStatusEnabled,
	}
	cleanupAbilityTestChannel(t, channel.Id)

	require.NoError(t, channel.AddAbilities(nil))

	var abilities []Ability
	require.NoError(t, DB.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
	require.Len(t, abilities, 4)
}

func TestUpdateAbilitiesSkipsEmptyModel(t *testing.T) {
	channel := &Channel{
		Id:     99003,
		Type:   constant.ChannelTypeOpenAI,
		Name:   "cleared-channel",
		Key:    "key",
		Models: "model-a",
		Group:  "root,yiguang",
		Status: common.ChannelStatusEnabled,
	}
	cleanupAbilityTestChannel(t, channel.Id)
	require.NoError(t, channel.AddAbilities(nil))

	channel.Models = ""
	require.NoError(t, channel.UpdateAbilities(nil))

	var count int64
	require.NoError(t, DB.Model(&Ability{}).Where("channel_id = ?", channel.Id).Count(&count).Error)
	require.Zero(t, count)
}

func TestAddAbilitiesTrimsModelTokens(t *testing.T) {
	channel := &Channel{
		Id:     99004,
		Type:   constant.ChannelTypeOpenAI,
		Name:   "padded-channel",
		Key:    "key",
		Models: " model-a , ,model-b, ",
		Group:  "root",
		Status: common.ChannelStatusEnabled,
	}
	cleanupAbilityTestChannel(t, channel.Id)

	require.NoError(t, channel.AddAbilities(nil))

	var models []string
	require.NoError(t, DB.Model(&Ability{}).Where("channel_id = ?", channel.Id).Order("model").Pluck("model", &models).Error)
	require.Equal(t, []string{"model-a", "model-b"}, models)
}

func TestUpdateAbilitiesTrimsModelTokens(t *testing.T) {
	channel := &Channel{
		Id:     99005,
		Type:   constant.ChannelTypeOpenAI,
		Name:   "updated-padded-channel",
		Key:    "key",
		Models: "model-a",
		Group:  "root",
		Status: common.ChannelStatusEnabled,
	}
	cleanupAbilityTestChannel(t, channel.Id)
	require.NoError(t, channel.AddAbilities(nil))

	channel.Models = " model-a , ,model-b, "
	require.NoError(t, channel.UpdateAbilities(nil))

	var models []string
	require.NoError(t, DB.Model(&Ability{}).Where("channel_id = ?", channel.Id).Order("model").Pluck("model", &models).Error)
	require.Equal(t, []string{"model-a", "model-b"}, models)
}

func TestChannelGetModelsNormalizesTokens(t *testing.T) {
	channel := Channel{Models: " model-a , ,model-b, "}
	require.Equal(t, []string{"model-a", "model-b"}, channel.GetModels())
}

func TestChannelGetGroupsNormalizesTokens(t *testing.T) {
	channel := Channel{Group: " root , ,vip, "}
	require.Equal(t, []string{"root", "vip"}, channel.GetGroups())
}

func TestAddAbilitiesNormalizesGroups(t *testing.T) {
	channel := &Channel{
		Id:     99006,
		Type:   constant.ChannelTypeOpenAI,
		Name:   "padded-groups-channel",
		Key:    "key",
		Models: "model-a",
		Group:  " root , ,vip, ",
		Status: common.ChannelStatusEnabled,
	}
	cleanupAbilityTestChannel(t, channel.Id)

	require.NoError(t, channel.AddAbilities(nil))

	var abilities []Ability
	require.NoError(t, DB.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
	groups := make([]string, 0, len(abilities))
	for _, ability := range abilities {
		groups = append(groups, ability.Group)
	}
	require.ElementsMatch(t, []string{"root", "vip"}, groups)
}

func TestUpdateAbilitiesNormalizesGroups(t *testing.T) {
	channel := &Channel{
		Id:     99007,
		Type:   constant.ChannelTypeOpenAI,
		Name:   "updated-padded-groups-channel",
		Key:    "key",
		Models: "model-a",
		Group:  "root",
		Status: common.ChannelStatusEnabled,
	}
	cleanupAbilityTestChannel(t, channel.Id)
	require.NoError(t, channel.AddAbilities(nil))

	channel.Group = " root , ,vip, "
	require.NoError(t, channel.UpdateAbilities(nil))

	var abilities []Ability
	require.NoError(t, DB.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
	groups := make([]string, 0, len(abilities))
	for _, ability := range abilities {
		groups = append(groups, ability.Group)
	}
	require.ElementsMatch(t, []string{"root", "vip"}, groups)
}

func TestInitChannelCacheDeduplicatesChannelModelEntries(t *testing.T) {
	resetPricingEndpointTestTables(t)
	channel := &Channel{
		Id:     99013,
		Type:   constant.ChannelTypeOpenAI,
		Name:   "cache-duplicate-tokens",
		Key:    "key",
		Models: "model-a, model-a,  model-a ",
		Group:  "dup-group, dup-group ",
		Status: common.ChannelStatusEnabled,
	}
	require.NoError(t, DB.Create(channel).Error)

	require.NotPanics(t, InitChannelCache)

	channelSyncLock.RLock()
	channels := append([]int(nil), group2model2channels["dup-group"]["model-a"]...)
	channelSyncLock.RUnlock()
	require.Equal(t, []int{channel.Id}, channels)
}

func TestInitChannelCachePublishesGroupWithoutAbilities(t *testing.T) {
	resetPricingEndpointTestTables(t)
	channel := &Channel{
		Id:     99011,
		Type:   constant.ChannelTypeOpenAI,
		Name:   "cache-lonely-group",
		Key:    "key",
		Models: "model-a",
		Group:  "lonely-group",
		Status: common.ChannelStatusEnabled,
	}
	require.NoError(t, DB.Create(channel).Error)

	require.NotPanics(t, InitChannelCache)
	require.True(t, IsChannelEnabledForGroupModel("lonely-group", "model-a", channel.Id))
}

func TestInitChannelCacheSkipsBlankModelTokens(t *testing.T) {
	resetPricingEndpointTestTables(t)
	channel := &Channel{
		Id:     99012,
		Type:   constant.ChannelTypeOpenAI,
		Name:   "cache-blank-models",
		Key:    "key",
		Models: "model-a, ,model-b,",
		Group:  "blank-group",
		Status: common.ChannelStatusEnabled,
	}
	require.NoError(t, DB.Create(channel).Error)

	require.NotPanics(t, InitChannelCache)

	channelSyncLock.RLock()
	models := group2model2channels["blank-group"]
	channelSyncLock.RUnlock()
	require.Len(t, models, 2)
	require.Contains(t, models, "model-a")
	require.Contains(t, models, "model-b")
}
