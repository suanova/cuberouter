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
package helper

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/tidwall/gjson"
)

var errUnboundedCustomTool = errors.New("priced custom tools have no enforceable call limit")

// ApplyPrepaidBudget freezes a per-candidate upstream limit and prices the
// aggregate output. Unpriced/free groups do not rewrite the client's request.
func ApplyPrepaidBudget(info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta) error {
	price := &info.PriceData
	group := price.GroupRatioInfo.GroupRatio
	snap := info.TieredBillingSnapshot
	freeBase := snap == nil && ((price.UsePrice && price.ModelPrice == 0) || (!price.UsePrice && price.ModelRatio == 0))
	if group == 0 {
		return nil
	}
	if info.Prepaid != nil {
		return nil
	}
	metered := !price.UsePrice && !freeBase
	if metered && (info.RelayMode == relayconstant.RelayModeAudioTranscription || info.RelayMode == relayconstant.RelayModeAudioTranslation || info.RelayMode == relayconstant.RelayModeAudioSpeech || info.RelayFormat == types.RelayFormatOpenAIRealtime || info.RelayFormat == types.RelayFormatOpenAIImage) {
		return errors.New("this metered media request has no enforceable prepaid output limit")
	}
	if metered && len(meta.Files) > 0 {
		return errors.New("metered media inputs require a bounded price")
	}
	budget := &relaycommon.PrepaidBudget{Candidates: 1, PromptTokens: max(promptTokens, common.PreConsumedQuota, len(meta.CombineText))}
	var output **uint
	var candidates *int
	var toolPrice float64
	model := info.GetBillingModelName()
	switch request := info.Request.(type) {
	case *dto.GeneralOpenAIRequest:
		if info.RelayMode == relayconstant.RelayModeChatCompletions || info.RelayMode == relayconstant.RelayModeCompletions {
			if metered && request.MaxTokens != nil && request.MaxCompletionTokens != nil {
				return errors.New("conflicting output token limits")
			}
			output = &request.MaxTokens
			if request.MaxCompletionTokens != nil {
				output = &request.MaxCompletionTokens
			}
			candidates = request.N
			if _, batch := request.Prompt.([]any); batch && metered {
				return errors.New("batch completions need a bounded prepaid price")
			}
			if metered && (len(request.Audio) > 0 || len(request.SearchParameters) > 0) {
				return errors.New("unbounded audio or search request")
			}
			for _, tool := range request.Tools {
				if info.IsPricedCustomTool(tool.Function.Name) {
					return errUnboundedCustomTool
				}
			}
			if !freeBase && !strings.HasSuffix(model, "search-preview") && request.WebSearchOptions != nil {
				return errors.New("web search requires a priced search model or a bounded Responses tool")
			}
		}
	case *dto.ClaudeRequest:
		if metered && request.MaxTokensToSample != nil {
			return errors.New("prepaid messages require max_tokens instead of max_tokens_to_sample")
		}
		output = &request.MaxTokens
		if request.Tools != nil {
			raw, err := common.Marshal(request.Tools)
			if err != nil {
				return err
			}
			var tools []struct {
				Type    string
				Name    string
				MaxUses *int `json:"max_uses"`
			}
			if err := common.Unmarshal(raw, &tools); err != nil {
				return err
			}
			for _, tool := range tools {
				if info.IsPricedCustomTool(tool.Name) {
					return errUnboundedCustomTool
				}
				if !strings.HasPrefix(tool.Type, "web_search") {
					continue
				}
				if tool.MaxUses == nil || *tool.MaxUses <= 0 || *tool.MaxUses > maxTokensLimit-budget.ToolCalls {
					return errors.New("prepaid web search requires a positive bounded max_uses")
				}
				budget.ToolCalls += *tool.MaxUses
			}
			toolPrice = float64(budget.ToolCalls) * operation_setting.GetToolPriceForModel(dto.BuildInToolWebSearch, model)
		}
	case *dto.OpenAIResponsesRequest:
		if metered && (request.PreviousResponseID != "" || len(request.Conversation) > 0 || len(request.Prompt) > 0) {
			return errors.New("stored response context has no local prepaid input bound")
		}
		output = &request.MaxOutputTokens
		var highest float64
		for _, tool := range request.GetToolsMap() {
			name, _ := tool["type"].(string)
			if customName, _ := tool["name"].(string); info.IsPricedCustomTool(customName) {
				return errUnboundedCustomTool
			}
			if name == "function" || name == "custom" {
				continue
			}
			rate := operation_setting.GetToolPriceForModel(name, model)
			if rate > 0 {
				highest = max(highest, rate)
			}
		}
		if highest > 0 {
			if request.MaxToolCalls == nil || *request.MaxToolCalls == 0 || *request.MaxToolCalls > maxTokensLimit {
				return errors.New("paid built-in tools require a bounded max_tool_calls")
			}
			budget.ToolCalls = int(*request.MaxToolCalls)
			toolPrice = highest * float64(budget.ToolCalls)
		}
	case *dto.GeminiChatRequest:
		if (len(request.Requests) > 0 || request.CachedContent != "") && metered {
			return errors.New("batch generation needs a bounded prepaid price")
		}
		output = &request.GenerationConfig.MaxOutputTokens
		candidates = request.GenerationConfig.CandidateCount
		for _, tool := range request.GetTools() {
			if tool.GoogleSearch != nil || tool.GoogleSearchRetrieval != nil {
				toolPrice = operation_setting.GetToolPriceForModel(dto.BuildInToolGoogleSearch, model)
			}
		}
	case *dto.AlphaSearchRequest:
		toolPrice = operation_setting.GetToolPriceForModel(dto.BuildInToolWebSearchPreview, model)
	}
	// The settlement fallback charges one preview call independently from
	// calls recorded on the response (including the Alpha Search endpoint).
	if info.RelayMode != relayconstant.RelayModeResponses && strings.HasSuffix(model, "search-preview") {
		toolPrice += operation_setting.GetToolPriceForModel(dto.BuildInToolWebSearchPreview, model)
	}
	if freeBase && toolPrice == 0 {
		return nil
	}
	if output != nil && metered {
		if candidates != nil {
			budget.Candidates = *candidates
		}
		if budget.Candidates <= 0 || budget.Candidates > maxTokensLimit {
			return errors.New("invalid candidate count")
		}
		if *output == nil {
			limit := defaultPreConsumeMaxTokens
			if raw, ok := os.LookupEnv("PREPAID_DEFAULT_MAX_OUTPUT_TOKENS"); ok {
				parsed, err := strconv.Atoi(raw)
				if err != nil || parsed <= 0 || parsed > maxTokensLimit {
					return errors.New("invalid PREPAID_DEFAULT_MAX_OUTPUT_TOKENS")
				}
				limit = parsed
			}
			*output = common.GetPointer(uint(limit))
		}
		if **output == 0 || **output > uint(maxTokensLimit/budget.Candidates) {
			return errors.New("invalid aggregate output token limit")
		}
		budget.MaxTokens = int(**output)
	}
	total := budget.MaxTokens * budget.Candidates
	if price.UsePrice {
		budget.QuotaBeforeGroup = price.ApplyOtherRatiosToFloat(price.ModelPrice * common.QuotaPerUnit)
	} else {
		if total == 0 {
			total = meta.MaxTokens
		}
		base, err := prepaidTokenQuota(info, budget.PromptTokens, total)
		if err != nil {
			return err
		}
		budget.QuotaBeforeGroup = base
		if price.PreConsumeDetail != nil {
			price.PreConsumeDetail.EstimatedPromptTokens = promptTokens
			price.PreConsumeDetail.PreConsumedTokens = budget.PromptTokens + total
		}
	}
	budget.ToolPrice = toolPrice
	budget.QuotaBeforeGroup += toolPrice / 1000 * common.QuotaPerUnit
	quota, err := common.QuotaFromFloatStrict(math.Ceil(budget.QuotaBeforeGroup * group))
	if err != nil {
		return fmt.Errorf("invalid prepaid cost: %w", err)
	}
	price.QuotaToPreConsume = max(1, quota)
	if price.PreConsumeDetail != nil {
		price.PreConsumeDetail.Quota = price.QuotaToPreConsume
	}
	price.FreeModel = false
	info.Prepaid = budget
	return nil
}

