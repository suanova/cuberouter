package helper

import (
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

func modelPriceNotConfiguredError(modelName string, userId int) error {
	if model.IsAdmin(userId) {
		return fmt.Errorf(
			"模型 %s 的价格未配置。请前往「系统设置 → 运营设置」开启自用模式，或在「系统设置 → 分组与模型定价设置」中为该模型配置价格；"+
				"Model %s price not configured. Go to System Settings → Operation Settings to enable self-use mode, or configure the model price in System Settings → Group & Model Pricing.",
			modelName, modelName,
		)
	}
	return fmt.Errorf(
		"模型 %s 的价格尚未由管理员配置，暂时无法使用，请联系站点管理员开启该模型；"+
			"Model %s has not been priced by the administrator yet. Please contact the site administrator to enable this model.",
		modelName, modelName,
	)
}

func unsupportedImageSizeError(modelName, size string, table *ratio_setting.ImagePriceTable) error {
	supported := strings.Join(ratio_setting.SupportedImagePriceResolutions(table), ", ")
	return fmt.Errorf(
		"模型 %s 不支持分辨率 %s；支持的分辨率：%s。Model %s does not support size %s; supported sizes: %s.",
		modelName, size, supported, modelName, size, supported,
	)
}

// https://docs.claude.com/en/docs/build-with-claude/prompt-caching#1-hour-cache-duration
const claudeCacheCreation1hMultiplier = 6 / 3.75

// defaultPreConsumeMaxTokens is the fallback completion-token estimate used at
// pre-consume when the client omits max_tokens, so the reserved quota still
// reflects a plausible output cost (tiered expression billing and ratio-based
// billing share it).
const defaultPreConsumeMaxTokens = 8192

// HandleGroupRatio checks for "auto_group" in the context and updates the group ratio and relayInfo.UsingGroup if present
func HandleGroupRatio(ctx *gin.Context, relayInfo *relaycommon.RelayInfo) hosttypes.GroupRatioInfo {
	groupRatioInfo := hosttypes.GroupRatioInfo{
		GroupRatio:        1.0, // default ratio
		GroupSpecialRatio: -1,
	}

	// check auto group
	autoGroup, exists := ctx.Get("auto_group")
	if exists {
		logger.LogDebug(ctx, "final group: %s", autoGroup)
		relayInfo.UsingGroup = autoGroup.(string)
	}

	// check user group special ratio
	userGroupRatio, ok := ratio_setting.GetGroupGroupRatio(relayInfo.UserGroup, relayInfo.UsingGroup)
	if ok {
		// user group special ratio
		groupRatioInfo.GroupSpecialRatio = userGroupRatio
		groupRatioInfo.GroupRatio = userGroupRatio
		groupRatioInfo.HasSpecialRatio = true
	} else {
		// normal group ratio
		groupRatioInfo.GroupRatio = ratio_setting.GetGroupRatio(relayInfo.UsingGroup)
	}

	// 用户×模型折扣：每次调用都从基准分组倍率重新合成，auto 分组重试天然幂等。
	// 令牌未带折扣快照（nil）时按 actor 回源；没有用户(<=0)时保持原价。
	discounts := relayInfo.UserModelDiscounts
	if discounts == nil {
		actorUserId := relayInfo.ActorUserId
		if actorUserId <= 0 {
			actorUserId = relayInfo.UserId
		}
		if actorUserId > 0 {
			loaded, err := model.GetUserModelDiscounts(actorUserId, false)
			if err != nil {
				// 回源失败按原价继续（fail-open），但必须留痕：否则一次缓存整体
				// 失效期间的无折扣会被当成常态，账单少收且无迹可循。
				common.SysError(fmt.Sprintf("用户模型折扣回源失败，本次按原价计费: userId=%d, err=%v", actorUserId, err))
			} else {
				discounts = loaded
			}
		}
	}
	discount := model.LookupModelDiscount(discounts, relayInfo.GetBillingModelName())
	groupRatioInfo.GroupRatio *= discount
	groupRatioInfo.UserModelDiscount = discount
	groupRatioInfo.HasUserModelDiscount = discount != 1

	return groupRatioInfo
}

func ModelPriceHelper(c *gin.Context, info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta) (hosttypes.PriceData, error) {
	billingModelName := info.GetBillingModelName()
	modelPrice, usePrice := ratio_setting.GetModelPrice(billingModelName, false)

	groupRatioInfo := HandleGroupRatio(c, info)

	// Check if this model uses tiered_expr billing
	if billing_setting.GetBillingMode(billingModelName) == billing_setting.BillingModeTieredExpr {
		return modelPriceHelperTiered(c, info, billingModelName, promptTokens, meta, groupRatioInfo)
	}

	// 图片按张定价(画质档位 × 个数):模型配置图片价格表时,锚点(最高价行)作为
	// 单张 USD 计费基准,档位系数由请求 quality 推导、张数系数由请求 "n" 提供,
	// 表优先于模型价格/倍率(与视频按秒表同机制)。
	imagePriceTable, hasImagePriceTable := ratio_setting.GetImagePrice(billingModelName)
	if hasImagePriceTable {
		modelPrice = ratio_setting.ImagePriceAnchor(imagePriceTable)
		usePrice = true
	}

	var preConsumedQuota int
	var modelRatio float64
	var completionRatio float64
	var cacheRatio float64
	var imageRatio float64
	var cacheCreationRatio float64
	var cacheCreationRatio5m float64
	var cacheCreationRatio1h float64
	var audioRatio float64
	var audioCompletionRatio float64
	var freeModel bool
	var requestMaxTokens int
	if meta != nil {
		requestMaxTokens = meta.MaxTokens
	}
	var preConsumedTokens int
	if !usePrice {
		promptTokensFloor := common.Max(promptTokens, common.PreConsumedQuota)
		var success bool
		var matchName string
		modelRatio, success, matchName = ratio_setting.GetModelRatio(billingModelName)
		if !success {
			acceptUnsetRatio := false
			if info.UserSetting.AcceptUnsetRatioModel {
				acceptUnsetRatio = true
			}
			if !acceptUnsetRatio {
				return hosttypes.PriceData{}, modelPriceNotConfiguredError(matchName, info.UserId)
			}
		}
		completionRatio = ratio_setting.GetCompletionRatio(billingModelName)
		cacheRatio, _ = ratio_setting.GetCacheRatio(billingModelName)
		cacheCreationRatio, _ = ratio_setting.GetCreateCacheRatio(billingModelName)
		cacheCreationRatio5m = cacheCreationRatio
		// 固定1h和5min缓存写入价格的比例
		cacheCreationRatio1h = cacheCreationRatio * claudeCacheCreation1hMultiplier
		imageRatio, _ = ratio_setting.GetImageRatio(billingModelName)
		audioRatio = ratio_setting.GetAudioRatio(billingModelName)
		audioCompletionRatio = ratio_setting.GetAudioCompletionRatio(billingModelName)
		// 补全份额：客户端未带 max_tokens 时用 defaultPreConsumeMaxTokens 兜底，
		// 且按 completionRatio 加价——估价口径与结算一致（结算的补全按 CR 计费），
		// 否则高 CR 模型的单笔估价可远低于实际成本，准门封不住实际支出。
		completionTokens := meta.MaxTokens
		if completionTokens == 0 {
			completionTokens = defaultPreConsumeMaxTokens
		}
		preConsumedTokens = promptTokensFloor + completionTokens
		ratio := modelRatio * groupRatioInfo.GroupRatio
		quota, err := common.QuotaFromFloatStrict(
			(float64(promptTokensFloor) + float64(completionTokens)*completionRatio) * ratio)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		preConsumedQuota = quota
	} else {
		// 图片价格表已按画质档位或分辨率定价(锚点为单张 USD 价),
		// 旧 ImagePriceRatio(dall-e 硬编码 size/quality 系数)不得叠加。
		if !hasImagePriceTable && meta.ImagePriceRatio != 0 {
			modelPrice = modelPrice * meta.ImagePriceRatio
		}
		if hasImagePriceTable {
			// 分辨率表:按请求 size(缺省用表的默认分辨率)推导计费系数。
			// 尺寸不在表内直接拒绝,避免未知尺寸按锚点便宜收费或大尺寸挂住实例。
			if imagePriceTable.IsResolutionBased() {
				rawSize := ""
				if meta != nil {
					rawSize = strings.TrimSpace(meta.ImageSize)
				}
				size := ratio_setting.NormalizeImagePriceResolution(rawSize)
				if rawSize == "" {
					size = imagePriceTable.EffectiveDefaultResolution()
				} else if size == "" {
					return hosttypes.PriceData{}, unsupportedImageSizeError(billingModelName, rawSize, imagePriceTable)
				}
				sizeRatio, ok := ratio_setting.ImagePriceResolutionRatio(imagePriceTable, size)
				if !ok {
					return hosttypes.PriceData{}, unsupportedImageSizeError(billingModelName, size, imagePriceTable)
				}
				if meta != nil && sizeRatio > 0 && sizeRatio != 1 {
					if meta.BillingRatios == nil {
						meta.BillingRatios = map[string]float64{}
					}
					meta.BillingRatios["size"] = sizeRatio
				}
			} else if tierRatio := ratio_setting.ImagePriceTierRatio(imagePriceTable, meta.ImageQuality); tierRatio > 0 && tierRatio != 1 {
				// 画质表:按请求 quality 档位推导计费系数并入 BillingRatios,
				// 与预扣/结算的通用系数通道(含 "n")同一出口。表外档位(或请求
				// 未带 quality)不加系数,即按锚点(最贵档)计费。
				if meta.BillingRatios == nil {
					meta.BillingRatios = map[string]float64{}
				}
				meta.BillingRatios["quality"] = tierRatio
			}
		}
	}

	// check if free model pre-consume is disabled
	if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
		// if model price or ratio is 0, do not pre-consume quota
		if groupRatioInfo.GroupRatio == 0 {
			preConsumedQuota = 0
			freeModel = true
		} else if usePrice {
			if modelPrice == 0 {
				preConsumedQuota = 0
				freeModel = true
			}
		} else {
			if modelRatio == 0 {
				preConsumedQuota = 0
				freeModel = true
			}
		}
	}

	priceData := hosttypes.PriceData{
		FreeModel:            freeModel,
		ModelPrice:           modelPrice,
		ModelRatio:           modelRatio,
		CompletionRatio:      completionRatio,
		GroupRatioInfo:       groupRatioInfo,
		UsePrice:             usePrice,
		CacheRatio:           cacheRatio,
		ImageRatio:           imageRatio,
		AudioRatio:           audioRatio,
		AudioCompletionRatio: audioCompletionRatio,
		CacheCreationRatio:   cacheCreationRatio,
		CacheCreation5mRatio: cacheCreationRatio5m,
		CacheCreation1hRatio: cacheCreationRatio1h,
		QuotaToPreConsume:    preConsumedQuota,
	}
	if usePrice {
		for name, ratio := range meta.BillingRatios {
			priceData.AddOtherRatio(name, ratio)
		}
		quotaToPreConsume := priceData.ApplyOtherRatiosToFloat(modelPrice * common.QuotaPerUnit * groupRatioInfo.GroupRatio)
		quota, err := common.QuotaFromFloatStrict(quotaToPreConsume)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		priceData.QuotaToPreConsume = quota
	}

	priceData.PreConsumeDetail = &hosttypes.PreConsumeDetail{
		EstimatedPromptTokens: promptTokens,
		FloorTokens:           common.PreConsumedQuota,
		RequestMaxTokens:      requestMaxTokens,
		PreConsumedTokens:     preConsumedTokens,
		ModelRatio:            modelRatio,
		GroupRatio:            groupRatioInfo.GroupRatio,
		UserModelDiscount:     groupRatioInfo.UserModelDiscount,
		UsePrice:              usePrice,
		Quota:                 priceData.QuotaToPreConsume,
	}

	if common.DebugEnabled {
		logger.LogDebug(c, "model_price_helper result: %s", priceData.ToSetting())
	}
	info.PriceData = priceData
	return priceData, nil
}

