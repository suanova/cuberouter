package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"gorm.io/gorm"
)

type Pricing struct {
	ModelName              string                               `json:"model_name"`
	Description            string                               `json:"description,omitempty"`
	Icon                   string                               `json:"icon,omitempty"`
	Tags                   string                               `json:"tags,omitempty"`
	VendorID               int                                  `json:"vendor_id,omitempty"`
	QuotaType              int                                  `json:"quota_type"`
	ModelRatio             float64                              `json:"model_ratio"`
	ModelPrice             float64                              `json:"model_price"`
	OwnerBy                string                               `json:"owner_by"`
	CompletionRatio        float64                              `json:"completion_ratio"`
	CacheRatio             *float64                             `json:"cache_ratio,omitempty"`
	CreateCacheRatio       *float64                             `json:"create_cache_ratio,omitempty"`
	ImageRatio             *float64                             `json:"image_ratio,omitempty"`
	AudioRatio             *float64                             `json:"audio_ratio,omitempty"`
	AudioCompletionRatio   *float64                             `json:"audio_completion_ratio,omitempty"`
	EnableGroup            []string                             `json:"enable_groups"`
	SupportedEndpointTypes []constant.EndpointType              `json:"supported_endpoint_types"`
	BillingMode            string                               `json:"billing_mode,omitempty"`
	BillingExpr            string                               `json:"billing_expr,omitempty"`
	BillingUsageSchema     map[string]jsplugin.UsageFieldSchema `json:"billing_usage_schema,omitempty"`
	BillingUsageExamples   []jsplugin.UsageExample              `json:"billing_usage_examples,omitempty"`
	VideoPrices            *ratio_setting.VideoPriceTable       `json:"video_prices,omitempty"`
	ImagePrices            *ratio_setting.ImagePriceTable       `json:"image_prices,omitempty"`
	PricingVersion         string                               `json:"pricing_version,omitempty"`
	PriceAnchor            string                               `json:"price_anchor"`
}

type PricingVendor struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Icon        string `json:"icon,omitempty"`
	PriceAnchor string `json:"price_anchor"`
}

var (
	pricingMap           []Pricing
	vendorsList          []PricingVendor
	supportedEndpointMap map[string]common.EndpointInfo
	lastGetPricingTime   time.Time
	updatePricingLock    sync.Mutex

	// 缓存映射：模型名 -> 启用分组 / 计费类型
	modelEnableGroups     = make(map[string][]string)
	modelQuotaTypeMap     = make(map[string]int)
	modelEnableGroupsLock = sync.RWMutex{}

	// 缓存映射：模型名 -> 定价锚定币种（CNY / USD）。随价目表一起重建，
	// 缺失时按 CNY（站点汇率）处理。
	priceAnchorMap  = make(map[string]string)
	priceAnchorLock = sync.RWMutex{}
)

var (
	modelSupportEndpointTypes = make(map[string][]constant.EndpointType)
	// 同一个模型名在不同分组可能挂在不同渠道上（例如一组走 OpenAI 对话渠道、
	// 另一组走视频渠道），按模型名合并后的端点会掩盖单个分组的真实能力，
	// 因此再按分组记录一份，接口见 GetModelSupportEndpointTypesByGroups。
	modelGroupSupportEndpointTypes = make(map[string]map[string][]constant.EndpointType)
	modelSupportEndpointsLock      = sync.RWMutex{}
)

func refreshPricingIfStale() error {
	if time.Since(lastGetPricingTime) <= time.Minute*1 && len(pricingMap) > 0 {
		return nil
	}
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()
	// Double check after acquiring the lock
	if time.Since(lastGetPricingTime) <= time.Minute*1 && len(pricingMap) > 0 {
		return nil
	}
	modelSupportEndpointsLock.Lock()
	defer modelSupportEndpointsLock.Unlock()
	return updatePricing()
}

func GetPricing() []Pricing {
	_ = refreshPricingIfStale()
	return pricingMap
}

