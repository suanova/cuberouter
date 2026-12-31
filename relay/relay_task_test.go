package relay

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskModel2DtoNormalizesLegacyAction(t *testing.T) {
	task := &model.Task{Action: "firstTailGenerate"}

	dtoTask := TaskModel2Dto(task)

	assert.Equal(t, constant.TaskActionFirstTailToVideo, dtoTask.Action)
	assert.Equal(t, "firstTailGenerate", task.Action)
}

// cubeStackTaskPlatform 是 CubeStack 渠道（type 64）任务落库时的 platform 值。
// fork 的 Go 任务适配器按渠道类型数字串解析（relay_adaptor.go forkTaskAdaptor），
// 所以这里必须用 strconv 而不是任何人工命名的常量。
func cubeStackTaskPlatform() constant.TaskPlatform {
	return constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeCubeStack))
}

// pinGatewayResultURLFixtures 固定 capability 签发所需的密钥与网关基址。
func pinGatewayResultURLFixtures(t *testing.T) {
	t.Helper()
	previousSecret := common.CryptoSecret
	previousPublicAddress := system_setting.TaskPublicAddress
	previousServerAddress := system_setting.ServerAddress
	common.CryptoSecret = "relay-task-dto-test-secret"
	system_setting.TaskPublicAddress = "https://gateway.example/cuberouter"
	system_setting.ServerAddress = "https://fallback.invalid"
	t.Cleanup(func() {
		common.CryptoSecret = previousSecret
		system_setting.TaskPublicAddress = previousPublicAddress
		system_setting.ServerAddress = previousServerAddress
	})
}

func TestTaskModel2DtoPublishesGatewayContentURLForCubeStack(t *testing.T) {
	pinGatewayResultURLFixtures(t)
	task := &model.Task{
		TaskID:   "task-gateway-content",
		Platform: cubeStackTaskPlatform(),
		Status:   model.TaskStatusSuccess,
		PrivateData: model.TaskPrivateData{
			ResultURL: "http://minimax-h3-sglang.default.svc:30000/v1/videos/upstream-1/content",
		},
	}

	dtoTask := TaskModel2Dto(task)

	parsed, err := url.Parse(dtoTask.ResultURL)
	require.NoError(t, err)
	assert.Equal(t, "gateway.example", parsed.Host)
	assert.Equal(t, "/cuberouter/v1/videos/task-gateway-content/content", parsed.Path)
	// 客户端拿到的是 capability 签名，而不是集群内地址。
	assert.True(t, service.VerifyTaskArtifactAccess(
		parsed.Query().Get(service.TaskArtifactAccessQueryParameter),
		task.TaskID,
		service.TaskVideoArtifactKey,
	))
	assert.NotContains(t, dtoTask.ResultURL, ".svc:30000")
	// 服务端回源定位符保持不变：ResultURL 的两种语义不允许互相覆盖。
	assert.Equal(t, task.PrivateData.ResultURL, task.GetResultURL())
}

func TestTaskModel2DtoFallsBackToStoredResultURL(t *testing.T) {
	const stored = "https://cdn.example/provider-video.mp4"

	tests := []struct {
		name     string
		platform constant.TaskPlatform
		status   model.TaskStatus
		secret   string
		baseURL  string
	}{
		{
			name:     "platform without a gateway content adaptor",
			platform: constant.TaskPlatform("platform-without-gateway-content"),
			status:   model.TaskStatusSuccess,
			secret:   "relay-task-dto-test-secret",
			baseURL:  "https://gateway.example",
		},
		{
			name:     "cube stack task still running",
			platform: cubeStackTaskPlatform(),
			status:   model.TaskStatusQueued,
			secret:   "relay-task-dto-test-secret",
			baseURL:  "https://gateway.example",
		},
		{
			name:     "cube stack without a stable crypto secret",
			platform: cubeStackTaskPlatform(),
			status:   model.TaskStatusSuccess,
			secret:   "",
			baseURL:  "https://gateway.example",
		},
		{
			name:     "cube stack without a usable base address",
			platform: cubeStackTaskPlatform(),
			status:   model.TaskStatusSuccess,
			secret:   "relay-task-dto-test-secret",
			baseURL:  "not-a-url",
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			previousSecret := common.CryptoSecret
			previousPublicAddress := system_setting.TaskPublicAddress
			common.CryptoSecret = testCase.secret
			system_setting.TaskPublicAddress = testCase.baseURL
			t.Cleanup(func() {
				common.CryptoSecret = previousSecret
				system_setting.TaskPublicAddress = previousPublicAddress
			})

			task := &model.Task{
				TaskID:      "task-fallback",
				Platform:    testCase.platform,
				Status:      testCase.status,
				PrivateData: model.TaskPrivateData{ResultURL: stored},
			}

			assert.Equal(t, stored, TaskModel2Dto(task).ResultURL)
		})
	}
}

