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

package astraflow

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchModelPricingsSendsBearerAndParsesPricing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		assert.Equal(t, "Bearer channel-key", r.Header.Get("Authorization"))

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"object":"list",
			"data":[
				{"id":"claude-opus-5-5","object":"model","owned_by":"UCloud_UModelverse","pricing":[
					{"Condition":"默认","Rates":[
						{"ChargeItem":"input","Price":28.8,"Currency":"CNY","Unit":"百万 Token","UnitEn":"Million Tokens"},
						{"ChargeItem":"output_text_tokens","Price":"144","Currency":"CNY","Unit":"百万 Token","UnitEn":"Million Tokens"}
					]}
				]},
				{"id":"wan3.0-video","pricing":[
					{"Condition":"1080p","Rates":[
						{"ChargeItem":"video_duration","Price":1.2,"Currency":"CNY","Unit":"秒","UnitEn":"Second"}
					]}
				]}
			]
		}`)
	}))
	defer server.Close()

	client := NewClientWithBaseURL(server.URL, "channel-key")
	models, err := client.FetchModelPricings(context.Background())
	require.NoError(t, err)
	require.Len(t, models, 2)

	assert.Equal(t, "claude-opus-5-5", models[0].ID)
	require.Len(t, models[0].Pricing, 1)
	require.Len(t, models[0].Pricing[0].Rates, 2)
	assert.Equal(t, float64(28.8), float64(models[0].Pricing[0].Rates[0].Price))
	assert.Equal(t, float64(144), float64(models[0].Pricing[0].Rates[1].Price))
	assert.Equal(t, "Million Tokens", models[0].Pricing[0].Rates[0].UnitEn)

	assert.Equal(t, "wan3.0-video", models[1].ID)
	assert.Equal(t, "1080p", models[1].Pricing[0].Condition)
	assert.Equal(t, float64(1.2), float64(models[1].Pricing[0].Rates[0].Price))
}

func TestFetchModelPricingsReturnsErrorOnAuthFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"message":"Validate Certification failed","type":"invalid_request_error","code":"auth_error"}}`)
	}))
	defer server.Close()

	client := NewClientWithBaseURL(server.URL, "bad-key")
	_, err := client.FetchModelPricings(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "400")
	assert.Contains(t, err.Error(), "Validate Certification failed")
}

func TestValidateKey(t *testing.T) {
	okServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"object":"list","data":[]}`)
	}))
	defer okServer.Close()
	require.NoError(t, NewClientWithBaseURL(okServer.URL, "channel-key").Validate(context.Background()))

	badServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"message":"Validate Certification failed"}}`)
	}))
	defer badServer.Close()
	err := NewClientWithBaseURL(badServer.URL, "bad-key").Validate(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Validate Certification failed")
}
