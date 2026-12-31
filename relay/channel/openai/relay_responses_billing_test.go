package openai

import (
	"bytes"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newOrganizationRelayUsageTest(t *testing.T, body string, stream bool) (*gin.Context, *http.Response, *relaycommon.RelayInfo) {
	t.Helper()
	setupOpenAIStreamSettleDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Organization{}, &model.OrganizationMember{}, &model.OrganizationDisableRecord{}, &model.OrganizationAuditLog{}, &model.OrganizationBillingSession{}, &model.OrganizationBillingRecord{}, &model.OrganizationExchangeRate{}))
	user := createOpenAIStreamSettleUser(t, 100)
	org, err := service.CreateOrganization(user.Id, service.CreateOrganizationRequest{Name: "Usage"})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(org).Update("quota", 1000).Error)
	c, resp, info := newAbnormalSettleStreamTest(t, io.NopCloser(strings.NewReader(body)), user)
	info.RequestId = "request"
	info.BillingAccountType, info.BillingAccountId = model.AccountContextTypeOrganization, org.Id
	info.OrganizationId, info.ResponsibleUserId, info.IsPlayground = org.Id, user.Id, true
	info.IsStream = stream
	require.Nil(t, service.PreConsumeBilling(c, 8, info))
	require.Nil(t, service.BeginOrganizationRelay(info))
	resp.StatusCode = http.StatusOK
	return c, resp, info
}

func TestOrganizationRelayAudioUsageEvidence(t *testing.T) {
	for _, tc := range []struct {
		name        string
		tts, stream bool
		body        string
		expected    *int
	}{
		{"pcm duration estimated locally", true, false, "pcm data", nil},
		{"speech stream missing usage", true, true, "data: [DONE]\n\n", nil},
		{"speech stream empty usage", true, true, "data: " + `{"usage":{}}` + "\n\ndata: [DONE]\n\n", nil},
		{"speech stream zero report", true, true, "data: " + `{"usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}` + "\n\ndata: [DONE]\n\n", common.GetPointer(0)},
		{"TTS breakdown only", true, true, "data: " + `{"usage":{"input_tokens":3,"output_tokens":4}}` + "\n\ndata: [DONE]\n\n", common.GetPointer(7)},
		{"TTS total overflow", true, true, "data: " + `{"usage":{"input_tokens":` + strconv.Itoa(math.MaxInt) + `,"output_tokens":1}}` + "\n\ndata: [DONE]\n\n", nil},
		{"TTS conflicting zero total", true, true, "data: " + `{"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":0}}` + "\n\ndata: [DONE]\n\n", nil},
		{"TTS conflicting total", true, true, "data: " + `{"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":2}}` + "\n\ndata: [DONE]\n\n", nil},
		{"TTS negative count", true, true, "data: " + `{"usage":{"input_tokens":3,"output_tokens":-1}}` + "\n\ndata: [DONE]\n\n", nil},
		{"TTS standalone zero", true, true, "data: " + `{"usage":{"output_tokens":0}}` + "\n\ndata: [DONE]\n\n", nil},
		{"TTS zero pair", true, true, "data: " + `{"usage":{"input_tokens":0,"output_tokens":0}}` + "\n\ndata: [DONE]\n\n", common.GetPointer(0)},
		{"STT mixed zero aliases", false, false, `{"usage":{"input_tokens":0,"completion_tokens":0}}`, nil},
		{"STT zero prompt pair", false, false, `{"usage":{"prompt_tokens":0,"completion_tokens":0}}`, common.GetPointer(0)},
		{"STT zero input pair", false, false, `{"usage":{"input_tokens":0,"output_tokens":0}}`, common.GetPointer(0)},
		{"speech stream with provider usage", true, true, "data: " + `{"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}}` + "\n\ndata: [DONE]\n\n", common.GetPointer(7)},
		{"transcript empty usage", false, false, `{"text":"hello","usage":{}}`, nil},
		{"transcript zero report", false, false, `{"text":"hello","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}`, common.GetPointer(0)},
		{"audio breakdown without total", false, false, `{"usage":{"input_tokens":4,"output_tokens":0,"prompt_tokens_details":{"audio_tokens":4}}}`, common.GetPointer(4)},
		{"audio contradicts zero total", false, false, `{"usage":{"input_tokens":4,"output_tokens":0,"prompt_tokens_details":{"audio_tokens":4},"total_tokens":0}}`, nil},
		{"audio detail contradicts zero", false, false, `{"usage":{"input_tokens":0,"output_tokens":0,"prompt_tokens_details":{"audio_tokens":4},"total_tokens":0}}`, nil},
		{"transcript without usage", false, false, `{"text":"hello"}`, nil},
		{"reported audio seconds", false, false, `{"usage":{"type":"duration","seconds":3},"text":"hello"}`, common.GetPointer(50)},
		{"reported transcript usage", false, false, `{"usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5},"text":"hello"}`, common.GetPointer(5)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, resp, info := newOrganizationRelayUsageTest(t, tc.body, tc.stream)
			var usage *dto.Usage
			if tc.tts {
				info.Request = &dto.AudioRequest{ResponseFormat: "pcm"}
				usage = OpenaiTTSHandler(c, resp, info)
			} else {
				apiErr, transcribed := OpenaiSTTHandler(c, resp, info, "json")
				require.Nil(t, apiErr)
				usage = transcribed
			}
			require.NotNil(t, usage)
			if tc.expected != nil {
				require.Equal(t, *tc.expected, usage.TotalTokens)
			}
			// Match AudioHelper's routing, including text settlement for STT.
			if usage.CompletionTokenDetails.AudioTokens > 0 || usage.PromptTokensDetails.AudioTokens > 0 {
				service.PostAudioConsumeQuota(c, info, usage, "")
			} else {
				service.PostTextConsumeQuota(c, info, usage, nil)
			}
			var session model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
			assert.Equal(t, tc.expected, session.SyncActualQuota)
			if tc.expected == nil {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
				assert.Zero(t, session.RefundedQuota)
				assert.Zero(t, latestConsumeLog(t).Quota)
			} else {
				assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
				assert.Equal(t, *tc.expected, session.SettledQuota)
			}
		})
	}
}

