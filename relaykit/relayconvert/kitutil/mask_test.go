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
package kitutil

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMaskSensitiveInfoMasksURLsAndAddresses(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "valid url",
			input: "see https://api.test.org/v1/users/123?key=secret",
			want:  "see https://***.org/***/***/***?key=***",
		},
		{
			name:  "malformed url masks whole value",
			input: "bad url https://internal.example.com/%zz/secret?token=abc done",
			want:  "bad url *** done",
		},
		{
			name:  "ipv4 url",
			input: "http://192.168.1.1:8080/path?token=abc",
			want:  "http://***:8080/***?token=***",
		},
		{
			name:  "ipv6 url",
			input: "https://[2001:db8::1]:8443/v1",
			want:  "https://***:8443/***",
		},
		{
			name:  "ipv4",
			input: "dial 192.168.1.1:8080 failed",
			want:  "dial ***.***.***.***:8080 failed",
		},
		{
			name:  "ipv6 compressed",
			input: "addr 2001:db8::1 down",
			want:  "addr *** down",
		},
		{
			name:  "ipv6 after label",
			input: "ip:2001:db8::1",
			want:  "ip:***",
		},
		{
			name:  "ipv6 after labeled address",
			input: "addr:2001:db8::1 down",
			want:  "addr:*** down",
		},
		{
			name:  "ipv6 trailing colon punctuation",
			input: "dial 2001:db8::1: connection refused",
			want:  "dial ***: connection refused",
		},
		{
			name:  "ipv6 label and trailing colon",
			input: "addr:2001:db8::1:",
			want:  "addr:***:",
		},
		{
			name:  "ipv6 compressed ending with double colon",
			input: "addr 2001:db8:: down",
			want:  "addr *** down",
		},
		{
			name:  "ipv6 loopback",
			input: "listen on ::1",
			want:  "listen on ***",
		},
		{
			name:  "ipv6 with zone",
			input: "link fe80::1%eth0 down",
			want:  "link ***%eth0 down",
		},
		{
			name:  "labeled ipv6 with zone",
			input: "ip:fe80::1%eth0",
			want:  "ip:***%eth0",
		},
		{
			name:  "ipv6 mapped ipv4",
			input: "from ::ffff:192.168.1.1",
			want:  "from ***",
		},
		{
			name:  "ipv6 bracketed",
			input: "proxy [2001:db8::1]:8080",
			want:  "proxy [***]:8080",
		},
		{
			name:  "authorization bearer",
			input: "Authorization: Bearer abc123",
			want:  "Authorization: Bearer ***",
		},
		{
			name:  "authorization basic",
			input: "authorization=Basic dXNlcjpwYXNz",
			want:  "authorization=Basic ***",
		},
		{
			name:  "standalone bearer",
			input: "Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig",
			want:  "Bearer ***",
		},
		{
			name:  "sk token",
			input: "Incorrect API key provided: sk-proj-abcdef123456",
			want:  "Incorrect API key provided: ***",
		},
		{
			name:  "x-api-key header",
			input: "x-api-key: abc123",
			want:  "x-api-key: ***",
		},
		{
			name:  "quoted headers json",
			input: `{"Authorization":"Bearer abc123","x-api-key":"secret"}`,
			want:  `{"Authorization":"***","x-api-key":"***"}`,
		},
		{
			name:  "quoted headers with spaces",
			input: `{"Authorization": "Bearer abc123", "x-api-key": "secret"}`,
			want:  `{"Authorization": "***", "x-api-key": "***"}`,
		},
		{
			name:  "single quoted authorization",
			input: `{'Authorization': 'Bearer abc123'}`,
			want:  `{'Authorization': '***'}`,
		},
		{
			name:  "json escaped credential value",
			input: `{"Authorization":"Bearer abc\"def"}`,
			want:  `{"Authorization":"***"}`,
		},
		{
			name:  "quoted api key",
			input: `{"api_key": "secret"}`,
			want:  `{"api_key": "***"}`,
		},
		{
			name:  "api key with comma",
			input: "api_key:abc,def",
			want:  "api_key:***",
		},
		{
			name:  "ampersand inside a plain credential",
			input: "password=***&private=***",
			want:  "password=***",
		},
		{
			name:  "api key starting with comma",
			input: "api_key:,example",
			want:  "api_key:***",
		},
		{
			name:  "quoted secret with punctuation",
			input: `{"password":"abc,def","user":"alice"}`,
			want:  `{"password":"***","user":"alice"}`,
		},
		{
			name:  "quoted secret with escaped quote and comma",
			input: `{"password":"abc\"def,ghi"}`,
			want:  `{"password":"***"}`,
		},
		{
			name:  "short standalone bearer",
			input: "Bearer abc123",
			want:  "Bearer ***",
		},
		{
			name:  "lowercase bearer credential",
			input: "bearer eyJhbGciOiJIUzI1NiJ9.payload.sig",
			want:  "bearer ***",
		},
		{
			name:  "short sk token",
			input: "sk-1234567",
			want:  "***",
		},
		{
			name:  "ordinary bearer prose preserved",
			input: "the bearer of bad news and Bearer of bad news",
			want:  "the bearer of bad news and Bearer of bad news",
		},
		{
			name:  "password field masked",
			input: "password: hunter2",
			want:  "password: ***",
		},
		{
			name:  "quoted password field masked",
			input: `{"password":"hunter2","user":"alice"}`,
			want:  `{"password":"***","user":"alice"}`,
		},
		{
			name:  "prefixed secret fields masked",
			input: "client_secret=abc123 access_token: tok_123",
			want:  "client_secret=*** access_token: ***",
		},
		{
			name:  "token counters preserved",
			input: "usage: prompt_tokens=12 total_tokens: 34",
			want:  "usage: prompt_tokens=12 total_tokens: 34",
		},
		{
			name:  "timestamp preserved",
			input: "at 12:34:56 and 2026-12-28T01:52:33Z",
			want:  "at 12:34:56 and 2026-12-28T01:52:33Z",
		},
		{
			name:  "cpp-like identifiers preserved",
			input: "std::vector and std::bad_alloc",
			want:  "std::vector and std::bad_alloc",
		},
		{
			name:  "mac address preserved",
			input: "mac 00:1A:2B:3C:4D:5E ok",
			want:  "mac 00:1A:2B:3C:4D:5E ok",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, MaskSensitiveInfo(tt.input))
		})
	}
}

