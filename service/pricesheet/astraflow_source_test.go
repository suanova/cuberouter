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

package pricesheet

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/security_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAstraflowSourceFetchesWithEnabledChannelCredentials(t *testing.T) {
	db := setupPriceSheetServiceDB(t)

	var gotPath, gotAuthorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuthorization = r.Header.Get("Authorization")
		fmt.Fprint(w, `{"object":"list","data":[{"id":"gpt-5","pricing":[{"Condition":"默认","Rates":[{"ChargeItem":"input","Price":8.75,"Unit":"百万 Token","UnitEn":"Million Tokens"}]}]}]}`)
	}))
	defer server.Close()

	baseURL := server.URL
	require.NoError(t, db.Create(&model.Channel{
		Type:    constant.ChannelTypeAstraFlow,
		Status:  common.ChannelStatusEnabled,
		Key:     "sk-channel-key",
		BaseURL: &baseURL,
		Name:    "astraflow",
	}).Error)

	source := astraflowSource{}
	require.True(t, source.Enabled())

	models, err := source.Fetch(context.Background())
	require.NoError(t, err)
	require.Len(t, models, 1)
	assert.Equal(t, "gpt-5", models[0].ModelName)
	assert.Equal(t, "/v1/models", gotPath)
	assert.Equal(t, "Bearer sk-channel-key", gotAuthorization)
}

func TestAstraflowSourceIgnoresDisabledAndForeignChannels(t *testing.T) {
	db := setupPriceSheetServiceDB(t)

	require.NoError(t, db.Create(&model.Channel{
		Type:   constant.ChannelTypeAstraFlow,
		Status: common.ChannelStatusManuallyDisabled,
		Key:    "sk-disabled",
		Name:   "astraflow-disabled",
	}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Type:   constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled,
		Key:    "sk-openai",
		Name:   "openai",
	}).Error)

	source := astraflowSource{}
	assert.False(t, source.Enabled())
	_, err := source.Fetch(context.Background())
	require.Error(t, err)
}

func TestAstraflowSourceMatchesChannelBaseURL(t *testing.T) {
	source := astraflowSource{}

	assert.True(t, source.MatchesChannelBaseURL("https://api.modelverse.cn"))
	assert.True(t, source.MatchesChannelBaseURL("https://api.modelverse.cn/"))
	assert.True(t, source.MatchesChannelBaseURL("https://API.MODELVERSE.CN/some/path"))
	assert.False(t, source.MatchesChannelBaseURL("https://api.other.example"))
	assert.False(t, source.MatchesChannelBaseURL(""))
}

func TestAssignLocalSourcesFromEnabledModelChannels(t *testing.T) {
	db := setupPriceSheetServiceDB(t)

	starChannel := &model.Channel{
		Type:   constant.ChannelTypeAstraFlow,
		Status: common.ChannelStatusEnabled,
		Key:    "sk-star",
		Name:   "astraflow",
	}
	otherBaseURL := "https://api.other.example"
	otherChannel := &model.Channel{
		Type:    constant.ChannelTypeOpenAI,
		Status:  common.ChannelStatusEnabled,
		Key:     "sk-other",
		BaseURL: &otherBaseURL,
		Name:    "other",
	}
	disabledBaseURL := "https://api.modelverse.cn"
	disabledChannel := &model.Channel{
		Type:    constant.ChannelTypeAstraFlow,
		Status:  common.ChannelStatusManuallyDisabled,
		Key:     "sk-disabled-star",
		BaseURL: &disabledBaseURL,
		Name:    "disabled-star",
	}
	require.NoError(t, db.Create(starChannel).Error)
	require.NoError(t, db.Create(otherChannel).Error)
	require.NoError(t, db.Create(disabledChannel).Error)
	for _, ability := range []model.Ability{
		{Group: "default", Model: "star-model", ChannelId: starChannel.Id, Enabled: true},
		{Group: "default", Model: "other-model", ChannelId: otherChannel.Id, Enabled: true},
		{Group: "default", Model: "disabled-model", ChannelId: otherChannel.Id, Enabled: false},
		{Group: "default", Model: "disabled-channel-model", ChannelId: disabledChannel.Id, Enabled: true},
	} {
		require.NoError(t, db.Create(&ability).Error)
	}

	channels, err := model.GetEnabledModelChannels()
	require.NoError(t, err)
	require.Len(t, channels, 2)
	got := make(map[string]bool, len(channels))
	for _, channel := range channels {
		got[channel.Model] = true
	}
	assert.Equal(t, map[string]bool{"star-model": true, "other-model": true}, got)

	local := []LocalModel{
		{ModelName: "star-model"},
		{ModelName: "other-model"},
		{ModelName: "disabled-model"},
		{ModelName: "disabled-channel-model"},
	}
	assignLocalSources(local, channels)

	assert.Equal(t, "astraflow", local[0].SourceKey)
	assert.Equal(t, "星图", local[0].SourceLabel)
	assert.Empty(t, local[1].SourceKey)
	assert.Empty(t, local[1].SourceLabel)
	assert.Empty(t, local[2].SourceKey)
	assert.Empty(t, local[3].SourceKey)
}

func TestAstraflowSourceRejectsPlaintextPublicBaseURL(t *testing.T) {
	db := setupPriceSheetServiceDB(t)
	baseURL := "http://example.com"
	require.NoError(t, db.Create(&model.Channel{
		Type:    constant.ChannelTypeAstraFlow,
		Status:  common.ChannelStatusEnabled,
		Key:     "sk-plaintext",
		BaseURL: &baseURL,
		Name:    "plaintext-star",
	}).Error)

	setting := security_setting.GetSecuritySetting()
	original := setting.RequireHTTPSChannelBaseURL
	setting.RequireHTTPSChannelBaseURL = true
	t.Cleanup(func() { setting.RequireHTTPSChannelBaseURL = original })

	_, err := astraflowSource{}.Fetch(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "HTTPS")
}

func TestAstraflowSourceUsesFirstKeyOfLowestIDChannel(t *testing.T) {
	db := setupPriceSheetServiceDB(t)

	var gotAuthorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthorization = r.Header.Get("Authorization")
		fmt.Fprint(w, `{"object":"list","data":[]}`)
	}))
	defer server.Close()

	baseURL := server.URL
	require.NoError(t, db.Create(&model.Channel{
		Type:    constant.ChannelTypeAstraFlow,
		Status:  common.ChannelStatusEnabled,
		Key:     "sk-first\nsk-second",
		BaseURL: &baseURL,
		Name:    "astraflow-primary",
	}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Type:    constant.ChannelTypeAstraFlow,
		Status:  common.ChannelStatusEnabled,
		Key:     "sk-later",
		BaseURL: &baseURL,
		Name:    "astraflow-secondary",
	}).Error)

	models, err := astraflowSource{}.Fetch(context.Background())
	require.NoError(t, err)
	assert.Empty(t, models)
	assert.Equal(t, "Bearer sk-first", gotAuthorization)
}
