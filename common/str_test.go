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
package common

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestLocalLogPreviewKeepsValidUTF8AtBoundary(t *testing.T) {
	oldDebug := DebugEnabled
	DebugEnabled = false
	t.Cleanup(func() { DebugEnabled = oldDebug })

	content := strings.Repeat("a", LocalLogContentLimit-1) + "温度"

	preview := LocalLogPreview(content)

	assert.True(t, utf8.ValidString(preview))
	assert.Contains(t, preview, "[truncated, original_length=")
}

func TestBoundedLogPreviewIgnoresDebugLogging(t *testing.T) {
	oldDebug := DebugEnabled
	DebugEnabled = true
	t.Cleanup(func() { DebugEnabled = oldDebug })

	content := strings.Repeat("a", 60) + "温度"
	preview := BoundedLogPreview(content, 64)

	assert.True(t, utf8.ValidString(preview))
	assert.LessOrEqual(t, len(preview), 64)
	assert.Contains(t, preview, "[truncated, original_length=66, limit=64]")
}

func TestBoundedLogPreviewKeepsTinyLimitWithinBounds(t *testing.T) {
	content := strings.Repeat("a", 7) + "温度"
	preview := BoundedLogPreview(content, 8)

	assert.True(t, utf8.ValidString(preview))
	assert.LessOrEqual(t, len(preview), 8)
	assert.NotContains(t, preview, "truncated")
}
