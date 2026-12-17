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
package arkasset

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignV4GoldenVector(t *testing.T) {
	now := func() time.Time { return time.Unix(1767225600, 0) }
	headers, err := SignV4(SignRequest{
		Method:    "POST",
		URL:       "https://ark.cn-beijing.volcengineapi.com/?Action=CreateAssetGroup&Version=2024-01-01",
		Headers:   map[string]string{"content-type": "application/json"},
		Body:      `{"Name":"my_figures","ProjectName":"default"}`,
		AccessKey: "AKTEST",
		SecretKey: "SKTEST",
		Region:    "cn-beijing",
		Service:   "ark",
		Timestamp: 1767225600,
	}, now)
	require.NoError(t, err)
	assert.Equal(t, "20260101T000000Z", headers["X-Date"])
	assert.Equal(t, "458cc981944b502580e6b1797b4a5ccb2833fa5744597902bbf01a44edc062c7", headers["X-Content-Sha256"])
	assert.Equal(t, "HMAC-SHA256 Credential=AKTEST/20260101/cn-beijing/ark/request, SignedHeaders=content-type;host;x-content-sha256;x-date, Signature=bc992a47d467ef8860e6ea304fe812a361c74640721ebbe697ca4cfabf560379", headers["Authorization"])
}

func TestSignV4AppliesRegionAndServiceDefaults(t *testing.T) {
	now := func() time.Time { return time.Unix(1767225600, 0) }
	headers, err := SignV4(SignRequest{
		Method:    "POST",
		URL:       "https://example.volcengineapi.com/?Action=GetAsset&Version=2024-01-01",
		Headers:   map[string]string{"content-type": "application/json"},
		Body:      `{}`,
		AccessKey: "AK",
		SecretKey: "SK",
	}, now)
	require.NoError(t, err)
	assert.Contains(t, headers["Authorization"], "/cn-north-1/cv/request")
}

func TestSignV4RejectsInvalidURL(t *testing.T) {
	_, err := SignV4(SignRequest{Method: "POST", URL: "://bad"}, time.Now)
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "invalid Volcengine signing URL"))
}
