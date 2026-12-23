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
package errattribution

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
)

type timeoutTestError struct{}

func (timeoutTestError) Error() string   { return "simulated timeout" }
func (timeoutTestError) Timeout() bool   { return true }
func (timeoutTestError) Temporary() bool { return true }

func TestClassify(t *testing.T) {
	tests := []struct {
		name string
		in   Input
		want Attribution
	}{
		{
			name: "upstream diagnostics wins over provider error code",
			in:   Input{ErrorCode: "rate_limit_exceeded", StatusCode: 400, UpstreamStatus: 429},
			want: Attribution{Source: SourceUpstream, Category: "http", Code: "429"},
		},
		{
			name: "upstream response with non-error status is upstream response",
			in:   Input{ErrorCode: "provider_error_code", StatusCode: 200, UpstreamStatus: 200},
			want: Attribution{Source: SourceUpstream, Category: "response", Code: "provider_error_code"},
		},
		{
			name: "upstream response with non-error status and no code",
			in:   Input{StatusCode: 200, UpstreamStatus: 200},
			want: Attribution{Source: SourceUpstream, Category: "response", Code: "upstream_response_error"},
		},
		{
			name: "bad response status without diagnostics is gateway transport",
			in:   Input{ErrorCode: "bad_response_status_code", StatusCode: 502},
			want: Attribution{Source: SourceGateway, Category: "transport", Code: TransportOther},
		},
		{
			name: "bad response status with upstream diagnostics is upstream",
			in:   Input{ErrorCode: "bad_response_status_code", StatusCode: 502, UpstreamStatus: 503},
			want: Attribution{Source: SourceUpstream, Category: "http", Code: "503"},
		},
		{
			name: "client request codes",
			in:   Input{ErrorCode: "invalid_request", StatusCode: 400},
			want: Attribution{Source: SourceClient, Category: "request", Code: "invalid_request"},
		},
		{
			name: "sensitive words is client request",
			in:   Input{ErrorCode: "sensitive_words_detected", StatusCode: 400},
			want: Attribution{Source: SourceClient, Category: "request", Code: "sensitive_words_detected"},
		},
		{
			name: "client auth code",
			in:   Input{ErrorCode: "access_denied", StatusCode: 403},
			want: Attribution{Source: SourceClient, Category: "auth", Code: "access_denied"},
		},
		{
			name: "model not found 503 is gateway channel",
			in:   Input{ErrorCode: "model_not_found", StatusCode: 503},
			want: Attribution{Source: SourceGateway, Category: "channel", Code: "model_not_found"},
		},
		{
			name: "model not found 404 is client auth",
			in:   Input{ErrorCode: "model_not_found", StatusCode: 404},
			want: Attribution{Source: SourceClient, Category: "auth", Code: "model_not_found"},
		},
		{
			name: "client quota codes",
			in:   Input{ErrorCode: "insufficient_organization_quota", StatusCode: 403},
			want: Attribution{Source: SourceClient, Category: "quota", Code: "insufficient_organization_quota"},
		},
		{
			name: "client disconnect",
			in:   Input{ErrorCode: "stream_client_disconnected", StatusCode: 200},
			want: Attribution{Source: SourceClient, Category: "cancelled", Code: "stream_client_disconnected"},
		},
		{
			name: "upstream response anomalies",
			in:   Input{ErrorCode: "bad_response_body", StatusCode: 502},
			want: Attribution{Source: SourceUpstream, Category: "response", Code: "bad_response_body"},
		},
		{
			name: "upstream stream failures",
			in:   Input{ErrorCode: "stream_idle_timeout", StatusCode: 504},
			want: Attribution{Source: SourceUpstream, Category: "stream", Code: "stream_idle_timeout"},
		},
		{
			name: "transport dns",
			in:   Input{ErrorCode: "do_request_failed", StatusCode: 500, FailureCause: "dns"},
			want: Attribution{Source: SourceGateway, Category: "transport", Code: "dns"},
		},
		{
			name: "transport canceled maps to client cancelled",
			in:   Input{ErrorCode: "do_request_failed", StatusCode: 500, FailureCause: "canceled"},
			want: Attribution{Source: SourceClient, Category: "cancelled", Code: "request_cancelled"},
		},
		{
			name: "transport without cause falls back to other",
			in:   Input{ErrorCode: "do_request_failed", StatusCode: 500},
			want: Attribution{Source: SourceGateway, Category: "transport", Code: "other"},
		},
		{
			name: "channel response time exceeded is transport timeout",
			in:   Input{ErrorCode: "channel:response_time_exceeded", StatusCode: 504},
			want: Attribution{Source: SourceGateway, Category: "transport", Code: "timeout"},
		},
		{
			name: "channel key error is gateway channel",
			in:   Input{ErrorCode: "channel:no_available_key", StatusCode: 500},
			want: Attribution{Source: SourceGateway, Category: "channel", Code: "channel:no_available_key"},
		},
		{
			name: "get channel failed is gateway channel",
			in:   Input{ErrorCode: "get_channel_failed", StatusCode: 503},
			want: Attribution{Source: SourceGateway, Category: "channel", Code: "get_channel_failed"},
		},
		{
			name: "gateway internal code",
			in:   Input{ErrorCode: "count_token_failed", StatusCode: 500},
			want: Attribution{Source: SourceGateway, Category: "internal", Code: "count_token_failed"},
		},
		{
			name: "overload context code",
			in:   Input{ErrorCode: "system_overloaded", StatusCode: 503},
			want: Attribution{Source: SourceGateway, Category: "overload", Code: "503"},
		},
		{
			name: "rate limit context code",
			in:   Input{ErrorCode: "rate_limit_exceeded", StatusCode: 429},
			want: Attribution{Source: SourceGateway, Category: "rate_limit", Code: "429"},
		},
		{
			name: "unknown 4xx is client request",
			in:   Input{ErrorCode: "origin_task_channel_disabled", StatusCode: 400},
			want: Attribution{Source: SourceClient, Category: "request", Code: "origin_task_channel_disabled"},
		},
		{
			name: "unknown 4xx without code uses http status",
			in:   Input{StatusCode: 418},
			want: Attribution{Source: SourceClient, Category: "request", Code: "http_418"},
		},
		{
			name: "unknown 401 is client auth",
			in:   Input{StatusCode: 401},
			want: Attribution{Source: SourceClient, Category: "auth", Code: "http_401"},
		},
		{
			name: "unknown 5xx is gateway internal",
			in:   Input{ErrorCode: "boom", StatusCode: 502},
			want: Attribution{Source: SourceGateway, Category: "internal", Code: "boom"},
		},
		{
			name: "unknown 503 is gateway internal",
			in:   Input{StatusCode: 503},
			want: Attribution{Source: SourceGateway, Category: "internal", Code: "http_503"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, Classify(tc.in))
		})
	}
}

