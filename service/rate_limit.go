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
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/ratelimit"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

const RateLimitOption = "ModelRateLimitPolicy"
const policyKey = "rateLimit:{rules}:policy:v1"

type RateLimitPolicy struct {
	raw          string
	Rules        *ratelimit.RuleSet
	OutputBudget int64
	HasModelRPM  bool
}

var cachedPolicy atomic.Pointer[RateLimitPolicy]

// The entire policy is one ordinary system option. Reject unknown selectors
// rather than silently widening a rule (e.g. group + model to model only).
func ParseRateLimitPolicy(raw string) (*RateLimitPolicy, error) {
	var cfg struct {
		Mode         string            `json:"mode"`
		OutputBudget int64             `json:"output_budget"`
		Rules        []json.RawMessage `json:"rules"`
	}
	if len(raw) > 60000 || common.UnmarshalJsonStr(raw, &cfg) != nil || cfg.Rules == nil ||
		(cfg.Mode != "rules" && cfg.Mode != "legacy") || cfg.OutputBudget < 0 || cfg.OutputBudget > ratelimit.MaxOutputTokens {
		return nil, errors.New("invalid model rate limit policy")
	}
	hasModelRPM := false
	rules := make([]ratelimit.Rule, 0, len(cfg.Rules))
	for i, data := range cfg.Rules {
		var row map[string]json.RawMessage
		if err := common.Unmarshal(data, &row); err != nil {
			return nil, err
		}
		for key, value := range row {
			if string(value) == "null" {
				return nil, fmt.Errorf("null rate limit field %q", key)
			}
			switch key {
			case "id", "user_id", "model", "metric", "window_seconds", "limit", "enabled":
			default:
				return nil, fmt.Errorf("unsupported rate limit field %q", key)
			}
		}
		var input struct {
			ID      int              `json:"id"`
			UserID  int              `json:"user_id"`
			Model   string           `json:"model"`
			Metric  ratelimit.Metric `json:"metric"`
			Window  int64            `json:"window_seconds"`
			Limit   int64            `json:"limit"`
			Enabled *bool            `json:"enabled"`
		}
		if common.Unmarshal(data, &input) != nil || input.Enabled == nil || input.Window < 1 || input.Window > 86400 ||
			input.ID > 9007199254740991 || input.UserID > 9007199254740991 || input.Limit > ratelimit.MaxCount ||
			len(input.Model) > 255 || strings.TrimSpace(input.Model) != input.Model {
			return nil, fmt.Errorf("invalid rate limit at row %d", i+1)
		}
		if input.Metric == ratelimit.Tokens && cfg.OutputBudget == 0 {
			return nil, errors.New("TPM requires a default output budget")
		}
		rule := ratelimit.Rule{ID: input.ID, Metric: input.Metric, Window: time.Duration(input.Window) * time.Second, Limit: input.Limit, Enabled: *input.Enabled}
		if input.UserID != 0 {
			rule.Subject = ratelimit.Subject{Type: ratelimit.User, ID: input.UserID}
		}
		if input.Model != "" {
			rule.Resource = ratelimit.Resource{Type: ratelimit.Model, ID: input.Model}
			if rule.Enabled && rule.Metric == ratelimit.Requests {
				hasModelRPM = true
			}
		}
		rules = append(rules, rule)
	}
	set, err := ratelimit.NewRuleSet(rules)
	if err != nil {
		return nil, err
	}
	if cfg.Mode == "legacy" {
		set = nil
	}
	return &RateLimitPolicy{raw: raw, Rules: set, OutputBudget: cfg.OutputBudget, HasModelRPM: set != nil && hasModelRPM}, nil
}

// Fence concurrent saves before committing the durable option. Until the
// save is published, no node should enforce a possibly stale policy.
const publishingPrefix = "publishing:"

var beginPolicySave = redis.NewScript(`
local old = redis.call('GET', KEYS[1]) or ''
if string.sub(old, 1, #ARGV[1]) == ARGV[1] then
  return redis.error_reply('rate limit policy update in progress')
end
redis.call('SET', KEYS[1], ARGV[2], 'EX', ARGV[3])
return old
`)

