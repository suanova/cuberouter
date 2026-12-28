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
package reasoning

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderGeminiGemini4ThinkingLevels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		model      string
		effort     Effort
		wantLevel  string
		wantEffort Effort
	}{
		{name: "carbon high", model: "gemini-4-carbon", effort: EffortHigh, wantLevel: "high", wantEffort: EffortHigh},
		{name: "neon high", model: "gemini-4-neon", effort: EffortHigh, wantLevel: "high", wantEffort: EffortHigh},
		{name: "carbon low", model: "gemini-4-carbon", effort: EffortLow, wantLevel: "low", wantEffort: EffortLow},
		{name: "neon medium", model: "gemini-4-neon", effort: EffortMedium, wantLevel: "medium", wantEffort: EffortMedium},
		{name: "carbon minimal maps to low", model: "gemini-4-carbon", effort: EffortMinimal, wantLevel: "low", wantEffort: EffortLow},
		{name: "neon minimal maps to low", model: "gemini-4-neon", effort: EffortMinimal, wantLevel: "low", wantEffort: EffortLow},
		{name: "carbon xhigh maps to high", model: "gemini-4-carbon", effort: EffortXHigh, wantLevel: "high", wantEffort: EffortHigh},
		{name: "carbon max maps to high", model: "gemini-4-carbon", effort: EffortMax, wantLevel: "high", wantEffort: EffortHigh},
		{name: "neon xhigh is kept", model: "gemini-4-neon", effort: EffortXHigh, wantLevel: "xhigh", wantEffort: EffortXHigh},
		{name: "neon max maps to xhigh", model: "gemini-4-neon", effort: EffortMax, wantLevel: "xhigh", wantEffort: EffortXHigh},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rendered, err := RenderGemini(tt.model, Intent{Mode: ModeEnabled, Effort: tt.effort}, nil, 0)

			require.NoError(t, err)
			require.NotNil(t, rendered.Config)
			assert.Equal(t, tt.wantLevel, rendered.Config.ThinkingLevel)
			assert.Nil(t, rendered.Config.ThinkingBudget)
			assert.Equal(t, tt.wantEffort, rendered.EffectiveEffort)
		})
	}
}