func TestOrganizationRelayImageUsageEvidence(t *testing.T) {
	for _, tc := range []struct {
		name          string
		mode          int
		body          string
		fixed, tiered bool
		expected      *int
	}{
		{"generation missing usage", relayconstant.RelayModeImagesGenerations, `{"data":[{}]}`, false, false, nil},
		{"edit missing usage", relayconstant.RelayModeImagesEdits, `{"data":[{}]}`, false, true, nil},
		{"per image", relayconstant.RelayModeImagesGenerations, `{"data":[{}]}`, true, false, common.GetPointer(5)},
		{"one reported token", relayconstant.RelayModeImagesGenerations, `{"data":[{}],"usage":{"prompt_tokens":1,"total_tokens":1}}`, false, false, common.GetPointer(1)},
		{"output only", relayconstant.RelayModeImagesEdits, `{"data":[{}],"usage":{"output_tokens":3,"total_tokens":3}}`, false, false, common.GetPointer(3)},
		{"reported tiered", relayconstant.RelayModeImagesEdits, `{"data":[{}],"usage":{"input_tokens":2,"output_tokens":3}}`, false, true, common.GetPointer(8)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, resp, info := newOrganizationRelayUsageTest(t, tc.body, false)
			info.RelayMode = tc.mode
			info.PriceData.UsePrice, info.PriceData.ModelPrice = tc.fixed, 5/common.QuotaPerUnit
			if tc.tiered {
				const expr = "p + c * 2"
				info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
					BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), QuotaPerUnit: 1_000_000, GroupRatio: 1,
				}
			}
			usage, apiErr := OpenaiImageHandler(c, info, resp)
			require.Nil(t, apiErr)
			service.PostImageConsumeQuota(c, info, usage, nil)
			var session model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
			assert.Equal(t, tc.expected, session.SyncActualQuota)
			if tc.expected == nil {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
				assert.Zero(t, latestConsumeLog(t).Quota)
			} else {
				assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
				assert.Equal(t, *tc.expected, session.SettledQuota)
			}
		})
	}
}

