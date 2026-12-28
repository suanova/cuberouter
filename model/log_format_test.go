package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFormatUserLogsStripsQuotaSaturation verifies the admin-only quota
// saturation marker (nested under other.admin_info) is removed for non-admin
// log views, since formatUserLogs strips the whole admin_info object.
func TestFormatUserLogsStripsQuotaSaturation(t *testing.T) {
	other := common.MapToJsonStr(map[string]interface{}{
		"model_price": 0.004,
		"admin_info": map[string]interface{}{
			"quota_saturation": map[string]interface{}{
				"op":      "QuotaFromDecimal",
				"kind":    "overflow",
				"clamped": common.MaxQuota,
			},
		},
	})
	logs := []*Log{{Other: other}}

	formatUserLogs(logs, 0)

	parsed, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	_, hasAdminInfo := parsed["admin_info"]
	require.False(t, hasAdminInfo, "admin_info (and nested quota_saturation) must be stripped for non-admin views")
	// Non-admin billing fields remain visible.
	require.Contains(t, parsed, "model_price")
}

func TestFormatUserLogsStripsAdminUpstreamDiagnostics(t *testing.T) {
	fullOther := common.MapToJsonStr(map[string]interface{}{
		"error_detail": map[string]interface{}{"message": "bad request"},
		"upstream_error": map[string]interface{}{
			"status_code":  400,
			"request_id":   "up-1",
			"body_preview": `{"error":"bad"}`,
			"endpoint":     "https://internal-upstream.example",
			"headers":      map[string]interface{}{"Retry-After": "5"},
		},
		"admin_info": map[string]interface{}{"use_channel": []interface{}{"1"}},
	})
	adminOnlyOther := common.MapToJsonStr(map[string]interface{}{
		"upstream_error": map[string]interface{}{
			"endpoint": "https://internal-upstream.example",
			"headers":  map[string]interface{}{"Retry-After": "5"},
		},
	})
	logs := []*Log{{Other: fullOther}, {Other: adminOnlyOther}}

	formatUserLogs(logs, 0)

	parsed, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	assert.NotContains(t, parsed, "admin_info")
	assert.Contains(t, parsed, "error_detail")
	upstream, ok := parsed["upstream_error"].(map[string]interface{})
	require.True(t, ok)
	assert.NotContains(t, upstream, "endpoint")
	assert.NotContains(t, upstream, "headers")
	assert.Equal(t, "up-1", upstream["request_id"])
	assert.Equal(t, `{"error":"bad"}`, upstream["body_preview"])

	emptyParsed, err := common.StrToMap(logs[1].Other)
	require.NoError(t, err)
	assert.NotContains(t, emptyParsed, "upstream_error")
}

func TestStripOrganizationRawErrorFields(t *testing.T) {
	other := common.MapToJsonStr(map[string]interface{}{
		"error_detail": map[string]interface{}{
			"type":    "invalid_request_error",
			"code":    "bad_request",
			"param":   "temperature",
			"message": "raw upstream message",
		},
		"upstream_error": map[string]interface{}{
			"status_code":  400,
			"request_id":   "up-1",
			"body_preview": `{"error":"raw body"}`,
			"endpoint":     "https://internal-upstream.example",
		},
		"model_price": 1.25,
	})
	stripped := StripOrganizationRawErrorFields(other)

	parsed, err := common.StrToMap(stripped)
	require.NoError(t, err)
	detail, ok := parsed["error_detail"].(map[string]interface{})
	require.True(t, ok)
	assert.NotContains(t, detail, "message")
	assert.Equal(t, "temperature", detail["param"])
	assert.Equal(t, "invalid_request_error", detail["type"])
	upstream, ok := parsed["upstream_error"].(map[string]interface{})
	require.True(t, ok)
	assert.NotContains(t, upstream, "body_preview")
	assert.Equal(t, "up-1", upstream["request_id"])
	assert.Contains(t, parsed, "model_price")

	onlyRaw := common.MapToJsonStr(map[string]interface{}{
		"error_detail":   map[string]interface{}{"message": "raw upstream message"},
		"upstream_error": map[string]interface{}{"body_preview": `{"error":"raw body"}`},
	})
	parsedOnly, err := common.StrToMap(StripOrganizationRawErrorFields(onlyRaw))
	require.NoError(t, err)
	assert.NotContains(t, parsedOnly, "error_detail")
	assert.NotContains(t, parsedOnly, "upstream_error")

	assert.Equal(t, "not-json", StripOrganizationRawErrorFields("not-json"))
}

func TestTaskPluginLogVisibilityIsRoleSeparated(t *testing.T) {
	other := common.MapToJsonStr(map[string]interface{}{
		"model_price": 1.25,
		"admin_info": map[string]interface{}{
			"task_plugin": map[string]interface{}{
				"key":     "document-parser",
				"name":    "Document Parser",
				"version": "1.2.3",
			},
		},
		"root_info": map[string]interface{}{
			"upstream_task_id": "upstream-private",
			"task_plugin": map[string]interface{}{
				"generation": 42,
			},
		},
	})

	t.Run("user", func(t *testing.T) {
		logs := []*Log{{Other: other}}
		formatUserLogs(logs, 0)

		parsed, err := common.StrToMap(logs[0].Other)
		require.NoError(t, err)
		assert.NotContains(t, parsed, "admin_info")
		assert.NotContains(t, parsed, "root_info")
		assert.Equal(t, 1.25, parsed["model_price"])
	})

	t.Run("admin", func(t *testing.T) {
		logs := []*Log{{Other: other}}
		FormatAdminLogs(logs)

		parsed, err := common.StrToMap(logs[0].Other)
		require.NoError(t, err)
		assert.Contains(t, parsed, "admin_info")
		assert.NotContains(t, parsed, "root_info")
	})

	t.Run("root", func(t *testing.T) {
		parsed, err := common.StrToMap(other)
		require.NoError(t, err)
		assert.Contains(t, parsed, "admin_info")
		assert.Contains(t, parsed, "root_info")
	})
}