// InvalidatePricingCache 只把价目表缓存标记为过期，让下一次 GetPricing 重新构建；
// 不清空已经发布的 pricingMap / vendorsList / priceAnchorMap：重建预加载失败时
// 上一代缓存仍然可用，避免价目表瞬间变空或把已知 USD 锚定回落成 CNY。
func InvalidatePricingCache() {
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()
	lastGetPricingTime = time.Time{}
}

// GetModelPriceAnchor 返回模型继承自供应商的定价锚定币种，从不返回空串：
// 未知模型 / 未配置回落 CNY（站点汇率）。先触发 GetPricing 的 TTL 检查再查映射，
// 避免命中旧映射时绕过过期刷新、供应商改锚定后一直返回旧值。
func GetModelPriceAnchor(modelName string) string {
	// GetPricing 会重建 priceAnchorMap；不能在持有 priceAnchorLock 时调用，
	// 避免与 updatePricing 的写锁形成锁序死锁。
	GetPricing()
	priceAnchorLock.RLock()
	anchor := priceAnchorMap[modelName]
	priceAnchorLock.RUnlock()
	if anchor != "" {
		return anchor
	}
	return VendorPriceAnchorCNY
}

// resolveModelPriceAnchorFromMetadata 按 models / vendors 元数据解析模型锚定，
// 不依赖价目表展示缓存（模型停用/隐藏或渠道能力禁用时仍然有效）。found=false
// 表示没有匹配到模型元数据，由调用方决定是否继续尝试默认供应商或回落 CNY。
func resolveModelPriceAnchorFromMetadata(modelName string) (anchor string, found bool, err error) {
	var meta Model
	err = DB.Select("id", "model_name", "vendor_id", "name_rule").
		Where("model_name = ? AND name_rule = ?", modelName, NameRuleExact).
		First(&meta).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		var rules []Model
		if err := DB.Select("id", "model_name", "vendor_id", "name_rule").
			Where("name_rule <> ?", NameRuleExact).
			Order("id ASC").
			Find(&rules).Error; err != nil {
			return "", false, err
		}
		matched := false
		for _, rule := range rules {
			if rule.NameRule == NameRulePrefix && strings.HasPrefix(modelName, rule.ModelName) {
				meta = rule
				matched = true
				break
			}
		}
		if !matched {
			for _, rule := range rules {
				if rule.NameRule == NameRuleSuffix && strings.HasSuffix(modelName, rule.ModelName) {
					meta = rule
					matched = true
					break
				}
			}
		}
		if !matched {
			for _, rule := range rules {
				if rule.NameRule == NameRuleContains && strings.Contains(modelName, rule.ModelName) {
					meta = rule
					matched = true
					break
				}
			}
		}
		if !matched {
			return "", false, nil
		}
	}
	if meta.VendorID == 0 {
		return VendorPriceAnchorCNY, true, nil
	}
	var vendor Vendor
	if err := DB.Select("id", "price_anchor").Where("id = ?", meta.VendorID).First(&vendor).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return VendorPriceAnchorCNY, true, nil
		}
		return "", false, err
	}
	if anchor, err := NormalizeVendorPriceAnchor(vendor.PriceAnchor); err == nil {
		return anchor, true, nil
	}
	return VendorPriceAnchorCNY, true, nil
}

// resolveDefaultVendorPriceAnchorFromMetadata 解析没有 models 元数据、但配置了
// Ability（即使能力已停用）且命中默认供应商规则的模型。展示价目表会在重建时用
// 默认规则补一条内存元数据，账本快照不能依赖各进程的旧缓存，因此直接按同样的
// 规则查当前 vendor 行。
func resolveDefaultVendorPriceAnchorFromMetadata(modelName string) (string, bool, error) {
	vendorName := defaultVendorNameForModel(modelName)
	if vendorName == "" {
		return "", false, nil
	}
	var abilityCount int64
	if err := DB.Model(&Ability{}).Where("model = ?", modelName).Count(&abilityCount).Error; err != nil {
		return "", false, err
	}
	if abilityCount == 0 {
		return "", false, nil
	}
	var vendor Vendor
	err := DB.Select("id", "price_anchor").Where("name = ?", vendorName).First(&vendor).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return VendorPriceAnchorCNY, true, nil
		}
		return "", false, err
	}
	if anchor, err := NormalizeVendorPriceAnchor(vendor.PriceAnchor); err == nil {
		return anchor, true, nil
	}
	return VendorPriceAnchorCNY, true, nil
}

