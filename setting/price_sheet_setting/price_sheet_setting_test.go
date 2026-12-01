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

package price_sheet_setting

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resetSetting restores the package-level settings after a test mutates them.
func resetSetting(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		setting := Get()
		setting.AstraflowPublicApiKey = ""
		setting.AstraflowPrivateApiKey = ""
	})
}

func TestConfiguredRequiresBothKeys(t *testing.T) {
	resetSetting(t)

	setting := Get()
	setting.AstraflowPublicApiKey = ""
	setting.AstraflowPrivateApiKey = ""
	assert.False(t, Configured())

	setting.AstraflowPublicApiKey = "pub"
	assert.False(t, Configured())

	setting.AstraflowPrivateApiKey = "priv"
	assert.True(t, Configured())
}

func TestRegisteredOptionKeys(t *testing.T) {
	keys := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		keys[key] = value
		return nil
	}))

	assert.Contains(t, keys, "price_sheet_setting.astraflow_public_api_key")
	assert.Contains(t, keys, "price_sheet_setting.astraflow_private_api_key")
}

func TestLoadFromDBRestoresKeys(t *testing.T) {
	resetSetting(t)

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"price_sheet_setting.astraflow_public_api_key":  "pub-from-db",
		"price_sheet_setting.astraflow_private_api_key": "priv-from-db",
	}))

	assert.Equal(t, "pub-from-db", Get().AstraflowPublicApiKey)
	assert.Equal(t, "priv-from-db", Get().AstraflowPrivateApiKey)
}
