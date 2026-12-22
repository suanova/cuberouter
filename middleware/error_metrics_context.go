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
package middleware

import (
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/gin-gonic/gin"
)

const (
	contextKeyRequestErrorCode        = "perf_request_error_code"
	contextKeyRequestErrorAttribution = "perf_request_error_attribution"
)

// SetRequestErrorCode stores an error code for the RelayCapacity fallback
// classifier when a middleware aborts before controller.Relay runs.
func SetRequestErrorCode(c *gin.Context, code string) {
	if c == nil || code == "" {
		return
	}
	c.Set(contextKeyRequestErrorCode, code)
}

// SetRequestErrorAttribution marks the final error attribution for a failed
// request. RelayCapacity records it once after the handler returns.
func SetRequestErrorAttribution(c *gin.Context, attr errattribution.Attribution) {
	if c == nil {
		return
	}
	c.Set(contextKeyRequestErrorAttribution, attr)
}

func requestErrorCode(c *gin.Context) string {
	if c == nil {
		return ""
	}
	return c.GetString(contextKeyRequestErrorCode)
}

func requestErrorAttribution(c *gin.Context) (errattribution.Attribution, bool) {
	if c == nil {
		return errattribution.Attribution{}, false
	}
	value, ok := c.Get(contextKeyRequestErrorAttribution)
	if !ok {
		return errattribution.Attribution{}, false
	}
	attr, ok := value.(errattribution.Attribution)
	return attr, ok
}