// resolveModelPriceAnchorForSnapshot 返回模型锚定及是否匹配到已知模型/默认供应商；
// 查询失败时返回错误，调用方据此保留空快照等待补偿而不是写入错误的 CNY。
func resolveModelPriceAnchorForSnapshot(modelName string) (string, bool, error) {
	anchor, found, err := resolveModelPriceAnchorFromMetadata(modelName)
	if err != nil || found {
		return anchor, found, err
	}
	return resolveDefaultVendorPriceAnchorFromMetadata(modelName)
}

// GetModelPriceAnchorForSnapshot 返回不可变账本快照使用的定价锚定币种：
// 直接读取当前 models / vendors 元数据，不读进程内展示缓存，避免其他节点改了
// vendor 锚定后本进程在 TTL 内把旧锚定冻结进账本；元数据查询失败时返回错误，
// 由调用方留空锚定并交给持久化补偿任务重试；只有查询成功且确实没有元数据
// （也不属于默认供应商映射）的未知模型才回落 CNY。
func GetModelPriceAnchorForSnapshot(modelName string) (string, error) {
	anchor, found, err := resolveModelPriceAnchorForSnapshot(modelName)
	if err != nil {
		return "", err
	}
	if found {
		return anchor, nil
	}
	return VendorPriceAnchorCNY, nil
}

// GetVendors 返回当前定价接口使用到的供应商信息
func GetVendors() []PricingVendor {
	if time.Since(lastGetPricingTime) > time.Minute*1 || len(pricingMap) == 0 {
		// 保证先刷新一次
		GetPricing()
	}
	return vendorsList
}

func GetModelSupportEndpointTypes(model string) []constant.EndpointType {
	if model == "" {
		return make([]constant.EndpointType, 0)
	}
	modelSupportEndpointsLock.RLock()
	defer modelSupportEndpointsLock.RUnlock()
	if endpoints, ok := modelSupportEndpointTypes[model]; ok {
		return endpoints
	}
	return make([]constant.EndpointType, 0)
}

// GetModelSupportEndpointTypesByGroups 按分组汇总模型的可用端点类型。价目表按
// 模型名合并了全部分组的能力，调用方需要判断「这个分组里能不能用」时必须走这里：
// 同一个模型名在不同分组可能挂在不同渠道上，用合并后的端点会误判。模型级元数据
// （models 表的端点声明、text-to-image 标签）对模型本身生效，会计入每个分组。
func GetModelSupportEndpointTypesByGroups(groups []string) map[string][]constant.EndpointType {
	// 分组端点跟随价目表缓存一起重建，这里先按同样的节奏保证缓存新鲜。
	GetPricing()
	modelSupportEndpointsLock.RLock()
	defer modelSupportEndpointsLock.RUnlock()
	result := make(map[string][]constant.EndpointType)
	for _, group := range groups {
		for modelName, endpointsByGroup := range modelGroupSupportEndpointTypes {
			for _, endpoint := range endpointsByGroup[group] {
				if !slices.Contains(result[modelName], endpoint) {
					result[modelName] = append(result[modelName], endpoint)
				}
			}
		}
	}
	return result
}

func getPricingEndpointTypesForAbility(ability AbilityWithChannel, advancedCustomConfigs map[int]*dto.AdvancedCustomConfig) []constant.EndpointType {
	if ability.ChannelType != constant.ChannelTypeAdvancedCustom {
		return common.GetEndpointTypesByChannelType(ability.ChannelType, ability.Model)
	}
	if config := advancedCustomConfigs[ability.ChannelId]; config != nil {
		return config.SupportedEndpointTypesForModel(ability.Model)
	}
	return common.GetEndpointTypesByChannelType(ability.ChannelType, ability.Model)
}