func TestOrganizationRelayRerankEvidence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		channel  int
		body     string
		expected *int
	}{
		{"Xinference estimate", constant.ChannelTypeXinference, `{"results":[]}`, nil},
		{"provider report", constant.ChannelTypeOpenAI, `{"results":[],"usage":{"total_tokens":100}}`, common.GetPointer(100)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, resp, info := newOrganizationRelayUsageTest(t, tc.body, false)
			info.RelayMode, info.ChannelType = relayconstant.RelayModeRerank, tc.channel
			info.SetEstimatePromptTokens(100)
			result, apiErr := (&Adaptor{}).DoResponse(c, resp, info)
			require.Nil(t, apiErr)
			usage := result.(*dto.Usage)
			require.Equal(t, 100, usage.PromptTokens)
			service.PostTextConsumeQuota(c, info, usage, nil)
			var session model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
			assert.Equal(t, tc.expected, session.SyncActualQuota)
			if tc.expected == nil {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
				assert.Zero(t, latestConsumeLog(t).Quota)
			} else {
				assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
			}
		})
	}
}

func TestOrganizationRelayOpenAIUsageEvidence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		expected *int
	}{
		{"responses", `{"id":"resp_1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"delivered"}]}]}`, nil},
		{"responses zero", `{"id":"resp_2","status":"completed","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}`, common.GetPointer(0)},
		{"compact", `{"id":"resp_3","output":[],"usage":null}`, nil},
		{"responses empty usage", `{"usage":{}}`, nil},
		{"compact empty", `{"usage":{}}`, nil},
		{"chat stream interrupted zero", "data: " + `{"choices":[],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}` + "\n\n", common.GetPointer(0)},
		{"chat stream interrupted empty usage", "data: " + `{"choices":[],"usage":{}}` + "\n\n", nil},
		{"chat stream empty", "", nil},
		{"chat stream text", abnormalSettleContentChunk, nil},
		{"chat stream prompt", "data: " + `{"id":"abc","choices":[],"usage":{"prompt_tokens":5,"total_tokens":5}}` + "\n\n", common.GetPointer(5)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, resp, info := newOrganizationRelayUsageTest(t, tc.body, strings.HasPrefix(tc.name, "chat"))
			if info.IsStream {
				_, apiErr := OaiStreamHandler(c, info, resp)
				require.NotNil(t, apiErr)
				assert.Equal(t, types.ErrorCodeStreamIncomplete, apiErr.GetErrorCode())
			} else {
				w := httptest.NewRecorder()
				c, _ = gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
				var usage *dto.Usage
				var apiErr *types.NewAPIError
				if strings.HasPrefix(tc.name, "compact") {
					usage, apiErr = OaiResponsesCompactionHandler(c, resp)
				} else {
					usage, apiErr = OaiResponsesHandler(c, info, resp)
				}
				require.Nil(t, apiErr)
				assert.JSONEq(t, tc.body, w.Body.String())
				service.PostTextConsumeQuota(c, info, usage, nil)
			}
			var session model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
			assert.Equal(t, tc.expected, session.SyncActualQuota)
			if tc.expected == nil {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
				assert.Zero(t, session.RefundedQuota)
				assert.Zero(t, latestConsumeLog(t).Quota)
			} else {
				assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
				assert.Equal(t, *tc.expected, session.SettledQuota)
			}
		})
	}
}

