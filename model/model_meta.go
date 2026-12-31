package model

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"gorm.io/gorm"
)

const (
	NameRuleExact = iota
	NameRulePrefix
	NameRuleContains
	NameRuleSuffix
)

type BoundChannel struct {
	Name string `json:"name"`
	Type int    `json:"type"`
}

type Model struct {
	Id           int            `json:"id"`
	ModelName    string         `json:"model_name" gorm:"size:128;not null;uniqueIndex:uk_model_name_delete_at,priority:1"`
	Description  string         `json:"description,omitempty" gorm:"type:text"`
	Icon         string         `json:"icon,omitempty" gorm:"type:varchar(128)"`
	Tags         string         `json:"tags,omitempty" gorm:"type:varchar(255)"`
	VendorID     int            `json:"vendor_id,omitempty" gorm:"index"`
	Endpoints    string         `json:"endpoints,omitempty" gorm:"type:text"`
	Status       int            `json:"status" gorm:"default:1"`
	SyncOfficial int            `json:"sync_official" gorm:"default:1"`
	CreatedTime  int64          `json:"created_time" gorm:"bigint"`
	UpdatedTime  int64          `json:"updated_time" gorm:"bigint"`
	DeletedAt    gorm.DeletedAt `json:"-" gorm:"index;uniqueIndex:uk_model_name_delete_at,priority:2"`

	BoundChannels []BoundChannel `json:"bound_channels,omitempty" gorm:"-"`
	EnableGroups  []string       `json:"enable_groups,omitempty" gorm:"-"`
	QuotaTypes    []int          `json:"quota_types,omitempty" gorm:"-"`
	NameRule      int            `json:"name_rule" gorm:"default:0"`

	MatchedModels []string `json:"matched_models,omitempty" gorm:"-"`
	MatchedCount  int      `json:"matched_count,omitempty" gorm:"-"`
}

var ErrModelNameExists = errors.New("模型名称已存在")

func (mi *Model) Insert() error {
	// Both creation paths must check the name inside serializable transactions.
	// The nullable soft-delete column allows multiple active rows in a unique index.
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := checkModelNameAvailable(tx, 0, mi.ModelName); err != nil {
			return err
		}
		return mi.insert(tx)
	}, &sql.TxOptions{Isolation: sql.LevelSerializable})
}

func (mi *Model) insert(tx *gorm.DB) error {
	now := common.GetTimestamp()
	mi.CreatedTime = now
	mi.UpdatedTime = now

	// 保存原始值（因为 Create 后可能被 GORM 的 default 标签覆盖为 1）
	originalStatus := mi.Status
	originalSyncOfficial := mi.SyncOfficial

	// 先创建记录（GORM 会对零值字段应用默认值）
	if err := tx.Create(mi).Error; err != nil {
		return err
	}

	// 使用保存的原始值进行更新，确保零值能正确保存
	return tx.Model(&Model{}).Where("id = ?", mi.Id).Updates(map[string]interface{}{
		"status":        originalStatus,
		"sync_official": originalSyncOfficial,
	}).Error
}

func checkModelNameAvailable(tx *gorm.DB, id int, name string) error {
	var count int64
	if err := tx.Model(&Model{}).Where("model_name = ? AND id <> ?", name, id).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrModelNameExists
	}
	return nil
}

var ErrModelNameInUse = errors.New("An exact model with a channel or pricing cannot be renamed or reassigned.")

// ModelNamesInUse checks exact model names, including disabled channel bindings
// and zero prices. Pattern names are metadata rules, not billing keys.
func ModelNamesInUse(db *gorm.DB, names ...string) (bool, error) {
	if len(names) == 0 {
		return false, nil
	}
	var bindings []Ability
	// Keep the ability query separate from the pricing query even when db
	// already carries a row-lock clause.
	if err := db.Session(&gorm.Session{}).Select("model").Where("model IN ?", names).Limit(1).Find(&bindings).Error; err != nil {
		return false, err
	}
	if len(bindings) > 0 {
		return true, nil
	}
	tables, err := loadPricingMaps(db)
	if err != nil {
		return false, err
	}
	for _, name := range names {
		price := ModelPricing{Name: name, BillingKey: ratio_setting.FormatMatchingModelName(name)}
		for key, entries := range tables {
			// Protect both the effective price and any legacy literal entry.
			if entries[price.entryName(key)] != nil || entries[name] != nil {
				return true, nil
			}
		}
	}
	return false, nil
}

func (mi *Model) Update(version string) error {
	if version == "" {
		return ErrModelMetaConflict
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var current Model
		if err := lockForUpdate(tx).First(&current, mi.Id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrModelMetaConflict
			}
			return err
		}
		// Compare the full row under the same lock as the write. A status
		// toggle or a same-second edit need not change updated_time.
		latest, err := ModelMetaVersion(current.ModelName, current)
		if err != nil {
			return err
		}
		if version != latest {
			return ErrModelMetaConflict
		}
		if err := checkModelNameAvailable(tx, mi.Id, mi.ModelName); err != nil {
			return err
		}
		if current.ModelName == mi.ModelName && current.NameRule == mi.NameRule {
			return mi.update(tx)
		}

		// Validate both sides against persisted state. Changing the match rule
		// must not silently detach an exact record or claim a priced name.
		var names []string
		if current.NameRule == NameRuleExact {
			names = append(names, current.ModelName)
		}
		if mi.NameRule == NameRuleExact {
			names = append(names, mi.ModelName)
		}
		inUse, err := ModelNamesInUse(lockForUpdate(tx), names...)
		if err != nil {
			return err
		}
		if inUse {
			return ErrModelNameInUse
		}
		return mi.update(tx)
	}, &sql.TxOptions{Isolation: sql.LevelSerializable})
}