// loadPricingAdvancedCustomConfigs runs inside updatePricing while
// updatePricingLock is held, and nests channelSyncLock.RLock. This defines the
// global lock order updatePricingLock -> channelSyncLock: any code path holding
// channelSyncLock must release it before touching the pricing cache (see
// InitChannelCache / CacheUpdateChannel), otherwise it deadlocks.
// The returned configs are pointers shared with the channel cache; they are
// replaced wholesale on update and never mutated in place, so reading them after
// RUnlock is safe.
func loadPricingAdvancedCustomConfigs(enableAbilities []AbilityWithChannel) map[int]*dto.AdvancedCustomConfig {
	channelIDs := make([]int, 0)
	seen := make(map[int]struct{})
	for _, ability := range enableAbilities {
		if ability.ChannelType != constant.ChannelTypeAdvancedCustom {
			continue
		}
		if _, exists := seen[ability.ChannelId]; exists {
			continue
		}
		seen[ability.ChannelId] = struct{}{}
		channelIDs = append(channelIDs, ability.ChannelId)
	}
	if len(channelIDs) == 0 {
		return nil
	}

	configs := make(map[int]*dto.AdvancedCustomConfig, len(channelIDs))
	if common.MemoryCacheEnabled {
		channelSyncLock.RLock()
		defer channelSyncLock.RUnlock()
		for _, channelID := range channelIDs {
			if config := channel2advancedCustomConfig[channelID]; config != nil {
				configs[channelID] = config
			}
		}
		return configs
	}

	for _, channelID := range channelIDs {
		channel, err := CacheGetChannel(channelID)
		if err != nil {
			common.SysLog(fmt.Sprintf("load advanced custom channel settings error: channel_id=%d, error=%v", channelID, err))
			continue
		}
		if channel.Type != constant.ChannelTypeAdvancedCustom {
			continue
		}
		if config := channel.GetOtherSettings().AdvancedCustom; config != nil {
			configs[channelID] = config
		}
	}
	return configs
}

func appendPricingEndpoint(endpoints []string, endpoint string) []string {
	if endpoint == "" || common.StringsContains(endpoints, endpoint) {
		return endpoints
	}
	return append(endpoints, endpoint)
}

func parsePricingEndpointTypes(endpoints []string) []constant.EndpointType {
	endpointTypes := make([]constant.EndpointType, 0, len(endpoints))
	for _, endpoint := range endpoints {
		endpointTypes = append(endpointTypes, constant.EndpointType(endpoint))
	}
	return endpointTypes
}