func TestOrganizationRelayReportedTextUsage(t *testing.T) {
	const text = "data: " + `{"type":"response.output_text.delta","delta":"delivered"}` + "\n\n"
	const done = "\n\ndata: [DONE]\n\n"
	for _, tc := range []struct {
		name     string
		body     string
		stream   bool
		handler  func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
		expected *int
	}{
		{"chat via responses missing", `{"status":"completed","usage":null}`, false, OaiResponsesToChatHandler, nil},
		{"chat via responses empty", `{"status":"completed","usage":{}}`, false, OaiResponsesToChatHandler, nil},
		{"chat via responses buffered missing", text + "data: " + `{"type":"response.completed","response":{"status":"completed"}}` + done, false, OaiResponsesToChatBufferedStreamHandler, nil},
		{"chat via responses buffered zero", text + "data: " + `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}}` + done, false, OaiResponsesToChatBufferedStreamHandler, common.GetPointer(0)},
		{"chat via responses stream missing", text + "data: " + `{"type":"response.completed","response":{"status":"completed"}}` + done, true, OaiResponsesToChatStreamHandler, nil},
		{"chat via responses stream empty", text + "data: " + `{"type":"response.completed","response":{"status":"completed","usage":{}}}` + done, true, OaiResponsesToChatStreamHandler, nil},
		{"responses via chat stream missing", abnormalSettleContentChunk + "data: [DONE]\n\n", true, OaiChatToResponsesStreamHandler, nil},
		{"responses via chat stream empty", abnormalSettleContentChunk + "data: " + `{"choices":[],"usage":{}}` + done, true, OaiChatToResponsesStreamHandler, nil},
		{"responses via chat missing", `{"choices":[{"message":{"role":"assistant","content":"delivered"}}]}`, false, OaiChatToResponsesHandler, nil},
		{"responses via chat zero", `{"choices":[{"message":{"role":"assistant","content":"delivered"}}],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`, false, OaiChatToResponsesHandler, common.GetPointer(0)},
		{"responses via chat stream zero", abnormalSettleContentChunk + "data: " + `{"choices":[],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}` + done, true, OaiChatToResponsesStreamHandler, common.GetPointer(0)},
		{"chat via responses zero", `{"status":"completed","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}`, false, OaiResponsesToChatHandler, common.GetPointer(0)},
		{"chat via responses stream zero", text + "data: " + `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}}` + done, true, OaiResponsesToChatStreamHandler, common.GetPointer(0)},
		{"chat missing", `{"choices":[{"message":{"content":"delivered"}}]}`, false, OpenaiHandler, nil},
		{"chat contradictory total", `{"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":0,"total_tokens":0}}`, false, OpenaiHandler, nil},
		{"chat contradictory cache", `{"choices":[],"usage":{"prompt_tokens":0,"completion_tokens":0,"prompt_tokens_details":{"cached_tokens":4}}}`, false, OpenaiHandler, nil},
		{"chat contradictory image", `{"choices":[],"usage":{"total_tokens":0,"prompt_tokens_details":{"image_tokens":4}}}`, false, OpenaiHandler, nil},
		{"chat contradictory reasoning", `{"choices":[],"usage":{"total_tokens":0,"completion_tokens_details":{"reasoning_tokens":4}}}`, false, OpenaiHandler, nil},
		{"chat contradictory nested billing", `{"choices":[],"usage":{"total_tokens":0,"billing_usage":{"openai_usage":{"prompt_tokens_details":{"cache_write_tokens":4}}}}}`, false, OpenaiHandler, nil},
		{"chat nested native output", `{"choices":[],"usage":{"total_tokens":0,"billing_usage":{"openai_usage":{"output_tokens_details":{"reasoning_tokens":1}}}}}`, false, OpenaiHandler, nil},
		{"responses contradictory output", `{"status":"completed","usage":{"total_tokens":0,"output_tokens_details":{"image_tokens":4}}}`, false, OaiResponsesHandler, nil},
		{"chat isolated zero", `{"choices":[],"usage":{"prompt_tokens":0}}`, false, OpenaiHandler, nil},
		{"chat zero pair", `{"choices":[],"usage":{"prompt_tokens":0,"completion_tokens":0}}`, false, OpenaiHandler, common.GetPointer(0)},
		{"chat zero total", `{"choices":[],"usage":{"total_tokens":0}}`, false, OpenaiHandler, common.GetPointer(0)},
		{"responses isolated zero", `{"status":"completed","usage":{"output_tokens":0}}`, false, OaiResponsesHandler, nil},
		{"chat explicit zero", `{"choices":[],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`, false, OpenaiHandler, common.GetPointer(0)},
		{"chat output only", `{"choices":[{"message":{"content":"hello"}}],"usage":{"completion_tokens":7,"total_tokens":7}}`, false, OpenaiHandler, common.GetPointer(7)},
		{"chat stream missing", abnormalSettleContentChunk + "data: [DONE]\n\n", true, OaiStreamHandler, nil},
		{"chat stream zero", "data: " + `{"choices":[],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}` + done, true, OaiStreamHandler, common.GetPointer(0)},
		{"responses stream empty", text + "data: " + `{"type":"response.completed","response":{"usage":{}}}` + done, true, OaiResponsesStreamHandler, nil},
		{"responses stream missing", text + "data: " + `{"type":"response.completed","response":{}}` + done, true, OaiResponsesStreamHandler, nil},
		{"responses stream input only", text + "data: " + `{"type":"response.completed","response":{"usage":{"input_tokens":4,"total_tokens":4}}}` + done, true, OaiResponsesStreamHandler, common.GetPointer(4)},
		{"responses stream contradictory total", text + "data: " + `{"type":"response.completed","response":{"usage":{"input_tokens":4,"output_tokens":0,"total_tokens":0}}}` + done, true, OaiResponsesStreamHandler, nil},
		{"responses stream explicit zero", text + "data: " + `{"type":"response.completed","response":{"usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}}` + done, true, OaiResponsesStreamHandler, common.GetPointer(0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, resp, info := newOrganizationRelayUsageTest(t, tc.body, tc.stream)
			usage, apiErr := tc.handler(c, info, resp)
			require.Nil(t, apiErr)
			service.PostTextConsumeQuota(c, info, usage, nil)
			var session model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
			assert.Equal(t, tc.expected, session.SyncActualQuota)
			if tc.expected == nil {
				assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
				assert.Zero(t, session.RefundedQuota)
				assert.Zero(t, latestConsumeLog(t).Quota)
			} else {
				assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
				assert.Equal(t, *tc.expected, session.SettledQuota)
			}
		})
	}
}

