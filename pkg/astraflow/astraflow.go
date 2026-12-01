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

// Package astraflow is a minimal client for the UCloud public API gateway
// (https://api.ucloud.cn) that reads the AstraFlow (星图) modelverse model
// square prices. It mirrors the request/signature flow of
// github.com/ucloud/ucloud-sdk-go with stdlib only:
//
//   - POST the API base URL with application/x-www-form-urlencoded body;
//   - every request carries Action + PublicKey + Signature plus business params;
//   - signature = SHA1(key-sorted "name+value" concatenation + privateKey),
//     lowercase hex, computed over the raw (unescaped) params.
package astraflow

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	// DefaultBaseURL is the UCloud public API gateway.
	DefaultBaseURL = "https://api.ucloud.cn"
	// pageSize is the page size used by FetchAllModelPrices.
	pageSize = 100
	// requestTimeout bounds one API request.
	requestTimeout = 30 * time.Second
	// modelPricesAction is the modelverse model-square price action.
	modelPricesAction = "GetUFSquareModelPrices"
)

// Credential is the API key pair from https://console.ucloud.cn/uaccount/api_manage.
type Credential struct {
	PublicKey  string
	PrivateKey string
}

// Client is a signed-form API client. Create with NewClient.
type Client struct {
	baseURL    string
	credential Credential
	httpClient *http.Client
}

// NewClient returns a client against the default UCloud gateway.
func NewClient(cred Credential) *Client {
	return NewClientWithBaseURL(DefaultBaseURL, cred)
}

// NewClientWithBaseURL returns a client against an explicit gateway (tests).
func NewClientWithBaseURL(baseURL string, cred Credential) *Client {
	return &Client{
		baseURL:    baseURL,
		credential: cred,
		httpClient: &http.Client{Timeout: requestTimeout},
	}
}

// Sign computes the UCloud API signature over params: keys sorted ascending,
// each concatenated as name+value without URL escaping, private key appended
// at the tail, SHA1 encoded as lowercase hex.
func Sign(params map[string]string, privateKey string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString(params[k])
	}
	b.WriteString(privateKey)

	sum := sha1.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// FlexibleFloat accepts both JSON numbers and numeric strings: the modelverse
// API schema declares some price fields as strings, but real responses carry
// numbers.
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
		return fmt.Errorf("astraflow: parse %q as float: %w", s, err)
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

// PriceTier is one context-length or resolution pricing tier.
type PriceTier struct {
	Condition   string      `json:"Condition"`
	Description string      `json:"Description"`
	Rates       []PriceRate `json:"Rates"`
}

// ModelPriceGroup is one matched model with its pricing tiers.
type ModelPriceGroup struct {
	Manufacturer string      `json:"Manufacturer"`
	ModelID      string      `json:"ModelId"`
	ModelName    string      `json:"ModelName"`
	Tiers        []PriceTier `json:"Tiers"`
}

// ModelPricesResponse is the GetUFSquareModelPrices response payload.
type ModelPricesResponse struct {
	Models     []ModelPriceGroup `json:"Models"`
	TotalCount int               `json:"TotalCount"`
}

// envelope is the common response frame of the UCloud public API.
type envelope struct {
	RetCode int    `json:"RetCode"`
	Action  string `json:"Action"`
	Message string `json:"Message"`
}

// FetchAllModelPrices walks Offset/Limit pages until TotalCount is covered
// and returns every matched model price group.
func (c *Client) FetchAllModelPrices(ctx context.Context) ([]ModelPriceGroup, error) {
	var all []ModelPriceGroup
	for offset := 0; ; offset += pageSize {
		params := map[string]string{
			"Offset": strconv.Itoa(offset),
			"Limit":  strconv.Itoa(pageSize),
		}
		body, err := c.call(ctx, modelPricesAction, params)
		if err != nil {
			return nil, err
		}
		var res ModelPricesResponse
		if err := common.Unmarshal(body, &res); err != nil {
			return nil, fmt.Errorf("astraflow: %s: decode payload: %w", modelPricesAction, err)
		}
		all = append(all, res.Models...)
		if len(res.Models) == 0 || len(all) >= res.TotalCount {
			break
		}
	}
	return all, nil
}

// call sends a signed POST form request for the given action and returns the
// raw response body after validating the RetCode envelope.
func (c *Client) call(ctx context.Context, action string, params map[string]string) ([]byte, error) {
	payload := make(map[string]string, len(params)+3)
	for k, v := range params {
		payload[k] = v
	}
	payload["Action"] = action
	payload["PublicKey"] = c.credential.PublicKey
	payload["Signature"] = Sign(payload, c.credential.PrivateKey)

	form := url.Values{}
	for k, v := range payload {
		form.Set(k, v)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("astraflow: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("astraflow: %s: %w", action, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("astraflow: %s: read body: %w", action, err)
	}

	var env envelope
	if err := common.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("astraflow: %s: decode response: %w (body: %s)", action, err, truncate(string(body)))
	}
	if env.RetCode != 0 {
		return nil, fmt.Errorf("astraflow: %s: retcode=%d: %s", action, env.RetCode, env.Message)
	}
	return body, nil
}

func truncate(s string) string {
	if len(s) > 500 {
		return s[:500] + "..."
	}
	return s
}
