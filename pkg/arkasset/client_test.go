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
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	client := NewClient(server.URL, "cn-beijing", "proj", "AKTEST", "SKTEST", server.Client())
	client.now = func() time.Time { return time.Unix(1767225600, 0) }
	return client
}

func writeEnvelope(t *testing.T, w http.ResponseWriter, status int, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, err := w.Write([]byte(body))
	require.NoError(t, err)
}

func TestClientCreateAssetSignsRequestAndParsesResult(t *testing.T) {
	var captured *http.Request
	var capturedBody []byte
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		captured = r.Clone(context.Background())
		capturedBody, _ = io.ReadAll(r.Body)
		writeEnvelope(t, w, http.StatusOK, `{"ResponseMetadata":{"RequestId":"req-1"},"Result":{"Id":"asset-1"}}`)
	})

	id, err := client.CreateAsset(t.Context(), CreateAssetRequest{
		GroupID:   "proj-group",
		AssetType: "Image",
		URL:       "https://example.com/a.png",
		Name:      "pic",
	})
	require.NoError(t, err)
	assert.Equal(t, "asset-1", id)

	require.NotNil(t, captured)
	assert.Equal(t, http.MethodPost, captured.Method)
	assert.Equal(t, "/", captured.URL.Path)
	assert.Equal(t, "CreateAsset", captured.URL.Query().Get("Action"))
	assert.Equal(t, "2024-01-01", captured.URL.Query().Get("Version"))
	assert.Equal(t, "application/json", captured.Header.Get("Content-Type"))
	assert.Equal(t, "20260101T000000Z", captured.Header.Get("X-Date"))
	assert.NotEmpty(t, captured.Header.Get("X-Content-Sha256"))

	signed := SignRequest{
		Method:    http.MethodPost,
		URL:       "http://" + captured.Host + "/?" + captured.URL.RawQuery,
		Headers:   map[string]string{"content-type": "application/json"},
		Body:      string(capturedBody),
		AccessKey: "AKTEST",
		SecretKey: "SKTEST",
		Region:    "cn-beijing",
		Service:   Service,
	}
	expectedHeaders, err := SignV4(signed, client.now)
	require.NoError(t, err)
	assert.Equal(t, expectedHeaders["Authorization"], captured.Header.Get("Authorization"))
	assert.Equal(t, expectedHeaders["X-Content-Sha256"], captured.Header.Get("X-Content-Sha256"))

	var payload map[string]any
	require.NoError(t, common.Unmarshal(capturedBody, &payload))
	assert.Equal(t, "proj-group", payload["GroupId"])
	assert.Equal(t, "Image", payload["AssetType"])
	assert.Equal(t, "https://example.com/a.png", payload["URL"])
	assert.Equal(t, "pic", payload["Name"])
	assert.Equal(t, "proj", payload["ProjectName"])
}

func TestClientCreateAssetGroupBody(t *testing.T) {
	var body []byte
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		writeEnvelope(t, w, http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"group-1"}}`)
	})

	id, err := client.CreateAssetGroup(t.Context(), "my_figures")
	require.NoError(t, err)
	assert.Equal(t, "group-1", id)
	var payload map[string]any
	require.NoError(t, common.Unmarshal(body, &payload))
	assert.Equal(t, "my_figures", payload["Name"])
	assert.Equal(t, "proj", payload["ProjectName"])
}

func TestClientErrors(t *testing.T) {
	t.Run("http 500 envelope error", func(t *testing.T) {
		client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			writeEnvelope(t, w, http.StatusInternalServerError, `{"ResponseMetadata":{"RequestId":"req-2","Error":{"Code":"InternalServiceError","Message":"boom"}}}`)
		})
		_, err := client.CreateAssetGroup(t.Context(), "g")
		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, 500, apiErr.HTTPStatus)
		assert.Equal(t, "InternalServiceError", apiErr.Code)
		assert.Equal(t, "boom", apiErr.Message)
		assert.Equal(t, "req-2", apiErr.RequestID)
	})

	t.Run("http 200 metadata error", func(t *testing.T) {
		client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			writeEnvelope(t, w, http.StatusOK, `{"ResponseMetadata":{"Error":{"Code":"SignatureDoesNotMatch","Message":"bad sig"}}}`)
		})
		_, err := client.GetAsset(t.Context(), "asset-1")
		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, 200, apiErr.HTTPStatus)
		assert.Equal(t, "SignatureDoesNotMatch", apiErr.Code)
		assert.Equal(t, "bad sig", apiErr.Message)
	})

	t.Run("empty result on CreateAsset", func(t *testing.T) {
		client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			writeEnvelope(t, w, http.StatusOK, `{"ResponseMetadata":{}}`)
		})
		_, err := client.CreateAsset(t.Context(), CreateAssetRequest{GroupID: "g", AssetType: "Image", URL: "https://example.com/a.png"})
		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, "InvalidResponse", apiErr.Code)
	})

	t.Run("delete without result", func(t *testing.T) {
		client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			writeEnvelope(t, w, http.StatusOK, `{"ResponseMetadata":{}}`)
		})
		err := client.DeleteAsset(t.Context(), "asset-1")
		var apiErr *APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, "InvalidResponse", apiErr.Code)
	})
}

func TestClientGetAssetFailedStatus(t *testing.T) {
	var body []byte
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		writeEnvelope(t, w, http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-1","Status":"Failed","Error":{"Code":"FaceMismatch","Message":"face mismatch"},"GroupId":"group-1","AssetType":"Image"}}`)
	})

	state, err := client.GetAsset(t.Context(), "asset-1")
	require.NoError(t, err)
	assert.Equal(t, "asset-1", state.ID)
	assert.Equal(t, "Failed", state.Status)
	require.NotNil(t, state.Error)
	assert.Equal(t, "FaceMismatch", state.Error.Code)
	assert.Equal(t, "face mismatch", state.Error.Message)
	assert.Equal(t, "group-1", state.GroupID)

	var payload map[string]any
	require.NoError(t, common.Unmarshal(body, &payload))
	assert.Equal(t, "asset-1", payload["Id"])
	assert.Equal(t, "proj", payload["ProjectName"])
}