func TestOrganizationRelayIncompleteResponsesEvidence(t *testing.T) {
	for _, route := range []struct {
		name    string
		handler func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
	}{
		{"native", OaiResponsesStreamHandler},
		{"converted", OaiResponsesToChatStreamHandler},
	} {
		for _, tc := range []struct {
			name     string
			usage    string
			expected *int
		}{
			{"reported", `{"input_tokens":4,"output_tokens":2,"total_tokens":6}`, common.GetPointer(6)},
			{"zero", `{"input_tokens":0,"output_tokens":0,"total_tokens":0}`, common.GetPointer(0)},
			{"missing", `null`, nil},
			{"conflicting", `{"total_tokens":0,"input_tokens_details":{"cached_creation_tokens":3}}`, nil},
		} {
			t.Run(route.name+"/"+tc.name, func(t *testing.T) {
				body := `data: {"type":"response.output_text.delta","delta":"partial"}` + "\n\n" +
					`data: {"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":` + tc.usage + `}}` + "\n\n"
				c, resp, info := newOrganizationRelayUsageTest(t, body, true)
				_, apiErr := route.handler(c, info, resp)
				require.NotNil(t, apiErr)
				assert.Equal(t, types.ErrorCodeStreamIncomplete, apiErr.GetErrorCode())
				assert.True(t, types.IsSkipRetryError(apiErr))
				var session model.OrganizationBillingSession
				require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
				assert.Equal(t, tc.expected, session.SyncActualQuota)
				if tc.expected == nil {
					assert.Equal(t, model.OrganizationBillingSessionStatusReview, session.Status)
					assert.Zero(t, session.RefundedQuota)
				} else {
					assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
					assert.Equal(t, *tc.expected, session.SettledQuota)
				}
			})
		}
	}
}

func TestOrganizationRelayToolOnlyUsage(t *testing.T) {
	operation_setting.SetToolPriceForTest("verified_tool", 1)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest("verified_tool") })
	for _, tc := range []struct {
		name  string
		fixed bool
	}{{"by token", false}, {"fixed price", true}} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, info := newOrganizationRelayUsageTest(t, "", false)
			info.PriceData.UsePrice = tc.fixed
			info.PriceData.ModelPrice = 1
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, "verified_tool")
			usage := service.ResponseText2Usage(c, "delivered", "gpt-4o", 100)
			require.Positive(t, usage.CompletionTokens)
			service.PostTextConsumeQuota(c, info, usage, nil)
			var session model.OrganizationBillingSession
			require.NoError(t, model.DB.First(&session, info.OrganizationBillingSessionId).Error)
			assert.Equal(t, model.OrganizationBillingSessionStatusSettled, session.Status)
			assert.Equal(t, common.QuotaRound(common.QuotaPerUnit/1000), session.SettledQuota)
			entry := latestConsumeLog(t)
			assert.Zero(t, entry.PromptTokens)
			assert.Zero(t, entry.CompletionTokens)
		})
	}
}