func (mi *Model) update(tx *gorm.DB) error {
	mi.UpdatedTime = common.GetTimestamp()
	// 使用 Select 强制更新所有字段，包括零值
	return tx.Model(&Model{}).Where("id = ?", mi.Id).
		Select("model_name", "description", "icon", "tags", "vendor_id", "endpoints", "status", "sync_official", "name_rule", "updated_time").
		Updates(mi).Error
}

func (mi *Model) Delete() error {
	return DB.Delete(mi).Error
}

func GetVendorModelCounts() (map[int64]int64, error) {
	var stats []struct {
		VendorID int64
		Count    int64
	}
	if err := DB.Model(&Model{}).
		Select("vendor_id as vendor_id, count(*) as count").
		Group("vendor_id").
		Scan(&stats).Error; err != nil {
		return nil, err
	}
	m := make(map[int64]int64, len(stats))
	for _, s := range stats {
		m[s.VendorID] = s.Count
	}
	return m, nil
}

func GetAllModels(offset int, limit int) ([]*Model, error) {
	models, _, err := SearchModels("", "", "", "", offset, limit)
	return models, err
}

func GetBoundChannelsByModelsMap(modelNames []string) (map[string][]BoundChannel, error) {
	result := make(map[string][]BoundChannel)
	if len(modelNames) == 0 {
		return result, nil
	}
	type row struct {
		Model string
		Name  string
		Type  int
	}
	var rows []row
	err := DB.Table("channels").
		Select("abilities.model as model, channels.name as name, channels.type as type").
		Joins("JOIN abilities ON abilities.channel_id = channels.id").
		Where("abilities.model IN ? AND abilities.enabled = ?", modelNames, true).
		Distinct().
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		result[r.Model] = append(result[r.Model], BoundChannel{Name: r.Name, Type: r.Type})
	}
	return result, nil
}

func normalizeLookupValues(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return normalized
}

func GetPreferredModelOwnerChannelTypes(modelNames []string, groups []string) (map[string]int, error) {
	result := make(map[string]int)
	modelNames = normalizeLookupValues(modelNames)
	if len(modelNames) == 0 {
		return result, nil
	}

	type row struct {
		Model       string
		ChannelType int
	}
	var rows []row

	query := DB.Table("abilities").
		Select("abilities.model as model, channels.type as channel_type").
		Joins("JOIN channels ON abilities.channel_id = channels.id").
		Where("abilities.model IN ? AND abilities.enabled = ? AND channels.status = ?", modelNames, true, common.ChannelStatusEnabled).
		Order("COALESCE(abilities.priority, 0) DESC").
		Order("abilities.weight DESC").
		Order("abilities.channel_id ASC")

	groups = normalizeLookupValues(groups)
	if len(groups) > 0 {
		query = query.Where("abilities."+commonGroupCol+" IN ?", groups)
	}

	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}

	for _, r := range rows {
		if _, ok := result[r.Model]; ok {
			continue
		}
		result[r.Model] = r.ChannelType
	}
	return result, nil
}

func SearchModels(keyword string, vendor string, status string, syncOfficial string, offset int, limit int) ([]*Model, int64, error) {
	var models []*Model
	db := DB.Model(&Model{})
	if keyword != "" {
		like := "%" + keyword + "%"
		db = db.Where("model_name LIKE ? OR description LIKE ? OR tags LIKE ?", like, like, like)
	}
	if vendor != "" {
		if vid, err := strconv.Atoi(vendor); err == nil {
			db = db.Where("models.vendor_id = ?", vid)
		} else {
			db = db.Joins("JOIN vendors ON vendors.id = models.vendor_id").Where("vendors.name LIKE ?", "%"+vendor+"%")
		}
	}
	if statusValue, ok := parseModelStatusFilter(status); ok {
		db = db.Where("models.status = ?", statusValue)
	}
	if syncValue, ok := parseModelSyncFilter(syncOfficial); ok {
		db = db.Where("models.sync_official = ?", syncValue)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := db.Order("models.id DESC").Offset(offset).Limit(limit).Find(&models).Error; err != nil {
		return nil, 0, err
	}
	return models, total, nil
}

// parseModelStatusFilter maps UI/API status values to the models.status column.
// Returns ok=false when no status filter should be applied.
func parseModelStatusFilter(status string) (value int, ok bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "all":
		return 0, false
	case "enabled", "1":
		return 1, true
	case "disabled", "0":
		return 0, true
	default:
		n, err := strconv.Atoi(status)
		if err != nil {
			return 0, false
		}
		return n, true
	}
}

// parseModelSyncFilter maps UI/API sync values to the models.sync_official column.
// Returns ok=false when no sync filter should be applied.
func parseModelSyncFilter(syncOfficial string) (value int, ok bool) {
	switch strings.ToLower(strings.TrimSpace(syncOfficial)) {
	case "", "all":
		return 0, false
	case "yes", "1":
		return 1, true
	case "no", "0":
		return 0, true
	default:
		n, err := strconv.Atoi(syncOfficial)
		if err != nil {
			return 0, false
		}
		return n, true
	}
}

// GetModelByName 按模型名查询。GORM 自动应用 soft-delete 过滤；
// 不存在时返回 gorm.ErrRecordNotFound。
func GetModelByName(name string) (*Model, error) {
	var m Model
	err := DB.Where("model_name = ?", name).First(&m).Error
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// UpdateMetaFields 仅更新传入的 map 字段（白名单由 caller 控制），
// 用于 CSV 导入的 description/updated_time 等元数据写入，避免触碰
// status / sync_official / endpoints / name_rule / vendor_id 等敏感列。
func (mi *Model) UpdateMetaFields(fields map[string]interface{}) error {
	return DB.Model(&Model{}).Where("id = ?", mi.Id).Updates(fields).Error
}