const mappingOrderSubmitPlugin = `
export const meta = {apiVersion:1,key:"maporder",name:"Map Order",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl+"/submit", method:"POST", body:{upstreamModel: ctx.upstreamModel, model: ctx.model}, action:"text_to_video"};
}
export function parseSubmitResponse(){return {taskId:"1"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`

const mappingOrderRewritePlugin = `
export const meta = {apiVersion:1,key:"maporder-rw",name:"Map Order RW",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl+"/submit", method:"POST", body:{upstreamModel: ctx.upstreamModel}, rewriteModel:"rewritten"};
}
export function parseSubmitResponse(){return {taskId:"1"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`

func pinMappingOrderPlugin(t *testing.T, c *gin.Context, source string) {
	t.Helper()
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Plugin: plugin})
}

func newTaskSubmitContext(t *testing.T, originalModel, mapping string) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	common.SetContextKey(c, constant.ContextKeyOriginalModel, originalModel)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://provider.example")
	if mapping != "" {
		c.Set("model_mapping", mapping)
	}
	c.Set("task_request", map[string]any{"prompt": "p"})
	return c, &relaycommon.RelayInfo{TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
}

func TestRelayTaskSubmitMapsBeforeValidateWhenOriginSet(t *testing.T) {
	const mapping = `{"alias-model":"mid-model","mid-model":"declared-model"}`

	c, info := newTaskSubmitContext(t, "alias-model", mapping)
	pinMappingOrderPlugin(t, c, mappingOrderSubmitPlugin)
	info.OriginModelName = "alias-model"

	_, taskErr := RelayTaskSubmit(c, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, "model_price_error", taskErr.Code)
	assert.Equal(t, "alias-model", info.OriginModelName)
	assert.Equal(t, "declared-model", info.UpstreamModelName)
	assert.True(t, info.IsModelMapped)
}

func TestRelayTaskSubmitDeclaredNameWithoutMappingIsUnchanged(t *testing.T) {
	c, info := newTaskSubmitContext(t, "declared-model", "")
	pinMappingOrderPlugin(t, c, mappingOrderSubmitPlugin)
	info.OriginModelName = "declared-model"

	_, taskErr := RelayTaskSubmit(c, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, "model_price_error", taskErr.Code)
	assert.Equal(t, "declared-model", info.OriginModelName)
	assert.Equal(t, "declared-model", info.UpstreamModelName)
	assert.False(t, info.IsModelMapped)
}

func TestRelayTaskSubmitDoesNotApplyMappingTwice(t *testing.T) {
	c, info := newTaskSubmitContext(t, "alias-model", `{"alias-model":"declared-model"}`)
	pinMappingOrderPlugin(t, c, mappingOrderRewritePlugin)
	info.OriginModelName = "alias-model"

	_, taskErr := RelayTaskSubmit(c, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, "model_price_error", taskErr.Code)
	assert.Equal(t, "rewritten", info.UpstreamModelName, "late mapping would overwrite rewriteModel with the chain tail")
	assert.Equal(t, "alias-model", info.OriginModelName)
}

func TestRelayTaskSubmitEmptyOriginKeepsLateMapping(t *testing.T) {
	plugin, err := pluginruntime.NewRegistry().Register(mappingOrderSubmitPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	synthesized := service.CoverTaskActionToModelName(constant.TaskPlatform(plugin.Meta.Key), "text_to_video")
	c, info := newTaskSubmitContext(t, "pre-validate-upstream",
		`{"pre-validate-upstream":"should-not-apply-early","`+synthesized+`":"legacy-tail"}`)
	c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Plugin: plugin})
	info.OriginModelName = ""

	_, taskErr := RelayTaskSubmit(c, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, "model_price_error", taskErr.Code)
	assert.Equal(t, synthesized, info.OriginModelName)
	assert.Equal(t, "legacy-tail", info.UpstreamModelName)
	assert.True(t, info.IsModelMapped)
}

