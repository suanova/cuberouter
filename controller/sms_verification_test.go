package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSendSmsVerification(t *testing.T) {
	setupCampaignTestDB(t)
	gin.SetMode(gin.TestMode)

	oldEnabled, oldDebug, oldTurnstile := common.SmsVerificationEnabled, common.SmsDebugMode, common.TurnstileCheckEnabled
	common.SmsDebugMode = true // log the code instead of calling the gateway
	common.TurnstileCheckEnabled = false
	t.Cleanup(func() {
		common.SmsVerificationEnabled, common.SmsDebugMode, common.TurnstileCheckEnabled = oldEnabled, oldDebug, oldTurnstile
	})

	engine := gin.New()
	engine.GET("/api/verification/sms", SendSmsVerification)

	send := func(t *testing.T, phone string) (bool, string) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/verification/sms?phone="+phone, nil)
		engine.ServeHTTP(w, req)
		var resp struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
		return resp.Success, resp.Message
	}

	common.SmsVerificationEnabled = false
	ok, _ := send(t, "13812345678")
	assert.False(t, ok, "短信验证关闭时必须拒绝")

	common.SmsVerificationEnabled = true

	ok, _ = send(t, "1381234")
	assert.False(t, ok, "号码格式不合法时必须拒绝")

	taken := &model.User{Id: 970001, Username: "sms-taken", Password: "x", DisplayName: "sms-taken",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Phone: "+8613912345678"}
	require.NoError(t, model.DB.Create(taken).Error)
	ok, _ = send(t, "13912345678")
	assert.False(t, ok, "已注册的号码必须拒绝")

	ok, _ = send(t, "13812345678")
	assert.True(t, ok, "开启后合法号码应当受理")
}
