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
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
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

func TestRuleAdmission(t *testing.T) {
	backends := []string{"memory", "miniredis"}
	if os.Getenv("CUBEROUTER_TEST_RATE_REDIS") != "" {
		backends = append(backends, "external")
	}
	for _, backend := range backends {
		t.Run(backend, func(t *testing.T) {
			now := time.Unix(359, 0)
			a := NewEngine(nil)
			b := a
			if backend != "memory" {
				addr := os.Getenv("CUBEROUTER_TEST_RATE_REDIS")
				if backend == "miniredis" {
					srv := miniredis.RunT(t)
					srv.SetTime(now)
					addr = srv.Addr()
				} else {
					now = time.Now().Truncate(5 * time.Minute).Add(359 * time.Second)
				}
				a = NewEngine(redis.NewClient(&redis.Options{Addr: addr}))
				b = NewEngine(redis.NewClient(&redis.Options{Addr: addr}))
				t.Cleanup(func() { a.client.Close(); b.client.Close() })
			}
			a.clock = func() time.Time { return now }
			b.clock = a.clock
			ctx := context.Background()
			user := Rule{ID: 1, Subject: Subject{User, 7}, Metric: Requests, Limit: 2, Window: time.Minute, Enabled: true}
			model := Rule{ID: 2, Resource: Resource{Model, "A"}, Metric: Tokens, Limit: 100, Window: time.Minute, Enabled: true}
			if backend == "external" {
				// Repeated runs on a dedicated server must not reuse a live bucket.
				user.ID = int(uuid.New().ID()) + 1
				model.Resource.ID = uuid.NewString()
			}
			pair := Rule{ID: 3, Subject: user.Subject, Resource: model.Resource, Metric: Requests, Limit: 1, Window: 5 * time.Minute, Enabled: true}
			rules := []Rule{user, model, pair}
			ticket, deny, err := a.Reserve(ctx, rules, 60)
			require.NoError(t, err)
			require.Nil(t, deny)
			require.NoError(t, ticket.Close())
			ticket, deny, err = b.Reserve(ctx, rules, 60)
			require.NoError(t, err)
			require.Nil(t, deny)
			ticket.Sent()
			for _, value := range []int64{20, 65, 65, 58} {
				require.NoError(t, ticket.Observe(value, false))
			}
			_, deny, err = a.Reserve(ctx, rules, 36)
			require.NoError(t, err)
			require.NotNil(t, deny)
			assert.ElementsMatch(t, []Rule{model, pair}, deny.Rules)
			assert.Equal(t, int64(241), deny.RetryAfter)
			require.NoError(t, ticket.Observe(32, true))
			require.NoError(t, ticket.Observe(32, true))
			require.NoError(t, ticket.Close())
			require.NoError(t, ticket.Close())
			next, deny, err := a.Reserve(ctx, []Rule{user, model}, 68)
			require.NoError(t, err)
			require.Nil(t, deny, "a rejected batch must not use any request slot")
			next.Sent()
			require.NoError(t, next.Close())
			_, deny, err = b.Reserve(ctx, []Rule{user, model}, 1)
			require.NoError(t, err)
			require.NotNil(t, deny)
			assert.ElementsMatch(t, []Rule{user, model}, deny.Rules)
			now = now.Add(2 * time.Second)
			long := model
			long.ID = 4
			long.Window = 5 * time.Minute
			stream, deny, err := a.Reserve(ctx, []Rule{model, long}, 60)
			require.NoError(t, err)
			require.Nil(t, deny)
			stream.Sent()
			now = now.Add(time.Minute)
			_, err = stream.Retry(ctx)
			require.ErrorContains(t, err, "token reservation expired")
			other, deny, err := b.Reserve(ctx, []Rule{model}, 9)
			require.NoError(t, err)
			require.Nil(t, deny)
			other.Sent()
			require.NoError(t, other.Close())
			require.NoError(t, stream.Observe(35, true))
			require.NoError(t, stream.Close())
			_, deny, err = a.Reserve(ctx, []Rule{model, long}, 92)
			require.NoError(t, err)
			require.NotNil(t, deny)
			assert.ElementsMatch(t, []Rule{model, long}, deny.Rules)
			last, deny, err := b.Reserve(ctx, []Rule{model, long}, 65)
			require.NoError(t, err)
			require.Nil(t, deny)
			require.NoError(t, last.Close())

			unsent, deny, err := a.Reserve(ctx, []Rule{model}, 20)
			require.NoError(t, err)
			require.Nil(t, deny)
			now = now.Add(time.Minute)
			_, err = unsent.Retry(ctx)
			require.ErrorContains(t, err, "token reservation expired")
			require.NoError(t, unsent.Close())
			_, deny, err = b.Reserve(ctx, []Rule{model}, 100)
			require.NoError(t, err)
			require.Nil(t, deny)

			retryRule := model
			retryRule.ID = 8
			attempts, deny, err := a.Reserve(ctx, []Rule{retryRule}, 50)
			require.NoError(t, err)
			require.Nil(t, deny)
			require.NoError(t, attempts.Observe(12, true))
			deny, err = attempts.Retry(ctx)
			require.NoError(t, err)
			require.Nil(t, deny)
			require.NoError(t, attempts.Observe(55, false))
			require.NoError(t, attempts.Observe(28, true))
			require.NoError(t, attempts.Close())
			_, deny, err = b.Reserve(ctx, []Rule{retryRule}, 61)
			require.NoError(t, err)
			require.NotNil(t, deny, "settlement must retain both attempts, 12+28")
			_, deny, err = b.Reserve(ctx, []Rule{retryRule}, 60)
			require.NoError(t, err)
			require.Nil(t, deny)

			// An attachment may leave the gateway before conversion fails.
			// A retry must still fit, and closing must return the entire TPM.
			uploads, generation := user, model
			uploads.ID, generation.ID = 9, 10
			uploads.Resource = model.Resource
			uploads.Limit = 1
			lease, deny, err := a.Reserve(ctx, []Rule{uploads, generation}, 100)
			require.NoError(t, err)
			require.Nil(t, deny)
			lease.AttachmentSent()
			deny, err = lease.Retry(ctx)
			require.NoError(t, err)
			require.Nil(t, deny)
			lease.AttachmentSent()
			require.NoError(t, lease.Close())
			_, deny, err = b.Reserve(ctx, []Rule{uploads, generation}, 100)
			require.NoError(t, err)
			require.NotNil(t, deny)
			assert.Equal(t, []Rule{uploads}, deny.Rules)
			_, deny, err = b.Reserve(ctx, []Rule{generation}, 100)
			require.NoError(t, err)
			require.Nil(t, deny)
		})
	}
}