const billingFallbackPlugin = `
export const meta = {apiVersion:1,key:"bill-fallback",name:"Bill Fallback",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl+"/submit", method:"POST", body:{upstreamModel: ctx.upstreamModel, model: ctx.model}, action:"text_to_video"};
}
export function parseSubmitResponse(){return {taskId:"1"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`

func saveBillingConfig(t *testing.T) {
	t.Helper()
	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		saved[key] = value
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
	})
}

func TestRelayTaskSubmitAliasBillingIdentityAndExprFallback(t *testing.T) {
	const mapping = `{"alias-model":"declared-model"}`
	const aliasExpr = `tier("alias", 2)`
	const tailExpr = `tier("tail", 3)`

	tests := []struct {
		name       string
		modes      map[string]string
		exprs      map[string]string
		wantTiered bool
		wantExpr   string
	}{
		{
			name:       "alias own tiered wins",
			modes:      map[string]string{"alias-model": "tiered_expr", "declared-model": "tiered_expr"},
			exprs:      map[string]string{"alias-model": aliasExpr, "declared-model": tailExpr},
			wantTiered: true,
			wantExpr:   aliasExpr,
		},
		{
			name:       "fallback uses tail expr",
			modes:      map[string]string{"declared-model": "tiered_expr"},
			exprs:      map[string]string{"declared-model": tailExpr},
			wantTiered: true,
			wantExpr:   tailExpr,
		},
		{
			name:       "neither tiered uses ordinary pricing",
			wantTiered: false,
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			saveBillingConfig(t)
			if len(testCase.modes) > 0 {
				modeJSON, marshalErr := common.Marshal(testCase.modes)
				require.NoError(t, marshalErr)
				exprJSON, marshalErr := common.Marshal(testCase.exprs)
				require.NoError(t, marshalErr)
				require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
					"billing_setting.billing_mode": string(modeJSON),
					"billing_setting.billing_expr": string(exprJSON),
				}))
				if testCase.wantExpr == aliasExpr {
					require.Equal(t, billing_setting.BillingModeTieredExpr, billing_setting.GetBillingMode("alias-model"))
				} else {
					require.Equal(t, billing_setting.BillingModeRatio, billing_setting.GetBillingMode("alias-model"))
					require.Equal(t, billing_setting.BillingModeTieredExpr, billing_setting.GetBillingMode("declared-model"))
				}
			}

			c, info := newTaskSubmitContext(t, "alias-model", mapping)
			c.Set("group", "default")
			info.UserGroup = "default"
			info.UsingGroup = "default"
			pinMappingOrderPlugin(t, c, billingFallbackPlugin)
			info.OriginModelName = "alias-model"

			_, taskErr := RelayTaskSubmit(c, info)
			require.NotNil(t, taskErr)
			assert.Equal(t, "alias-model", info.OriginModelName)
			assert.Equal(t, "declared-model", info.UpstreamModelName)
			assert.True(t, info.IsModelMapped)

			task := model.InitTask(constant.TaskPlatform("bill-fallback"), info)
			assert.Equal(t, "alias-model", task.Properties.OriginModelName)
			assert.Equal(t, "declared-model", task.Properties.UpstreamModelName)

			if testCase.wantTiered {
				require.NotNil(t, info.TieredBillingSnapshot)
				assert.Equal(t, "alias-model", info.TieredBillingSnapshot.ModelName)
				assert.Equal(t, testCase.wantExpr, info.TieredBillingSnapshot.ExprString)
				assert.Equal(t, billingexpr.ExprHashString(testCase.wantExpr), info.TieredBillingSnapshot.ExprHash)
				assert.NotEqual(t, "model_price_error", taskErr.Code)
			} else {
				assert.Nil(t, info.TieredBillingSnapshot)
				assert.Equal(t, "model_price_error", taskErr.Code)
			}
		})
	}
}

