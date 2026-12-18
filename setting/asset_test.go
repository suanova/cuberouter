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
package setting

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setAssetChannelsOption(t *testing.T, raw string) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previous := common.OptionMap
	common.OptionMap = map[string]string{AssetProviderChannelsKey: raw}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previous
		common.OptionMapRWMutex.Unlock()
	})
}

func TestGetAssetProviderChannelsAppliesDefaults(t *testing.T) {
	setAssetChannelsOption(t, `{"ark":{"channel_id":54}}`)
	channel, ok := GetAssetProviderChannel(AssetProviderArk)
	require.True(t, ok)
	assert.Equal(t, 54, channel.ChannelId)
	assert.Equal(t, DefaultAssetProjectName, channel.ProjectName)
	assert.Equal(t, DefaultAssetEndpoint, channel.Endpoint)
	assert.Equal(t, DefaultAssetRegion, channel.Region)
	assert.Equal(t, DefaultAssetQPS, channel.Qps)
	assert.Empty(t, channel.Groups)
}

func TestGetAssetProviderChannelsNormalizesGroups(t *testing.T) {
	setAssetChannelsOption(t, `{"ark":{"channel_id":54,"groups":[" yiguang ","","yiguang","vip"]}}`)
	channel, ok := GetAssetProviderChannel(AssetProviderArk)
	require.True(t, ok)
	assert.Equal(t, []string{"yiguang", "vip"}, channel.Groups)
}

func TestGetAssetProviderChannelsPreservesExplicitValues(t *testing.T) {
	setAssetChannelsOption(t, `{"ark":{"channel_id":9,"endpoint":"https://x","region":"r","project_name":"p","qps":3}}`)
	channel, ok := GetAssetProviderChannel(AssetProviderArk)
	require.True(t, ok)
	assert.Equal(t, 9, channel.ChannelId)
	assert.Equal(t, "https://x", channel.Endpoint)
	assert.Equal(t, "r", channel.Region)
	assert.Equal(t, "p", channel.ProjectName)
	assert.Equal(t, 3, channel.Qps)
}

func TestGetAssetProviderChannelsRejectsInvalidJSON(t *testing.T) {
	setAssetChannelsOption(t, `not-json`)
	assert.Empty(t, GetAssetProviderChannels())
	_, ok := GetAssetProviderChannel(AssetProviderArk)
	assert.False(t, ok)
}

func TestGetAssetProviderChannelsNormalizesNonPositiveQPS(t *testing.T) {
	setAssetChannelsOption(t, `{"ark":{"channel_id":9,"qps":-1}}`)
	channel, ok := GetAssetProviderChannel(AssetProviderArk)
	require.True(t, ok)
	assert.Equal(t, DefaultAssetQPS, channel.Qps)
}

func TestParseAssetProviderChannelsRejectsOverlongLibraryID(t *testing.T) {
	validID := strings.Repeat("a", 64)
	channels, err := ParseAssetProviderChannels(fmt.Sprintf("{%q:{\"channel_id\":54}}", validID))
	require.NoError(t, err)
	assert.Contains(t, channels, validID)

	overlongID := strings.Repeat("a", 65)
	_, err = ParseAssetProviderChannels(fmt.Sprintf("{%q:{\"channel_id\":54}}", overlongID))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at most 64 characters")
}

func TestAssetProviderChannels2JsonString(t *testing.T) {
	assert.Equal(t, "{}", AssetProviderChannels2JsonString())
}