// prepaidTokenQuota shares one pre-group calculation between admission and
// final serialized-body checks. Settlement still evaluates actual usage.
func prepaidTokenQuota(info *relaycommon.RelayInfo, prompt, output int) (float64, error) {
	price := &info.PriceData
	snap := info.TieredBillingSnapshot
	if snap == nil {
		inputRatio := max(1, price.CacheRatio, price.CacheCreationRatio, price.CacheCreation1hRatio)
		return (float64(prompt)*inputRatio + float64(output)*price.CompletionRatio) * price.ModelRatio, nil
	}
	raw, err := billingexpr.PrepaidUpperBound(snap.ExprString, prompt, output)
	if err != nil {
		return 0, err
	}
	snap.EstimatedPromptTokens = prompt
	snap.EstimatedCompletionTokens = output
	// The maximum may span several possible tiers, not one actual tier.
	snap.EstimatedTier = ""
	snap.EstimatedQuotaBeforeGroup = raw / 1_000_000 * snap.QuotaPerUnit
	snap.GroupRatio = price.GroupRatioInfo.GroupRatio
	snap.EstimatedQuotaAfterGroup, err = billingexpr.QuotaRoundStrict(snap.EstimatedQuotaBeforeGroup * snap.GroupRatio)
	return snap.EstimatedQuotaBeforeGroup, err
}