func TestClassifyTransportError(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		ctxErr error
		want   string
	}{
		{name: "client context canceled", err: errors.New("dial failed"), ctxErr: context.Canceled, want: TransportCanceled},
		{name: "wrapped cancel error", err: fmt.Errorf("do: %w", context.Canceled), want: TransportCanceled},
		{name: "client context deadline is timeout", err: errors.New("dial failed"), ctxErr: context.DeadlineExceeded, want: TransportTimeout},
		{name: "dns error type", err: &net.DNSError{Err: "no such host", Name: "api.example.com"}, want: TransportDNS},
		{name: "dns error string", err: errors.New("dial tcp: lookup api.example.com: i/o timeout"), want: TransportDNS},
		{name: "context deadline exceeded", err: fmt.Errorf("request failed: %w", context.DeadlineExceeded), want: TransportTimeout},
		{name: "net timeout", err: &net.OpError{Op: "dial", Err: timeoutTestError{}}, want: TransportTimeout},
		{name: "io timeout string", err: errors.New("read tcp: i/o timeout"), want: TransportTimeout},
		{name: "tls handshake", err: errors.New("tls: handshake failure"), want: TransportTLS},
		{name: "x509", err: errors.New("x509: certificate signed by unknown authority"), want: TransportTLS},
		{name: "connection refused", err: errors.New("dial tcp 127.0.0.1:1: connection refused"), want: TransportConnect},
		{name: "eof", err: io.EOF, want: TransportReset},
		{name: "connection reset", err: errors.New("read tcp: connection reset by peer"), want: TransportReset},
		{name: "broken pipe", err: errors.New("write: broken pipe"), want: TransportReset},
		{name: "other", err: errors.New("something unexpected"), want: TransportOther},
		{
			name: "url text does not override transport error",
			err: &url.Error{
				Op:  "Post",
				URL: "http://example.test/x509/lookup/eof",
				Err: errors.New("dial tcp 127.0.0.1:1: connection refused"),
			},
			want: TransportConnect,
		},
		{
			name: "url error wrapping dns error",
			err: &url.Error{
				Op:  "Get",
				URL: "http://example.test/",
				Err: &net.DNSError{Err: "no such host", Name: "example.test"},
			},
			want: TransportDNS,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ClassifyTransportError(tc.err, tc.ctxErr))
		})
	}
}

func TestClassifyTaskError(t *testing.T) {
	assert.Equal(t, Attribution{Source: SourceUpstream, Category: "http", Code: "500"},
		ClassifyTaskError("task_submit_failed", 500, false, ""))
	assert.Equal(t, Attribution{Source: SourceUpstream, Category: "http", Code: "502"},
		ClassifyTaskError("fail_to_fetch_task", 502, false, ""))
	assert.Equal(t, Attribution{Source: SourceClient, Category: "request", Code: "invalid_request"},
		ClassifyTaskError("invalid_request", 400, true, ""))
	assert.Equal(t, Attribution{Source: SourceClient, Category: "request", Code: "invalid_request"},
		ClassifyTaskError("invalid_request", 400, false, ""))
	assert.Equal(t, Attribution{Source: SourceClient, Category: "cancelled", Code: "request_cancelled"},
		ClassifyTaskError("request_cancelled", 408, true, ""))
	assert.Equal(t, Attribution{Source: SourceClient, Category: "quota", Code: "insufficient_user_quota"},
		ClassifyTaskError("insufficient_user_quota", 403, true, ""))
	assert.Equal(t, Attribution{Source: SourceGateway, Category: "channel", Code: "get_channel_failed"},
		ClassifyTaskError("get_channel_failed", 500, true, ""))
	assert.Equal(t, Attribution{Source: SourceGateway, Category: "channel", Code: "channel_no_available_key"},
		ClassifyTaskError("channel_no_available_key", 500, false, ""))
	assert.Equal(t, Attribution{Source: SourceGateway, Category: "transport", Code: "dns"},
		ClassifyTaskError("do_request_failed", 500, false, "dns"))
	assert.Equal(t, Attribution{Source: SourceGateway, Category: "internal", Code: "model_price_error"},
		ClassifyTaskError("model_price_error", 400, false, ""))
	assert.Equal(t, Attribution{Source: SourceGateway, Category: "internal", Code: "get_task_failed"},
		ClassifyTaskError("get_task_failed", 500, false, ""))
	assert.Equal(t, Attribution{Source: SourceGateway, Category: "internal", Code: "unknown_local_code"},
		ClassifyTaskError("unknown_local_code", 500, true, ""))
}
