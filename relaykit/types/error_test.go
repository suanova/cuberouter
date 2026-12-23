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
package types

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestErrOptionWithTransportCauseSurvivesHideErrMsg(t *testing.T) {
	err := NewError(errors.New("dial tcp: lookup api.example.com: i/o timeout"), ErrorCodeDoRequestFailed,
		ErrOptionWithHideErrMsg("upstream error: do request failed"),
		ErrOptionWithTransportCause("dns"),
	)

	assert.Equal(t, ErrorCodeDoRequestFailed, err.GetErrorCode())
	assert.Equal(t, "upstream error: do request failed", err.Error())
	assert.Equal(t, "dns", err.GetTransportCause())

	var nilErr *NewAPIError
	assert.Equal(t, "", nilErr.GetTransportCause())
}

func TestUpstreamStatusProvenance(t *testing.T) {
	parsed := WithOpenAIError(OpenAIError{Message: "rate limited", Code: "rate_limit_exceeded"}, 429)
	assert.Equal(t, 429, parsed.GetUpstreamStatus())
	local := NewOpenAIError(errors.New("local"), ErrorCodeDoRequestFailed, 500)
	assert.Equal(t, 0, local.GetUpstreamStatus())
	cleared := WithOpenAIError(OpenAIError{Message: "local", Code: "bad_request"}, 400, ErrOptionWithoutUpstreamStatus())
	assert.Equal(t, 0, cleared.GetUpstreamStatus())
	claude := WithClaudeError(ClaudeError{Message: "overloaded", Type: "overloaded_error"}, 529)
	assert.Equal(t, 529, claude.GetUpstreamStatus())
}