func TestRetryKeepsOneReservationOrStopsOnLostRedisState(t *testing.T) {
	srv := miniredis.RunT(t)
	srv.SetTime(time.Unix(359, 0))
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer client.Close()
	ctx := context.Background()
	engine := NewEngine(client)
	for _, sent := range []bool{false, true} {
		lease, deny, err := engine.Reserve(ctx, []Rule{{ID: 2, Metric: Tokens, Limit: 100, Window: time.Minute}}, 40)
		require.NoError(t, err)
		require.Nil(t, deny)
		if sent {
			lease.Sent()
		}
		srv.FlushAll()
		_, err = lease.Retry(ctx)
		require.ErrorContains(t, err, "missing rate limit reservation")
		require.NoError(t, lease.Close())
		assert.Empty(t, srv.Keys())
	}
}

func TestRetryKeepsOneRequestAndChargesSentAttempts(t *testing.T) {
	ctx := context.Background()
	rules := []Rule{{ID: 1, Metric: Requests, Limit: 2, Window: time.Minute}, {ID: 2, Metric: Tokens, Limit: 100, Window: time.Minute}}
	engine := NewEngine(nil)
	lease, deny, err := engine.Reserve(ctx, rules, 60)
	require.NoError(t, err)
	require.Nil(t, deny)
	lease.Sent()
	require.NoError(t, lease.Observe(12, true))
	deny, err = lease.Retry(ctx)
	require.NoError(t, err)
	require.Nil(t, deny)
	lease.Sent()
	require.NoError(t, lease.Observe(25, true))
	require.NoError(t, lease.Close())
	second, deny, err := engine.Reserve(ctx, rules, 63)
	require.NoError(t, err)
	require.Nil(t, deny)
	second.Sent()
	deny, err = second.Retry(ctx)
	require.NoError(t, err)
	require.NotNil(t, deny)
	assert.Equal(t, []Rule{rules[1]}, deny.Rules)
	require.NoError(t, second.Close())
	_, deny, err = engine.Reserve(ctx, rules, 1)
	require.NoError(t, err)
	require.NotNil(t, deny)
	assert.Len(t, deny.Rules, 2)
}

func TestContendedLastSlot(t *testing.T) {
	for _, backend := range []string{"memory", "miniredis", "external"} {
		t.Run(backend, func(t *testing.T) {
			engines := []*Engine{NewEngine(nil)}
			if backend != "memory" {
				addr := os.Getenv("CUBEROUTER_TEST_RATE_REDIS")
				if backend == "miniredis" {
					addr = miniredis.RunT(t).Addr()
				} else if addr == "" {
					t.Skip("dedicated Redis address not set")
				}
				engines = nil
				for range 2 {
					client := redis.NewClient(&redis.Options{Addr: addr})
					t.Cleanup(func() { client.Close() })
					engines = append(engines, NewEngine(client))
				}
			}
			rule := Rule{ID: 9, Resource: Resource{Model, t.Name() + uuid.NewString()}, Metric: Tokens, Limit: 100, Window: time.Hour}
			var accepted, denied atomic.Int32
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := range 2 {
				wg.Go(func() {
					<-start
					lease, deny, err := engines[i%len(engines)].Reserve(context.Background(), []Rule{rule}, 60)
					if !assert.NoError(t, err) {
						return
					}
					if deny != nil {
						denied.Add(1)
						return
					}
					lease.Sent()
					assert.NoError(t, lease.Close())
					accepted.Add(1)
				})
			}
			close(start)
			wg.Wait()
			assert.Equal(t, int32(1), accepted.Load())
			assert.Equal(t, int32(1), denied.Load())
		})
	}
}
