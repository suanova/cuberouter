package middleware

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/pkg/ratelimit"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/model_setting"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	ModelRequestRateLimitCountMark        = "MRRL"
	ModelRequestRateLimitSuccessCountMark = "MRRLS"
	modelRateLimitTimeFormat              = "2006-01-02T15:04:05.000Z"
)

// 检查Redis中的请求限制
func checkRedisRateLimit(ctx context.Context, rdb *redis.Client, key string, maxCount int, duration int64) (bool, error) {
	// 如果maxCount为0，表示不限制
	if maxCount == 0 {
		return true, nil
	}

	// 获取当前计数
	length, err := rdb.LLen(ctx, key).Result()
	if err != nil {
		return false, err
	}

	// 如果未达到限制，允许请求
	if length < int64(maxCount) {
		return true, nil
	}

	// 检查时间窗口
	oldTimeStr, _ := rdb.LIndex(ctx, key, -1).Result()
	oldTime, err := time.Parse(modelRateLimitTimeFormat, oldTimeStr)
	if err != nil {
		return false, err
	}

	nowTimeStr := time.Now().UTC().Format(modelRateLimitTimeFormat)
	nowTime, err := time.Parse(modelRateLimitTimeFormat, nowTimeStr)
	if err != nil {
		return false, err
	}
	// 如果在时间窗口内已达到限制，拒绝请求
	subTime := nowTime.Sub(oldTime).Seconds()
	if int64(subTime) < duration {
		rdb.Expire(ctx, key, time.Duration(setting.ModelRequestRateLimitDurationMinutes)*time.Minute)
		return false, nil
	}

	return true, nil
}

// 记录Redis请求
func recordRedisRequest(ctx context.Context, rdb *redis.Client, key string, maxCount int) {
	// 如果maxCount为0，不记录请求
	if maxCount == 0 {
		return
	}

	now := time.Now().UTC().Format(modelRateLimitTimeFormat)
	rdb.LPush(ctx, key, now)
	rdb.LTrim(ctx, key, 0, int64(maxCount-1))
	rdb.Expire(ctx, key, time.Duration(setting.ModelRequestRateLimitDurationMinutes)*time.Minute)
}

// Redis限流处理器
func redisRateLimitHandler(duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	return func(c *gin.Context) {
		userId := strconv.Itoa(c.GetInt("id"))
		ctx := context.Background()
		rdb := common.RDB

		// 1. 检查成功请求数限制
		successKey := fmt.Sprintf("rateLimit:%s:%s", ModelRequestRateLimitSuccessCountMark, userId)
		allowed, err := checkRedisRateLimit(ctx, rdb, successKey, successMaxCount, duration)
		if err != nil {
			fmt.Println("检查成功请求数限制失败:", err.Error())
			abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
			return
		}
		if !allowed {
			// 429 拒绝计入容量桶 rejected_429：本中间件仅挂载在 relay 链上
			// （RelayCapacity 先于本检查执行），被拒请求已计入 attempts。
			perfmetrics.RecordRateLimitReject()
			SetRequestErrorCode(c, "rate_limit_exceeded")
			abortWithOpenAiMessage(c, http.StatusTooManyRequests, fmt.Sprintf("您已达到请求数限制：%d分钟内最多请求%d次", setting.ModelRequestRateLimitDurationMinutes, successMaxCount))
			return
		}

		//2.检查总请求数限制并记录总请求（当totalMaxCount为0时会自动跳过，使用令牌桶限流器
		if totalMaxCount > 0 {
			totalKey := fmt.Sprintf("rateLimit:%s", userId)
			// 初始化
			tb := limiter.New(ctx, rdb)
			allowed, err = tb.Allow(
				ctx,
				totalKey,
				limiter.WithCapacity(rateLimitCapacity(totalMaxCount, duration)),
				limiter.WithRate(int64(totalMaxCount)),
				limiter.WithRequested(duration),
			)

			if err != nil {
				fmt.Println("检查总请求数限制失败:", err.Error())
				abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
				return
			}

			if !allowed {
				// 同成功请求数分支：429 计入容量桶 rejected_429。
				perfmetrics.RecordRateLimitReject()
				SetRequestErrorCode(c, "rate_limit_exceeded")
				abortWithOpenAiMessage(c, http.StatusTooManyRequests, fmt.Sprintf("您已达到总请求数限制：%d分钟内最多请求%d次，包括失败次数，请检查您的请求是否正确", setting.ModelRequestRateLimitDurationMinutes, totalMaxCount))
			}
		}

		// 4. 处理请求
		c.Next()

		// 5. 如果请求成功，记录成功请求
		if c.Writer.Status() < 400 {
			recordRedisRequest(ctx, rdb, successKey, successMaxCount)
		}
	}
}