// Providers can disagree about key casing and whether the first or last
// duplicate wins. Inspect the original keys before accepting decoded limits.
func unambiguousPrepaidFields(object gjson.Result, nested bool) bool {
	if !object.IsObject() {
		return false
	}
	seen := map[string]bool{}
	valid := true
	object.ForEach(func(key, value gjson.Result) bool {
		name := strings.ToLower(strings.ReplaceAll(key.String(), "_", ""))
		if seen[name] {
			valid = false
			return false
		}
		seen[name] = true
		switch name {
		case "generationconfig":
			valid = !nested && key.String() == "generationConfig" && unambiguousPrepaidFields(value, true)
		case "tools":
			if nested || key.String() != "tools" || !value.IsArray() {
				valid = false
				return false
			}
			value.ForEach(func(_, tool gjson.Result) bool {
				valid = unambiguousPrepaidFields(tool, true)
				return valid
			})
		case "maxoutputtokens", "candidatecount", "googlesearch", "googlesearchretrieval", "maxtokens", "maxcompletiontokens", "maxtoolcalls", "maxuses", "n", "type":
			switch key.String() {
			case "max_output_tokens", "maxOutputTokens", "candidateCount", "googleSearch", "googleSearchRetrieval", "max_tokens", "max_completion_tokens", "max_tool_calls", "max_uses", "n", "type":
			default:
				valid = false
			}
		}
		return valid
	})
	return valid
}