// ModelPriceHelperPerCall 按次/按量计费的 PriceHelper (MJ、Task)
func ModelPriceHelperPerCall(c *gin.Context, info *relaycommon.RelayInfo) (hosttypes.PriceData, error) {
	groupRatioInfo := HandleGroupRatio(c, info)

	var modelPrice float64
	var usePrice bool
	var modelRatio float64

	// 视频按秒定价:模型配置了视频价格表时,锚点(最高 normal 价 USD/s)作为
	// per-call 价格,系数(分辨率/错峰)由适配器按表推导。
	if table, ok := ratio_setting.GetVideoPrice(info.OriginModelName); ok {
		modelPrice = ratio_setting.VideoPriceModelPrice(table)
		usePrice = true
		// 走下面的 usePrice 分支(quota = modelPrice × QuotaPerUnit × groupRatio)
	} else {
		var success bool
		modelPrice, success = ratio_setting.GetModelPrice(info.OriginModelName, true)
		usePrice = success
		if !success {
			defaultPrice, ok := ratio_setting.GetDefaultModelPriceMap()[info.OriginModelName]
			if ok {
				modelPrice = defaultPrice
				usePrice = true
			} else {
				var ratioSuccess bool
				var matchName string
				modelRatio, ratioSuccess, matchName = ratio_setting.GetModelRatio(info.OriginModelName)
				acceptUnsetRatio := false
				if info.UserSetting.AcceptUnsetRatioModel {
					acceptUnsetRatio = true
				}
				if !ratioSuccess && !acceptUnsetRatio {
					return hosttypes.PriceData{}, modelPriceNotConfiguredError(matchName, info.UserId)
				}
			}
		}
	}

	unitPrice := modelPrice
	if !usePrice {
		// 按量计费：以模型倍率的一半作为预扣额度
		unitPrice = modelRatio / 2
		modelPrice = -1
	}

	var quota int
	var exactBase decimal.Decimal
	if math.IsNaN(unitPrice) || math.IsInf(unitPrice, 0) ||
		math.IsNaN(groupRatioInfo.GroupRatio) || math.IsInf(groupRatioInfo.GroupRatio, 0) {
		// Decimal cannot represent NaN/Inf; keep the previous strict float clamp error.
		var err error
		quota, err = common.QuotaFromFloatStrict(unitPrice * common.QuotaPerUnit * groupRatioInfo.GroupRatio)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
	} else {
		exactBase = decimal.NewFromFloat(unitPrice).
			Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
			Mul(decimal.NewFromFloat(groupRatioInfo.GroupRatio))
		var err error
		quota, err = common.QuotaFromDecimalStrict(exactBase)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
	}

	freeModel := false
	if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
		if groupRatioInfo.GroupRatio == 0 || (usePrice && modelPrice == 0) || (!usePrice && modelRatio == 0) {
			quota = 0
			exactBase = decimal.Zero
			freeModel = true
		}
	}

	priceData := hosttypes.PriceData{
		FreeModel:      freeModel,
		ModelPrice:     modelPrice,
		ModelRatio:     modelRatio,
		UsePrice:       usePrice,
		Quota:          quota,
		BaseQuotaExact: exactBase,
		ExactQuota:     exactBase,
		GroupRatioInfo: groupRatioInfo,
	}
	return priceData, nil
}

