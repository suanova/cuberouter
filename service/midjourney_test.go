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
	"net/http/httptest"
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

func TestDoMidjourneyHttpRequestCancelsWithIncomingContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}))
	defer server.Close()
	defer close(release)

	previousClient := httpClient
	httpClient = server.Client()
	t.Cleanup(func() { httpClient = previousClient })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)

	go func() {
		<-started
		cancel()
	}()
	start := time.Now()
	resp, _, err := DoMidjourneyHttpRequest(c, 2*time.Second, server.URL+"/mj/submit/imagine")
	elapsed := time.Since(start)

	require.Error(t, err)
	require.NotNil(t, resp)
	assert.Less(t, elapsed, time.Second)
	assert.Equal(t, "do_request_failed", resp.Response.Description)
	assert.Equal(t, errattribution.TransportCanceled, resp.Response.TransportCause)
}
