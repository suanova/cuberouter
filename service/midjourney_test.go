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
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type cancelOnReadBody struct {
	cancel context.CancelFunc
}

func (b *cancelOnReadBody) Read([]byte) (int, error) {
	b.cancel()
	return 0, context.Canceled
}

func (b *cancelOnReadBody) Close() error { return nil }

type cancelOnReadTransport struct {
	cancel context.CancelFunc
}

func (t cancelOnReadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       &cancelOnReadBody{cancel: t.cancel},
		Request:    req,
	}, nil
}

func TestDoMidjourneyHttpRequestClassifiesBodyReadCancellation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)

	previousClient := httpClient
	httpClient = &http.Client{Transport: cancelOnReadTransport{cancel: cancel}}
	t.Cleanup(func() { httpClient = previousClient })

	resp, _, err := DoMidjourneyHttpRequest(c, time.Second, "http://upstream.test/mj/submit/imagine")
	require.Error(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "read_response_body_failed", resp.Response.Description)
	assert.Equal(t, errattribution.TransportCanceled, resp.Response.TransportCause)
}

type staticRoundTripper struct {
	status int
	body   string
}

func (t staticRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: t.status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(t.body)),
		Request:    req,
	}, nil
}

type readErrorBody struct{}

func (readErrorBody) Read([]byte) (int, error) {
	return 0, errors.New("read tcp: connection reset by peer")
}

func (readErrorBody) Close() error { return nil }

type statusWithReadErrorTransport struct {
	status int
}

func (t statusWithReadErrorTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: t.status,
		Header:     http.Header{},
		Body:       readErrorBody{},
		Request:    req,
	}, nil
}

func TestDoMidjourneyHttpRequestBodyReadFailurePreservesUpstreamStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	previousClient := httpClient
	httpClient = &http.Client{Transport: statusWithReadErrorTransport{status: http.StatusServiceUnavailable}}
	t.Cleanup(func() { httpClient = previousClient })

	resp, _, err := DoMidjourneyHttpRequest(c, time.Second, "http://upstream.test/mj/submit/imagine")
	require.Error(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, "read_response_body_failed", resp.Response.Description)
	assert.True(t, resp.Response.FromUpstream)
	assert.Equal(t, http.StatusServiceUnavailable, resp.Response.UpstreamStatusCode)
	assert.Equal(t, errattribution.TransportReset, resp.Response.TransportCause)
}

func TestDoMidjourneyHttpRequestDetachesFromClientCancellation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)

	previousClient := httpClient
	httpClient = &http.Client{Transport: staticRoundTripper{
		status: http.StatusOK,
		body:   `{"code":1,"description":"ok","result":"task-1"}`,
	}}
	t.Cleanup(func() { httpClient = previousClient })

	resp, _, err := DoMidjourneyHttpRequest(c, time.Second, "http://upstream.test/mj/submit/imagine")
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 1, resp.Response.Code)
	assert.True(t, resp.Response.FromUpstream)
	assert.Equal(t, http.StatusOK, resp.Response.UpstreamStatusCode)
}
