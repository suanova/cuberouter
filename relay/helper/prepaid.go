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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

var errUnboundedCustomTool = errors.New("priced custom tools have no enforceable call limit")

func prepaidDefaultOutput() (int, error) {
	raw, ok := os.LookupEnv("PREPAID_DEFAULT_MAX_OUTPUT_TOKENS")
	if !ok {
		return defaultPreConsumeMaxTokens, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 || n > maxTokensLimit {
		return 0, errors.New("invalid PREPAID_DEFAULT_MAX_OUTPUT_TOKENS")
	}
	return n, nil
}

// PreparePrepaidPrice gives strict preliminary pricing the same default as
// admission, without adding a limit to free or fixed-price requests.
func PreparePrepaidPrice(c *gin.Context, info *relaycommon.RelayInfo, prompt int, meta *types.TokenCountMeta) error {
	if err := PrepareImagePricing(c, info, meta); err != nil {
		return err
	}
	originalLimit := meta.MaxTokens
	if originalLimit == 0 {
		switch info.Request.(type) {
		case *dto.GeneralOpenAIRequest, *dto.OpenAIResponsesRequest, *dto.ClaudeRequest, *dto.GeminiChatRequest:
			// An invalid default is an error only when ApplyPrepaidBudget
			// actually needs to set the output cap.
			if n, err := prepaidDefaultOutput(); err == nil && n != defaultPreConsumeMaxTokens {
				estimate := *meta
				estimate.MaxTokens = n
				meta = &estimate
			}
		}
	}
	_, err := ModelPriceHelper(c, info, prompt, meta)
	if err == nil && info.PriceData.PreConsumeDetail != nil {
		// The audit log distinguishes omitted limits from explicit ones.
		info.PriceData.PreConsumeDetail.RequestMaxTokens = originalLimit
	}
	return err
}

// PrepareImagePricing selects the count before both the initial price calculation
// and each retry. Keep the original DTO intact for retries on other channels.
func PrepareImagePricing(c *gin.Context, info *relaycommon.RelayInfo, meta *types.TokenCountMeta) error {
	request, ok := info.Request.(*dto.ImageRequest)
	if !ok {
		return nil
	}
	n := uint(1)
	if request.N != nil {
		n = *request.N
	}
	if n == 0 || n > dto.MaxImageN {
		return errors.New("invalid prepaid image count")
	}
	if meta.BillingRatios == nil {
		meta.BillingRatios = make(map[string]float64)
	}
	meta.BillingRatios["n"] = float64(n)
	if info.RelayMode != relayconstant.RelayModeImagesGenerations || common.GetContextKeyInt(c, constant.ContextKeyChannelType) != constant.ChannelTypeAli {
		return nil
	}
	base, err := url.Parse(strings.TrimSpace(common.GetContextKeyString(c, constant.ContextKeyChannelBaseUrl)))
	if err != nil {
		return errors.New("invalid image channel URL")
	}
	host := strings.ToLower(base.Hostname())
	if !strings.HasPrefix(host, "yike.") || !strings.HasSuffix(host, ".aliyuncs.com") {
		return nil
	}
	// Mirror ali.yikeImageCount: validate the top-level field even when
	// parameters.n takes precedence. The final RPC N is checked again.
	const maxYikeImages = 4
	if n > maxYikeImages {
		return errors.New("Yike n must be between 1 and 4")
	}
	raw, ok := request.Extra["parameters"]
	if !ok {
		return nil
	}
	var options struct {
		N *int `json:"n"`
	}
	if err := common.Unmarshal(raw, &options); err != nil {
		return fmt.Errorf("invalid Yike parameters: %w", err)
	}
	if options.N != nil {
		if *options.N < 1 || *options.N > maxYikeImages {
			return errors.New("Yike parameters.n must be between 1 and 4")
		}
		meta.BillingRatios["n"] = float64(*options.N)
	}
	return nil
}

// PreparePrepaidChannel runs on the first selected channel and every retry.
// Embedding and rerank adaptors don't expose their converted body here. Until
// that body can be re-priced, an override could replace the input or documents.
// Read the active selection from Gin: InitChannelMeta has not run yet.
func PreparePrepaidChannel(c *gin.Context, info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta) error {
	if err := PrepareImagePricing(c, info, meta); err != nil {
		return err
	}
	if err := ApplyPrepaidBudget(info, promptTokens, meta); err != nil {
		return err
	}
	if info.Prepaid == nil || info.PriceData.UsePrice || info.PriceData.GroupRatioInfo.GroupRatio == 0 {
		return nil
	}
	switch info.Request.(type) {
	case *dto.EmbeddingRequest, *dto.RerankRequest, *dto.GeminiEmbeddingRequest, *dto.GeminiBatchEmbeddingRequest:
		if len(common.GetContextKeyStringMap(c, constant.ContextKeyChannelParamOverride)) > 0 {
			return errors.New("metered embedding and rerank requests cannot apply channel parameter overrides")
		}
	}
	return nil
}

// ApplyPrepaidBudget freezes a per-candidate upstream limit and prices the
// aggregate output. Unpriced/free groups do not rewrite the client's request.
func ApplyPrepaidBudget(info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta) error {
	price := &info.PriceData
	group := price.GroupRatioInfo.GroupRatio
	snap := info.TieredBillingSnapshot
	freeBase := snap == nil && ((price.UsePrice && price.ModelPrice == 0) || (!price.UsePrice && price.ModelRatio == 0))
	// An image retry may switch between Yike and a top-level n, even
	// when the group is unchanged. Never reuse the previous count.
	if info.Prepaid != nil && info.Prepaid.ImageCount > 0 {
		info.Prepaid = nil
	}
	if group == 0 || info.Prepaid != nil {
		return nil
	}
	metered := !price.UsePrice && !freeBase
	if metered && (info.RelayMode == relayconstant.RelayModeAudioTranscription || info.RelayMode == relayconstant.RelayModeAudioTranslation || info.RelayMode == relayconstant.RelayModeAudioSpeech || info.RelayFormat == types.RelayFormatOpenAIRealtime || info.RelayFormat == types.RelayFormatOpenAIImage) {
		return errors.New("this metered media request has no enforceable prepaid output limit")
	}
	input := len(meta.CombineText)
	imageTokens := 0
	if metered && len(meta.Files) > 0 {
		bound := lowDetailImageTokens(info.GetBillingModelName())
		if bound == 0 || len(meta.Files) > (common.MaxQuota-input)/bound {
			return errors.New("metered media inputs require a bounded price")
		}
		switch req := info.Request.(type) {
		case *dto.GeneralOpenAIRequest:
			if info.RelayMode != relayconstant.RelayModeChatCompletions {
				return errors.New("unsupported prepaid image input")
			}
			for _, file := range meta.Files {
				if file == nil || file.FileType != types.FileTypeImage || file.Detail != "low" {
					return errors.New("metered media inputs require a low-detail image")
				}
			}
		case *dto.OpenAIResponsesRequest:
			// ParseInput drops detail, so use the original content parts.
			n, ok := prepaidImageParts(gjson.ParseBytes(req.Input), types.RelayFormatOpenAIResponses, 0)
			if !ok || n != len(meta.Files) {
				return errors.New("unsupported prepaid Responses media")
			}
		default:
			return errors.New("unsupported prepaid media format")
		}
		imageTokens = len(meta.Files) * bound
		input += imageTokens
	}
	budget := &relaycommon.PrepaidBudget{Candidates: 1, PromptTokens: max(promptTokens, common.PreConsumedQuota, input)}
	var output **uint
	var candidates *int
	var toolPrice float64
	model := info.GetBillingModelName()
	switch request := info.Request.(type) {
	case *dto.EmbeddingRequest, *dto.RerankRequest, *dto.GeminiEmbeddingRequest, *dto.GeminiBatchEmbeddingRequest:
		if metered {
			// Token arrays and structured documents need not appear in CombineText.
			payload, err := common.Marshal(request)
			if err != nil {
				return err
			}
			budget.PromptTokens = max(budget.PromptTokens, len(payload))
		}
	case *dto.ImageRequest:
		if !freeBase {
			n := meta.BillingRatios["n"]
			if n < 1 || n > dto.MaxImageN || math.Trunc(n) != n {
				return errors.New("invalid prepaid image count")
			}
			budget.ImageCount = int(n)
			// Freeze the same multiplier used by admission and settlement.
			price.AddOtherRatio("n", float64(budget.ImageCount))
		}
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
	case *dto.OpenAIResponsesCompactionRequest:
		if metered {
			return errors.New("Responses compaction has no enforceable prepaid output limit")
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
				// The customer tariff currently records a single grounding
				// event. It does not enforce a limit on provider searches.
				if operation_setting.GetToolPriceForModel(dto.BuildInToolGoogleSearch, model) > 0 {
					return errors.New("priced Google Search has no enforceable search limit")
				}
			}
		}
	}
	// Alpha Search reports one explicit call. A preview model on the same
	// endpoint describes that call, not a second search.
	_, alphaSearch := info.Request.(*dto.AlphaSearchRequest)
	if alphaSearch || (info.RelayMode != relayconstant.RelayModeResponses && strings.HasSuffix(model, "search-preview")) {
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
			limit, err := prepaidDefaultOutput()
			if err != nil {
				return err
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
		base, err := prepaidTokenQuota(info, budget.PromptTokens, total, imageTokens)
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
func prepaidTokenQuota(info *relaycommon.RelayInfo, prompt, output, imageTokens int) (float64, error) {
	price := &info.PriceData
	snap := info.TieredBillingSnapshot
	if snap == nil {
		// OpenAI can bill the same prefix as both a read and a write.
		// Claude's split 5m/1h writes use separate input buckets.
		cacheOverlap := max(0, price.CacheRatio) + max(0, price.CacheCreationRatio)
		inputRatio := max(1, cacheOverlap, price.CacheCreation5mRatio, price.CacheCreation1hRatio, price.ImageRatio, price.AudioRatio)
		// Gemini audio input is quoted independently of the model ratio.
		audioRate := operation_setting.GetGeminiInputAudioPricePerMillionTokens(info.GetBillingModelName()) / 1_000_000 * common.QuotaPerUnit
		inputRate := max(inputRatio*price.ModelRatio, audioRate)
		outputRate := max(price.CompletionRatio, price.AudioRatio*price.AudioCompletionRatio) * price.ModelRatio
		// The same image tokens can also be included in cache counters.
		// Only the bounded image portion needs the combined rate.
		imageRate := max(inputRate, (cacheOverlap+price.ImageRatio)*price.ModelRatio)
		return float64(prompt-imageTokens)*inputRate + float64(imageTokens)*imageRate + float64(output)*outputRate, nil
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

// The wire decoder accepts only the canonical limit for each protocol.
// Reject alternative generation controls even when a valid cap is also
// present. Tool definitions and arbitrary JSON schemas are not controls.
func supportedGenerationControl(key string, depth int, native bool) bool {
	name := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
	switch name {
	case "maxtokens", "maxcompletiontokens":
		return !native && depth == 0 && (key == "max_tokens" || key == "max_completion_tokens")
	case "maxoutputtokens":
		return !native && ((depth == 0 && key == "max_output_tokens") || (depth == 1 && key == "maxOutputTokens"))
	case "n", "bestof":
		return !native && depth == 0 && (key == "n" || key == "best_of")
	case "candidatecount":
		return !native && depth == 1 && key == "candidateCount"
	case "generationconfig":
		return !native
	case "numpredict", "numreturnsequences", "maxgenlen", "maxgenerationlength", "maxoutputlength", "maxlength", "options", "inferenceconfig", "textgenerationconfig", "generationparameters":
		return false
	}
	return !(strings.HasPrefix(name, "max") && strings.Contains(name, "token"))
}

// Providers can disagree about key casing and whether the first or last
// duplicate wins. Inspect the original keys before accepting decoded limits.
func unambiguousPrepaidFields(object gjson.Result, depth int, checkGeneration bool, format types.RelayFormat, nativePath string) bool {
	if depth > 2 || !object.IsObject() {
		return false
	}
	nativeKey, childPath, nested := strings.Cut(nativePath, ".")
	seen := map[string]bool{}
	valid := true
	object.ForEach(func(key, value gjson.Result) bool {
		name := strings.ToLower(strings.ReplaceAll(key.String(), "_", ""))
		if seen[name] {
			valid = false
			return false
		}
		seen[name] = true
		// Only the selected adapter's exact path can replace the standard
		// cap. Its container still needs duplicate and alias checks.
		if nativePath != "" && key.String() == nativeKey {
			if nested {
				valid = unambiguousPrepaidFields(value, depth+1, true, format, childPath)
			}
			return valid
		}
		if checkGeneration && !supportedGenerationControl(key.String(), depth, nativePath != "") {
			valid = false
			return false
		}
		switch name {
		case "previousresponseid", "conversation", "prompt", "cachedcontent":
			// Channel overrides can introduce stored input after admission.
			// Completions uses prompt for ordinary inline text.
			if depth == 0 && checkGeneration && value.Type != gjson.Null && value.String() != "" {
				if name == "cachedcontent" {
					valid = format != types.RelayFormatGemini
				} else {
					valid = format != types.RelayFormatOpenAIResponses
				}
			}
		case "generationconfig":
			valid = depth == 0 && key.String() == "generationConfig" && unambiguousPrepaidFields(value, depth+1, checkGeneration, format, "")
		case "function", "custom":
			valid = depth == 1 && key.String() == name && unambiguousPrepaidFields(value, depth+1, false, format, "")
		case "tools", "functions", "functiondeclarations":
			declarations := key.String() == "functionDeclarations" || key.String() == "function_declarations"
			topLevel := depth == 0 && key.String() == name && name != "functiondeclarations"
			if !value.IsArray() || !(topLevel || (declarations && depth == 1)) {
				valid = false
				return false
			}
			value.ForEach(func(_, tool gjson.Result) bool {
				valid = unambiguousPrepaidFields(tool, depth+1, false, format, "")
				return valid
			})
		case "name", "maxoutputtokens", "candidatecount", "googlesearch", "googlesearchretrieval", "maxtokens", "maxcompletiontokens", "maxtoolcalls", "maxuses", "n", "type":
			switch key.String() {
			case "name", "max_output_tokens", "maxOutputTokens", "candidateCount", "googleSearch", "googleSearchRetrieval", "max_tokens", "max_completion_tokens", "max_tool_calls", "max_uses", "n", "type":
			default:
				valid = false
			}
		}
		return valid
	})
	return valid
}

// PrepaidTokenCountMeta preserves a verified low detail setting before both
// counting paths. Responses' generic input parser drops the image detail.
func PrepaidTokenCountMeta(request dto.Request) *types.TokenCountMeta {
	meta := request.GetTokenCountMeta()
	req, ok := request.(*dto.OpenAIResponsesRequest)
	if !ok || meta == nil || len(meta.Files) == 0 || lowDetailImageTokens(req.Model) == 0 {
		return meta
	}
	n, valid := prepaidImageParts(gjson.ParseBytes(req.Input), types.RelayFormatOpenAIResponses, 0)
	if valid && n == len(meta.Files) {
		for _, file := range meta.Files {
			if file != nil && file.FileType == types.FileTypeImage {
				file.Detail = "low"
			}
		}
	}
	return meta
}

// These explicit low-detail tile prices mirror service.getImageToken.
// Unknown models and patch-based models cannot use a fallback estimate.
func lowDetailImageTokens(model string) int {
	switch strings.ToLower(model) {
	case "gpt-4o", "gpt-4o-2024-05-13", "gpt-4o-2024-08-06", "gpt-4o-2024-11-20":
		return 85
	case "gpt-4o-mini", "gpt-4o-mini-2024-07-18":
		return 2833
	}
	return 0
}

// Inspect only input containers, never tool schemas or arbitrary metadata.
// Preserve duplicate keys so a second detail or source cannot mask a charge.
func prepaidImageParts(part gjson.Result, format types.RelayFormat, depth int) (int, bool) {
	if depth > 24 {
		return 0, false
	}
	object := part.IsObject()
	if !object && !part.IsArray() {
		return 0, true
	}
	seen := map[string]bool{}
	var image, detail, kind gjson.Result
	count, ok := 0, true
	part.ForEach(func(key, value gjson.Result) bool {
		if object {
			name := strings.ToLower(strings.ReplaceAll(key.String(), "_", ""))
			if seen[name] {
				ok = false
				return false
			}
			seen[name] = true
			switch name {
			case "messages", "contents", "input", "content", "parts", "system", "systeminstruction", "instructions", "output", "toolresult", "functionresponse", "requests":
			case "type":
				kind = value
				return true
			case "imageurl":
				image = value
				ok = key.String() == "image_url"
				return ok
			case "detail":
				detail = value
				ok = key.String() == "detail"
				return ok
			case "inputaudio", "audio", "audiourl", "inputvideo", "video", "videourl", "image", "images", "file", "files", "fileid", "fileurl", "filedata", "inlinedata", "document", "attachments":
				ok = false
				return false
			default:
				return true
			}
		}
		var n int
		n, ok = prepaidImageParts(value, format, depth+1)
		count += n
		return ok
	})
	if !ok {
		return 0, false
	}
	switch kind.String() {
	case "image_url":
		if format != types.RelayFormatOpenAI || !image.IsObject() || detail.Exists() {
			return 0, false
		}
		fields := 0
		image.ForEach(func(k, v gjson.Result) bool {
			fields++
			ok = v.Type == gjson.String && (k.String() == "url" && v.String() != "" || k.String() == "detail" && v.String() == "low")
			return ok
		})
		return count + 1, ok && fields == 2 && image.Get("url").Exists() && image.Get("detail").Exists()
	case "input_image":
		return count + 1, format == types.RelayFormatOpenAIResponses && image.Type == gjson.String && image.String() != "" && detail.String() == "low"
	case "image", "input_audio", "audio", "input_video", "video", "video_url", "file", "input_file", "document":
		return 0, false
	}
	return count, !image.Exists()
}

// ValidatePrepaidBody inspects a second reader after conversion and channel
// overrides. Never consume the sender's reader or silently rewrite passthrough.
func ValidatePrepaidBody(info *relaycommon.RelayInfo, body io.Reader) *types.NewAPIError {
	budget := info.Prepaid
	if budget == nil {
		if info.PriceData.GroupRatioInfo.GroupRatio == 0 {
			return nil
		}
		// A zero base tariff can still have billable tools. A channel
		// override must not add charges to an initially free request.
		budget = &relaycommon.PrepaidBudget{}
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
	format := info.GetFinalRequestRelayFormat()
	if err != nil || common.Unmarshal(payload, &wire) != nil {
		return invalid
	}
	var nativePath string
	if budget.MaxTokens > 0 {
		if wire.BestOf != nil || len(wire.Parameters) > 0 || len(wire.ExtraBody) > 0 {
			return invalid
		}
		switch info.GetChannelType() {
		case constant.ChannelTypeOllama:
			nativePath = "options.num_predict"
		case constant.ChannelTypeAws:
			// Match the Bedrock adapter's choice after model mapping.
			if strings.Contains(info.GetUpstreamModelName(), "nova-") {
				nativePath = "inferenceConfig.maxTokens"
			}
		case constant.ChannelTypeBaidu:
			nativePath = "max_output_tokens"
		case constant.ChannelTypeCoze, constant.ChannelTypeDify:
			return invalid
		case constant.ChannelTypeCodex:
			if info.RelayMode != relayconstant.RelayModeResponsesCompact {
				return invalid
			}
		}
	}
	root := gjson.ParseBytes(payload)
	if !unambiguousPrepaidFields(root, 0, budget.MaxTokens > 0, format, nativePath) {
		return invalid
	}
	if nativePath != "" {
		// None of these converters forwards a candidate count.
		limit, err := strconv.Atoi(root.Get(nativePath).Raw)
		if err != nil || limit != budget.MaxTokens || budget.Candidates != 1 {
			return invalid
		}
	} else if budget.MaxTokens > 0 {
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
		switch format {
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
		if (format != types.RelayFormatGemini && wire.Generation.CandidateCount != nil) || maxTokens == nil || *maxTokens != budget.MaxTokens || (n == nil && budget.Candidates != 1) || (n != nil && *n != budget.Candidates) {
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
			if operation_setting.GetToolPriceForModel(dto.BuildInToolGoogleSearch, model) > 0 {
				return invalid
			}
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
	if budget.MaxTokens > 0 && info.PriceData.GroupRatioInfo.GroupRatio > 0 {
		images, ok := prepaidImageParts(root, format, 0)
		if !ok || len(payload) > common.MaxQuota {
			return invalid
		}
		prompt := len(payload)
		imageTokens := 0
		if images > 0 {
			bound := lowDetailImageTokens(model)
			// A mapped model or final override must also have a known price.
			if info.ChannelMeta != nil && info.UpstreamModelName != "" && lowDetailImageTokens(info.UpstreamModelName) != bound {
				return invalid
			}
			if bound == 0 || lowDetailImageTokens(root.Get("model").String()) != bound || images > (common.MaxQuota-prompt)/bound {
				return invalid
			}
			imageTokens = images * bound
			prompt += imageTokens
		}
		if prompt <= budget.PromptTokens && imageTokens == 0 {
			return nil
		}
		// A newly added image can increase cost even below the text floor.
		prompt = max(prompt, budget.PromptTokens)
		output := budget.MaxTokens * budget.Candidates
		price := &info.PriceData
		base, err := prepaidTokenQuota(info, prompt, output, imageTokens)
		if err != nil {
			return invalid
		}
		base += budget.ToolPrice / 1000 * common.QuotaPerUnit
		required, err := common.QuotaFromFloatStrict(math.Ceil(base * price.GroupRatioInfo.GroupRatio))
		if err != nil {
			return invalid
		}
		if base <= budget.QuotaBeforeGroup && prompt == budget.PromptTokens {
			return nil
		}
		if info.Billing == nil {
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

// ValidatePrepaidImageBody checks the actual payload after format conversion
// and parameter overrides. Leave the transport reader at its original offset.
func ValidatePrepaidImageBody(info *relaycommon.RelayInfo, body io.Reader, contentType, imageURL string) *types.NewAPIError {
	budget := info.Prepaid
	if budget == nil {
		return nil
	}
	invalid := types.NewErrorWithStatusCode(errors.New("cannot verify the prepaid image count in the upstream request"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	count := budget.ImageCount
	if count < 1 || count > dto.MaxImageN || info.PriceData.OtherRatios()["n"] != float64(count) {
		return invalid
	}
	expected := strconv.Itoa(count)
	var reader io.Reader
	switch r := body.(type) {
	case common.ReplayableBody:
		replay, err := r.NewReader()
		if err != nil {
			return invalid
		}
		defer replay.Close()
		reader = replay
	case *bytes.Buffer:
		if r.Len() == 0 {
			endpoint, err := url.Parse(imageURL)
			if err != nil {
				return invalid
			}
			query, err := url.ParseQuery(endpoint.RawQuery)
			if err != nil || query.Get("Action") != "SubmitImageGenerationJob" || len(query["N"]) != 1 || query.Get("N") != expected || query.Has("n") {
				return invalid
			}
			return nil
		}
		reader = bytes.NewReader(r.Bytes())
	default:
		return invalid
	}
	media, params, err := mime.ParseMediaType(contentType)
	if contentType != "" && err != nil {
		return invalid
	}
	if media == "multipart/form-data" {
		form := multipart.NewReader(reader, params["boundary"])
		seen := false
		for {
			part, err := form.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return invalid
			}
			switch strings.ToLower(strings.ReplaceAll(part.FormName(), "_", "")) {
			case "n":
				if seen || part.FormName() != "n" || part.FileName() != "" {
					return invalid
				}
				value, err := io.ReadAll(io.LimitReader(part, int64(len(expected)+1)))
				if err != nil || string(value) != expected {
					return invalid
				}
				seen = true
			case "batchsize", "numoutputs", "numimages", "samplecount", "parameters", "extrafields", "n[]", "imagecount", "maximages", "input":
				return invalid
			}
		}
		if !seen && count != 1 {
			return invalid
		}
		return nil
	}
	data, err := io.ReadAll(reader)
	if err != nil || !gjson.ValidBytes(data) {
		return invalid
	}
	root := gjson.ParseBytes(data)
	if !root.IsObject() {
		return invalid
	}
	// OpenAI n, Ali parameters.n, Imagen parameters.sampleCount,
	// Replicate input.num_outputs and SiliconFlow batch_size.
	objects := []gjson.Result{root}
	seenCount := false
	for i := 0; i < len(objects); i++ {
		seen := map[string]bool{}
		valid := true
		objects[i].ForEach(func(key, value gjson.Result) bool {
			name := strings.ToLower(strings.ReplaceAll(key.String(), "_", ""))
			if seen[name] {
				valid = false
				return false
			}
			seen[name] = true
			switch name {
			case "input", "parameters", "extrafields":
				if i != 0 || !value.IsObject() {
					valid = false
					return false
				}
				objects = append(objects, value)
			case "instances":
				valid = value.IsArray() && len(value.Array()) == 1
			case "n", "samplecount", "numoutputs", "numimages", "batchsize", "maximages", "imagecount":
				switch key.String() {
				case "n", "sampleCount", "num_outputs", "num_images", "batch_size", "max_images", "image_count":
					valid = !seenCount && value.Type == gjson.Number && value.Raw == expected
				default:
					valid = false
				}
				seenCount = true
			case "sequentialimagegeneration":
				valid = value.String() == "disabled"
			}
			return valid
		})
		if !valid {
			return invalid
		}
	}
	if !seenCount && count != 1 {
		return invalid
	}
	return nil
}