func TestRelayTaskSubmitAliasExplicitPricingOverridesUpstreamExpression(t *testing.T) {
	saveBillingConfig(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1"}`))
	}))
	t.Cleanup(server.Close)
	oldGroups := ratio_setting.GroupRatio2JSONString()
	oldPrices := ratio_setting.ModelPrice2JSONString()
	oldRatios := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroups))
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrices))
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(oldRatios))
		require.NoError(t, ratio_setting.UpdateVideoPriceByJSONString("{}"))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"fixed-alias":0.5,"free-alias":0,"legacy-alias":0.5}`))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"ratio-alias":0.5}`))
	require.NoError(t, ratio_setting.UpdateVideoPriceByJSONString(`{"video-alias":{"rows":[{"resolution":"720p","normal_price":1,"off_peak_price":1}]}}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"declared-model":"tiered_expr","fixed-alias":"ratio","free-alias":"ratio","ratio-alias":"ratio","video-alias":"ratio"}`,
		"billing_setting.billing_expr": `{"declared-model":"3"}`,
	}))
	for _, tc := range []struct {
		name     string
		cost     float64
		inherits bool
	}{
		{"fixed-alias", 0.5, false},
		{"free-alias", 0, false},
		{"ratio-alias", 0.25, false},
		{"video-alias", 5, false},
		// An existing fallback price without an explicit mode must not
		// turn off inherited task billing when this change is deployed.
		{"legacy-alias", 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapping, err := common.Marshal(map[string]string{tc.name: "declared-model"})
			require.NoError(t, err)
			c, info := newTaskSubmitContext(t, tc.name, string(mapping))
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
			c.Set("group", "default")
			info.OriginModelName = tc.name
			info.UserGroup = "default"
			info.UsingGroup = "default"
			info.Billing = &service.BillingSession{}
			if tc.name == "video-alias" {
				// CubeStack has no expression meter. A retry switching to the
				// ordinary rate must clear the prior snapshot and bill all 5s.
				info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{TaskUsageBilling: true, ExprString: "3"}
				common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeCubeStack)
				c.Set("platform", string(cubeStackTaskPlatform()))
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"prompt":"p","model":"video-alias","duration":5,"size":"720p"}`))
				c.Request.Header.Set("Content-Type", "application/json")
			} else {
				pinMappingOrderPlugin(t, c, billingFallbackPlugin)
			}
			result, taskErr := RelayTaskSubmit(c, info)
			require.Nil(t, taskErr)
			require.NotNil(t, result)
			assert.Equal(t, tc.inherits, info.TieredBillingSnapshot != nil)
			assert.Equal(t, tc.cost*common.QuotaPerUnit, float64(result.Quota))
		})
	}
}

const exactQuotaVideoPlugin = `
export const meta = {apiVersion:1,key:"exact-quota-video",name:"Exact Quota Video",version:"1.0.0",author:{name:"Test"},models:["video-exact-quota-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl + "/submit", method: "POST", body: {model: ctx.model}};
}
export function parseSubmitResponse(){return {taskId:"upstream-video-exact"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`

func TestRelayTaskSubmitVideoPriceExactQuotaSingleRound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"taskId":"upstream-video-exact"}`))
	}))
	t.Cleanup(server.Close)

	savedGroupRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(savedGroupRatios))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))

	require.NoError(t, ratio_setting.UpdateVideoPriceByJSONString(`{
		"video-exact-quota-model": {"rows": [
			{"resolution":"1080p","normal_price":0.10273972602739727,"off_peak_price":0.10273972602739727},
			{"resolution":"720p","normal_price":0.051369863013698635,"off_peak_price":0.051369863013698635}
		]}
	}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateVideoPriceByJSONString(`{}`))
	})

	c, info := newTaskSubmitContext(t, "video-exact-quota-model", "")
	c.Set("task_request", map[string]any{"prompt": "p", "duration": 10, "size": "720p"})
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
	c.Set("group", "default")
	info.OriginModelName = "video-exact-quota-model"
	info.UserGroup = "default"
	info.UsingGroup = "default"
	info.Billing = &service.BillingSession{}
	pinMappingOrderPlugin(t, c, exactQuotaVideoPlugin)

	result, taskErr := RelayTaskSubmit(c, info)
	require.Nil(t, taskErr)
	require.NotNil(t, result)
	assert.Equal(t, 256849, result.Quota)
	assert.Equal(t, 256849, info.PriceData.Quota)
	assert.Equal(t, map[string]float64{"seconds": 10, "size": 0.5}, info.PriceData.OtherRatios())
	assert.Equal(t, "51369.863013698635", common.FormatExactQuota(info.PriceData.BaseQuotaExact))
	assert.Equal(t, "256849.315068493175", common.FormatExactQuota(info.PriceData.ExactQuota))
}

const exactQuotaRatioPlugin = `
export const meta = {apiVersion:1,key:"exact-quota-ratio",name:"Exact Quota Ratio",version:"1.0.0",author:{name:"Test"},models:["percall-exact-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl + "/submit", method: "POST", body: {model: ctx.model}};
}
export function extractUsage(ctx) {
  return {seconds: 5, size: 0.5};
}
export function parseSubmitResponse(){return {taskId:"upstream-ratio-exact"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`

func TestRelayTaskSubmitPerCallOtherRatiosExactQuotaSingleRound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"taskId":"upstream-ratio-exact"}`))
	}))
	t.Cleanup(server.Close)

	savedModelPrices := ratio_setting.ModelPrice2JSONString()
	savedGroupRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(savedModelPrices))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(savedGroupRatios))
	})
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"percall-exact-model":0.1000012}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))

	c, info := newTaskSubmitContext(t, "percall-exact-model", "")
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
	c.Set("group", "default")
	info.OriginModelName = "percall-exact-model"
	info.UserGroup = "default"
	info.UsingGroup = "default"
	info.Billing = &service.BillingSession{}
	pinMappingOrderPlugin(t, c, exactQuotaRatioPlugin)

	result, taskErr := RelayTaskSubmit(c, info)
	require.Nil(t, taskErr)
	require.NotNil(t, result)
	assert.Equal(t, 125002, result.Quota)
	assert.Equal(t, 125002, info.PriceData.Quota)
	assert.Equal(t, map[string]float64{"seconds": 5, "size": 0.5}, info.PriceData.OtherRatios())
	assert.Equal(t, "50000.6", common.FormatExactQuota(info.PriceData.BaseQuotaExact))
	// 50000.6 × 5 × 0.5 = 125001.5, rounded once to 125002.
	assert.Equal(t, "125001.5", common.FormatExactQuota(info.PriceData.ExactQuota))
}

