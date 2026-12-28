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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGetBase64ContextCacheKeyDistinguishesSameLengthAndPrefix(t *testing.T) {
	prefix := strings.Repeat("A", 5000)
	first := prefix + "tail-one"
	second := prefix + "tail-two"
	assert.Equal(t, len(first), len(second))

	assert.NotEqual(
		t,
		getBase64ContextCacheKey(first, "image/png"),
		getBase64ContextCacheKey(second, "image/png"),
	)
}

func TestGetBase64ContextCacheKeyIncludesMimeType(t *testing.T) {
	data := "aGVsbG8="

	assert.NotEqual(
		t,
		getBase64ContextCacheKey(data, "image/png"),
		getBase64ContextCacheKey(data, "image/jpeg"),
	)
	assert.Equal(
		t,
		getBase64ContextCacheKey(data, "image/png"),
		getBase64ContextCacheKey(data, "image/png"),
	)
}