// 内存限流处理器
func memoryRateLimitHandler(duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	inMemoryRateLimiter.Init(time.Duration(setting.ModelRequestRateLimitDurationMinutes) * time.Minute)

	return func(c *gin.Context) {
		userId := strconv.Itoa(c.GetInt("id"))
		totalKey := ModelRequestRateLimitCountMark + userId
		successKey := ModelRequestRateLimitSuccessCountMark + userId

		// 1. 检查总请求数限制（当totalMaxCount为0时跳过）
		if totalMaxCount > 0 && !inMemoryRateLimiter.Request(totalKey, totalMaxCount, duration) {
			// 429 拒绝计入容量桶 rejected_429：本中间件仅挂载在 relay 链上
			// （RelayCapacity 先于本检查执行），被拒请求已计入 attempts。
			perfmetrics.RecordRateLimitReject()
			SetRequestErrorCode(c, "rate_limit_exceeded")
			c.Status(http.StatusTooManyRequests)
			c.Abort()
			return
		}

		// 2. 检查成功请求数限制
		// 使用一个临时key来检查限制，这样可以避免实际记录
		checkKey := successKey + "_check"
		if !inMemoryRateLimiter.Request(checkKey, successMaxCount, duration) {
			// 同总请求数分支：429 计入容量桶 rejected_429。
			perfmetrics.RecordRateLimitReject()
			SetRequestErrorCode(c, "rate_limit_exceeded")
			c.Status(http.StatusTooManyRequests)
			c.Abort()
			return
		}

		// 3. 处理请求
		c.Next()

		// 4. 如果请求成功，记录到实际的成功请求计数中
		if c.Writer.Status() < 400 {
			inMemoryRateLimiter.Request(successKey, successMaxCount, duration)
		}
	}
}

// BindRatePolicy takes one snapshot, including an explicitly absent or
// legacy policy. Native task routes can reach the controller without this
// middleware, and should only opt into the new policy, not legacy groups.
func BindRatePolicy(c *gin.Context) bool {
	if _, bound := c.Get(policyContextKey); bound {
		return true
	}
	policy, err := service.CurrentRateLimits(c.Request.Context())
	if !RateLimitResult(c, nil, err) {
		return false
	}
	c.Set(policyContextKey, policy)
	return true
}

func TaskFetchNeedsModel(c *gin.Context) bool {
	policy, _ := c.MustGet(policyContextKey).(*service.RateLimitPolicy)
	return policy != nil && policy.HasModelRPM
}

func CloseRateLease(c *gin.Context) {
	if lease := service.RateLease(c); lease != nil {
		if err := lease.Close(); err != nil {
			logger.LogWarn(c, "rate limit settlement failed: "+err.Error())
		}
	}
}

