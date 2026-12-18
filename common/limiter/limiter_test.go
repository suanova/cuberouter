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
package limiter

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestLimiter(t *testing.T) *RedisLimiter {
	t.Helper()
	redisServer := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return &RedisLimiter{client: client}
}

func TestRedisLimiterLoadsScriptLazily(t *testing.T) {
	limiter := newTestLimiter(t)
	allowed, err := limiter.Allow(context.Background(), "lazy-key", WithCapacity(2), WithRate(1))
	require.NoError(t, err)
	assert.True(t, allowed)
	limiter.mu.RLock()
	sha := limiter.limitScriptSHA
	limiter.mu.RUnlock()
	assert.NotEmpty(t, sha)

	allowed, err = limiter.Allow(context.Background(), "lazy-key", WithCapacity(1), WithRate(0), WithRequested(1))
	require.NoError(t, err)
	assert.True(t, allowed)
	allowed, err = limiter.Allow(context.Background(), "lazy-key", WithCapacity(1), WithRate(0), WithRequested(1))
	require.NoError(t, err)
	assert.False(t, allowed, "empty bucket must deny")
}

func TestRedisLimiterRecoversFromNoScript(t *testing.T) {
	limiter := newTestLimiter(t)
	limiter.limitScriptSHA = "0000000000000000000000000000000000000000"
	allowed, err := limiter.Allow(context.Background(), "noscript-key", WithCapacity(2), WithRate(1))
	require.NoError(t, err)
	assert.True(t, allowed)
	limiter.mu.RLock()
	sha := limiter.limitScriptSHA
	limiter.mu.RUnlock()
	assert.NotEqual(t, "0000000000000000000000000000000000000000", sha)
	assert.NotEmpty(t, sha)
}
