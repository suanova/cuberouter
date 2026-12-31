package controller

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	taskdto "github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/errattribution"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAttachUpstreamErrorDiagnostics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "kimi-k3-j",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    "https://modelservice.jdcloud.com",
			UpstreamModelName: "kimi-k3-jy",
		},
	}
	err := &types.NewAPIError{
		Diagnostics: &types.UpstreamErrorDiagnostics{
			StatusCode:  502,
			RequestID:   "jd-request-id",
			BodyPreview: "status_code=502, upstream error",
		},
	}
	other := map[string]interface{}{}

	attachUpstreamErrorDiagnostics(c, other, err, relayInfo)

	diagnostics, ok := other["upstream_error"].(types.UpstreamErrorDiagnostics)
	require.True(t, ok)
	require.Equal(t, 502, diagnostics.StatusCode)
	require.Equal(t, "jd-request-id", diagnostics.RequestID)
	require.Equal(t, "status_code=502, upstream error", diagnostics.BodyPreview)
	require.Equal(t, "https://modelservice.jdcloud.com", diagnostics.Endpoint)
	require.Equal(t, "kimi-k3-j", diagnostics.RequestedModel)
	require.Equal(t, "kimi-k3-jy", diagnostics.UpstreamModel)
	require.Equal(t, "jd-request-id", c.GetString(common.UpstreamRequestIdKey))
}

func TestAttachUpstreamErrorDiagnosticsWithoutDiagnostics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	other := map[string]interface{}{}

	attachUpstreamErrorDiagnostics(c, other, &types.NewAPIError{}, nil)

	require.Empty(t, other)
	require.Empty(t, c.GetString(common.UpstreamRequestIdKey))
}

func TestAttributionForRelayError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamErr := types.NewOpenAIError(errors.New("rate limited"), types.ErrorCodeBadResponseStatusCode, 400)
	upstreamErr.Diagnostics = &types.UpstreamErrorDiagnostics{StatusCode: 429}
	require.Equal(t, errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "429"},
		attributionForRelayError(upstreamErr))

	noDiagnostics := types.NewOpenAIError(errors.New("bad gateway"), types.ErrorCodeBadResponseStatusCode, 502)
	require.Equal(t, errattribution.Attribution{Source: errattribution.SourceGateway, Category: "transport", Code: "other"},
		attributionForRelayError(noDiagnostics))

	upstream429 := types.NewOpenAIError(errors.New("rate limited"), types.ErrorCode("rate_limit_exceeded"), 429,
		types.ErrOptionWithUpstreamStatus(429))
	require.Equal(t, errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "429"},
		attributionForRelayError(upstream429))

	transportErr := types.NewError(errors.New("dial tcp: lookup api.example.com: i/o timeout"), types.ErrorCodeDoRequestFailed,
		types.ErrOptionWithTransportCause("dns"))
	require.Equal(t, errattribution.Attribution{Source: errattribution.SourceGateway, Category: "transport", Code: "dns"},
		attributionForRelayError(transportErr))

	canceledErr := types.NewError(errors.New("context canceled"), types.ErrorCodeDoRequestFailed,
		types.ErrOptionWithTransportCause("canceled"))
	require.Equal(t, errattribution.Attribution{Source: errattribution.SourceClient, Category: "cancelled", Code: "request_cancelled"},
		attributionForRelayError(canceledErr))
}