func TestMaskSignedURLPreservesMaskedQueryFields(t *testing.T) {
	signedFields := []string{"X-Amz-Credential=***", "X-Amz-Signature=***"}
	tests := []struct {
		query string
		want  []string
	}{
		{"X-Amz-Credential=private&X-Amz-Signature=signed", signedFields},
		{"X-Amz-Signature=signed&X-Amz-Credential=private", signedFields},
		{"api_key=private&token=secret&authorization=signed", []string{"api_key=***", "token=***", "authorization=***"}},
	}
	for _, tc := range tests {
		for _, mask := range []func(string) string{MaskSensitiveInfo, MaskSensitiveURLsAndKeys} {
			got := mask("https://bucket.example.com/path?" + tc.query + " password=outside")
			base, query, _ := strings.Cut(got, "?")
			fields, rest, _ := strings.Cut(query, " ")
			assert.Equal(t, "https://***.com/***", base)
			assert.ElementsMatch(t, tc.want, strings.Split(fields, "&"))
			assert.Equal(t, "password=***", rest)
		}
	}
}

func TestMaskSensitiveURLsAndKeysPreservesIdentifiers(t *testing.T) {
	assert.Equal(t, "response.format", MaskSensitiveURLsAndKeys("response.format"))
	assert.Equal(t, "***", MaskSensitiveURLsAndKeys("https://internal.example.com/%zz/secret?token=abc"))
	assert.Equal(t, "addr ***", MaskSensitiveURLsAndKeys("addr 2001:db8::1"))
	assert.Equal(t, "ip:***", MaskSensitiveURLsAndKeys("ip:2001:db8::1"))
	assert.Equal(t, "http://***:8080/***", MaskSensitiveURLsAndKeys("http://192.168.1.1:8080/path"))
	assert.Equal(t, "api_key:***", MaskSensitiveURLsAndKeys("api_key:secret"))
	assert.Equal(t, "api_key:***", MaskSensitiveURLsAndKeys("api_key:abc,def"))
	assert.Equal(t, "api_key:***", MaskSensitiveURLsAndKeys("api_key:,example"))
	assert.Equal(t, "Authorization: Bearer ***", MaskSensitiveURLsAndKeys("Authorization: Bearer abc123"))
	assert.Equal(t, `{"Authorization":"***","x-api-key":"***"}`, MaskSensitiveURLsAndKeys(`{"Authorization":"Bearer abc123","x-api-key":"secret"}`))
	assert.Equal(t, `{"password":"***"}`, MaskSensitiveURLsAndKeys(`{"password":"abc,def"}`))
	assert.Equal(t, "addr:***:", MaskSensitiveURLsAndKeys("addr:2001:db8::1:"))
}
