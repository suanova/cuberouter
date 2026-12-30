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

const (
	assetQueueItemPending int32 = iota
	assetQueueItemDispatched
	assetQueueItemExpired
)

var ErrAssetQueueTimeout = errors.New("asset queue wait timed out")

type assetQueueItem struct {
	ctx      context.Context
	deadline time.Time
	fn       func(context.Context) error
	qps      int
	state    atomic.Int32
	started  chan struct{}
	done     chan struct{}
	err      error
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
	channels    map[string]*assetChannelQueue
}

func newAssetQueue(capacity int, waitTimeout time.Duration) *assetQueueRunner {
	return &assetQueueRunner{
		capacity:    capacity,
		waitTimeout: waitTimeout,
		channels:    make(map[string]*assetChannelQueue),
	}
}

var assetQueue = newAssetQueue(assetQueueCapacity, assetQueueWaitTimeout)

func (q *assetQueueRunner) channelState(queueKey string) *assetChannelQueue {
	q.mu.Lock()
	defer q.mu.Unlock()
	state, ok := q.channels[queueKey]
	if !ok {
		state = &assetChannelQueue{items: make(chan *assetQueueItem, q.capacity)}
		q.channels[queueKey] = state
		go q.worker(queueKey, state)
	}
	return state
}

func (q *assetQueueRunner) Run(ctx context.Context, queueKey string, qps int, fn func(context.Context) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	state := q.channelState(queueKey)
	deadline := time.Now().Add(q.waitTimeout)
	item := &assetQueueItem{
		ctx:      ctx,
		deadline: deadline,
		fn:       fn,
		qps:      qps,
		started:  make(chan struct{}),
		done:     make(chan struct{}),
	}
	remaining := func() time.Duration {
		d := time.Until(deadline)
		if d < 0 {
			return 0
		}
		return d
	}
	enqueueTimer := time.NewTimer(remaining())
	defer enqueueTimer.Stop()

	select {
	case state.items <- item:
	case <-enqueueTimer.C:
		return ErrAssetQueueTimeout
	case <-ctx.Done():
		return ctx.Err()
	}
	if !enqueueTimer.Stop() {
		select {
		case <-enqueueTimer.C:
		default:
		}
	}
	waitTimer := time.NewTimer(remaining())
	defer waitTimer.Stop()
	select {
	case <-item.started:
		select {
		case <-item.done:
			return item.err
		case <-ctx.Done():
			return ctx.Err()
		}
	case <-waitTimer.C:
		if item.state.CompareAndSwap(assetQueueItemPending, assetQueueItemExpired) {
			return ErrAssetQueueTimeout
		}
		// Dispatch won the race; wait for the in-flight callback instead of
		// reporting a timeout for upstream work that already started.
		select {
		case <-item.done:
			return item.err
		case <-ctx.Done():
			return ctx.Err()
		}
	case <-ctx.Done():
		if item.state.CompareAndSwap(assetQueueItemPending, assetQueueItemExpired) {
			return ctx.Err()
		}
		return ctx.Err()
	}
}

func (q *assetQueueRunner) worker(queueKey string, state *assetChannelQueue) {
	for item := range state.items {
		if item.state.Load() != assetQueueItemPending {
			close(item.done)
			continue
		}
		acquireCtx, cancel := context.WithDeadline(item.ctx, item.deadline)
		err := q.acquire(acquireCtx, queueKey, state, item.qps)
		cancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				err = ErrAssetQueueTimeout
			}
			item.err = err
			if item.state.CompareAndSwap(assetQueueItemPending, assetQueueItemExpired) {
				close(item.started)
			}
			close(item.done)
			continue
		}
		if !item.state.CompareAndSwap(assetQueueItemPending, assetQueueItemDispatched) {
			close(item.done)
			continue
		}
		close(item.started)
		item.err = item.fn(item.ctx)
		close(item.done)
	}
}

func (q *assetQueueRunner) acquire(ctx context.Context, queueKey string, state *assetChannelQueue, qps int) error {
	if qps <= 0 {
		qps = defaultAssetChannelQPS
	}
	if common.RedisEnabled && common.RDB != nil {
		rateLimiter := limiter.New(ctx, common.RDB)
		key := fmt.Sprintf("asset:qps:%s", queueKey)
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
	if ctx.Err() != nil {
		return ctx.Err()
	}
	q.warnInProcessOnce(queueKey, state)
	return q.acquireInProcess(ctx, state, qps)
}

func (q *assetQueueRunner) warnInProcessOnce(queueKey string, state *assetChannelQueue) {
	q.mu.Lock()
	first := !state.warned
	state.warned = true
	q.mu.Unlock()
	if first {
		common.SysError(fmt.Sprintf(
			"asset queue %s: redis rate limiter unavailable, using in-process token bucket; multi-instance aggregate QPS may exceed budget",
			queueKey,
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
