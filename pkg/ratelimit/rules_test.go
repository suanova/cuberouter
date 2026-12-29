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
package ratelimit

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMatchReturnsAllApplicableLimits(t *testing.T) {
	user := Subject{Type: User, ID: 7}
	model := Resource{Type: Model, ID: "public/chat"}
	userRPM := Rule{ID: 1, Subject: user, Metric: Requests, Window: time.Minute, Limit: 20, Enabled: true}
	modelRPM := Rule{ID: 2, Resource: model, Metric: Requests, Window: time.Minute, Limit: 50, Enabled: true}
	pairRPM := Rule{ID: 3, Subject: user, Resource: model, Metric: Requests, Window: time.Minute, Limit: 5, Enabled: true}
	pairTPM := Rule{ID: 4, Subject: user, Resource: model, Metric: Tokens, Window: time.Minute, Limit: 800, Enabled: true}
	longWindow := Rule{ID: 5, Subject: user, Metric: Requests, Window: time.Hour, Limit: 200, Enabled: true}
	disabled := Rule{ID: 6, Subject: user, Metric: Tokens, Window: time.Minute, Limit: 1}
	rules, err := NewRuleSet([]Rule{pairTPM, userRPM, disabled, longWindow, modelRPM, pairRPM})
	require.NoError(t, err)

	for _, tt := range []struct {
		name   string
		userID int
		model  string
		want   []Rule
	}{
		{"all scopes and windows stack", 7, "public/chat", []Rule{userRPM, longWindow, modelRPM, pairRPM, pairTPM}},
		{"same user on another model", 7, "public/other", []Rule{userRPM, longWindow}},
		{"model is shared across users", 8, "public/chat", []Rule{modelRPM}},
		{"an unrelated request is unlimited", 8, "public/other", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.ElementsMatch(t, tt.want, rules.Match(tt.userID, tt.model))
		})
	}
}

func TestDisabledRulesAndMissingConfigurationAreUnlimited(t *testing.T) {
	disabled := Rule{ID: 1, Subject: Subject{Type: User, ID: 7}, Metric: Requests, Window: time.Minute, Limit: 1}
	for _, config := range [][]Rule{nil, {disabled}} {
		rules, err := NewRuleSet(config)
		require.NoError(t, err)
		assert.Empty(t, rules.Match(7, "chat"))
	}
}

func TestRulePreviewCannotChangeActiveLimits(t *testing.T) {
	original := Rule{ID: 1, Resource: Resource{Type: Model, ID: "chat"}, Metric: Requests, Window: time.Minute, Limit: 10, Enabled: true}
	config := []Rule{original}
	rules, err := NewRuleSet(config)
	require.NoError(t, err)

	config[0].Enabled = false
	preview := rules.Match(7, "chat")
	require.Len(t, preview, 1)
	preview[0].Limit = 100
	assert.Equal(t, []Rule{original}, rules.Match(8, "chat"))

	updated, err := NewRuleSet(config)
	require.NoError(t, err)
	assert.Empty(t, updated.Match(8, "chat"))
}

func TestInvalidRuleCannotBecomeAnUnscopedLimit(t *testing.T) {
	model := Resource{Type: Model, ID: "chat"}
	for _, tt := range []struct {
		name     string
		subject  Subject
		resource Resource
	}{
		{"global", Subject{}, Resource{}},
		{"missing subject type", Subject{ID: 1}, model},
		{"missing user ID", Subject{Type: User}, model},
		{"invalid user ID", Subject{Type: User, ID: -1}, model},
		{"group", Subject{Type: "group", ID: 1}, model},
		{"reserved organization", Subject{Type: Organization, ID: 1}, model},
		{"reserved project", Subject{Type: Project, ID: 1}, model},
		{"missing resource type", Subject{Type: User, ID: 7}, Resource{ID: "chat"}},
		{"blank model", Subject{Type: User, ID: 7}, Resource{Type: Model, ID: " "}},
		{"channel", Subject{}, Resource{Type: "channel", ID: "1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rule := Rule{ID: 1, Subject: tt.subject, Resource: tt.resource, Metric: Requests, Window: time.Minute, Limit: 1, Enabled: true}
			_, err := NewRuleSet([]Rule{rule})
			require.Error(t, err)
		})
	}
}

func TestRejectInvalidLimits(t *testing.T) {
	valid := Rule{ID: 1, Subject: Subject{Type: User, ID: 7}, Metric: Requests, Window: time.Minute, Limit: 1, Enabled: true}
	for _, tt := range []struct {
		name   string
		metric Metric
		window time.Duration
		limit  int64
	}{
		{"unsupported metric", "concurrency", time.Minute, 1},
		{"zero window", Requests, 0, 1},
		{"negative window", Tokens, -time.Second, 1},
		{"zero limit", Requests, time.Minute, 0},
		{"negative limit", Tokens, time.Minute, -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rule := valid
			rule.Metric, rule.Window, rule.Limit = tt.metric, tt.window, tt.limit
			_, err := NewRuleSet([]Rule{rule})
			require.Error(t, err)
		})
	}
	_, err := NewRuleSet([]Rule{valid, valid})
	require.Error(t, err, "one rule must not be charged twice")
}