// ModelRequestRateLimit 模型请求限流中间件
func ModelRequestRateLimit() func(c *gin.Context) {
	return func(c *gin.Context) {
		if !BindRatePolicy(c) {
			return
		}
		policy, _ := c.MustGet(policyContextKey).(*service.RateLimitPolicy)
		if policy != nil && policy.Rules != nil {
			defer CloseRateLease(c)
			c.Next()
			return
		}
		// Legacy mode is mutually exclusive with the rule policy.
		if !setting.ModelRequestRateLimitEnabled {
			c.Next()
			return
		}

		// 计算限流参数
		duration := rateLimitDurationSeconds(setting.ModelRequestRateLimitDurationMinutes)
		totalMaxCount := setting.ModelRequestRateLimitCount
		successMaxCount := setting.ModelRequestRateLimitSuccessCount

		// 获取分组
		group := common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
		if group == "" {
			group = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
		}

		//获取分组的限流配置
		groupTotalCount, groupSuccessCount, found := setting.GetGroupRateLimit(group)
		if found {
			totalMaxCount = groupTotalCount
			successMaxCount = groupSuccessCount
		}

		// 根据存储类型选择并执行限流处理器
		if common.RedisEnabled {
			redisRateLimitHandler(duration, totalMaxCount, successMaxCount)(c)
		} else {
			memoryRateLimitHandler(duration, totalMaxCount, successMaxCount)(c)
		}
	}
}

func rateLimitDurationSeconds(durationMinutes int) int64 {
	if durationMinutes <= 0 {
		return 0
	}
	minutes := int64(durationMinutes)
	if minutes > math.MaxInt64/60 {
		return math.MaxInt64
	}
	return minutes * 60
}

func rateLimitCapacity(count int, durationSeconds int64) int64 {
	if count <= 0 || durationSeconds <= 0 {
		return 0
	}
	c := int64(count)
	if c > math.MaxInt64/durationSeconds {
		return math.MaxInt64
	}
	return c * durationSeconds
}

const policyContextKey = "relay.rate.policy"
const unsupportedOutputLimit = "This request cannot enforce a TPM output limit. Use an endpoint that supports output limits."

var localLimits = ratelimit.NewEngine(nil)

// ModelLimits is bound after Distribute has resolved the public model and
// before channel retries can remap it.
type ModelLimits struct {
	rules  []ratelimit.Rule
	output int64
}

func RequestLimits(c *gin.Context, model string) ModelLimits {
	v, _ := c.Get(policyContextKey)
	policy, ok := v.(*service.RateLimitPolicy)
	if !ok || policy == nil || policy.Rules == nil {
		return ModelLimits{}
	}
	actor := common.GetContextKeyInt(c, constant.ContextKeyActorUserId)
	if actor <= 0 {
		actor = c.GetInt("id")
	}
	matches := policy.Rules.Match(actor, model)
	limits := ModelLimits{rules: matches}
	for _, rule := range matches {
		if rule.Metric == ratelimit.Tokens {
			limits.output = policy.OutputBudget
			break
		}
	}
	return limits
}

func (m ModelLimits) NeedsTokens() bool { return m.output > 0 }

// ValidateOutputChannel runs after defaults are applied and again when a
// retry changes adaptors. A zero is explicit and must not be silently
// rewritten to a provider default that can exceed the reservation.
func (m ModelLimits) ValidateOutputChannel(c *gin.Context, req dto.Request, channelType int) error {
	if !m.NeedsTokens() {
		return nil
	}
	var limit *uint
	switch r := req.(type) {
	case *dto.GeneralOpenAIRequest:
		if relayconstant.Path2RelayMode(c.Request.URL.Path) == relayconstant.RelayModeModerations {
			return nil
		}
		limit = r.MaxTokens
		if r.MaxCompletionTokens != nil {
			if limit != nil && *limit != *r.MaxCompletionTokens {
				return errors.New("max_tokens and max_completion_tokens must match under a TPM output limit")
			}
			limit = r.MaxCompletionTokens
		}
	case *dto.OpenAIResponsesRequest:
		limit = r.MaxOutputTokens
	case *dto.ClaudeRequest:
		limit = r.MaxTokens
	case *dto.GeminiChatRequest:
		limit = r.GenerationConfig.MaxOutputTokens
	default:
		return nil
	}
	// Some converters omit zero or use it to request their own default.
	// Require a positive cap even if a retry changes the target protocol.
	if limit == nil || *limit == 0 {
		return errors.New(unsupportedOutputLimit)
	}
	switch channelType {
	case constant.ChannelTypeAws:
		// The public name can map to Nova after channel selection. Its
		// converter reads only max_tokens and raw Chat bodies bypass it.
		if chat, ok := req.(*dto.GeneralOpenAIRequest); ok {
			settings, _ := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
			if chat.MaxTokens == nil || settings.PassThroughBodyEnabled || model_setting.GetGlobalSettings().PassThroughRequestEnabled {
				return errors.New("This AWS Chat route cannot enforce a TPM output limit. Use max_tokens with request conversion enabled.")
			}
		}
	case constant.ChannelTypeCodex, constant.ChannelTypeCoze, constant.ChannelTypeDify,
		constant.ChannelTypeTencent, constant.ChannelTypeZhipu:
		// These generation adaptors remove or do not map the output cap.
		return errors.New(unsupportedOutputLimit)
	case constant.ChannelTypeBaidu:
		if *limit < 2 { // The legacy Baidu converter rounds one up to two.
			return errors.New(unsupportedOutputLimit)
		}
	}
	return nil
}