// ValidatePrepaidBody inspects a second reader after conversion and channel
// overrides. Never consume the sender's reader or silently rewrite passthrough.
func ValidatePrepaidBody(info *relaycommon.RelayInfo, body io.Reader) *types.NewAPIError {
	budget := info.Prepaid
	if budget == nil {
		return nil
	}
	invalid := types.NewErrorWithStatusCode(errors.New("upstream output or tool limits do not match the prepaid budget"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	replay, ok := body.(common.ReplayableBody)
	if !ok {
		return invalid
	}
	reader, err := replay.NewReader()
	if err != nil {
		return invalid
	}
	defer reader.Close()
	type namedTool struct {
		Name string `json:"name"`
	}
	var wire struct {
		Functions     []namedTool                    `json:"functions"`
		MaxTokens     *int                           `json:"max_tokens"`
		MaxCompletion *int                           `json:"max_completion_tokens"`
		MaxOutput     *int                           `json:"max_output_tokens"`
		N             *int                           `json:"n"`
		BestOf        *int                           `json:"best_of"`
		Generation    dto.GeminiChatGenerationConfig `json:"generationConfig"`
		ToolCalls     *int                           `json:"max_tool_calls"`
		Tools         []struct {
			namedTool
			Function              namedTool   `json:"function"`
			Custom                namedTool   `json:"custom"`
			FunctionDeclarations  []namedTool `json:"functionDeclarations"`
			SnakeDeclarations     []namedTool `json:"function_declarations"`
			Type                  string      `json:"type"`
			MaxUses               *int        `json:"max_uses"`
			GoogleSearch          any         `json:"googleSearch"`
			GoogleSearchRetrieval any         `json:"googleSearchRetrieval"`
		} `json:"tools"`
		Parameters json.RawMessage `json:"parameters"`
		ExtraBody  json.RawMessage `json:"extra_body"`
	}
	payload, err := io.ReadAll(reader)
	if err != nil || common.Unmarshal(payload, &wire) != nil || !unambiguousPrepaidFields(gjson.ParseBytes(payload), false) || (budget.MaxTokens > 0 && (wire.BestOf != nil || len(wire.Parameters) > 0 || len(wire.ExtraBody) > 0)) {
		return invalid
	}
	if budget.MaxTokens > 0 {
		maxTokens, n := wire.MaxTokens, wire.N
		limitCount := 0
		for _, v := range []*int{wire.MaxTokens, wire.MaxOutput, wire.MaxCompletion} {
			if v != nil {
				limitCount++
			}
		}
		if wire.Generation.MaxOutputTokens != nil {
			limitCount++
		}
		if limitCount != 1 {
			return invalid
		}
		switch info.GetFinalRequestRelayFormat() {
		case types.RelayFormatGemini:
			if wire.N != nil || wire.Generation.MaxOutputTokens == nil || *wire.Generation.MaxOutputTokens > maxTokensLimit {
				return invalid
			}
			maxTokens = common.GetPointer(int(*wire.Generation.MaxOutputTokens))
			n = wire.Generation.CandidateCount
		case types.RelayFormatOpenAIResponses:
			maxTokens = wire.MaxOutput
		case types.RelayFormatOpenAI:
			if wire.MaxCompletion != nil {
				if maxTokens != nil {
					return invalid
				}
				maxTokens = wire.MaxCompletion
			}
		case types.RelayFormatClaude:
		default:
			return invalid
		}
		if (info.GetFinalRequestRelayFormat() != types.RelayFormatGemini && wire.Generation.CandidateCount != nil) || maxTokens == nil || *maxTokens != budget.MaxTokens || (n == nil && budget.Candidates != 1) || (n != nil && *n != budget.Candidates) {
			return invalid
		}
	}
	model := info.GetBillingModelName()
	var cost, maxRate float64
	for _, function := range wire.Functions {
		if info.IsPricedCustomTool(function.Name) {
			return invalid
		}
	}
	for _, tool := range wire.Tools {
		// max_tool_calls bounds built-in tools only. A priced user-defined
		// function could be emitted multiple times, including after conversion.
		if info.IsPricedCustomTool(tool.Name) || info.IsPricedCustomTool(tool.Function.Name) || info.IsPricedCustomTool(tool.Custom.Name) {
			return invalid
		}
		for _, declaration := range append(tool.FunctionDeclarations, tool.SnakeDeclarations...) {
			if info.IsPricedCustomTool(declaration.Name) {
				return invalid
			}
		}
		switch {
		case tool.GoogleSearch != nil || tool.GoogleSearchRetrieval != nil:
			cost += operation_setting.GetToolPriceForModel(dto.BuildInToolGoogleSearch, model)
		case strings.HasPrefix(tool.Type, "web_search_20"):
			if tool.MaxUses == nil || *tool.MaxUses <= 0 || *tool.MaxUses > budget.ToolCalls {
				return invalid
			}
			cost += float64(*tool.MaxUses) * operation_setting.GetToolPriceForModel(dto.BuildInToolWebSearch, model)
		case tool.Type != "" && tool.Type != "function" && tool.Type != "custom":
			maxRate = max(maxRate, operation_setting.GetToolPriceForModel(tool.Type, model))
		}
	}
	if maxRate > 0 {
		if wire.ToolCalls == nil || *wire.ToolCalls <= 0 || *wire.ToolCalls > budget.ToolCalls {
			return invalid
		}
		cost += float64(*wire.ToolCalls) * maxRate
	}
	if cost > budget.ToolPrice {
		return invalid
	}
	// A selected channel can inject a system prompt or convert the request
	// to another protocol. Use the final text JSON byte count as a conservative
	// allowance for local input, including wrappers and tool descriptions.
	if budget.MaxTokens > 0 && replay.Size() > int64(budget.PromptTokens) && info.PriceData.GroupRatioInfo.GroupRatio > 0 {
		if replay.Size() > common.MaxQuota || info.Billing == nil {
			return invalid
		}
		prompt := int(replay.Size())
		output := budget.MaxTokens * budget.Candidates
		price := &info.PriceData
		base, err := prepaidTokenQuota(info, prompt, output)
		if err != nil {
			return invalid
		}
		base += budget.ToolPrice / 1000 * common.QuotaPerUnit
		required, err := common.QuotaFromFloatStrict(math.Ceil(base * price.GroupRatioInfo.GroupRatio))
		if err != nil {
			return invalid
		}
		if required > info.Billing.GetPreConsumedQuota() {
			if err := info.Billing.Reserve(required); err != nil {
				var apiErr *types.NewAPIError
				if errors.As(err, &apiErr) {
					return apiErr
				}
				return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
			}
			info.FinalPreConsumedQuota = info.Billing.GetPreConsumedQuota()
		}
		budget.PromptTokens = prompt
		budget.QuotaBeforeGroup = base
		price.QuotaToPreConsume = required
		if price.PreConsumeDetail != nil {
			price.PreConsumeDetail.Quota = required
			price.PreConsumeDetail.PreConsumedTokens = prompt + output
		}
	}
	return nil
}
