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
package controller

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseTokenUsageSummaryIDs(t *testing.T) {
	ctx, _ := newAuthenticatedContext(t, "GET", "/api/token/usage-summary?token_ids=3,1,3,2", nil, 7)
	ids, ok := parseTokenUsageSummaryIDs(ctx)
	require.True(t, ok)
	require.Equal(t, []int{3, 1, 2}, ids)

	ctx, _ = newAuthenticatedContext(t, "GET", "/api/token/usage-summary?token_ids=", nil, 7)
	_, ok = parseTokenUsageSummaryIDs(ctx)
	require.False(t, ok)

	ctx, _ = newAuthenticatedContext(t, "GET", "/api/token/usage-summary?token_ids=1,x", nil, 7)
	_, ok = parseTokenUsageSummaryIDs(ctx)
	require.False(t, ok)

	tooMany := make([]string, 0, maxTokenUsageSummaryIDs+1)
	for i := 1; i <= maxTokenUsageSummaryIDs+1; i++ {
		tooMany = append(tooMany, strconv.Itoa(i))
	}
	ctx, _ = newAuthenticatedContext(t, "GET", "/api/token/usage-summary?token_ids="+strings.Join(tooMany, ","), nil, 7)
	_, ok = parseTokenUsageSummaryIDs(ctx)
	require.False(t, ok)
}
