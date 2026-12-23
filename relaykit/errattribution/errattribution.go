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
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Source identifies which side an error came from. The three values are
// persisted verbatim in error_metrics.source and log other.error_source.
type Source string

const (
	SourceClient   Source = "client"
	SourceUpstream Source = "upstream"
	SourceGateway  Source = "gateway"
)

// Transport cause values persisted in error_metrics.code for gateway/transport
// errors and in log other.failure_cause.
const (
	TransportCanceled = "canceled"
	TransportDNS      = "dns"
	TransportConnect  = "connect"
	TransportTimeout  = "timeout"
	TransportTLS      = "tls"
	TransportReset    = "reset"
	TransportOther    = "other"
)

// Attribution is the classification of a single failed request.
type Attribution struct {
	Source   Source `json:"source"`
	Category string `json:"category"`
	Code     string `json:"code"`
}

// Input is everything the classifier needs to attribute a NewAPIError.
// UpstreamStatus must only be set when the error came from an actual upstream
// HTTP response (RelayErrorHandler diagnostics).
type Input struct {
	ErrorCode      string
	StatusCode     int
	UpstreamStatus int
	FailureCause   string
}

// Classify maps an error to (source, category, code). Rule order is
// significant: upstream diagnostics win over provider error codes that
// RelayErrorHandler may have copied into error_code.
func Classify(in Input) Attribution {
	if in.UpstreamStatus > 0 {
		if in.UpstreamStatus >= 400 {
			return Attribution{Source: SourceUpstream, Category: "http", Code: strconv.Itoa(in.UpstreamStatus)}
		}
		code := strings.TrimSpace(in.ErrorCode)
		if code == "" {
			code = "upstream_response_error"
		}
		return Attribution{Source: SourceUpstream, Category: "response", Code: code}
	}
	if attr, ok := classifyKnown(in); ok {
		return attr
	}
	return classifyByStatus(in)
}

func classifyKnown(in Input) (Attribution, bool) {
	code := strings.TrimSpace(in.ErrorCode)
	status := in.StatusCode

	switch code {
	case "invalid_request", "bad_request_body", "read_request_body_failed", "sensitive_words_detected":
		return Attribution{Source: SourceClient, Category: "request", Code: code}, true
	case "access_denied":
		return Attribution{Source: SourceClient, Category: "auth", Code: code}, true
	case "model_not_found":
		if status == 503 {
			return Attribution{Source: SourceGateway, Category: "channel", Code: code}, true
		}
		return Attribution{Source: SourceClient, Category: "auth", Code: code}, true
	case "organization_billing_session_conflict", "organization_confirmation_mismatch",
		"organization_idempotency_conflict", "organization_idempotency_key_required",
		"organization_name_conflict", "organization_limit_exceeded",
		"organization_invite_unavailable", "organization_invite_delivery_failed",
		"organization_invite_delivery_in_progress", "organization_invite_recipient_rejected",
		"organization_invite_already_sent", "organization_join_rule_invalid",
		"organization_join_rule_email_verification_disabled":
		return Attribution{Source: SourceClient, Category: "request", Code: code}, true
	case "organization_context_mismatch", "organization_access_denied", "organization_disabled",
		"organization_dissolved", "organization_member_operation_forbidden",
		"organization_operation_blocked", "organization_token_responsible_member_disabled",
		"organization_token_responsible_user_disabled", "organization_token_enable_forbidden":
		return Attribution{Source: SourceClient, Category: "auth", Code: code}, true
	case "insufficient_user_quota", "pre_consume_token_quota_failed",
		"insufficient_organization_quota", "insufficient_organization_member_quota":
		return Attribution{Source: SourceClient, Category: "quota", Code: code}, true
	case "stream_client_disconnected", "request_cancelled":
		return Attribution{Source: SourceClient, Category: "cancelled", Code: code}, true
	case "bad_response_status_code":
		// Some callers use this code for local failures without an upstream
		// response (for example WebSocket dial errors). Real upstream HTTP
		// responses are handled by the UpstreamStatus check in Classify.
		return Attribution{Source: SourceGateway, Category: "transport", Code: TransportOther}, true
	case "bad_response", "bad_response_body", "empty_response", "read_response_body_failed",
		"prompt_blocked", "unmarshal_response_body_failed":
		return Attribution{Source: SourceUpstream, Category: "response", Code: code}, true
	case "stream_idle_timeout", "stream_incomplete", "stream_scanner_error":
		return Attribution{Source: SourceUpstream, Category: "stream", Code: code}, true
	case "do_request_failed":
		if in.FailureCause == TransportCanceled {
			return Attribution{Source: SourceClient, Category: "cancelled", Code: "request_cancelled"}, true
		}
		cause := in.FailureCause
		if cause == "" {
			cause = TransportOther
		}
		return Attribution{Source: SourceGateway, Category: "transport", Code: cause}, true
	case "channel:response_time_exceeded":
		return Attribution{Source: SourceGateway, Category: "transport", Code: TransportTimeout}, true
	case "get_channel_failed", "channel_no_available_key":
		return Attribution{Source: SourceGateway, Category: "channel", Code: code}, true
	case "count_token_failed", "model_price_error", "invalid_api_type", "json_marshal_failed",
		"gen_relay_info_failed", "convert_request_failed", "query_data_error", "update_data_error",
		"stream_data_handler_error", "stream_data_handler", "aws_invoke_error",
		"get_origin_task_failed", "build_request_failed", "get_task_failed",
		"convert_to_ark_video_failed", "convert_to_openai_video_failed",
		"marshal_response_failed", "copy_response_body_failed",
		"insert_midjourney_task_failed", "update_midjourney_task_failed":
		return Attribution{Source: SourceGateway, Category: "internal", Code: code}, true
	case "system_overloaded":
		return Attribution{Source: SourceGateway, Category: "overload", Code: "503"}, true
	case "rate_limit_exceeded":
		return Attribution{Source: SourceGateway, Category: "rate_limit", Code: "429"}, true
	}
	if strings.HasPrefix(code, "channel:") {
		return Attribution{Source: SourceGateway, Category: "channel", Code: code}, true
	}
	return Attribution{}, false
}

