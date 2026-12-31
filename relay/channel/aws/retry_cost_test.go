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
package aws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBedrockFailureStaysSingleAttempt(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("X-Amzn-Requestid", "aws-attempt-id")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	for _, key := range []string{"test-access|test-secret|us-east-1", "test-bearer|us-east-1"} {
		calls.Store(0)
		c := newAwsTestContext(httptest.NewRecorder(), context.Background())
		info := newAwsTestRelayInfo()
		info.ApiKey = key
		service.BeginUpstreamAttempt(c, 2)
		client, err := newAwsClient(c, info)
		require.NoError(t, err)
		_, err = client.InvokeModel(c.Request.Context(), newAwsInvokeModelInput(), func(o *bedrockruntime.Options) {
			o.BaseEndpoint = aws.String(server.URL)
			// Trust only the test server's self-signed certificate.
			o.HTTPClient = service.UpstreamHTTPClient{Context: c, Client: server.Client()}
		})
		require.Error(t, err)
		assert.EqualValues(t, 1, calls.Load(), "%v", err)
		assert.Equal(t, "aws-attempt-id", c.GetString(common.UpstreamRequestIdKey))
		assert.True(t, service.UpstreamAttemptMayHaveRun(c))
	}
}
