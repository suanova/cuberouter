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

// Package astraflow reads the AstraFlow (星图/Modelverse) model list and its
// embedded pricing with the platform model API key (the same Bearer key the
// AstraFlow channel uses for inference). No UCloud console key pair is needed:
// GET https://api.modelverse.cn/v1/models returns every model the key can see
// with a Condition/Rates pricing array in CNY.
package astraflow

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	// DefaultBaseURL is the AstraFlow model API endpoint.
	DefaultBaseURL = "https://api.modelverse.cn"
	// requestTimeout bounds one model-list request.
	requestTimeout = 30 * time.Second
	// modelsPath is the OpenAI-compatible model list path.
	modelsPath = "/v1/models"
)

// Client is an AstraFlow model API client authenticated with a model API key.
type Client struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

// NewClient returns a client against the default model API endpoint.
func NewClient(apiKey string) *Client {
	return NewClientWithBaseURL(DefaultBaseURL, apiKey)
}

// NewClientWithBaseURL returns a client against an explicit endpoint (tests).
func NewClientWithBaseURL(baseURL, apiKey string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: requestTimeout},
	}
}

// FlexibleFloat accepts both JSON numbers and numeric strings for prices.
type FlexibleFloat float64

// UnmarshalJSON implements json.Unmarshaler.
func (f *FlexibleFloat) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	s = strings.Trim(s, `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*f = FlexibleFloat(n)
	return nil
}

// PriceRate is one charge item (input/output/cache/video duration...) of a tier.
type PriceRate struct {
	ChargeItem    string        `json:"ChargeItem"`
	Description   string        `json:"ChargeItemDescription"`
	DescriptionEn string        `json:"ChargeItemDescriptionEn"`
	Price         FlexibleFloat `json:"Price"`
	Currency      string        `json:"Currency"`
	Unit          string        `json:"Unit"`
	UnitEn        string        `json:"UnitEn"`
}

// PriceTier is one context-length, resolution or variant pricing tier.
type PriceTier struct {
	Condition   string      `json:"Condition"`
	Description string      `json:"Description"`
	Rates       []PriceRate `json:"Rates"`
}

// ModelPricing is one model entry of GET /v1/models.
type ModelPricing struct {
	ID      string      `json:"id"`
	Object  string      `json:"object"`
	OwnedBy string      `json:"owned_by"`
	Pricing []PriceTier `json:"pricing"`
}

// ModelListResponse is the GET /v1/models payload.
type ModelListResponse struct {
	Object string         `json:"object"`
	Data   []ModelPricing `json:"data"`
}

// FetchModelPricings returns every model visible to the API key with its
// pricing tiers. Models without pricing entries are dropped.
func (c *Client) FetchModelPricings(ctx context.Context) ([]ModelPricing, error) {
	body, err := c.fetch(ctx)
	if err != nil {
		return nil, err
	}

	var response ModelListResponse
	if err := common.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("astraflow: list models: decode payload: %w (body: %s)", err, truncate(string(body)))
	}

	models := make([]ModelPricing, 0, len(response.Data))
	for _, model := range response.Data {
		if len(model.Pricing) == 0 {
			continue
		}
		models = append(models, model)
	}
	return models, nil
}

// Validate checks that the API key can read the model list. It is used by the
// settings save path so an invalid key fails immediately with the upstream's
// message instead of surfacing later as a failed sync.
func (c *Client) Validate(ctx context.Context) error {
	body, err := c.fetch(ctx)
	if err != nil {
		return err
	}
	var response ModelListResponse
	if err := common.Unmarshal(body, &response); err != nil {
		return fmt.Errorf("astraflow: validate key: decode payload: %w (body: %s)", err, truncate(string(body)))
	}
	return nil
}

// fetch performs the authenticated model-list request and returns the body.
func (c *Client) fetch(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+modelsPath, nil)
	if err != nil {
		return nil, fmt.Errorf("astraflow: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("astraflow: list models: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("astraflow: list models: read body: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("astraflow: list models: http %d: %s", resp.StatusCode, truncate(string(body)))
	}
	return body, nil
}

func truncate(s string) string {
	if len(s) > 500 {
		return s[:500] + "..."
	}
	return s
}
