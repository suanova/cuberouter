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
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"

	"gorm.io/gorm"
)

var (
	ErrOrganizationAssetLibraryNotFound = errors.New("asset library not found")
	ErrOrganizationAssetLibraryInUse    = errors.New("asset library still has assets")
	ErrOrganizationAssetLibraryConflict = errors.New("asset library id conflict")
)

// organizationAssetEndpointProtection 是组织素材库 endpoint 的无条件目标策略：
// 不论全局 Fetch 设置是否关闭或允许私网，组织库 endpoint 都不允许回环、私网、
// 链路本地及保留地址，域名解析出的所有 IP 也必须满足同一策略。
func organizationAssetEndpointProtection() *common.SSRFProtection {
	return &common.SSRFProtection{
		AllowPrivateIp:         false,
		DomainFilterMode:       false,
		IpFilterMode:           false,
		ApplyIPFilterForDomain: true,
	}
}

type organizationAssetLibraryConflictError struct {
	message string
}

func (e *organizationAssetLibraryConflictError) Error() string {
	return e.message
}

func (e *organizationAssetLibraryConflictError) Unwrap() error {
	return ErrOrganizationAssetLibraryConflict
}

func newOrganizationAssetLibraryConflictError(format string, args ...any) error {
	return &organizationAssetLibraryConflictError{message: fmt.Sprintf(format, args...)}
}