// Requests without a per-generation cap must not start billable work
// against a token reservation that the protocol cannot enforce.
func (m ModelLimits) AdmitUncappedGeneration(c *gin.Context) bool {
	if m.NeedsTokens() {
		abortWithOpenAiMessage(c, http.StatusBadRequest, unsupportedOutputLimit)
		return false
	}
	return m.Admit(c, nil, 0, 0)
}

// A retry can forward the original JSON even when the first channel converts it.
// Go matches fields case-insensitively and accepts duplicates. Providers may
// read a different value, so reject ambiguous cap and multiplicity fields.
func validateGenerationFields(obj gjson.Result, fields ...string) error {
	seen := make(map[string]bool)
	var err error
	obj.ForEach(func(key, _ gjson.Result) bool {
		name := key.String()
		for _, field := range fields {
			if !strings.EqualFold(name, field) {
				continue
			}
			if name != field || seen[field] {
				err = fmt.Errorf("ambiguous %s field under TPM output limit", field)
				return false
			}
			seen[field] = true
			break
		}
		return true
	})
	return err
}

// ApplyDefaultOutputLimit keeps the validated DTO and replayable request in
// sync before token counting. Retries can switch between conversion and raw
// forwarding, so both must use the same per-candidate limit.
func (m ModelLimits) ApplyDefaultOutputLimit(c *gin.Context, req dto.Request) error {
	if !m.NeedsTokens() {
		return nil
	}
	var field **uint
	var fields []string
	var path string
	limit := m.output
	switch r := req.(type) {
	case *dto.GeneralOpenAIRequest:
		if relayconstant.Path2RelayMode(c.Request.URL.Path) == relayconstant.RelayModeModerations {
			return nil
		}
		fields = []string{"max_tokens", "max_completion_tokens", "n", "prompt", "best_of"}
		field, path = &r.MaxTokens, "max_tokens"
		if dto.IsOpenAIReasoningOModel(r.Model) || dto.IsOpenAIGPT5Model(r.Model) {
			field, path = &r.MaxCompletionTokens, "max_completion_tokens"
		}
	case *dto.OpenAIResponsesRequest:
		fields = []string{"max_output_tokens"}
		field, path = &r.MaxOutputTokens, "max_output_tokens"
	case *dto.ClaudeRequest:
		fields = []string{"max_tokens", "max_tokens_to_sample"}
		if r.MaxTokens == nil && r.MaxTokensToSample != nil {
			// Otherwise the Messages adaptor inserts its own model default.
			limit = int64(*r.MaxTokensToSample)
		}
		field, path = &r.MaxTokens, "max_tokens"
	case *dto.GeminiChatRequest:
		if len(r.Requests) != 0 {
			// The token estimator only understands top-level Contents.
			return fmt.Errorf("Gemini batch generation is unsupported under a token limit")
		}
		fields = []string{"generationConfig"}
		field, path = &r.GenerationConfig.MaxOutputTokens, "generationConfig.maxOutputTokens"
	case *dto.EmbeddingRequest, *dto.GeminiEmbeddingRequest, *dto.GeminiBatchEmbeddingRequest, *dto.RerankRequest, *dto.AlphaSearchRequest:
		return nil
	default:
		return errors.New(unsupportedOutputLimit)
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return err
	}
	raw, err := storage.Bytes()
	if err != nil {
		return err
	}
	root := gjson.ParseBytes(raw)
	if err := validateGenerationFields(root, fields...); err != nil {
		return err
	}
	switch r := req.(type) {
	case *dto.GeneralOpenAIRequest:
		if relayconstant.Path2RelayMode(c.Request.URL.Path) == relayconstant.RelayModeCompletions {
			// best_of is only present on the raw wire, not in the converted DTO.
			if value := root.Get("best_of"); value.Exists() && value.Type != gjson.Null {
				best, err := strconv.Atoi(value.Raw)
				if err != nil || best < 1 {
					return errors.New("invalid best_of under TPM output limit")
				}
				c.Set("relay.rate.best_of", best)
			}
		}
		if r.MaxTokens != nil || r.MaxCompletionTokens != nil {
			return nil
		}
	case *dto.GeminiChatRequest:
		if err := validateGenerationFields(root.Get("generationConfig"), "maxOutputTokens", "candidateCount"); err != nil {
			return err
		}
	}
	if *field != nil {
		return nil
	}
	patched, err := sjson.SetBytes(raw, path, limit)
	if err != nil {
		return err
	}
	replacement, err := common.CreateBodyStorage(patched)
	if err != nil {
		return err
	}
	*field = common.GetPointer(uint(limit))
	_ = storage.Close()
	c.Set(common.KeyBodyStorage, replacement)
	c.Set(common.KeyRequestBody, nil)
	c.Request.Body = io.NopCloser(replacement)
	c.Request.ContentLength = int64(len(patched))
	return nil
}

