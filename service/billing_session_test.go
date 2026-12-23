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
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBillingSessionTokenQuotaTxHelpersRespectUnlimitedToken(t *testing.T) {
	_, member, organization := createOrganizationTokenTestOrg(t)
	limitedToken, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "tx-limited-key", ExpiredTime: -1, RemainQuota: 100})
	require.NoError(t, err)
	unlimitedToken, err := insertOrganizationTokenForTest(t, organization, member, OrganizationTokenRequest{Name: "tx-unlimited-key", ExpiredTime: -1, UnlimitedQuota: true})
	require.NoError(t, err)

	limitedRelayInfo := organizationBillingRelayInfo(limitedToken, organization.Id)
	require.NoError(t, model.DB.Transaction(func(tx *gorm.DB) error {
		deducted, err := DecreaseTokenQuotaTx(tx, limitedRelayInfo, 40)
		require.NoError(t, err)
		require.Equal(t, 40, deducted)
		refunded, err := IncreaseTokenQuotaTx(tx, limitedRelayInfo, 15)
		require.NoError(t, err)
		require.Equal(t, 15, refunded)
		return nil
	}))
	storedLimited, err := model.GetTokenById(limitedToken.Id)
	require.NoError(t, err)
	require.Equal(t, 75, storedLimited.RemainQuota)
	require.Equal(t, 25, storedLimited.UsedQuota)

	unlimitedRelayInfo := organizationBillingRelayInfo(unlimitedToken, organization.Id)
	require.NoError(t, model.DB.Transaction(func(tx *gorm.DB) error {
		deducted, err := DecreaseTokenQuotaTx(tx, unlimitedRelayInfo, 40)
		require.NoError(t, err)
		require.Zero(t, deducted)
		refunded, err := IncreaseTokenQuotaTx(tx, unlimitedRelayInfo, 15)
		require.NoError(t, err)
		require.Zero(t, refunded)
		return nil
	}))
	storedUnlimited, err := model.GetTokenById(unlimitedToken.Id)
	require.NoError(t, err)
	require.Zero(t, storedUnlimited.RemainQuota)
	require.Equal(t, 25, storedUnlimited.UsedQuota)
}

func TestPreConsumeTokenQuotaInsufficientReturnsSentinel(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	model.DB = db
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
	})
	token := &model.Token{UserId: 1, Key: "insufficient-token-key", Name: "limited", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 10, UnlimitedQuota: false}
	require.NoError(t, db.Create(token).Error)

	err = PreConsumeTokenQuota(&relaycommon.RelayInfo{TokenId: token.Id, TokenKey: token.Key}, 100)
	require.ErrorIs(t, err, ErrInsufficientTokenQuota)
	require.Contains(t, err.Error(), "token quota is not enough, token remain quota:")
}

func TestBillingSessionReserveTokenMapsGatewayErrors(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	model.DB = db
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
	})
	token := &model.Token{UserId: 1, Key: "reserve-token-key", Name: "limited", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 10}
	require.NoError(t, db.Create(token).Error)
	session := &BillingSession{relayInfo: &relaycommon.RelayInfo{TokenId: token.Id, TokenKey: token.Key}}

	err = session.reserveToken(100)
	var apiErr *types.NewAPIError
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, types.ErrorCodePreConsumeTokenQuotaFailed, apiErr.GetErrorCode())

	require.NoError(t, db.Migrator().DropTable(&model.Token{}))
	err = session.reserveToken(100)
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, types.ErrorCodeUpdateDataError, apiErr.GetErrorCode())
}
