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
	"context"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildOrganizationAssetUpstream(t *testing.T) {
	library := &model.OrganizationAssetLibrary{
		LibraryId:   "wumi-ark",
		Provider:    model.OrganizationAssetLibraryProviderArk,
		AccessKey:   "AKWUMI",
		SecretKey:   "SKWUMI",
		ProjectName: "lib-project",
		Endpoint:    "https://ark.lib.example.com/",
		Region:      "cn-shanghai",
		Qps:         12,
	}

	t.Run("explicit overrides and normalized endpoint", func(t *testing.T) {
		up, apiErr := buildOrganizationAssetUpstream(library, "override-project", "https://ark.override.example.com///", "cn-beijing")
		require.Nil(t, apiErr)
		require.NotNil(t, up)
		assert.Equal(t, "wumi-ark", up.libraryID)
		assert.Equal(t, "org_library:wumi-ark", up.queueKey)
		assert.Equal(t, 0, up.channelID)
		assert.Equal(t, setting.AssetProviderArk, up.provider)
		assert.Equal(t, 12, up.qps)
		assert.Equal(t, "override-project", up.projectName)
		assert.Equal(t, "https://ark.override.example.com", up.endpoint)
		assert.Equal(t, "cn-beijing", up.region)
		require.NotNil(t, up.client)
		assert.Equal(t, "https://ark.override.example.com", up.client.Endpoint)
		assert.Equal(t, "cn-beijing", up.client.Region)
		assert.Equal(t, "override-project", up.client.ProjectName)
		assert.Equal(t, "AKWUMI", up.client.AccessKey)
		assert.Equal(t, "SKWUMI", up.client.SecretKey)
		assert.Same(t, organizationAssetUpstreamHTTPClient, up.client.HTTP)
	})

	t.Run("parameters fall back to library values then setting defaults", func(t *testing.T) {
		up, apiErr := buildOrganizationAssetUpstream(library, "", "", "")
		require.Nil(t, apiErr)
		require.NotNil(t, up)
		assert.Equal(t, "lib-project", up.projectName)
		assert.Equal(t, "https://ark.lib.example.com", up.endpoint)
		assert.Equal(t, "cn-shanghai", up.region)
		assert.Equal(t, 12, up.qps)

		defaults := &model.OrganizationAssetLibrary{
			LibraryId: "defaults-ark",
			AccessKey: "AKDEFAULT",
			SecretKey: "SKDEFAULT",
		}
		up, apiErr = buildOrganizationAssetUpstream(defaults, "  ", "  ", "  ")
		require.Nil(t, apiErr)
		require.NotNil(t, up)
		assert.Equal(t, "org_library:defaults-ark", up.queueKey)
		assert.Equal(t, setting.AssetProviderArk, up.provider)
		assert.Equal(t, setting.DefaultAssetProjectName, up.projectName)
		assert.Equal(t, setting.DefaultAssetEndpoint, up.endpoint)
		assert.Equal(t, setting.DefaultAssetRegion, up.region)
		assert.Equal(t, setting.DefaultAssetQPS, up.qps)
		assert.Equal(t, 8, up.qps)
	})

	t.Run("non-positive qps falls back to default", func(t *testing.T) {
		negativeQPS := *library
		negativeQPS.Qps = -3
		up, apiErr := buildOrganizationAssetUpstream(&negativeQPS, "", "", "")
		require.Nil(t, apiErr)
		require.NotNil(t, up)
		assert.Equal(t, setting.DefaultAssetQPS, up.qps)
	})

	t.Run("empty credential returns upstream unavailable", func(t *testing.T) {
		cases := []struct {
			name      string
			accessKey string
			secretKey string
		}{
			{name: "empty access key", accessKey: "", secretKey: "SKWUMI"},
			{name: "empty secret key", accessKey: "AKWUMI", secretKey: ""},
			{name: "whitespace credential", accessKey: "  ", secretKey: "\t"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				broken := *library
				broken.AccessKey = tc.accessKey
				broken.SecretKey = tc.secretKey
				up, apiErr := buildOrganizationAssetUpstream(&broken, "", "", "")
				assert.Nil(t, up)
				require.NotNil(t, apiErr)
				assert.Equal(t, http.StatusBadGateway, apiErr.Status)
				assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code)
			})
		}
	})

	t.Run("nil library returns upstream unavailable", func(t *testing.T) {
		up, apiErr := buildOrganizationAssetUpstream(nil, "", "", "")
		assert.Nil(t, up)
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusBadGateway, apiErr.Status)
		assert.Equal(t, AssetCodeUpstreamUnavailable, apiErr.Code)
	})
}

func TestResolveAssetUpstreamUsesChannelQueueKey(t *testing.T) {
	fixture := setupAssetServiceTest(t)
	group := fixture.seedAssetGroup(t, testAssetUserA, "group-1", "g")

	up, apiErr := resolveAssetUpstream()
	require.Nil(t, apiErr)
	require.NotNil(t, up)
	assert.Equal(t, 54, up.channelID)
	assert.Equal(t, "channel:54", up.queueKey)

	groupUp, apiErr := resolveAssetUpstreamForGroup(context.Background(), group)
	require.Nil(t, apiErr)
	require.NotNil(t, groupUp)
	assert.Equal(t, 54, groupUp.channelID)
	assert.Equal(t, "channel:54", groupUp.queueKey)
}

func TestOrganizationAssetEndpointPolicyIsUnconditional(t *testing.T) {
	fetchSetting := system_setting.GetFetchSetting()
	original := *fetchSetting
	t.Cleanup(func() { *fetchSetting = original })
	fetchSetting.EnableSSRFProtection = false
	fetchSetting.AllowPrivateIp = true

	client := newOrganizationAssetUpstreamHTTPClient()
	for _, endpoint := range []string{
		"https://127.0.0.1/",
		"https://10.0.0.1/",
		"https://169.254.169.254/",
		"https://[::1]/",
		"https://localhost/",
	} {
		t.Run(endpoint, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, endpoint, nil)
			require.NoError(t, err)
			resp, err := client.Do(req)
			require.Error(t, err)
			assert.Nil(t, resp)
			assert.Contains(t, err.Error(), "private IP address not allowed")
		})
	}

	nextCalled := false
	roundTripper := &organizationAssetEndpointRoundTripper{
		next: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			nextCalled = true
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: req}, nil
		}),
	}
	req, err := http.NewRequest(http.MethodPost, "https://93.184.216.34/", nil)
	require.NoError(t, err)
	resp, err := roundTripper.RoundTrip(req)
	require.NoError(t, err)
	assert.True(t, nextCalled)
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
}