var finishPolicySave = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
if ARGV[2] == '' then
  redis.call('DEL', KEYS[1])
else
  redis.call('SET', KEYS[1], ARGV[2], 'EX', ARGV[3])
end
return 1
`)

// Extend the fence only while the same writer still owns it. A disconnected
// administrator does not cancel the in-progress option transaction.
func renewPolicySave(ctx context.Context, client *redis.Client, marker string, ttl int) (bool, error) {
	attempt, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ok, err := finishPolicySave.Run(attempt, client, []string{policyKey}, marker, marker, ttl).Int()
	return ok == 1, err
}

func SaveRateLimitPolicy(ctx context.Context, raw string) error {
	policy, err := ParseRateLimitPolicy(raw)
	if err != nil {
		return err
	}
	// Enforce the editor's schema on writes only. Older stored policies must
	// remain enforceable even if the editor cannot safely rewrite them.
	var fields map[string]json.RawMessage
	if err := common.UnmarshalJsonStr(raw, &fields); err != nil {
		return err
	}
	for key, value := range fields {
		switch key {
		case "mode", "rules", "output_budget":
			if string(value) == "null" {
				return fmt.Errorf("null rate limit policy field %q", key)
			}
		default:
			return fmt.Errorf("unsupported rate limit policy field %q", key)
		}
	}

	var previous, marker string
	ttl := max(60, common.SyncFrequency) * 3
	client := common.RDB
	if common.RedisEnabled {
		if client == nil {
			return errors.New("rate limit Redis client unavailable")
		}
		marker = publishingPrefix + uuid.NewString()
		previous, err = beginPolicySave.Run(ctx, client, []string{policyKey}, publishingPrefix, marker, ttl).Text()
		if err != nil {
			return fmt.Errorf("cannot start rate limit policy update: %w", err)
		}
		keepAlive, stop := context.WithCancel(context.WithoutCancel(ctx))
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(time.Duration(ttl/3) * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-keepAlive.Done():
					return
				case <-ticker.C:
					owned, err := renewPolicySave(keepAlive, client, marker, ttl)
					if err != nil {
						if keepAlive.Err() == nil {
							common.SysError("rate limit policy renewal failed: " + err.Error())
						}
						continue
					}
					if !owned {
						return
					}
				}
			}
		}()
		defer func() {
			stop()
			<-done
		}()
	}
	saveErr := model.UpdateOptionsBulk(map[string]string{RateLimitOption: raw})
	if saveErr == nil {
		cachedPolicy.Store(policy)
	}
	if marker == "" {
		return saveErr
	}
	// Finish even if the administrator disconnected during the database write.
	publishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if saveErr != nil {
		raw = previous
	}
	ok, err := finishPolicySave.Run(publishCtx, client, []string{policyKey}, marker, raw, ttl).Int()
	if err != nil || ok != 1 {
		if saveErr != nil {
			return fmt.Errorf("Redis policy restoration unconfirmed after save failure: %w", saveErr)
		}
		return errors.New("policy saved, Redis publication unconfirmed, check node synchronization")
	}
	return saveErr
}

// RateLimitPolicyValue is also used by the settings endpoint so that an
// administrator previews the same published version used for admission.
func RateLimitPolicyValue(ctx context.Context) (string, error) {
	if common.RedisEnabled {
		if common.RDB == nil {
			return "", errors.New("rate limit Redis client unavailable")
		}
		// Only a confirmed cache miss permits reading synchronized options.
		// On a read failure even an empty local policy may be stale.
		published, err := common.RDB.Get(ctx, policyKey).Result()
		if err == nil && strings.HasPrefix(published, publishingPrefix) {
			return "", errors.New("rate limit policy update in progress")
		}
		if !errors.Is(err, redis.Nil) {
			return published, err
		}
	}
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[RateLimitOption], nil
}

func CurrentRateLimits(ctx context.Context) (*RateLimitPolicy, error) {
	raw, err := RateLimitPolicyValue(ctx)
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, nil
	}
	if p := cachedPolicy.Load(); p != nil && p.raw == raw {
		return p, nil
	}
	policy, err := ParseRateLimitPolicy(raw)
	if err != nil {
		return nil, err
	}
	cachedPolicy.Store(policy)
	return policy, nil
}

const RateLeaseKey = "relay.rate.lease"

type rateLeaseContextKey struct{}

func MarkRateLimitSent(c *gin.Context) {
	if lease := RateLease(c); lease != nil {
		lease.Sent()
	}
}

func RateLease(c *gin.Context) *ratelimit.Lease {
	if c == nil {
		return nil
	}
	value, _ := c.Get(RateLeaseKey)
	l, _ := value.(*ratelimit.Lease)
	return l
}

// Keep billing's attempted marker separate from evidence that an HTTP
// request actually left the gateway (a dial failure is not a send).
func TraceRateLimitSend(c *gin.Context, req *http.Request) *http.Request {
	l := RateLease(c)
	if l == nil {
		return req
	}
	trace := &httptrace.ClientTrace{WroteHeaders: l.Sent}
	ctx := context.WithValue(req.Context(), rateLeaseContextKey{}, l)
	return req.WithContext(httptrace.WithClientTrace(ctx, trace))
}

// DoRelayAttachmentUpload tracks a provider upload even if conversion fails
// before the main request. A dial failure alone does not commit the RPM slot.
func DoRelayAttachmentUpload(c *gin.Context, req *http.Request) (*http.Response, error) {
	MarkUpstreamAttempted(c)
	lease := RateLease(c)
	if lease != nil {
		trace := &httptrace.ClientTrace{WroteHeaders: lease.AttachmentSent}
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	}
	resp, err := GetHttpClient().Do(req)
	if resp != nil && lease != nil {
		lease.AttachmentSent()
	}
	return resp, err
}

// Gorilla writes the upgrade request with http.Request.Write. A successful
// write is dispatch evidence even when the peer closes without responding.
func DialRateLimitedWebsocket(c *gin.Context, dialer *websocket.Dialer, url string, header http.Header) (*websocket.Conn, *http.Response, error) {
	lease := RateLease(c)
	if lease == nil {
		return dialer.Dial(url, header)
	}
	trace := &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		if info.Err == nil {
			lease.Sent()
		}
	}}
	conn, resp, err := dialer.DialContext(httptrace.WithClientTrace(c.Request.Context(), trace), url, header)
	if resp != nil || err == nil {
		lease.Sent()
	}
	return conn, resp, err
}

// Failed HTTP attempts can still carry authoritative usage. A partial
// snapshot can increase usage but cannot refund the unused output budget.
func observeFailedResponse(ctx context.Context, resp *http.Response, body []byte) {
	if resp.Request == nil {
		return
	}
	l, _ := resp.Request.Context().Value(rateLeaseContextKey{}).(*ratelimit.Lease)
	if l == nil {
		return
	}
	u := gjson.GetBytes(body, "usage")
	if !u.IsObject() {
		return
	}
	var usage struct {
		Prompt     *int64 `json:"prompt_tokens"`
		Completion *int64 `json:"completion_tokens"`
		Input      *int64 `json:"input_tokens"`
		Output     *int64 `json:"output_tokens"`
		Total      *int64 `json:"total_tokens"`
	}
	if common.UnmarshalJsonStr(u.Raw, &usage) != nil {
		return
	}
	input, output := usage.Prompt, usage.Completion
	if input == nil {
		input = usage.Input
	}
	if output == nil {
		output = usage.Output
	}
	var count int64
	for _, n := range []*int64{input, output} {
		if n != nil {
			if *n < 0 || *n > ratelimit.MaxCount {
				return
			}
			count += *n
		}
	}
	complete := input != nil && output != nil
	if usage.Total != nil {
		if *usage.Total < count {
			return
		}
		count, complete = *usage.Total, true
	}
	if err := l.Observe(count, complete); err != nil {
		logger.LogWarn(ctx, "failed response rate limit correction failed: "+err.Error())
	}
}

func ObserveRateUsage(c *gin.Context, usage *dto.Usage, final bool) {
	if usage == nil {
		return
	}
	l := RateLease(c)
	if l == nil {
		return
	}
	if common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens) || c.GetBool("relay.rate.estimated") ||
		(usage.BillingUsage != nil && usage.BillingUsage.Estimated) {
		final = false
	}
	input, output := int64(usage.PromptTokens), int64(usage.CompletionTokens)
	if input == 0 {
		input = int64(usage.InputTokens)
	}
	if output == 0 {
		output = int64(usage.OutputTokens)
	}
	if input < 0 || output < 0 || usage.TotalTokens < 0 {
		return
	}
	// Anthropic reports uncached prompt, cache reads and cache writes separately.
	// OpenAI already includes cache hits in prompt_tokens. InputTokens may
	// also be an inclusive normalized total, never add caches to it twice.
	if usage.UsageSemantic == dto.BillingUsageSemanticAnthropic || usage.UsageSource == dto.BillingUsageSourceClaudeMessages {
		read, written := usage.PromptTokensDetails.CachedTokens, usage.PromptTokensDetails.CachedCreationTokens
		short, long := usage.ClaudeCacheCreation5mTokens, usage.ClaudeCacheCreation1hTokens
		if min(usage.PromptTokens, read, written, short, long) < 0 {
			return
		}
		cache := min(int64(written), ratelimit.MaxCount)
		if cache == 0 {
			cache = min(int64(short), ratelimit.MaxCount) + min(int64(long), ratelimit.MaxCount)
		}
		inclusive := min(int64(usage.PromptTokens), ratelimit.MaxCount) + min(int64(read), ratelimit.MaxCount) + cache
		input = max(input, int64(usage.InputTokens), inclusive)
	}
	// An empty normalized DTO cannot distinguish missing usage from zero.
	// Only a reported total or both components can justify a refund.
	tokens := min(input, ratelimit.MaxCount) + min(output, ratelimit.MaxCount)
	if (input == 0 || output == 0) && usage.TotalTokens == 0 {
		final = false
	}
	tokens = max(tokens, int64(usage.TotalTokens))
	if err := l.Observe(tokens, final); err != nil {
		logger.LogWarn(c, "rate limit usage correction failed: "+err.Error())
	}
}

// Observe only upstream usage frames, independent of client include_usage.
// Protocol aliases describe the same tokens and must never be added twice.
func ObserveStreamRateUsage(c *gin.Context, data string) {
	if !strings.Contains(data, "usage") || RateLease(c) == nil {
		return
	}
	root := gjson.Parse(data)
	usage := root.Get("usage")
	if !usage.Exists() {
		usage = root.Get("response.usage")
	}
	if !usage.Exists() {
		usage = root.Get("message.usage")
	}
	if usage.Exists() {
		event := root.Get("type").String()
		if event == "message_start" || event == "message_delta" {
			var update dto.ClaudeUsage
			if common.UnmarshalJsonStr(usage.Raw, &update) != nil {
				return
			}
			var previous *dto.ClaudeUsage
			if event == "message_delta" {
				value, _ := c.Get("relay.rate.claude")
				previous, _ = value.(*dto.ClaudeUsage)
			}
			merged := dto.MergeClaudeUsageNonZero(previous, &update)
			c.Set("relay.rate.claude", merged)
			u := dto.Usage{
				UsageSemantic: dto.BillingUsageSemanticAnthropic,
				PromptTokens:  merged.InputTokens, CompletionTokens: merged.OutputTokens,
				ClaudeCacheCreation5mTokens: merged.ClaudeCacheCreation5mTokens,
				ClaudeCacheCreation1hTokens: merged.ClaudeCacheCreation1hTokens,
			}
			u.PromptTokensDetails.CachedTokens = merged.CacheReadInputTokens
			u.PromptTokensDetails.CachedCreationTokens = merged.CacheCreationInputTokens
			ObserveRateUsage(c, &u, false)
			return
		}
		var u dto.Usage
		if common.UnmarshalJsonStr(usage.Raw, &u) != nil {
			return
		}
		ObserveRateUsage(c, &u, false)
		return
	}
	if meta := root.Get("usageMetadata"); meta.Exists() {
		ObserveRateUsage(c, &dto.Usage{TotalTokens: int(meta.Get("totalTokenCount").Int())}, false)
	}
}
