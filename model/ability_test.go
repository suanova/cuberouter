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
