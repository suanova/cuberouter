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
package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	appI18n "github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 混合分组里两个渠道同组同名模型：OpenAI（不承载 Ark 视频任务端点）与
// AstraFlow（承载）。选择阶段必须只落在 AstraFlow；普通路径则按优先级
// 选中更高优先级的 OpenAI，证明过滤器没有在全路径生效。
const arkVideoRouteTestModels = "happywan,happywan-prime,wan3.0-video"

func setupArkVideoRouteTest(t *testing.T) (*model.Channel, *model.Channel) {
	t.Helper()
	require.NoError(t, appI18n.Init())

	previousDB := model.DB
	previousType := common.MainDatabaseType()
	previousCache := common.MemoryCacheEnabled
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrate(&model.Channel{}, &model.Ability{}))
	model.DB = database
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled = true
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		common.MemoryCacheEnabled = previousCache
	})

	openAIPriority := int64(50)
	openaiChannel := &model.Channel{
		Name:     "chat-video",
		Key:      "sk-openai",
		Status:   common.ChannelStatusEnabled,
		Type:     constant.ChannelTypeOpenAI,
		Models:   arkVideoRouteTestModels,
		Group:    "default",
		Priority: &openAIPriority,
	}
	require.NoError(t, openaiChannel.Insert())
	astraflowPriority := int64(0)
	astraflowChannel := &model.Channel{
		Name:     "astraflow-video",
		Key:      "sk-astraflow",
		Status:   common.ChannelStatusEnabled,
		Type:     constant.ChannelTypeAstraFlow,
		Models:   arkVideoRouteTestModels,
		Group:    "default",
		Priority: &astraflowPriority,
	}
	require.NoError(t, astraflowChannel.Insert())
	model.InitChannelCache()
	return openaiChannel, astraflowChannel
}

func distributeArkVideo(t *testing.T, path string, modelName string) (*httptest.ResponseRecorder, *gin.Context) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"`+modelName+`"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
	Distribute()(c)
	return recorder, c
}

func TestDistributeArkVideoRoutesOnlyToCompatibleChannels(t *testing.T) {
	openaiChannel, astraflowChannel := setupArkVideoRouteTest(t)

	t.Run("mixed group selects astraflow for the ark endpoint", func(t *testing.T) {
		for _, modelName := range strings.Split(arkVideoRouteTestModels, ",") {
			t.Run(modelName, func(t *testing.T) {
				recorder, c := distributeArkVideo(t, "/v1/videos/generations/tasks", modelName)
				require.False(t, c.IsAborted(), recorder.Body.String())
				assert.Equal(t, astraflowChannel.Id, common.GetContextKeyInt(c, constant.ContextKeyChannelId))
			})
		}
	})

	t.Run("non-ark video endpoint keeps selecting by priority", func(t *testing.T) {
		recorder, c := distributeArkVideo(t, "/v1/video/generations", "happywan")
		require.False(t, c.IsAborted(), recorder.Body.String())
		// OpenAI 渠道优先级更高；若 ark 过滤器被错误地挂到所有路径上，这里会
		// 落到 AstraFlow。
		assert.Equal(t, openaiChannel.Id, common.GetContextKeyInt(c, constant.ContextKeyChannelId))
	})
}

// TestDistributeArkVideoRejectsGroupWithoutCompatibleChannel 锁定失败契约：
// 组里只有不兼容渠道时必须直接报无可用渠道（503），不能先选中再吃 400。
func TestDistributeArkVideoRejectsGroupWithoutCompatibleChannel(t *testing.T) {
	openaiChannel, astraflowChannel := setupArkVideoRouteTest(t)

	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", astraflowChannel.Id).Update("status", common.ChannelStatusManuallyDisabled).Error)
	model.InitChannelCache()

	for _, modelName := range strings.Split(arkVideoRouteTestModels, ",") {
		t.Run(modelName, func(t *testing.T) {
			recorder, c := distributeArkVideo(t, "/v1/videos/generations/tasks", modelName)
			require.True(t, c.IsAborted())
			assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
			assert.Contains(t, recorder.Body.String(), "model_not_found")
			assert.NotEqual(t, openaiChannel.Id, common.GetContextKeyInt(c, constant.ContextKeyChannelId))
		})
	}
}