// AdmitCountOnly checks request limits without reserving tokens for a
// local utility call that will never run inference.
func (m ModelLimits) AdmitCountOnly(c *gin.Context) bool {
	var limits ModelLimits
	for _, rule := range m.rules {
		if rule.Metric == ratelimit.Requests {
			limits.rules = append(limits.rules, rule)
		}
	}
	return limits.Admit(c, nil, 0, 0)
}

func (m ModelLimits) Admit(c *gin.Context, req dto.Request, input, output int) bool {
	if len(m.rules) == 0 {
		return true
	}
	var tokens int64
	if m.NeedsTokens() {
		candidates, prompts := 1, 1
		switch r := req.(type) {
		case *dto.GeneralOpenAIRequest:
			if r.N != nil {
				candidates = *r.N
			}
			if relayconstant.Path2RelayMode(c.Request.URL.Path) == relayconstant.RelayModeCompletions {
				if candidates > 0 {
					candidates = max(candidates, c.GetInt("relay.rate.best_of"))
				}
				// A flat array of token IDs represents a single prompt.
				if list, ok := r.Prompt.([]any); ok && len(list) > 0 {
					switch list[0].(type) {
					case string, []any:
						prompts = len(list)
					}
				}
			}
		case *dto.GeminiChatRequest:
			if r.GenerationConfig.CandidateCount != nil {
				candidates = *r.GenerationConfig.CandidateCount
			}
		case *dto.ClaudeRequest:
			if r.MaxTokensToSample != nil && *r.MaxTokensToSample > uint(output) {
				output = int(*r.MaxTokensToSample)
			}
		}
		budget := int64(output)
		if output == 0 {
			budget = m.output
		}
		switch r := req.(type) {
		case *dto.GeneralOpenAIRequest:
			if relayconstant.Path2RelayMode(c.Request.URL.Path) == relayconstant.RelayModeModerations {
				budget = 0
				// ParseInput already counted plain strings. Include structured
				// moderation text in TPM without changing billing or the payload.
				parts, _ := r.Input.([]any)
				var texts []string
				for _, part := range parts {
					item, _ := part.(map[string]any)
					if text, ok := item["text"].(string); ok {
						texts = append(texts, text)
					}
				}
				if len(texts) > 0 {
					input += service.CountTextToken(strings.Join(texts, "\n"), common.GetContextKeyString(c, constant.ContextKeyOriginalModel))
				}
			}
		case *dto.EmbeddingRequest, *dto.GeminiEmbeddingRequest, *dto.GeminiBatchEmbeddingRequest, *dto.RerankRequest, *dto.AlphaSearchRequest:
			budget = 0
		}
		if input < 0 || int64(input) > ratelimit.MaxCount || budget < 0 || candidates < 1 ||
			budget > (ratelimit.MaxCount-int64(input))/int64(candidates)/int64(prompts) {
			abortRuleRequest(c, http.StatusBadRequest, "invalid token reservation", nil)
			return false
		}
		tokens = int64(input) + budget*int64(candidates)*int64(prompts)
	}
	engine := localLimits
	if common.RedisEnabled {
		if common.RDB == nil {
			return RateLimitResult(c, nil, fmt.Errorf("rate limit Redis client unavailable"))
		}
		engine = ratelimit.NewEngine(common.RDB)
	}
	lease, deny, err := engine.Reserve(c.Request.Context(), m.rules, tokens)
	if !RateLimitResult(c, deny, err) {
		return false
	}
	c.Set(service.RateLeaseKey, lease)
	return true
}