type OrganizationAssetLibraryView struct {
	Id              int    `json:"id"`
	LibraryId       string `json:"library_id"`
	Provider        string `json:"provider"`
	AccessKeyMasked string `json:"access_key_masked"`
	SecretKeyMasked string `json:"secret_key_masked"`
	ProjectName     string `json:"project_name"`
	Endpoint        string `json:"endpoint"`
	Region          string `json:"region"`
	Qps             int    `json:"qps"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

type OrganizationAssetLibraryInput struct {
	LibraryId   string
	AccessKey   string
	SecretKey   string
	ProjectName string
	Endpoint    string
	Region      string
	Qps         int
}

type OrganizationAssetLibrarySummary struct {
	LibraryId   string `json:"library_id"`
	ProjectName string `json:"project_name"`
}

type OrganizationMemberAssetLibrariesView struct {
	LibraryIds []string                          `json:"library_ids"`
	Available  []OrganizationAssetLibrarySummary `json:"available"`
}

// MaskAssetCredential hides an AK/SK value while keeping a short prefix and
// suffix for identification. Short values are fully masked.
func MaskAssetCredential(value string) string {
	if len(value) <= 8 {
		return "****"
	}
	return value[:4] + "****" + value[len(value)-4:]
}

func ListOrganizationAssetLibrariesForActor(operatorUserId, organizationId int, accessMode string) ([]OrganizationAssetLibraryView, error) {
	if operatorUserId <= 0 || organizationId <= 0 {
		return nil, errors.New("invalid organization request")
	}
	actor, err := GetOrganizationActorContextForAccessMode(operatorUserId, organizationId, accessMode, accessMode == OrganizationAccessModeAdmin)
	if err != nil {
		return nil, err
	}
	if !actor.Capabilities.CanViewOrganizationWideData {
		return nil, errors.New("permission denied")
	}
	libraries, err := model.ListOrganizationAssetLibraries(organizationId)
	if err != nil {
		return nil, err
	}
	views := make([]OrganizationAssetLibraryView, 0, len(libraries))
	for i := range libraries {
		views = append(views, organizationAssetLibraryView(&libraries[i]))
	}
	return views, nil
}

func CreateOrganizationAssetLibrary(operatorUserId, organizationId int, accessMode string, input OrganizationAssetLibraryInput, auditMetadata ...OrganizationAuditRequestMetadata) (*OrganizationAssetLibraryView, error) {
	if operatorUserId <= 0 || organizationId <= 0 {
		return nil, errors.New("invalid organization request")
	}
	libraryId := strings.TrimSpace(input.LibraryId)
	if err := model.ValidateOrganizationAssetLibraryID(libraryId); err != nil {
		return nil, err
	}
	accessKey := strings.TrimSpace(input.AccessKey)
	if accessKey == "" {
		return nil, errors.New("access key is required")
	}
	if len(accessKey) > 255 {
		return nil, errors.New("access key must be at most 255 characters")
	}
	secretKey := strings.TrimSpace(input.SecretKey)
	if secretKey == "" {
		return nil, errors.New("secret key is required")
	}
	if len(secretKey) > 255 {
		return nil, errors.New("secret key must be at most 255 characters")
	}
	projectName, endpoint, region, qps, err := normalizeOrganizationAssetLibraryFields(input.ProjectName, input.Endpoint, input.Region, input.Qps)
	if err != nil {
		return nil, err
	}

	now := common.GetTimestamp()
	library := &model.OrganizationAssetLibrary{
		OrganizationId: organizationId,
		LibraryId:      libraryId,
		Provider:       model.OrganizationAssetLibraryProviderArk,
		AccessKey:      accessKey,
		SecretKey:      secretKey,
		ProjectName:    projectName,
		Endpoint:       endpoint,
		Region:         region,
		Qps:            qps,
		CreatedBy:      operatorUserId,
		UpdatedBy:      operatorUserId,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		organization, decision, err := lockedOrganizationManagementDecisionWithTx(tx, operatorUserId, organizationId, accessMode, OrganizationCapabilityManageOrganizationAssetLibraries)
		if err != nil {
			return err
		}
		platformRaw, err := model.LockOptionValue(tx, setting.AssetProviderChannelsKey)
		if err != nil {
			return err
		}
		platformChannels, err := setting.ParseAssetProviderChannels(platformRaw)
		if err != nil {
			return fmt.Errorf("failed to parse platform asset provider channels: %w", err)
		}
		if len(organizationAssetLibraryIDConflictsFromIDs(platformChannels, []string{libraryId})) > 0 {
			return newOrganizationAssetLibraryConflictError("asset library id %q conflicts with platform asset provider channels", libraryId)
		}
		var existing int64
		if err := tx.Model(&model.OrganizationAssetLibrary{}).Where("library_id = ?", libraryId).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			return newOrganizationAssetLibraryConflictError("asset library id %q already exists", libraryId)
		}
		if err := tx.Create(library).Error; err != nil {
			if model.IsDuplicateKeyError(tx, err) {
				return newOrganizationAssetLibraryConflictError("asset library id %q already exists", libraryId)
			}
			return err
		}
		snapshot := organizationAssetLibraryAuditSnapshot(library)
		return recordOrganizationAudit(tx, organization, operatorUserId, decision.Role, organizationAuditActionAssetLibraryCreate, "asset_library", library.Id, nil, snapshot, organizationAuditReasonAssetLibraryCreate, auditMetadata...)
	})
	if err != nil {
		return nil, err
	}
	view := organizationAssetLibraryView(library)
	return &view, nil
}

func UpdateOrganizationAssetLibrary(operatorUserId, organizationId int, accessMode string, libraryId string, input OrganizationAssetLibraryInput, auditMetadata ...OrganizationAuditRequestMetadata) (*OrganizationAssetLibraryView, error) {
	if operatorUserId <= 0 || organizationId <= 0 {
		return nil, errors.New("invalid organization request")
	}
	libraryId = strings.TrimSpace(libraryId)
	if libraryId == "" {
		return nil, errors.New("invalid asset library id")
	}
	if requestedId := strings.TrimSpace(input.LibraryId); requestedId != "" && requestedId != libraryId {
		return nil, errors.New("asset library id cannot be changed")
	}
	projectName, endpoint, region, qps, err := normalizeOrganizationAssetLibraryFields(input.ProjectName, input.Endpoint, input.Region, input.Qps)
	if err != nil {
		return nil, err
	}
	accessKey := strings.TrimSpace(input.AccessKey)
	secretKey := strings.TrimSpace(input.SecretKey)
	if (accessKey == "") != (secretKey == "") {
		return nil, errors.New("access key and secret key must be provided together")
	}
	credentialsChanged := accessKey != ""
	if credentialsChanged {
		if len(accessKey) > 255 {
			return nil, errors.New("access key must be at most 255 characters")
		}
		if len(secretKey) > 255 {
			return nil, errors.New("secret key must be at most 255 characters")
		}
	}

	now := common.GetTimestamp()
	var view OrganizationAssetLibraryView
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		organization, decision, err := lockedOrganizationManagementDecisionWithTx(tx, operatorUserId, organizationId, accessMode, OrganizationCapabilityManageOrganizationAssetLibraries)
		if err != nil {
			return err
		}
		library, err := getOrganizationAssetLibraryWithTx(tx, organizationId, libraryId)
		if err != nil {
			return err
		}
		previousEndpoint := strings.TrimSpace(library.Endpoint)
		if previousEndpoint == "" {
			previousEndpoint = setting.DefaultAssetEndpoint
		}
		if endpoint != normalizeAssetEndpoint(previousEndpoint) && !credentialsChanged {
			return errors.New("access key and secret key are required when changing endpoint")
		}
		before := organizationAssetLibraryAuditSnapshot(library)
		before["credentials_changed"] = credentialsChanged

		updates := map[string]any{
			"project_name": projectName,
			"endpoint":     endpoint,
			"region":       region,
			"qps":          qps,
			"updated_by":   operatorUserId,
			"updated_at":   now,
		}
		if credentialsChanged {
			updates["access_key"] = accessKey
			updates["secret_key"] = secretKey
		}
		updateResult := tx.Model(&model.OrganizationAssetLibrary{}).
			Where("organization_id = ? AND library_id = ? AND deleted_at = 0", organizationId, libraryId).
			Updates(updates)
		if updateResult.Error != nil {
			return updateResult.Error
		}
		if updateResult.RowsAffected == 0 {
			// MySQL 对值未变化的 UPDATE 返回 0；重新按当前读确认库仍存活，
			// 避免把并发软删误当成幂等成功。
			if _, err := getOrganizationAssetLibraryWithTx(tx, organizationId, libraryId); err != nil {
				return err
			}
		}

		library.ProjectName = projectName
		library.Endpoint = endpoint
		library.Region = region
		library.Qps = qps
		library.UpdatedBy = operatorUserId
		library.UpdatedAt = now
		if credentialsChanged {
			library.AccessKey = accessKey
			library.SecretKey = secretKey
		}
		after := organizationAssetLibraryAuditSnapshot(library)
		after["credentials_changed"] = credentialsChanged
		if err := recordOrganizationAudit(tx, organization, operatorUserId, decision.Role, organizationAuditActionAssetLibraryUpdate, "asset_library", library.Id, before, after, organizationAuditReasonAssetLibraryUpdate, auditMetadata...); err != nil {
			return err
		}
		view = organizationAssetLibraryView(library)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &view, nil
}

func DeleteOrganizationAssetLibrary(operatorUserId, organizationId int, accessMode string, libraryId string, force bool, auditMetadata ...OrganizationAuditRequestMetadata) error {
	if operatorUserId <= 0 || organizationId <= 0 {
		return errors.New("invalid organization request")
	}
	libraryId = strings.TrimSpace(libraryId)
	if libraryId == "" {
		return errors.New("invalid asset library id")
	}
	now := common.GetTimestamp()
	return model.DB.Transaction(func(tx *gorm.DB) error {
		organization, decision, err := lockedOrganizationManagementDecisionWithTx(tx, operatorUserId, organizationId, accessMode, OrganizationCapabilityManageOrganizationAssetLibraries)
		if err != nil {
			return err
		}
		library, err := getOrganizationAssetLibraryWithTx(tx, organizationId, libraryId)
		if err != nil {
			return err
		}
		var assetCount int64
		if err := tx.Model(&model.Asset{}).Where("library_id = ? AND deleted_at = 0", libraryId).Count(&assetCount).Error; err != nil {
			return err
		}
		if assetCount > 0 && !force {
			return ErrOrganizationAssetLibraryInUse
		}
		before := organizationAssetLibraryAuditSnapshot(library)
		before["force"] = force
		before["asset_count"] = assetCount
		deleteResult := tx.Model(&model.OrganizationAssetLibrary{}).
			Where("organization_id = ? AND library_id = ? AND deleted_at = 0", organizationId, libraryId).
			Updates(map[string]any{
				"deleted_at": now,
				"updated_at": now,
			})
		if deleteResult.Error != nil {
			return deleteResult.Error
		}
		if deleteResult.RowsAffected == 0 {
			return ErrOrganizationAssetLibraryNotFound
		}

		var members []model.OrganizationMember
		if err := tx.Select("id", "asset_libraries").Where("organization_id = ?", organizationId).Find(&members).Error; err != nil {
			return err
		}
		for i := range members {
			assigned := model.ParseMemberAssetLibraries(members[i].AssetLibraries)
			remaining := make([]string, 0, len(assigned))
			removed := false
			for _, id := range assigned {
				if id == libraryId {
					removed = true
					continue
				}
				remaining = append(remaining, id)
			}
			if !removed {
				continue
			}
			if err := tx.Model(&model.OrganizationMember{}).
				Where("id = ?", members[i].Id).
				Update("asset_libraries", model.MarshalMemberAssetLibraries(remaining)).Error; err != nil {
				return err
			}
		}

		return recordOrganizationAudit(tx, organization, operatorUserId, decision.Role, organizationAuditActionAssetLibraryDelete, "asset_library", library.Id, before, nil, organizationAuditReasonAssetLibraryDelete, auditMetadata...)
	})
}

// GetOrganizationMemberAssetLibraries 读取成员已分配的组织素材库与本组织现存库摘要。
// 与成员名单同权限：只有能看到全组织数据的人读得到。library_ids 是存储分配与现存组织库
// 的交集（排序去重，已删除的库自动忽略）；available 是本组织全部现存库（按 library_id 排序）。
func GetOrganizationMemberAssetLibraries(operatorUserId, organizationId int, accessMode string, targetUserId int) (*OrganizationMemberAssetLibrariesView, error) {
	if operatorUserId <= 0 || organizationId <= 0 || targetUserId <= 0 {
		return nil, errors.New("invalid organization member request")
	}
	actor, err := GetOrganizationActorContextForAccessMode(operatorUserId, organizationId, accessMode, true)
	if err != nil {
		return nil, err
	}
	if !actor.Capabilities.CanViewOrganizationWideData {
		return nil, errors.New("permission denied")
	}
	var member struct {
		AssetLibraries sql.NullString
	}
	if err := model.DB.Model(&model.OrganizationMember{}).
		Select("asset_libraries").
		Where("organization_id = ? AND user_id = ? AND status = ?", organizationId, targetUserId, model.OrganizationMemberStatusActive).
		First(&member).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("active organization member required")
		}
		return nil, err
	}
	libraries, err := model.ListOrganizationAssetLibraries(organizationId)
	if err != nil {
		return nil, err
	}
	available := make([]OrganizationAssetLibrarySummary, 0, len(libraries))
	existing := make(map[string]struct{}, len(libraries))
	for i := range libraries {
		available = append(available, OrganizationAssetLibrarySummary{
			LibraryId:   libraries[i].LibraryId,
			ProjectName: libraries[i].ProjectName,
		})
		existing[libraries[i].LibraryId] = struct{}{}
	}
	sort.Slice(available, func(i, j int) bool { return available[i].LibraryId < available[j].LibraryId })
	libraryIds := make([]string, 0, len(available))
	for _, id := range model.ParseMemberAssetLibraries(member.AssetLibraries.String) {
		if _, ok := existing[id]; ok {
			libraryIds = append(libraryIds, id)
		}
	}
	sort.Strings(libraryIds)
	return &OrganizationMemberAssetLibrariesView{LibraryIds: libraryIds, Available: available}, nil
}

// UpdateOrganizationMemberAssetLibraries 全量替换成员的组织素材库分配（空列表即取消全部权限）。
// 每个库 ID 必须是本组织现存素材库。素材库分配是授权动作，允许分配给本组织任意 active
// 成员（含 owner/admin/自己），不复用降权类动作的 ensureOrganizationMemberTargetAllowed。
func UpdateOrganizationMemberAssetLibraries(operatorUserId, organizationId int, accessMode string, targetUserId int, libraryIds []string, auditMetadata ...OrganizationAuditRequestMetadata) error {
	if operatorUserId <= 0 || organizationId <= 0 || targetUserId <= 0 {
		return errors.New("invalid organization member request")
	}
	if err := model.ValidateMemberAssetLibraries(libraryIds); err != nil {
		return err
	}
	requested := make([]string, 0, len(libraryIds))
	seen := make(map[string]struct{}, len(libraryIds))
	for _, id := range libraryIds {
		trimmed := strings.TrimSpace(id)
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		requested = append(requested, trimmed)
	}
	sort.Strings(requested)
	var after []string
	if len(requested) > 0 {
		after = requested
	}
	raw := model.MarshalMemberAssetLibraries(requested)
	return model.DB.Transaction(func(tx *gorm.DB) error {
		organization, decision, err := lockedOrganizationManagementDecisionWithTx(tx, operatorUserId, organizationId, accessMode, OrganizationCapabilityManageMemberAssetLibraries)
		if err != nil {
			return err
		}
		var target struct {
			Id             int
			AssetLibraries sql.NullString
		}
		if err := model.LockForUpdate(tx).Model(&model.OrganizationMember{}).
			Select("id", "asset_libraries").
			Where("organization_id = ? AND user_id = ? AND status = ?", organizationId, targetUserId, model.OrganizationMemberStatusActive).
			First(&target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("active organization member required")
			}
			return err
		}
		var libraries []model.OrganizationAssetLibrary
		if err := tx.Where("organization_id = ? AND deleted_at = 0", organizationId).Find(&libraries).Error; err != nil {
			return err
		}
		live := make(map[string]struct{}, len(libraries))
		for i := range libraries {
			live[libraries[i].LibraryId] = struct{}{}
		}
		for _, id := range requested {
			if _, ok := live[id]; !ok {
				return fmt.Errorf("unknown asset library: %s", id)
			}
		}
		before := model.ParseMemberAssetLibraries(target.AssetLibraries.String)
		sort.Strings(before)
		if err := tx.Model(&model.OrganizationMember{}).Where("id = ?", target.Id).Update("asset_libraries", raw).Error; err != nil {
			return err
		}
		return recordOrganizationAudit(tx, organization, operatorUserId, decision.Role, organizationAuditActionMemberAssetLibrariesUpdate, "member", target.Id, before, after, organizationAuditReasonMemberAssetLibrariesUpdate, auditMetadata...)
	})
}

func getOrganizationAssetLibraryWithTx(tx *gorm.DB, organizationId int, libraryId string) (*model.OrganizationAssetLibrary, error) {
	var library model.OrganizationAssetLibrary
	if err := model.LockForUpdate(tx).Where("organization_id = ? AND library_id = ? AND deleted_at = 0", organizationId, libraryId).First(&library).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrOrganizationAssetLibraryNotFound
		}
		return nil, err
	}
	return &library, nil
}

func normalizeOrganizationAssetLibraryFields(projectName, endpoint, region string, qps int) (string, string, string, int, error) {
	projectName = strings.TrimSpace(projectName)
	if projectName == "" {
		projectName = setting.DefaultAssetProjectName
	}
	if utf8.RuneCountInString(projectName) > 191 {
		return "", "", "", 0, errors.New("asset library project name must be at most 191 characters")
	}
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		endpoint = setting.DefaultAssetEndpoint
	}
	endpoint = normalizeAssetEndpoint(endpoint)
	parsedEndpoint, err := url.Parse(endpoint)
	if err != nil || parsedEndpoint.Scheme != "https" || parsedEndpoint.Host == "" || parsedEndpoint.User != nil {
		return "", "", "", 0, errors.New("asset library endpoint must be a valid https URL")
	}
	if utf8.RuneCountInString(endpoint) > 255 {
		return "", "", "", 0, errors.New("asset library endpoint must be at most 255 characters")
	}
	if endpoint != setting.DefaultAssetEndpoint {
		if err := organizationAssetEndpointProtection().ValidateURL(endpoint); err != nil {
			return "", "", "", 0, errors.New("asset library endpoint host is not allowed")
		}
	}
	region = strings.TrimSpace(region)
	if region == "" {
		region = setting.DefaultAssetRegion
	}
	if utf8.RuneCountInString(region) > 64 {
		return "", "", "", 0, errors.New("asset library region must be at most 64 characters")
	}
	if qps == 0 {
		qps = setting.DefaultAssetQPS
	}
	if qps < 0 {
		return "", "", "", 0, errors.New("asset library qps must be positive")
	}
	return projectName, endpoint, region, qps, nil
}

func organizationAssetLibraryView(library *model.OrganizationAssetLibrary) OrganizationAssetLibraryView {
	return OrganizationAssetLibraryView{
		Id:              library.Id,
		LibraryId:       library.LibraryId,
		Provider:        library.Provider,
		AccessKeyMasked: MaskAssetCredential(library.AccessKey),
		SecretKeyMasked: MaskAssetCredential(library.SecretKey),
		ProjectName:     library.ProjectName,
		Endpoint:        library.Endpoint,
		Region:          library.Region,
		Qps:             library.Qps,
		CreatedAt:       library.CreatedAt,
		UpdatedAt:       library.UpdatedAt,
	}
}

func organizationAssetLibraryAuditSnapshot(library *model.OrganizationAssetLibrary) map[string]any {
	return map[string]any{
		"library_id":   library.LibraryId,
		"provider":     library.Provider,
		"project_name": library.ProjectName,
		"endpoint":     library.Endpoint,
		"region":       library.Region,
		"qps":          library.Qps,
	}
}