func classifyByStatus(in Input) Attribution {
	code := strings.TrimSpace(in.ErrorCode)
	status := in.StatusCode
	fallbackCode := code
	if fallbackCode == "" {
		fallbackCode = "http_" + strconv.Itoa(status)
	}
	switch {
	case status == 429:
		return Attribution{Source: SourceGateway, Category: "rate_limit", Code: fallbackCode}
	case status == 401 || status == 403:
		return Attribution{Source: SourceClient, Category: "auth", Code: fallbackCode}
	case status >= 400 && status < 500:
		return Attribution{Source: SourceClient, Category: "request", Code: fallbackCode}
	case status >= 500 && status < 600:
		return Attribution{Source: SourceGateway, Category: "internal", Code: fallbackCode}
	case code != "":
		return Attribution{Source: SourceGateway, Category: "internal", Code: code}
	default:
		return Attribution{Source: SourceGateway, Category: "internal", Code: "unknown"}
	}
}

// ClassifyTransportError classifies an outbound request failure that never got
// an upstream HTTP response. ctxErr is the incoming request context error at
// failure time (req.Context().Err() on the client request, which may differ
// from the outbound request's own context).
func ClassifyTransportError(err error, ctxErr error) string {
	if errors.Is(ctxErr, context.Canceled) || errors.Is(err, context.Canceled) {
		return TransportCanceled
	}
	if errors.Is(ctxErr, context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return TransportTimeout
	}
	if ctxErr != nil {
		return TransportCanceled
	}
	underlying := err
	var urlErr *url.Error
	if errors.As(underlying, &urlErr) && urlErr.Err != nil {
		underlying = urlErr.Err
	}
	text := ""
	if underlying != nil {
		text = strings.ToLower(underlying.Error())
	}
	var dnsErr *net.DNSError
	if errors.As(underlying, &dnsErr) || strings.Contains(text, "lookup ") || strings.Contains(text, "no such host") {
		return TransportDNS
	}
	if strings.Contains(text, "i/o timeout") || strings.Contains(text, "client.timeout") {
		return TransportTimeout
	}
	var netErr net.Error
	if errors.As(underlying, &netErr) && netErr.Timeout() {
		return TransportTimeout
	}
	if strings.Contains(text, "tls:") || strings.Contains(text, "x509") {
		return TransportTLS
	}
	if strings.Contains(text, "connection refused") {
		return TransportConnect
	}
	if errors.Is(underlying, io.EOF) || strings.Contains(text, "connection reset") ||
		strings.Contains(text, "broken pipe") || strings.Contains(text, "eof") {
		return TransportReset
	}
	return TransportOther
}

// ClassifyTaskError reuses the shared classifier for task submission/fetch
// errors. Known gateway/client codes take precedence over LocalError; only
// unknown non-local task errors are treated as upstream/http by status.
func ClassifyTaskError(code string, statusCode int, localError bool, transportCause string) Attribution {
	in := Input{ErrorCode: code, StatusCode: statusCode, FailureCause: transportCause}
	if attr, ok := classifyKnown(in); ok {
		return attr
	}
	if !localError {
		codeStr := "unknown"
		if statusCode > 0 {
			codeStr = strconv.Itoa(statusCode)
		}
		return Attribution{Source: SourceUpstream, Category: "http", Code: codeStr}
	}
	return classifyByStatus(in)
}
