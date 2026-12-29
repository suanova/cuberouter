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
		})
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
