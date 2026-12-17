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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	maxArkResponseBytes     = 1 << 20
	maxArkErrorMessageBytes = 512
)

type Client struct {
	Endpoint    string
	Region      string
	Service     string
	ProjectName string
	AccessKey   string
	SecretKey   string
	HTTP        *http.Client
	now         func() time.Time
}

func NewClient(endpoint, region, projectName, accessKey, secretKey string, httpClient *http.Client) *Client {
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	if region == "" {
		region = DefaultRegion
	}
	if projectName == "" {
		projectName = DefaultProject
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		Endpoint:    endpoint,
		Region:      region,
		Service:     Service,
		ProjectName: projectName,
		AccessKey:   accessKey,
		SecretKey:   secretKey,
		HTTP:        httpClient,
	}
}

type responseMetadata struct {
	RequestID string       `json:"RequestId"`
	Error     *ErrorDetail `json:"Error"`
}

type responseEnvelope struct {
	ResponseMetadata responseMetadata `json:"ResponseMetadata"`
	Result           json.RawMessage  `json:"Result"`
}

func (c *Client) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func isLoopbackAssetHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *Client) doAction(ctx context.Context, action string, payload any, out any) error {
	body, err := common.Marshal(payload)
	if err != nil {
		return err
	}
	parsed, err := url.Parse(strings.TrimRight(c.Endpoint, "/") + "/")
	if err != nil {
		return err
	}
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	if parsed.Scheme != "https" && !isLoopbackAssetHost(parsed.Hostname()) {
		return fmt.Errorf("ark asset endpoint must use https")
	}
	parsed.RawQuery = url.Values{"Action": {action}, "Version": {APIVersion}}.Encode()
	fullURL := parsed.String()
	signed, err := SignV4(SignRequest{
		Method:    http.MethodPost,
		URL:       fullURL,
		Headers:   map[string]string{"content-type": "application/json"},
		Body:      string(body),
		AccessKey: c.AccessKey,
		SecretKey: c.SecretKey,
		Region:    c.Region,
		Service:   c.Service,
	}, c.clock)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for name, value := range signed {
		req.Header.Set(name, value)
	}
	httpClient := *c.HTTP
	httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxArkResponseBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxArkResponseBytes {
		return &APIError{HTTPStatus: resp.StatusCode, Code: "ResponseTooLarge", Message: "ark asset response exceeds size limit"}
	}
	var envelope responseEnvelope
	envelopeErr := common.Unmarshal(raw, &envelope)
	if resp.StatusCode != http.StatusOK {
		apiErr := &APIError{HTTPStatus: resp.StatusCode, Code: "HTTPError", Message: resp.Status}
		if envelopeErr == nil {
			apiErr.RequestID = envelope.ResponseMetadata.RequestID
			if envelope.ResponseMetadata.Error != nil && envelope.ResponseMetadata.Error.Code != "" {
				apiErr.Code = envelope.ResponseMetadata.Error.Code
				apiErr.Message = envelope.ResponseMetadata.Error.Message
			}
		}
		if apiErr.Code == "HTTPError" {
			if text := strings.TrimSpace(string(raw)); text != "" {
				if len(text) > maxArkErrorMessageBytes {
					text = text[:maxArkErrorMessageBytes]
				}
				apiErr.Message = text
			}
		}
		return apiErr
	}
	if envelopeErr != nil {
		return fmt.Errorf("decode ark asset response: %w", envelopeErr)
	}
	if envelope.ResponseMetadata.Error != nil && envelope.ResponseMetadata.Error.Code != "" {
		return &APIError{
			HTTPStatus: resp.StatusCode,
			Code:       envelope.ResponseMetadata.Error.Code,
			Message:    envelope.ResponseMetadata.Error.Message,
			RequestID:  envelope.ResponseMetadata.RequestID,
		}
	}
	if out == nil {
		return nil
	}
	if len(envelope.Result) == 0 {
		return &APIError{HTTPStatus: resp.StatusCode, Code: "InvalidResponse", Message: "empty result", RequestID: envelope.ResponseMetadata.RequestID}
	}
	if err := common.Unmarshal(envelope.Result, out); err != nil {
		return fmt.Errorf("decode ark asset result: %w", err)
	}
	return nil
}