func updatePricing() error {
	//modelRatios := common.GetModelRatios()
	enableAbilities, err := GetAllEnableAbilityWithChannels()
	if err != nil {
		common.SysLog(fmt.Sprintf("GetAllEnableAbilityWithChannels error: %v", err))
		return fmt.Errorf("get all enable ability with channels: %w", err)
	}
	// 预加载模型元数据与供应商一次，避免循环查询。任一步读取失败都中止重建，
	// 保留上一代缓存；否则瞬时 DB 错误会把全量锚定按 CNY 发布并刷新 TTL。
	var allMeta []Model
	if err := DB.Order("id ASC").Find(&allMeta).Error; err != nil {
		common.SysLog(fmt.Sprintf("updatePricing preload model metadata error: %v", err))
		return fmt.Errorf("preload model metadata: %w", err)
	}
	metaMap := make(map[string]*Model)
	prefixList := make([]*Model, 0)
	suffixList := make([]*Model, 0)
	containsList := make([]*Model, 0)
	for i := range allMeta {
		m := &allMeta[i]
		if m.NameRule == NameRuleExact {
			metaMap[m.ModelName] = m
		} else {
			switch m.NameRule {
			case NameRulePrefix:
				prefixList = append(prefixList, m)
			case NameRuleSuffix:
				suffixList = append(suffixList, m)
			case NameRuleContains:
				containsList = append(containsList, m)
			}
		}
	}

	// 将非精确规则模型匹配到 metaMap
	for _, m := range prefixList {
		for _, pricingModel := range enableAbilities {
			if strings.HasPrefix(pricingModel.Model, m.ModelName) {
				if _, exists := metaMap[pricingModel.Model]; !exists {
					metaMap[pricingModel.Model] = m
				}
			}
		}
	}
	for _, m := range suffixList {
		for _, pricingModel := range enableAbilities {
			if strings.HasSuffix(pricingModel.Model, m.ModelName) {
				if _, exists := metaMap[pricingModel.Model]; !exists {
					metaMap[pricingModel.Model] = m
				}
			}
		}
	}
	for _, m := range containsList {
		for _, pricingModel := range enableAbilities {
			if strings.Contains(pricingModel.Model, m.ModelName) {
				if _, exists := metaMap[pricingModel.Model]; !exists {
					metaMap[pricingModel.Model] = m
				}
			}
		}
	}

	// 预加载供应商
	var vendors []Vendor
	if err := DB.Find(&vendors).Error; err != nil {
		common.SysLog(fmt.Sprintf("updatePricing preload vendors error: %v", err))
		return fmt.Errorf("preload vendors: %w", err)
	}
	vendorMap := make(map[int]*Vendor)
	for i := range vendors {
		vendorMap[vendors[i].Id] = &vendors[i]
	}

	// 初始化默认供应商映射
	initDefaultVendorMapping(metaMap, vendorMap, enableAbilities)

	// 构建对前端友好的供应商列表
	vendorsList = make([]PricingVendor, 0, len(vendorMap))
	for _, v := range vendorMap {
		priceAnchor, err := NormalizeVendorPriceAnchor(v.PriceAnchor)
		if err != nil {
			priceAnchor = VendorPriceAnchorCNY
		}
		vendorsList = append(vendorsList, PricingVendor{
			ID:          v.Id,
			Name:        v.Name,
			Description: v.Description,
			Icon:        v.Icon,
			PriceAnchor: priceAnchor,
		})
	}

	modelGroupsMap := make(map[string]*types.Set[string])

	for _, ability := range enableAbilities {
		groups, ok := modelGroupsMap[ability.Model]
		if !ok {
			groups = types.NewSet[string]()
			modelGroupsMap[ability.Model] = groups
		}
		groups.Add(ability.Group)
	}

	//这里使用切片而不是Set，因为一个模型可能支持多个端点类型，并且第一个端点是优先使用端点
	modelSupportEndpointsStr := make(map[string][]string)
	modelGroupEndpointsStr := make(map[string]map[string][]string)
	advancedCustomConfigs := loadPricingAdvancedCustomConfigs(enableAbilities)
	// 记录「模型 × 分组」里是否有能承载 Ark 视频任务的渠道（doubao / astraflow）。
	// 元数据声明的 ark-video 端点只在这样的分组里合并；否则会把只有聊天渠道的
	// 分组也标成可走 /v1/videos/generations/tasks，而分发器的 ark 过滤器又会把
	// 该组渠道全部剔除，广告出去的端点实际不可用。
	arkCapableGroup := make(map[string]map[string]bool)

	// 先根据已有能力填充原生端点
	for _, ability := range enableAbilities {
		// abilities.enabled 可能与 channels.status 不一致（禁用渠道时更新能力
		// 状态失败会留下 stale enabled 行）。渠道行存在且非启用时，不为它推导
		// 任何端点，否则价目表/端点广告会承诺一个分发路由已经排除的渠道。
		if ability.ChannelStatus != nil && *ability.ChannelStatus != common.ChannelStatusEnabled {
			continue
		}
		endpoints := modelSupportEndpointsStr[ability.Model]
		groupEndpoints, ok := modelGroupEndpointsStr[ability.Model]
		if !ok {
			groupEndpoints = make(map[string][]string)
			modelGroupEndpointsStr[ability.Model] = groupEndpoints
		}
		if ability.ChannelType == constant.ChannelTypeDoubaoVideo || ability.ChannelType == constant.ChannelTypeAstraFlow {
			groups, exists := arkCapableGroup[ability.Model]
			if !exists {
				groups = make(map[string]bool)
				arkCapableGroup[ability.Model] = groups
			}
			groups[ability.Group] = true
		}
		channelTypes := getPricingEndpointTypesForAbility(ability, advancedCustomConfigs)
		for _, channelType := range channelTypes {
			if !common.StringsContains(endpoints, string(channelType)) {
				endpoints = append(endpoints, string(channelType))
			}
			groupEndpoints[ability.Group] = appendPricingEndpoint(groupEndpoints[ability.Group], string(channelType))
		}
		modelSupportEndpointsStr[ability.Model] = endpoints
	}

	// 模型级元数据（端点声明、text-to-image 标签）描述模型本身，对它在每个分组里
	// 的能力都生效，先单独收集，最后合并进全局与分组两份视图。
	modelMetaEndpoints := make(map[string][]string)

	// 再补充模型自定义端点：若配置有效则追加到已有推断，不再裁剪渠道真实能力
	for modelName, meta := range metaMap {
		if strings.TrimSpace(meta.Endpoints) == "" {
			continue
		}
		var raw map[string]interface{}
		if err := common.Unmarshal([]byte(meta.Endpoints), &raw); err == nil {
			endpoints := modelSupportEndpointsStr[modelName]
			metaEndpoints := modelMetaEndpoints[modelName]
			for k, v := range raw {
				switch v.(type) {
				case string, map[string]interface{}:
					endpoints = appendPricingEndpoint(endpoints, k)
					metaEndpoints = appendPricingEndpoint(metaEndpoints, k)
				}
			}
			modelMetaEndpoints[modelName] = metaEndpoints
			if len(endpoints) > 0 {
				modelSupportEndpointsStr[modelName] = endpoints
			}
		}
	}

	// 再补充模型标签声明的图片能力。text-to-image 表示该模型可用于
	// /v1/images/generations，即 image-generation 端点；前置于列表首位，与
	// IsImageGenerationModel 的既有顺序一致——端点列表首项是各处的默认示例端点
	// （定价页据此选默认展示的示例）。image-to-image 走 /v1/images/edits，没有
	// 对应的端点类型，刻意不在此声明，否则仅支持编辑的模型会再次被当成文生图模型。
	// 标签跟随元数据行的匹配规则（前缀/包含/后缀）生效，可能同时作用于多个模型，
	// 因此图片能力应当按精确模型名单独建行声明。
	for modelName, meta := range metaMap {
		if !common.HasModelTag(meta.Tags, common.ModelTagTextToImage) {
			continue
		}
		metaEndpoints := modelMetaEndpoints[modelName]
		if !common.StringsContains(metaEndpoints, string(constant.EndpointTypeImageGeneration)) {
			modelMetaEndpoints[modelName] = append(
				[]string{string(constant.EndpointTypeImageGeneration)}, metaEndpoints...)
		}
		endpoints := modelSupportEndpointsStr[modelName]
		if common.StringsContains(endpoints, string(constant.EndpointTypeImageGeneration)) {
			continue
		}
		modelSupportEndpointsStr[modelName] = append(
			[]string{string(constant.EndpointTypeImageGeneration)}, endpoints...)
	}

	for modelName, metaEndpoints := range modelMetaEndpoints {
		for group, groupEndpoints := range modelGroupEndpointsStr[modelName] {
			for _, metaEndpoint := range metaEndpoints {
				if metaEndpoint == string(constant.EndpointTypeArkVideo) && !arkCapableGroup[modelName][group] {
					continue
				}
				groupEndpoints = appendPricingEndpoint(groupEndpoints, metaEndpoint)
			}
			modelGroupEndpointsStr[modelName][group] = groupEndpoints
		}
	}

	modelSupportEndpointTypes = make(map[string][]constant.EndpointType)
	for model, endpoints := range modelSupportEndpointsStr {
		modelSupportEndpointTypes[model] = parsePricingEndpointTypes(endpoints)
	}

	modelGroupSupportEndpointTypes = make(map[string]map[string][]constant.EndpointType)
	for modelName, groupEndpoints := range modelGroupEndpointsStr {
		endpointsByGroup := make(map[string][]constant.EndpointType, len(groupEndpoints))
		for group, endpoints := range groupEndpoints {
			endpointsByGroup[group] = parsePricingEndpointTypes(endpoints)
		}
		modelGroupSupportEndpointTypes[modelName] = endpointsByGroup
	}

	// 构建全局 supportedEndpointMap（默认 + 自定义覆盖）
	supportedEndpointMap = make(map[string]common.EndpointInfo)
	// 1. 默认端点
	for _, endpoints := range modelSupportEndpointTypes {
		for _, et := range endpoints {
			if info, ok := common.GetDefaultEndpointInfo(et); ok {
				if _, exists := supportedEndpointMap[string(et)]; !exists {
					supportedEndpointMap[string(et)] = info
				}
			}
		}
	}
	// 2. 自定义端点（models 表）覆盖默认
	for _, meta := range metaMap {
		if strings.TrimSpace(meta.Endpoints) == "" {
			continue
		}
		var raw map[string]interface{}
		if err := common.Unmarshal([]byte(meta.Endpoints), &raw); err == nil {
			for k, v := range raw {
				switch val := v.(type) {
				case string:
					supportedEndpointMap[k] = common.EndpointInfo{Path: val, Method: "POST"}
				case map[string]interface{}:
					ep := common.EndpointInfo{Method: "POST"}
					if p, ok := val["path"].(string); ok {
						ep.Path = p
					}
					if m, ok := val["method"].(string); ok {
						ep.Method = strings.ToUpper(m)
					}
					supportedEndpointMap[k] = ep
				default:
					// ignore unsupported types
				}
			}
		}
	}

	pricingMap = make([]Pricing, 0)
	anchors := make(map[string]string, len(enableAbilities))
	pluginGeneration := jsplugin.DefaultRegistry.Generation()
	for model, groups := range modelGroupsMap {
		pricing := Pricing{
			ModelName:              model,
			EnableGroup:            groups.Items(),
			SupportedEndpointTypes: modelSupportEndpointTypes[model],
		}

		// 补充模型元数据（描述、标签、供应商、状态）
		if meta, ok := metaMap[model]; ok {
			// 若模型被禁用(status!=1)，则直接跳过，不返回给前端
			if meta.Status != 1 {
				continue
			}
			pricing.Description = meta.Description
			pricing.Icon = meta.Icon
			pricing.Tags = meta.Tags
			pricing.VendorID = meta.VendorID
			// USD 锚定模型在组织上下文按组织汇率展示/结算；无供应商或
			// 未配置回落 CNY（站点汇率），既有行为不变。
			if vendor, exists := vendorMap[meta.VendorID]; exists {
				if anchor, err := NormalizeVendorPriceAnchor(vendor.PriceAnchor); err == nil {
					pricing.PriceAnchor = anchor
				}
			}
		}
		if pricing.PriceAnchor == "" {
			pricing.PriceAnchor = VendorPriceAnchorCNY
		}
		anchors[model] = pricing.PriceAnchor
		modelPrice, findPrice := ratio_setting.GetModelPrice(model, false)
		if findPrice {
			pricing.ModelPrice = modelPrice
			pricing.QuotaType = 1
		} else {
			modelRatio, _, _ := ratio_setting.GetModelRatio(model)
			pricing.ModelRatio = modelRatio
			pricing.CompletionRatio = ratio_setting.GetCompletionRatio(model)
			pricing.QuotaType = 0
		}
		if cacheRatio, ok := ratio_setting.GetCacheRatio(model); ok {
			pricing.CacheRatio = &cacheRatio
		}
		if createCacheRatio, ok := ratio_setting.GetCreateCacheRatio(model); ok {
			pricing.CreateCacheRatio = &createCacheRatio
		}
		if imageRatio, ok := ratio_setting.GetImageRatio(model); ok {
			pricing.ImageRatio = &imageRatio
		}
		if ratio_setting.ContainsAudioRatio(model) {
			audioRatio := ratio_setting.GetAudioRatio(model)
			pricing.AudioRatio = &audioRatio
		}
		if ratio_setting.ContainsAudioCompletionRatio(model) {
			audioCompletionRatio := ratio_setting.GetAudioCompletionRatio(model)
			pricing.AudioCompletionRatio = &audioCompletionRatio
		}
		if billingMode := billing_setting.GetBillingMode(model); billingMode == "tiered_expr" {
			if expr, ok := billing_setting.GetBillingExpr(model); ok && strings.TrimSpace(expr) != "" {
				pricing.BillingMode = billingMode
				pricing.BillingExpr = expr
			}
		} else if target, resolved := ResolveTaskModelAlias(pluginGeneration, model); resolved && target.Declared != "" {
			if tailMode := billing_setting.GetBillingMode(target.Declared); tailMode == "tiered_expr" {
				if expr, ok := billing_setting.GetBillingExpr(target.Declared); ok && strings.TrimSpace(expr) != "" {
					pricing.BillingMode = tailMode
					pricing.BillingExpr = expr
				}
			}
		}
		// 视频按秒定价:模型配置了视频价格表时随定价缓存一并返回
		if videoPriceTable, ok := ratio_setting.GetVideoPrice(model); ok {
			pricing.VideoPrices = videoPriceTable
		}
		// 图片按张定价(分辨率 × 个数):模型配置了图片价格表时随定价缓存一并返回
		if imagePriceTable, ok := ratio_setting.GetImagePrice(model); ok {
			pricing.ImagePrices = imagePriceTable
		}
		// 插件 usage schema:插件声明了 usage 字段时随定价缓存一并返回
		plugin, ok := pluginGeneration.GetByModel(model)
		if !ok {
			if target, resolved := ResolveTaskModelAlias(pluginGeneration, model); resolved {
				plugin, ok = pluginGeneration.Get(target.PluginKey)
			}
		}
		if ok && plugin != nil && len(plugin.Meta.UsageSchema) > 0 {
			pricing.BillingUsageSchema = make(map[string]jsplugin.UsageFieldSchema, len(plugin.Meta.UsageSchema))
			for key, field := range plugin.Meta.UsageSchema {
				field.Enum = append([]string(nil), field.Enum...)
				field.Description = maps.Clone(field.Description)
				pricing.BillingUsageSchema[key] = field
			}
			if len(plugin.Meta.UsageExamples) > 0 {
				pricing.BillingUsageExamples = make([]jsplugin.UsageExample, len(plugin.Meta.UsageExamples))
				for index, example := range plugin.Meta.UsageExamples {
					facts := make(map[string]any, len(example.Facts))
					for key, value := range example.Facts {
						facts[key] = value
					}
					pricing.BillingUsageExamples[index] = jsplugin.UsageExample{
						Label: example.Label,
						Facts: facts,
					}
				}
			}
		} else if schema, found := billingexpr.LookupTaskUsageSchema(model); found && len(schema) > 0 {
			// Go 任务适配器注册的 usage schema（kling/happywan 等）同样要随价目表
			// 下发，否则前端无法把 u() 表达式解析成“档位 + 单价”，详情抽屉只剩
			// 档位没有价格。插件 schema 优先（校验路径同序）。
			pricing.BillingUsageSchema = make(map[string]jsplugin.UsageFieldSchema, len(schema))
			for key, field := range schema {
				pricing.BillingUsageSchema[key] = jsplugin.UsageFieldSchema{
					Type: field.Type,
					Unit: field.Unit,
					Enum: append([]string(nil), field.Enum...),
				}
			}
		}
		pricingMap = append(pricingMap, pricing)
	}

	// 防止大更新后数据不通用
	// 2026-09-08:VideoPrice option 迁移为 USD/s 语义,版本号随之变化使既有缓存失效
	if len(pricingMap) > 0 {
		pricingMap[0].PricingVersion = "6be793d2da24eee0e8557ce5bc713f2c0ae3622bc561a55d7dd0db1b690c806b"
	}

	// 刷新缓存映射，供高并发快速查询
	modelEnableGroupsLock.Lock()
	modelEnableGroups = make(map[string][]string)
	modelQuotaTypeMap = make(map[string]int)
	for _, p := range pricingMap {
		modelEnableGroups[p.ModelName] = p.EnableGroup
		modelQuotaTypeMap[p.ModelName] = p.QuotaType
	}
	modelEnableGroupsLock.Unlock()

	// 锚定映射跟随价目表整体重建，保持与 pricingMap 同一代
	priceAnchorLock.Lock()
	priceAnchorMap = anchors
	priceAnchorLock.Unlock()

	lastGetPricingTime = time.Now()
	return nil
}

// GetSupportedEndpointMap 返回全局端点到路径的映射
func GetSupportedEndpointMap() map[string]common.EndpointInfo {
	return supportedEndpointMap
}
