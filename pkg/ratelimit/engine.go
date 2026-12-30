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
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

// Leave room for overages while keeping Redis Lua integer arithmetic exact.
const MaxCount int64 = 1 << 40
const maxTotal int64 = 1 << 52

type Engine struct {
	client  *redis.Client
	clock   func() time.Time
	mu      sync.Mutex
	buckets map[string]*bucket
	sweep   int64
}

type bucket struct {
	end, used int64
}

func NewEngine(client *redis.Client) *Engine {
	return &Engine{client: client, buckets: make(map[string]*bucket)}
}

type Denial struct {
	Rules      []Rule
	RetryAfter int64
}

type allocation struct {
	rule Rule
	key  string
	end  int64
}

type Lease struct {
	mu                            sync.Mutex
	engine                        *Engine
	id                            string
	items                         []allocation
	estimate, previous, current   int64
	sent, everSent, final, closed bool
}

func (e *Engine) now(ctx context.Context) (int64, error) {
	if e.clock != nil {
		return e.clock().Unix(), nil
	}
	if e.client == nil {
		return time.Now().Unix(), nil
	}
	t, err := e.client.Time(ctx).Result()
	return t.Unix(), err
}

// Reserve admits the entire batch or leaves every bucket unchanged.
func (e *Engine) Reserve(ctx context.Context, rules []Rule, tokens int64) (*Lease, *Denial, error) {
	if tokens < 0 || tokens > MaxCount {
		return nil, nil, errors.New("invalid token reservation")
	}
	now, err := e.now(ctx)
	if err != nil {
		return nil, nil, err
	}
	l := &Lease{engine: e, id: uuid.NewString(), estimate: tokens, current: tokens}
	for _, r := range rules {
		seconds := int64(r.Window / time.Second)
		if seconds <= 0 || r.Limit <= 0 || r.Limit > MaxCount {
			return nil, nil, errors.New("invalid rate limit")
		}
		end := now - now%seconds + seconds
		// Only bound dimensions enter the key. A user's other models and a
		// model's other users must see the same counter.
		identity := fmt.Sprintf("%d:%s:%d:%s:%d:%s:%s", r.ID, r.Subject.Type, r.Subject.ID, r.Metric, seconds, r.Resource.Type, r.Resource.ID)
		key := fmt.Sprintf("rateLimit:{rules}:v1:%x:%d", sha256.Sum256([]byte(identity)), end)
		l.items = append(l.items, allocation{r, key, end})
	}
	deny, err := l.apply(ctx, now, "reserve", 0, tokens, 1)
	if err != nil || deny != nil {
		return nil, deny, err
	}
	return l, nil, nil
}

func (l *Lease) Sent() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent, l.everSent = true, true
}

// Observe receives cumulative usage for one attempt. A partial snapshot
// never releases capacity. Only a definitive final total can do that.
func (l *Lease) Observe(tokens int64, final bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.final || tokens < 0 || (tokens == 0 && !final) {
		return nil
	}
	if tokens > MaxCount {
		tokens = MaxCount
		final = false
	}
	l.sent, l.everSent = true, true
	if !final && tokens <= l.current {
		return nil
	}
	if tokens != l.current {
		if err := l.adjust("observe", l.previous+tokens, 1); err != nil {
			return err
		}
	}
	l.current, l.final = tokens, final
	return nil
}

// ReserveRealtimeTurn admits another generation on the same socket. The
// previous turn was already observed, even if it ran over its reservation.
// Never move an existing connection into a fresh token window.
func (l *Lease) ReserveRealtimeTurn(ctx context.Context, cumulative int64) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.final {
		return false, nil
	}
	if l.estimate == 0 {
		return true, nil // RPM only
	}
	if cumulative <= 0 || cumulative > MaxCount-l.estimate {
		return false, nil
	}
	now, err := l.engine.now(ctx)
	if err != nil {
		return false, err
	}
	for _, item := range l.items {
		if item.rule.Metric == Tokens && item.end <= now {
			return false, nil
		}
	}
	next := max(l.current, cumulative+l.estimate)
	deny, err := l.apply(ctx, now, "renew", l.previous+l.current, l.previous+next, 1)
	if err != nil || deny != nil {
		return false, err
	}
	l.current = next
	return true, nil
}

// Retry reserves a new output budget only if the previous attempt left
// the gateway. All attempts share the original RPM slot and window.
func (l *Lease) Retry(ctx context.Context) (*Denial, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || !l.sent {
		return nil, nil
	}
	now, err := l.engine.now(ctx)
	if err != nil {
		return nil, err
	}
	total := l.previous + l.current
	deny, err := l.apply(ctx, now, "retry", total, total+l.estimate, 1)
	if err != nil || deny != nil {
		return deny, err
	}
	l.previous, l.current = total, l.estimate
	l.sent, l.final = false, false
	return nil, nil
}

// Close is also called on cancellation and before-dispatch failures.
func (l *Lease) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	tokens, rpm := l.previous, int64(0)
	if l.sent {
		tokens += l.current
	}
	if l.everSent {
		rpm = 1
	}
	if err := l.adjust("close", tokens, rpm); err != nil {
		return err
	}
	l.closed = true
	return nil
}

func (l *Lease) adjust(op string, tokens, rpm int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	now, err := l.engine.now(ctx)
	if err != nil {
		return err
	}
	_, err = l.apply(ctx, now, op, l.previous+l.current, tokens, rpm)
	return err
}

func (l *Lease) apply(ctx context.Context, now int64, op string, old, tokens, rpm int64) (*Denial, error) {
	e := l.engine
	if e.client != nil {
		return l.redisApply(ctx, now, op, tokens, rpm)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if now >= e.sweep {
		for key, b := range e.buckets {
			if b.end <= now {
				delete(e.buckets, key)
			}
		}
		e.sweep = now + 60
	}
	var deny Denial
	deltas := make([]int64, len(l.items))
	for i, item := range l.items {
		if item.end <= now {
			continue
		}
		delta := tokens - old
		if item.rule.Metric == Requests {
			delta = rpm - 1
			if op == "reserve" {
				delta = rpm
			}
		}
		var used int64
		if b := e.buckets[item.key]; b != nil {
			used = b.used
		} else if op != "reserve" {
			continue
		}
		if (op == "reserve" || op == "retry" || op == "renew") && delta > 0 && used > item.rule.Limit-delta {
			deny.Rules = append(deny.Rules, item.rule)
			deny.RetryAfter = max(deny.RetryAfter, item.end-now)
		}
		deltas[i] = delta
	}
	if len(deny.Rules) > 0 {
		return &deny, nil
	}
	for i, delta := range deltas {
		item := l.items[i]
		if item.end <= now {
			continue
		}
		b := e.buckets[item.key]
		if b == nil {
			if op != "reserve" {
				continue
			}
			b = &bucket{end: item.end}
			e.buckets[item.key] = b
		}
		b.used = min(maxTotal, b.used+delta)
	}
	return nil, nil
}
