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
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// ConsumeOutcome classifies a consume log row for usage-page accounting.
// Settlement failures, abnormal stream settlements, and requests without
// billable usage are failed; everything else (including admin reject reasons
// that still settle normally) is success.
func ConsumeOutcome(settleFailed, abnormalSettled, hasBillableUsage bool) string {
	if settleFailed || abnormalSettled || !hasBillableUsage {
		return model.UsageOutcomeFailed
	}
	return model.UsageOutcomeSuccess
}

// consumeDiscountRatio returns the user×model discount snapshot for the log.
// Missing or invalid values normalize to 1 so new rows always carry an
// explicit ratio while preserving four-decimal discounts such as 0.8575.
func consumeDiscountRatio(relayInfo *relaycommon.RelayInfo) float64 {
	if relayInfo == nil {
		return 1
	}
	return common.NormalizeDiscountRatio(relayInfo.PriceData.GroupRatioInfo.UserModelDiscount)
}
