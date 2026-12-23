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
package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/stretchr/testify/assert"
)

func TestMidjourneyUpstreamErrorAttribution(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		resp     *dto.MidjourneyResponse
		upload   bool
		want     errattribution.Attribution
		wantFail bool
	}{
		{
			name:     "http error status",
			status:   502,
			resp:     &dto.MidjourneyResponse{Code: 1},
			want:     errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "502"},
			wantFail: true,
		},
		{
			name:   "success",
			status: 200,
			resp:   &dto.MidjourneyResponse{Code: 1},
		},
		{
			name:   "task exists",
			status: 200,
			resp:   &dto.MidjourneyResponse{Code: 21},
		},
		{
			name:   "queued",
			status: 200,
			resp:   &dto.MidjourneyResponse{Code: 22},
		},
		{
			name:   "upload empty response",
			status: 200,
			resp:   &dto.MidjourneyResponse{},
			upload: true,
		},
		{
			name:     "non-upload zero code is an error",
			status:   200,
			resp:     &dto.MidjourneyResponse{},
			want:     errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "response", Code: "midjourney_error"},
			wantFail: true,
		},
		{
			name:     "provider error code",
			status:   200,
			resp:     &dto.MidjourneyResponse{Code: 23, Description: "queue full"},
			want:     errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "response", Code: "midjourney_error"},
			wantFail: true,
		},
		{
			name:     "http error status wins over provider code",
			status:   400,
			resp:     &dto.MidjourneyResponse{Code: 24},
			want:     errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "400"},
			wantFail: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, failed := midjourneyUpstreamErrorAttribution(tc.status, tc.resp, tc.upload)
			assert.Equal(t, tc.wantFail, failed)
			assert.Equal(t, tc.want, got)
		})
	}
}