func TestOaiResponsesHandlerCountsOutputCallsNotDeclarations(t *testing.T) {
	gin.SetMode(gin.TestMode)
	operation_setting.SetToolPriceForTest("priced_fn", 5.0)
	t.Cleanup(func() {
		operation_setting.DeleteToolPriceForTest("priced_fn")
	})

	body, err := common.Marshal(dto.OpenAIResponsesResponse{
		Tools: []map[string]any{
			{"type": "web_search_preview"},
			{"type": "file_search"},
		},
		Output: []dto.ResponsesOutput{
			{Type: dto.BuildInCallWebSearchCall},
			{Type: dto.BuildInCallWebSearchCall},
			{Type: dto.BuildInCallFunctionCall, Name: "priced_fn"},
			{Type: dto.BuildInCallFunctionCall, Name: "unpriced_fn"},
		},
		Usage: &dto.Usage{InputTokens: 1, OutputTokens: 1, TotalTokens: 2},
	})
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.1",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolWebSearchPreview: {ToolName: dto.BuildInToolWebSearchPreview, CallCount: 0},
				dto.BuildInToolFileSearch:       {ToolName: dto.BuildInToolFileSearch, CallCount: 0},
			},
		},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}

	usage, apiErr := OaiResponsesHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 2, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolWebSearchPreview].CallCount)
	assert.Equal(t, 0, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolFileSearch].CallCount)
	require.Contains(t, info.ResponsesUsageInfo.BuiltInTools, "priced_fn")
	assert.Equal(t, 1, info.ResponsesUsageInfo.BuiltInTools["priced_fn"].CallCount)
	assert.NotContains(t, info.ResponsesUsageInfo.BuiltInTools, "unpriced_fn")
}

func TestOaiResponsesHandlerDeclaredToolsWithoutOutputCountZero(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body, err := common.Marshal(dto.OpenAIResponsesResponse{
		Tools: []map[string]any{
			{"type": "web_search_preview"},
			{"type": "file_search"},
		},
		Output: []dto.ResponsesOutput{
			{Type: "message", Role: "assistant"},
		},
		Usage: &dto.Usage{InputTokens: 1, OutputTokens: 1, TotalTokens: 2},
	})
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.1",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolWebSearchPreview: {ToolName: dto.BuildInToolWebSearchPreview, CallCount: 0},
				dto.BuildInToolFileSearch:       {ToolName: dto.BuildInToolFileSearch, CallCount: 0},
			},
		},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}

	_, apiErr := OaiResponsesHandler(c, info, resp)
	require.Nil(t, apiErr)
	assert.Equal(t, 0, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolWebSearchPreview].CallCount)
	assert.Equal(t, 0, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolFileSearch].CallCount)
}

func TestOaiResponsesHandlerCountsCompletedImageGenerationOutputs(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body, err := common.Marshal(dto.OpenAIResponsesResponse{
		Status: []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{
				Type:   dto.ResponsesOutputTypeImageGenerationCall,
				ID:     "img_1",
				Status: "completed",
				Result: "base64-a",
			},
			{
				Type:   dto.ResponsesOutputTypeImageGenerationCall,
				ID:     "img_2",
				Status: "completed",
				Result: "base64-b",
			},
			{
				Type:   dto.ResponsesOutputTypeImageGenerationCall,
				ID:     "img_empty",
				Status: "completed",
				Result: "",
			},
		},
		Usage: &dto.Usage{InputTokens: 1, OutputTokens: 1, TotalTokens: 2},
	})
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	info := &relaycommon.RelayInfo{OriginModelName: "gpt-5.1"}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}

	_, apiErr := OaiResponsesHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Contains(t, info.ResponsesUsageInfo.BuiltInTools, dto.BuildInToolImageGeneration)
	assert.Equal(t, 2, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolImageGeneration].CallCount)
	assert.False(t, c.GetBool("image_generation_call"))
}

func TestOaiResponsesHandlerIncompleteStatusCommitsZeroImageGeneration(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body, err := common.Marshal(dto.OpenAIResponsesResponse{
		Status: []byte(`"incomplete"`),
		Output: []dto.ResponsesOutput{
			{
				Type:   dto.ResponsesOutputTypeImageGenerationCall,
				ID:     "img_1",
				Status: "completed",
				Result: "base64-a",
			},
		},
		Usage: &dto.Usage{InputTokens: 1, OutputTokens: 1, TotalTokens: 2},
	})
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.1",
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolImageGeneration: {ToolName: dto.BuildInToolImageGeneration, CallCount: 0},
			},
		},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}

	_, apiErr := OaiResponsesHandler(c, info, resp)
	require.Nil(t, apiErr)
	assert.Equal(t, 0, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolImageGeneration].CallCount)
}