func HasModelBillingConfig(modelName string) bool {
	// 视频按秒定价:模型配置了视频价格表即有计费配置,避免无价格模型的走 ratio 路径误判
	if _, ok := ratio_setting.GetVideoPrice(modelName); ok {
		return true
	}
	// 图片按张定价:模型配置了图片价格表即有计费配置
	if _, ok := ratio_setting.GetImagePrice(modelName); ok {
		return true
	}
	if _, ok := ratio_setting.GetModelPrice(modelName, false); ok {
		return true
	}
	if _, ok, _ := ratio_setting.GetModelRatio(modelName); ok {
		return true
	}
	if billing_setting.GetBillingMode(modelName) != billing_setting.BillingModeTieredExpr {
		return false
	}
	expr, ok := billing_setting.GetBillingExpr(modelName)
	return ok && strings.TrimSpace(expr) != ""
}

func modelPriceHelperTiered(c *gin.Context, info *relaycommon.RelayInfo, billingModelName string, promptTokens int, meta *types.TokenCountMeta, groupRatioInfo hosttypes.GroupRatioInfo) (hosttypes.PriceData, error) {
	exprStr, ok := billing_setting.GetBillingExpr(billingModelName)
	if !ok {
		return hosttypes.PriceData{}, fmt.Errorf("model %s is configured as tiered_expr but has no billing expression", billingModelName)
	}

	estimatedCompletionTokens := meta.MaxTokens
	if estimatedCompletionTokens == 0 && groupRatioInfo.GroupRatio != 0 {
		estimatedCompletionTokens = defaultPreConsumeMaxTokens
	}

	requestInput, err := ResolveIncomingBillingExprRequestInput(c, info)
	if err != nil {
		return hosttypes.PriceData{}, err
	}

	rawCost, trace, err := billingexpr.RunExprWithRequest(exprStr, billingexpr.TokenParams{
		P:   float64(promptTokens),
		C:   float64(estimatedCompletionTokens),
		Len: float64(promptTokens),
	}, requestInput)
	if err != nil {
		return hosttypes.PriceData{}, fmt.Errorf("model %s tiered expr run failed: %w", billingModelName, err)
	}

	// Expression coefficients are $/1M tokens prices; convert to quota the same way per-call billing does.
	quotaBeforeGroup := rawCost / 1_000_000 * common.QuotaPerUnit
	preConsumedQuota, err := billingexpr.QuotaRoundStrict(quotaBeforeGroup * groupRatioInfo.GroupRatio)
	if err != nil {
		return hosttypes.PriceData{}, err
	}

	freeModel := false
	if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
		if groupRatioInfo.GroupRatio == 0 {
			preConsumedQuota = 0
			freeModel = true
		}
	}

	exprHash := billingexpr.ExprHashString(exprStr)
	snapshot := &billingexpr.BillingSnapshot{
		BillingMode:               billing_setting.BillingModeTieredExpr,
		ModelName:                 billingModelName,
		ExprString:                exprStr,
		ExprHash:                  exprHash,
		GroupRatio:                groupRatioInfo.GroupRatio,
		EstimatedPromptTokens:     promptTokens,
		EstimatedCompletionTokens: estimatedCompletionTokens,
		EstimatedQuotaBeforeGroup: quotaBeforeGroup,
		EstimatedQuotaAfterGroup:  preConsumedQuota,
		EstimatedTier:             trace.MatchedTier,
		QuotaPerUnit:              common.QuotaPerUnit,
		ExprVersion:               billingexpr.ExprVersion(exprStr),
	}
	info.TieredBillingSnapshot = snapshot
	info.BillingRequestInput = &requestInput

	priceData := hosttypes.PriceData{
		FreeModel:         freeModel,
		GroupRatioInfo:    groupRatioInfo,
		QuotaToPreConsume: preConsumedQuota,
	}

	logger.LogDebug(c, "model_price_helper_tiered result: model=%s preConsume=%d quotaBeforeGroup=%.2f groupRatio=%.2f tier=%s", billingModelName, preConsumedQuota, quotaBeforeGroup, groupRatioInfo.GroupRatio, trace.MatchedTier)

	info.PriceData = priceData
	return priceData, nil
}