func (c *Client) CreateAssetGroup(ctx context.Context, name string) (string, error) {
	payload := struct {
		Name        string `json:"Name"`
		ProjectName string `json:"ProjectName"`
	}{Name: name, ProjectName: c.ProjectName}
	var result struct {
		ID string `json:"Id"`
	}
	if err := c.doAction(ctx, "CreateAssetGroup", payload, &result); err != nil {
		return "", err
	}
	if result.ID == "" {
		return "", &APIError{HTTPStatus: http.StatusOK, Code: "InvalidResponse", Message: "empty asset group id"}
	}
	return result.ID, nil
}

func (c *Client) CreateAsset(ctx context.Context, request CreateAssetRequest) (string, error) {
	payload := struct {
		GroupID     string `json:"GroupId"`
		AssetType   string `json:"AssetType"`
		URL         string `json:"URL"`
		Name        string `json:"Name,omitempty"`
		ProjectName string `json:"ProjectName"`
	}{
		GroupID:     request.GroupID,
		AssetType:   request.AssetType,
		URL:         request.URL,
		Name:        request.Name,
		ProjectName: c.ProjectName,
	}
	var result struct {
		ID string `json:"Id"`
	}
	if err := c.doAction(ctx, "CreateAsset", payload, &result); err != nil {
		return "", err
	}
	if result.ID == "" {
		return "", &APIError{HTTPStatus: http.StatusOK, Code: "InvalidResponse", Message: "empty asset id"}
	}
	return result.ID, nil
}

func (c *Client) GetAsset(ctx context.Context, id string) (AssetState, error) {
	payload := struct {
		ID          string `json:"Id"`
		ProjectName string `json:"ProjectName"`
	}{ID: id, ProjectName: c.ProjectName}
	var state AssetState
	if err := c.doAction(ctx, "GetAsset", payload, &state); err != nil {
		return AssetState{}, err
	}
	if state.ID != id {
		return AssetState{}, &APIError{HTTPStatus: http.StatusOK, Code: "InvalidResponse", Message: "asset response id does not match request"}
	}
	if strings.TrimSpace(state.Status) == "" {
		return AssetState{}, &APIError{HTTPStatus: http.StatusOK, Code: "InvalidResponse", Message: "asset response is missing status"}
	}
	return state, nil
}

func (c *Client) DeleteAsset(ctx context.Context, id string) error {
	payload := struct {
		ID          string `json:"Id"`
		ProjectName string `json:"ProjectName"`
	}{ID: id, ProjectName: c.ProjectName}
	return c.doAction(ctx, "DeleteAsset", payload, nil)
}

func (c *Client) ListAssets(ctx context.Context, filter ListFilter) ([]AssetState, string, error) {
	if filter.GroupType == "" {
		filter.GroupType = "AIGC"
	}
	payload := struct {
		Filter struct {
			GroupIDs  []string `json:"GroupIds,omitempty"`
			GroupType string   `json:"GroupType,omitempty"`
			Name      string   `json:"Name,omitempty"`
			Statuses  []string `json:"Statuses,omitempty"`
		} `json:"Filter"`
		MaxResults  int    `json:"MaxResults,omitempty"`
		NextToken   string `json:"NextToken,omitempty"`
		ProjectName string `json:"ProjectName"`
	}{
		MaxResults:  filter.PageSize,
		NextToken:   filter.NextToken,
		ProjectName: c.ProjectName,
	}
	payload.Filter.GroupIDs = filter.GroupIDs
	payload.Filter.GroupType = filter.GroupType
	payload.Filter.Name = filter.Name
	payload.Filter.Statuses = filter.Statuses
	var result struct {
		Items     []AssetState `json:"Items"`
		NextToken string       `json:"NextToken"`
	}
	if err := c.doAction(ctx, "ListAssets", payload, &result); err != nil {
		return nil, "", err
	}
	return result.Items, result.NextToken, nil
}