func runResponsesImageBillingStream(t *testing.T, events ...string) *relaycommon.RelayInfo {
	t.Helper()
	gin.SetMode(gin.TestMode)
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() {
		constant.StreamingTimeout = oldTimeout
	})

	var body strings.Builder
	for _, event := range events {
		body.WriteString("data: ")
		body.WriteString(event)
		body.WriteString("\n\n")
	}
	body.WriteString("data: [DONE]\n\n")

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(common.RequestIdKey, "responses-image-billing-test")
	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.1",
		DisablePing:     true,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gpt-5.1",
		},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body.String())),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}

	_, apiErr := OaiResponsesStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, info.ResponsesUsageInfo)
	require.Contains(t, info.ResponsesUsageInfo.BuiltInTools, dto.BuildInToolImageGeneration)
	return info
}

func TestOaiResponsesStreamHandlerDeduplicatesCompletedImageOutput(t *testing.T) {
	item := `{"type":"image_generation_call","id":"img_1","call_id":"call_1","status":"completed","result":"base64-a"}`
	info := runResponsesImageBillingStream(
		t,
		`{"type":"response.output_item.done","output_index":0,"item":`+item+`}`,
		`{"type":"response.completed","response":{"status":"completed","output":[`+item+`],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
	)

	assert.Equal(t, 1, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolImageGeneration].CallCount)
}

func TestOaiResponsesStreamHandlerDiscardsImageOutputOnIncomplete(t *testing.T) {
	info := runResponsesImageBillingStream(
		t,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"image_generation_call","id":"img_1","status":"completed","result":"base64-a"}}`,
		`{"type":"response.incomplete","response":{"status":"incomplete"}}`,
	)

	assert.Equal(t, 0, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolImageGeneration].CallCount)
}

func TestOaiResponsesStreamHandlerDoesNotCountPartialImageEvent(t *testing.T) {
	info := runResponsesImageBillingStream(
		t,
		`{"type":"response.image_generation_call.partial_image","output_index":0,"partial_image_b64":"partial-bytes"}`,
		`{"type":"response.completed","response":{"status":"completed","output":[]}}`,
	)

	assert.Equal(t, 0, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolImageGeneration].CallCount)
}

// 未收到 response.completed 就 EOF（不完整流）时不再全额免单：
// 按已收文本估算部分结算，日志标记 partial_settled。
func TestOaiResponsesStreamHandler_IncompleteStreamSettlesPartialUsage(t *testing.T) {
	setupOpenAIStreamSettleDB(t)
	user := createOpenAIStreamSettleUser(t, 1_000_000)

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"partial output"}`,
		``,
	}, "\n")

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(common.RequestIdKey, "responses-incomplete-settle-test")
	info := &relaycommon.RelayInfo{
		UserId:          user.Id,
		IsStream:        true,
		DisablePing:     true,
		OriginModelName: "gpt-5.1",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.1"},
		PriceData: hosttypes.PriceData{
			ModelRatio:      1,
			CompletionRatio: 1,
			GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	// ChannelId 是 ChannelMeta 上的提升字段，字面量里不能直接赋值。
	info.ChannelId = 1
	info.SetEstimatePromptTokens(100)
	info.StartTime = time.Now()
	info.FirstResponseTime = info.StartTime
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}

	usage, apiErr := OaiResponsesStreamHandler(c, info, resp)

	require.NotNil(t, apiErr)
	assert.Equal(t, types.ErrorCodeStreamIncomplete, apiErr.GetErrorCode())
	assert.True(t, types.IsSkipRetryError(apiErr))
	assert.Nil(t, usage)

	entry := latestConsumeLog(t)
	assert.Equal(t, 100, entry.PromptTokens)
	assert.Greater(t, entry.Quota, 0)
	assert.Contains(t, entry.Other, "partial_settled")
	assert.Contains(t, entry.Other, "eof")
}
