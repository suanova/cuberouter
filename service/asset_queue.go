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
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
)

const (
	assetQueueCapacity     = 64
	assetQueueWaitTimeout  = 3 * time.Second
	defaultAssetChannelQPS = 8
)

var ErrAssetQueueTimeout = errors.New("asset queue wait timed out")

type assetQueueItem struct {
	ctx      context.Context
	fn       func(context.Context) error
	qps      int
	started  chan struct{}
	done     chan struct{}
	err      error
	canceled atomic.Bool
}

type assetTokenBucket struct {
	tokens float64
	last   time.Time
}

type assetChannelQueue struct {
	items  chan *assetQueueItem
	bucket assetTokenBucket
	warned bool
}

type assetQueueRunner struct {
	capacity    int
	waitTimeout time.Duration
	mu          sync.Mutex
	channels    map[int]*assetChannelQueue
}

func newAssetQueue(capacity int, waitTimeout time.Duration) *assetQueueRunner {
	return &assetQueueRunner{
		capacity:    capacity,
		waitTimeout: waitTimeout,
		channels:    make(map[int]*assetChannelQueue),
	}
}

var assetQueue = newAssetQueue(assetQueueCapacity, assetQueueWaitTimeout)

func (q *assetQueueRunner) channelState(channelID int) *assetChannelQueue {
	q.mu.Lock()
	defer q.mu.Unlock()
	state, ok := q.channels[channelID]
	if !ok {
		state = &assetChannelQueue{items: make(chan *assetQueueItem, q.capacity)}
		q.channels[channelID] = state
		go q.worker(channelID, state)
	}
	return state
}

func (q *assetQueueRunner) Run(ctx context.Context, channelID, qps int, fn func(context.Context) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	state := q.channelState(channelID)
	item := &assetQueueItem{
		ctx:     ctx,
		fn:      fn,
		qps:     qps,
		started: make(chan struct{}),
		done:    make(chan struct{}),
	}
	deadline := time.Now().Add(q.waitTimeout)
	remaining := func() time.Duration {
		d := time.Until(deadline)
		if d < 0 {
			return 0
		}
		return d
	}
	timer := time.NewTimer(remaining())
	defer timer.Stop()

	select {
	case state.items <- item:
	case <-timer.C:
		return ErrAssetQueueTimeout
	case <-ctx.Done():
		return ctx.Err()
	}
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(remaining())
	select {
	case <-item.started:
		select {
		case <-item.done:
			return item.err
		case <-ctx.Done():
			return ctx.Err()
		}
	case <-timer.C:
		item.canceled.Store(true)
		return ErrAssetQueueTimeout
	case <-ctx.Done():
		item.canceled.Store(true)
		return ctx.Err()
	}
}

func (q *assetQueueRunner) worker(channelID int, state *assetChannelQueue) {
	for item := range state.items {
		if item.canceled.Load() {
			close(item.done)
			continue
		}
		if err := q.acquire(item.ctx, channelID, state, item.qps); err != nil {
			item.err = err
			close(item.started)
			close(item.done)
			continue
		}
		if item.canceled.Load() {
			item.err = ErrAssetQueueTimeout
			close(item.started)
			close(item.done)
			continue
		}
		close(item.started)
		item.err = item.fn(item.ctx)
		close(item.done)
	}
}

func (q *assetQueueRunner) acquire(ctx context.Context, channelID int, state *assetChannelQueue, qps int) error {
	if qps <= 0 {
		qps = defaultAssetChannelQPS
	}
	if common.RedisEnabled && common.RDB != nil {
		rateLimiter := limiter.New(ctx, common.RDB)
		key := fmt.Sprintf("asset:qps:%d", channelID)
		for {
			allowed, err := rateLimiter.Allow(
				ctx,
				key,
				limiter.WithRate(int64(qps)),
				limiter.WithCapacity(int64(qps)),
			)
			if err != nil {
				break
			}
			if allowed {
				return nil
			}
			timer := time.NewTimer(25 * time.Millisecond)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			}
		}
	}
	q.warnInProcessOnce(channelID, state)
	return q.acquireInProcess(ctx, state, qps)
}

func (q *assetQueueRunner) warnInProcessOnce(channelID int, state *assetChannelQueue) {
	q.mu.Lock()
	first := !state.warned
	state.warned = true
	q.mu.Unlock()
	if first {
		common.SysError(fmt.Sprintf(
			"asset queue channel %d: redis rate limiter unavailable, using in-process token bucket; multi-instance aggregate QPS may exceed budget",
			channelID,
		))
	}
}

func (q *assetQueueRunner) acquireInProcess(ctx context.Context, state *assetChannelQueue, qps int) error {
	rate := float64(qps)
	capacity := float64(qps)
	for {
		now := time.Now()
		q.mu.Lock()
		if state.bucket.last.IsZero() {
			state.bucket.tokens = capacity
		} else {
			elapsed := now.Sub(state.bucket.last).Seconds()
			state.bucket.tokens = math.Min(capacity, state.bucket.tokens+elapsed*rate)
		}
		state.bucket.last = now
		if state.bucket.tokens >= 1 {
			state.bucket.tokens -= 1
			q.mu.Unlock()
			return nil
		}
		wait := time.Duration((1 - state.bucket.tokens) / rate * float64(time.Second))
		q.mu.Unlock()
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}
