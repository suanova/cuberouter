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
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

const (
	AssetProviderChannelsKey = "AssetProviderChannels"
	AssetProviderArk         = "ark"
	DefaultAssetEndpoint     = "https://ark.cn-beijing.volcengineapi.com"
	DefaultAssetRegion       = "cn-beijing"
	DefaultAssetProjectName  = "default"
	DefaultAssetQPS          = 8
	assetLibraryIDMaxLength  = 64
	assetLibraryIDPattern    = `^[a-z0-9][a-z0-9_-]{0,63}$`
)

var assetLibraryIDRegexp = regexp.MustCompile(assetLibraryIDPattern)

// ValidateAssetProviderChannelID validates a platform asset library ID.
// Platform and organization library IDs share one logical namespace, and SQL
// comparisons on MySQL are case-insensitive, so both must use the same
// canonical lowercase form.
func ValidateAssetProviderChannelID(id string) error {
	if utf8.RuneCountInString(id) > assetLibraryIDMaxLength {
		return fmt.Errorf("asset library id %q must be at most %d characters", id, assetLibraryIDMaxLength)
	}
	if !assetLibraryIDRegexp.MatchString(id) {
		return fmt.Errorf("invalid asset library id %q: must match %s", id, assetLibraryIDPattern)
	}
	return nil
}

type AssetProviderChannel struct {
	Provider    string   `json:"provider,omitempty"`
	ChannelId   int      `json:"channel_id"`
	ProjectName string   `json:"project_name"`
	Endpoint    string   `json:"endpoint"`
	Region      string   `json:"region"`
	Qps         int      `json:"qps"`
	Groups      []string `json:"groups,omitempty"`
}

func normalizeAssetProviderChannel(channel AssetProviderChannel) AssetProviderChannel {
	channel.Provider = strings.ToLower(strings.TrimSpace(channel.Provider))
	if channel.Provider == "" {
		channel.Provider = AssetProviderArk
	}
	if strings.TrimSpace(channel.Endpoint) == "" {
		channel.Endpoint = DefaultAssetEndpoint
	}
	if strings.TrimSpace(channel.Region) == "" {
		channel.Region = DefaultAssetRegion
	}
	if strings.TrimSpace(channel.ProjectName) == "" {
		channel.ProjectName = DefaultAssetProjectName
	}
	if channel.Qps <= 0 {
		channel.Qps = DefaultAssetQPS
	}
	if len(channel.Groups) > 0 {
		seen := make(map[string]struct{}, len(channel.Groups))
		normalized := make([]string, 0, len(channel.Groups))
		for _, group := range channel.Groups {
			group = strings.TrimSpace(group)
			if group == "" {
				continue
			}
			if _, ok := seen[group]; ok {
				continue
			}
			seen[group] = struct{}{}
			normalized = append(normalized, group)
		}
		if len(normalized) > 0 {
			channel.Groups = normalized
		} else {
			channel.Groups = nil
		}
	}
	return channel
}

func ParseAssetProviderChannels(raw string) (map[string]AssetProviderChannel, error) {
	channels := make(map[string]AssetProviderChannel)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return channels, nil
	}
	var parsed map[string]AssetProviderChannel
	if err := common.UnmarshalJsonStr(raw, &parsed); err != nil {
		return nil, err
	}
	for provider, channel := range parsed {
		if utf8.RuneCountInString(provider) > assetLibraryIDMaxLength {
			return nil, fmt.Errorf("asset library id %q must be at most %d characters", provider, assetLibraryIDMaxLength)
		}
		channels[provider] = normalizeAssetProviderChannel(channel)
	}
	return channels, nil
}

func GetAssetProviderChannels() map[string]AssetProviderChannel {
	common.OptionMapRWMutex.RLock()
	raw := ""
	if common.OptionMap != nil {
		raw = common.OptionMap[AssetProviderChannelsKey]
	}
	common.OptionMapRWMutex.RUnlock()

	channels, err := ParseAssetProviderChannels(raw)
	if err != nil {
		return map[string]AssetProviderChannel{}
	}
	return channels
}

func GetAssetProviderChannel(provider string) (AssetProviderChannel, bool) {
	channel, ok := GetAssetProviderChannels()[provider]
	return channel, ok
}

func AssetProviderChannels2JsonString() string {
	encoded, err := common.Marshal(map[string]AssetProviderChannel{})
	if err != nil {
		return "{}"
	}
	return string(encoded)
}