func TestAttributionForMidjourneyError(t *testing.T) {
	tests := []struct {
		name string
		err  *taskdto.MidjourneyResponse
		want errattribution.Attribution
	}{
		{
			name: "local validation is client request",
			err:  &taskdto.MidjourneyResponse{Code: 4, Description: "prompt_is_required"},
			want: errattribution.Attribution{Source: errattribution.SourceClient, Category: "request", Code: "prompt_is_required"},
		},
		{
			name: "local persistence failure is gateway internal",
			err:  &taskdto.MidjourneyResponse{Code: 4, Description: "insert_midjourney_task_failed"},
			want: errattribution.Attribution{Source: errattribution.SourceGateway, Category: "internal", Code: "insert_midjourney_task_failed"},
		},
		{
			name: "quota failure is client quota",
			err:  &taskdto.MidjourneyResponse{Code: 4, Description: "quota_not_enough"},
			want: errattribution.Attribution{Source: errattribution.SourceClient, Category: "quota", Code: "quota_not_enough"},
		},
		{
			name: "transport failure keeps cause",
			err:  &taskdto.MidjourneyResponse{Code: 5, Description: "do_request_failed", TransportCause: "dns"},
			want: errattribution.Attribution{Source: errattribution.SourceGateway, Category: "transport", Code: "dns"},
		},
		{
			name: "transport cancellation is client cancelled",
			err:  &taskdto.MidjourneyResponse{Code: 5, Description: "do_request_failed", TransportCause: "canceled"},
			want: errattribution.Attribution{Source: errattribution.SourceClient, Category: "cancelled", Code: "request_cancelled"},
		},
		{
			name: "empty upstream response is upstream response",
			err:  &taskdto.MidjourneyResponse{Code: 5, Description: "empty_response_body"},
			want: errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "response", Code: "empty_response_body"},
		},
		{
			name: "unknown action with custom id normalizes code",
			err:  &taskdto.MidjourneyResponse{Code: 4, Description: "unknown_action:MJ::JOB::weird::abc"},
			want: errattribution.Attribution{Source: errattribution.SourceClient, Category: "request", Code: "unknown_action"},
		},
		{
			name: "unknown action with long custom id normalizes code",
			err:  &taskdto.MidjourneyResponse{Code: 4, Description: "unknown_action:MJ::JOB::upsample::2::3dbbd469-36af-4a0f-8f02-df6c579e7011"},
			want: errattribution.Attribution{Source: errattribution.SourceClient, Category: "request", Code: "unknown_action"},
		},
		{
			name: "unknown local description normalizes code",
			err:  &taskdto.MidjourneyResponse{Code: 4, Description: "dial tcp 10.0.0.1:443: connect: connection refused"},
			want: errattribution.Attribution{Source: errattribution.SourceGateway, Category: "internal", Code: "midjourney_error"},
		},
		{
			name: "upstream response with error status is upstream http",
			err:  &taskdto.MidjourneyResponse{Code: 5, Description: "provider rejected prompt", FromUpstream: true, UpstreamStatusCode: 502},
			want: errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "502"},
		},
		{
			name: "upstream 200 error body with unknown description is upstream response",
			err:  &taskdto.MidjourneyResponse{Code: 5, Description: "provider rejected prompt", FromUpstream: true, UpstreamStatusCode: 200},
			want: errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "response", Code: "midjourney_error"},
		},
		{
			name: "upstream 200 error body keeps known description",
			err:  &taskdto.MidjourneyResponse{Code: 4, Description: "prompt_is_required", FromUpstream: true, UpstreamStatusCode: 200},
			want: errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "response", Code: "prompt_is_required"},
		},
		{
			name: "upstream body read failure with error status is upstream http",
			err:  &taskdto.MidjourneyResponse{Code: 5, Description: "read_response_body_failed", FromUpstream: true, UpstreamStatusCode: 503},
			want: errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "503"},
		},
		{
			name: "body read cancellation is client cancelled",
			err:  &taskdto.MidjourneyResponse{Code: 5, Description: "read_response_body_failed", TransportCause: errattribution.TransportCanceled},
			want: errattribution.Attribution{Source: errattribution.SourceClient, Category: "cancelled", Code: "request_cancelled"},
		},
		{
			name: "upstream unmarshal failure with error status is upstream http",
			err:  &taskdto.MidjourneyResponse{Code: 5, Description: "unmarshal_response_body_failed", FromUpstream: true, UpstreamStatusCode: 502},
			want: errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "502"},
		},
		{
			name: "upstream billing busy is not local overload",
			err:  &taskdto.MidjourneyResponse{Code: 4, Description: "task_billing_busy", FromUpstream: true, UpstreamStatusCode: 200},
			want: errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "response", Code: "task_billing_busy"},
		},
		{
			name: "overload code 30",
			err:  &taskdto.MidjourneyResponse{Code: 30, Description: "queue full"},
			want: errattribution.Attribution{Source: errattribution.SourceGateway, Category: "overload", Code: "429"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, attributionForMidjourneyError(tc.err))
		})
	}
}

func TestTaskErrorAttributionRecognizesGatewayCodes(t *testing.T) {
	require.Equal(t, errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "503"},
		taskErrorAttribution(&taskdto.TaskError{Code: "task_billing_busy", StatusCode: 503}))
	require.Equal(t, errattribution.Attribution{Source: errattribution.SourceGateway, Category: "internal", Code: "model_price_error"},
		taskErrorAttribution(&taskdto.TaskError{Code: "model_price_error", StatusCode: 400}))
	require.Equal(t, errattribution.Attribution{Source: errattribution.SourceGateway, Category: "channel", Code: "channel_no_available_key"},
		taskErrorAttribution(&taskdto.TaskError{Code: "channel_no_available_key", StatusCode: 500}))
	require.Equal(t, errattribution.Attribution{Source: errattribution.SourceGateway, Category: "transport", Code: "dns"},
		taskErrorAttribution(&taskdto.TaskError{Code: "do_request_failed", StatusCode: 500, Error: errors.New("dial tcp: lookup api.example.com: i/o timeout")}))
	require.Equal(t, errattribution.Attribution{Source: errattribution.SourceUpstream, Category: "http", Code: "502"},
		taskErrorAttribution(&taskdto.TaskError{Code: "fail_to_fetch_task", StatusCode: 502}))
}
