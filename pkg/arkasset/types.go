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

import "fmt"

const (
	Service         = "ark"
	APIVersion      = "2024-01-01"
	DefaultEndpoint = "https://ark.cn-beijing.volcengineapi.com"
	DefaultRegion   = "cn-beijing"
	DefaultProject  = "default"
)

type ErrorDetail struct {
	Code    string `json:"Code"`
	Message string `json:"Message"`
}

type AssetState struct {
	ID         string       `json:"Id"`
	Name       string       `json:"Name"`
	URL        string       `json:"URL"`
	GroupID    string       `json:"GroupId"`
	AssetType  string       `json:"AssetType"`
	Status     string       `json:"Status"`
	Error      *ErrorDetail `json:"Error"`
	CreateTime string       `json:"CreateTime"`
	UpdateTime string       `json:"UpdateTime"`
}

type CreateAssetRequest struct {
	GroupID   string `json:"GroupId"`
	AssetType string `json:"AssetType"`
	URL       string `json:"URL"`
	Name      string `json:"Name,omitempty"`
}

type ListFilter struct {
	GroupIDs  []string
	GroupType string
	Name      string
	Statuses  []string
	NextToken string
	PageSize  int
}

type APIError struct {
	HTTPStatus int
	Code       string
	Message    string
	RequestID  string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("ark asset api error (http=%d code=%s): %s", e.HTTPStatus, e.Code, e.Message)
}