func TestClientDeleteAssetConflict(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(t, w, http.StatusConflict, `{"ResponseMetadata":{"RequestId":"req-9","Error":{"Code":"InvalidAction.RunningTaskDeletion","Message":"asset is used by a running task"}}}`)
	})
	err := client.DeleteAsset(t.Context(), "asset-1")
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, 409, apiErr.HTTPStatus)
	assert.Equal(t, "InvalidAction.RunningTaskDeletion", apiErr.Code)
	assert.Equal(t, "asset is used by a running task", apiErr.Message)

	successClient := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(t, w, http.StatusOK, `{"ResponseMetadata":{},"Result":{"Id":"asset-1"}}`)
	})
	require.NoError(t, successClient.DeleteAsset(t.Context(), "asset-1"))
}

func TestClientListAssets(t *testing.T) {
	var bodies [][]byte
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, body)
		writeEnvelope(t, w, http.StatusOK, `{"ResponseMetadata":{},"Result":{"Items":[{"Id":"asset-1"}],"NextToken":"asset-2"}}`)
	})

	items, nextToken, err := client.ListAssets(t.Context(), ListFilter{
		GroupIDs: []string{"group-1"},
		PageSize: 25,
	})
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "asset-1", items[0].ID)
	assert.Equal(t, "asset-2", nextToken)

	_, _, err = client.ListAssets(t.Context(), ListFilter{
		GroupIDs:  []string{"group-1"},
		PageSize:  25,
		NextToken: nextToken,
	})
	require.NoError(t, err)
	require.Len(t, bodies, 2)
	for _, body := range bodies {
		var payload map[string]any
		require.NoError(t, common.Unmarshal(body, &payload))
		assert.Equal(t, "proj", payload["ProjectName"])
		assert.Equal(t, float64(25), payload["MaxResults"])
		_, hasPageSize := payload["PageSize"]
		assert.False(t, hasPageSize)
		filter, ok := payload["Filter"].(map[string]any)
		require.True(t, ok)
		groupIDs, ok := filter["GroupIds"].([]any)
		require.True(t, ok)
		require.Len(t, groupIDs, 1)
		assert.Equal(t, "group-1", groupIDs[0])
		assert.Equal(t, "AIGC", filter["GroupType"])
	}
	var continuation map[string]any
	require.NoError(t, common.Unmarshal(bodies[1], &continuation))
	assert.Equal(t, "asset-2", continuation["NextToken"])
}

func TestClientReturnsAPIErrorForNonEnvelopeFailure(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream down"))
	})
	_, err := client.GetAsset(t.Context(), "asset-1")
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusBadGateway, apiErr.HTTPStatus)
	assert.Equal(t, "HTTPError", apiErr.Code)
	assert.Equal(t, "upstream down", apiErr.Message)
}

func TestClientGetAssetRejectsInvalidResult(t *testing.T) {
	cases := map[string]string{
		"null result":    `{"ResponseMetadata":{},"Result":null}`,
		"empty object":   `{"ResponseMetadata":{},"Result":{}}`,
		"mismatched id":  `{"ResponseMetadata":{},"Result":{"Id":"other","Status":"Active"}}`,
		"missing status": `{"ResponseMetadata":{},"Result":{"Id":"asset-1"}}`,
	}
	for name, envelope := range cases {
		t.Run(name, func(t *testing.T) {
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				writeEnvelope(t, w, http.StatusOK, envelope)
			})
			_, err := client.GetAsset(t.Context(), "asset-1")
			var apiErr *APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, "InvalidResponse", apiErr.Code)
		})
	}
}

func TestClientRejectsHTTPEndpoint(t *testing.T) {
	for _, endpoint := range []string{"http://127.0.0.1:8080", "http://localhost:8080", "http://93.184.216.34"} {
		client := NewClient(endpoint, "cn-beijing", "proj", "AK", "SK", nil)
		_, err := client.GetAsset(t.Context(), "asset-1")
		require.Error(t, err, endpoint)
		assert.Contains(t, err.Error(), "must use https", endpoint)
	}
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	targetCalls := 0
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetCalls++
	}))
	defer target.Close()
	redirector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/next", http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()
	client := NewClient(redirector.URL, "cn-beijing", "proj", "AKTEST", "SKTEST", redirector.Client())
	client.now = func() time.Time { return time.Unix(1767225600, 0) }
	_, err := client.GetAsset(t.Context(), "asset-1")
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusTemporaryRedirect, apiErr.HTTPStatus)
	assert.Equal(t, 0, targetCalls)
}

func TestClientBoundsResponseBody(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(strings.Repeat("x", maxArkResponseBytes+16)))
	})
	_, err := client.CreateAssetGroup(t.Context(), "g")
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, "ResponseTooLarge", apiErr.Code)
}

func TestNewClientDefaults(t *testing.T) {
	client := NewClient("", "", "", "ak", "sk", nil)
	assert.Equal(t, DefaultEndpoint, client.Endpoint)
	assert.Equal(t, DefaultRegion, client.Region)
	assert.Equal(t, DefaultProject, client.ProjectName)
	assert.Equal(t, Service, client.Service)
	assert.NotNil(t, client.HTTP)
}
