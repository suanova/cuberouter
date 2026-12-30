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
package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func waitForQueueJobStart(t *testing.T, started <-chan struct{}, done <-chan error) {
	t.Helper()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("queue job ended before starting: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("queue job did not start in time")
	}
}

func TestAssetQueueTimeoutWhenWorkerBusy(t *testing.T) {
	queue := newAssetQueue(4, 30*time.Millisecond)
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWorker := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseWorker()
	firstErr := make(chan error, 1)
	go func() {
		firstErr <- queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	waitForQueueJobStart(t, started, firstErr)

	var secondRan atomic.Bool
	start := time.Now()
	err := queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
		secondRan.Store(true)
		return nil
	})
	assert.ErrorIs(t, err, ErrAssetQueueTimeout)
	assert.Less(t, time.Since(start), time.Second)
	assert.False(t, secondRan.Load(), "expired queue item must not run its callback")

	releaseWorker()
	require.NoError(t, <-firstErr)
	require.NoError(t, queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
		return nil
	}))
	assert.False(t, secondRan.Load(), "expired queue item must not run after worker release")
}

func TestAssetQueueTimeoutWhenFull(t *testing.T) {
	queue := newAssetQueue(1, 60*time.Millisecond)
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWorker := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseWorker()
	firstErr := make(chan error, 1)
	go func() {
		firstErr <- queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	waitForQueueJobStart(t, started, firstErr)

	state := queue.channelState("channel:54")
	secondErr := make(chan error, 1)
	go func() {
		secondErr <- queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
			return nil
		})
	}()
	require.Eventually(t, func() bool { return len(state.items) == 1 }, time.Second, time.Millisecond)

	err := queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
		return nil
	})
	assert.ErrorIs(t, err, ErrAssetQueueTimeout)

	releaseWorker()
	require.NoError(t, <-firstErr)
	select {
	case err := <-secondErr:
		assert.ErrorIs(t, err, ErrAssetQueueTimeout)
	case <-time.After(time.Second):
		t.Fatal("second queued call did not return")
	}
}

func TestAssetQueueFIFO(t *testing.T) {
	queue := newAssetQueue(8, time.Second)
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWorker := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseWorker()
	var mu sync.Mutex
	var order []int
	firstErr := make(chan error, 1)
	go func() {
		firstErr <- queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
			mu.Lock()
			order = append(order, 1)
			mu.Unlock()
			close(started)
			<-release
			return nil
		})
	}()
	waitForQueueJobStart(t, started, firstErr)

	state := queue.channelState("channel:54")
	var wg sync.WaitGroup
	for id := 2; id <= 4; id++ {
		current := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
				mu.Lock()
				order = append(order, current)
				mu.Unlock()
				return nil
			})
			assert.NoError(t, err)
		}()
		require.Eventually(t, func() bool { return len(state.items) == current-1 }, time.Second, time.Millisecond)
	}
	releaseWorker()
	require.NoError(t, <-firstErr)
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []int{1, 2, 3, 4}, order)
}

func TestAssetQueuePassesCallError(t *testing.T) {
	queue := newAssetQueue(4, time.Second)
	sentinel := errors.New("upstream failed")
	err := queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
		return sentinel
	})
	assert.ErrorIs(t, err, sentinel)
}

func TestAssetQueueSeparatesStringKeys(t *testing.T) {
	queue := newAssetQueue(1, 60*time.Millisecond)
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWorker := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseWorker()
	firstErr := make(chan error, 1)
	go func() {
		firstErr <- queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	waitForQueueJobStart(t, started, firstErr)

	var anotherKeyRan atomic.Bool
	err := queue.Run(context.Background(), "org_library:wumi-ark", 10000, func(ctx context.Context) error {
		anotherKeyRan.Store(true)
		return nil
	})
	require.NoError(t, err)
	assert.True(t, anotherKeyRan.Load(), "a different queue key must use its own worker")
	assert.NotSame(t, queue.channelState("channel:54"), queue.channelState("org_library:wumi-ark"))

	var blockedKeyRan atomic.Bool
	err = queue.Run(context.Background(), "channel:54", 10000, func(ctx context.Context) error {
		blockedKeyRan.Store(true)
		return nil
	})
	assert.ErrorIs(t, err, ErrAssetQueueTimeout)
	assert.False(t, blockedKeyRan.Load())

	releaseWorker()
	require.NoError(t, <-firstErr)
}

func TestAssetQueueRedisLimiterKeyUsesQueueKey(t *testing.T) {
	previousRedisEnabled := common.RedisEnabled
	previousRDB := common.RDB
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.RedisEnabled = true
	common.RDB = client
	t.Cleanup(func() {
		_ = client.Close()
		common.RedisEnabled = previousRedisEnabled
		common.RDB = previousRDB
	})

	queue := newAssetQueue(4, time.Second)
	require.NoError(t, queue.Run(context.Background(), "channel:54", 8, func(ctx context.Context) error {
		return nil
	}))
	require.NoError(t, queue.Run(context.Background(), "org_library:wumi-ark", 8, func(ctx context.Context) error {
		return nil
	}))
	assert.ElementsMatch(t, []string{
		"asset:qps:channel:54",
		"asset:qps:org_library:wumi-ark",
	}, server.Keys())
}