// A policy lookup may fail before the relay has a parsed request or a
// RelayInfo. The route already identifies both Messages endpoints.
func abortRuleRequest(c *gin.Context, status int, message string, details []string) {
	switch c.Request.URL.Path {
	case "/v1/messages", "/v1/messages/count_tokens":
		kind := "api_error"
		switch status {
		case http.StatusTooManyRequests:
			kind = "rate_limit_error"
		case http.StatusBadRequest:
			kind = "invalid_request_error"
		}
		c.AbortWithStatusJSON(status, gin.H{"type": "error", "error": gin.H{"type": kind, "message": message}})
	default:
		if status == http.StatusTooManyRequests {
			c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"type": "rate_limit_error", "code": "rate_limit_exceeded", "message": message, "limits": details}})
			return
		}
		abortWithOpenAiMessage(c, status, message)
	}
}

func RateLimitResult(c *gin.Context, deny *ratelimit.Denial, err error) bool {
	if err != nil {
		logger.LogWarn(c, "rate limit check failed: "+err.Error())
		abortRuleRequest(c, http.StatusServiceUnavailable, "rate_limit_check_failed", nil)
		return false
	}
	if deny == nil {
		return true
	}
	message, details := RecordLimitDenial(c, deny)
	abortRuleRequest(c, http.StatusTooManyRequests, message, details)
	return false
}

// RecordLimitDenial leaves the response body to the protocol presenter.
func RecordLimitDenial(c *gin.Context, deny *ratelimit.Denial) (string, []string) {
	details := make([]string, 0, len(deny.Rules))
	for _, r := range deny.Rules {
		scope := "user"
		if r.Subject.ID == 0 {
			scope = "model"
		} else if r.Resource.ID != "" {
			scope = "user_model"
		}
		metric := "RPM"
		if r.Metric == ratelimit.Tokens {
			metric = "TPM"
		}
		details = append(details, fmt.Sprintf("%s/%s #%d", scope, metric, r.ID))
	}
	message := "Rate limit exceeded: " + strings.Join(details, ", ")
	perfmetrics.RecordRateLimitReject()
	SetRequestErrorCode(c, "rate_limit_exceeded")
	logger.LogWarn(c, fmt.Sprintf("%s actor=%d model=%q retry_after=%d", message, common.GetContextKeyInt(c, constant.ContextKeyActorUserId), c.GetString("original_model"), deny.RetryAfter))
	c.Header("Retry-After", strconv.FormatInt(deny.RetryAfter, 10))
	return message, details
}