const exactQuotaTieredPlugin = `
export const meta = {apiVersion:1,key:"exact-quota-tiered",name:"Exact Quota Tiered",version:"1.0.0",author:{name:"Test"},models:["tiered-exact-model"],fetchMode:"per_task",usageSchema:{seconds:{type:"number",unit:"second"}}};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl + "/submit", method: "POST", body: {model: ctx.model}};
}
export function extractUsage() {
  return {seconds: 5};
}
export function parseSubmitResponse(){return {taskId:"upstream-tiered-exact"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`

func TestRelayTaskSubmitTieredExactQuota(t *testing.T) {
	gin.SetMode(gin.TestMode)
	saveBillingConfig(t)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":    `{"tiered-exact-model":"tiered_expr"}`,
		"billing_setting.billing_expr":    `{"tiered-exact-model":"tier(\"base\", u(\"seconds\") * 0.0000007)"}`,
		"group_ratio_setting.group_ratio": `{"default":1}`,
	}))
	require.Equal(t, billing_setting.BillingModeTieredExpr, billing_setting.GetBillingMode("tiered-exact-model"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"taskId":"upstream-tiered-exact"}`))
	}))
	t.Cleanup(server.Close)

	c, info := newTaskSubmitContext(t, "tiered-exact-model", "")
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
	c.Set("group", "default")
	info.OriginModelName = "tiered-exact-model"
	info.UserGroup = "default"
	info.UsingGroup = "default"
	info.Billing = &service.BillingSession{}
	pinMappingOrderPlugin(t, c, exactQuotaTieredPlugin)

	result, taskErr := RelayTaskSubmit(c, info)
	require.Nil(t, taskErr)
	require.NotNil(t, result)
	require.NotNil(t, info.TieredBillingSnapshot)
	assert.Equal(t, "tiered-exact-model", info.TieredBillingSnapshot.ModelName)
	// 5 seconds × 0.0000007 USD/s × 500000 = 1.75 quota, rounded once to 2.
	assert.Equal(t, 2, result.Quota)
	assert.Equal(t, 2, info.PriceData.Quota)
	assert.Equal(t, "1.75", common.FormatExactQuota(info.PriceData.ExactQuota))
}
