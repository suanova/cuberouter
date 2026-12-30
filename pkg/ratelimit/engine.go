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
// Package ratelimit selects and atomically accounts for relay request limits.
package ratelimit

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

type SubjectType string
type ResourceType string
type Metric string

const (
	// Defaulted and client-supplied output limits share the same safe bound.
	MaxOutputTokens = math.MaxInt32 / 2

	User SubjectType = "user"
	// Reserved for future scopes. Neither is accepted by Rule.Validate.
	Organization SubjectType = "organization"
	Project      SubjectType = "project"

	Model ResourceType = "model"

	Requests Metric = "requests"
	Tokens   Metric = "tokens"
)

type Subject struct {
	Type SubjectType
	ID   int
}

type Resource struct {
	Type ResourceType
	ID   string
}

// A zero Subject or Resource leaves that dimension unconstrained.
type Rule struct {
	ID       int
	Subject  Subject
	Resource Resource
	Metric   Metric
	Window   time.Duration
	Limit    int64
	Enabled  bool
}

// Validate checks a rule before it has been assigned a persistent ID.
func (r Rule) Validate() error {
	if r.Subject == (Subject{}) && r.Resource == (Resource{}) {
		return errors.New("a rate limit requires a user or a model")
	}
	if r.Subject != (Subject{}) && (r.Subject.Type != User || r.Subject.ID <= 0) {
		return errors.New("expected a user with a positive ID")
	}
	if r.Resource != (Resource{}) && (r.Resource.Type != Model || strings.TrimSpace(r.Resource.ID) == "") {
		return errors.New("expected a model with a nonblank name")
	}
	if r.Metric != Requests && r.Metric != Tokens {
		return errors.New("expected requests or tokens")
	}
	if r.Window <= 0 || r.Limit <= 0 {
		return errors.New("rate limit window and limit must be positive")
	}
	return nil
}

type scope struct {
	subject  Subject
	resource Resource
}

// RuleSet is a read-only snapshot shared by admission and rule previews.
type RuleSet struct {
	byScope map[scope][]Rule
}

func NewRuleSet(rules []Rule) (*RuleSet, error) {
	set := &RuleSet{byScope: make(map[scope][]Rule)}
	seen := make(map[int]bool, len(rules))
	for _, rule := range rules {
		if rule.ID <= 0 || seen[rule.ID] {
			return nil, fmt.Errorf("invalid or duplicate rate limit ID %d", rule.ID)
		}
		seen[rule.ID] = true
		if err := rule.Validate(); err != nil {
			return nil, fmt.Errorf("rate limit %d: %w", rule.ID, err)
		}
		if !rule.Enabled {
			continue
		}
		key := scope{rule.Subject, rule.Resource}
		set.byScope[key] = append(set.byScope[key], rule)
	}
	return set, nil
}

// Match returns every applicable rule for the authenticated actor and the
// public model name, before upstream remapping. All must pass independently.
func (s *RuleSet) Match(actorUserID int, publicModel string) []Rule {
	user := Subject{Type: User, ID: actorUserID}
	model := Resource{Type: Model, ID: publicModel}
	var matches []Rule
	matches = append(matches, s.byScope[scope{subject: user}]...)
	matches = append(matches, s.byScope[scope{resource: model}]...)
	return append(matches, s.byScope[scope{subject: user, resource: model}]...)
}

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
	if l.closed {
		return nil, errors.New("rate limit reservation closed")
	}
	now, err := l.engine.now(ctx)
	if err != nil {
		return nil, err
	}
	// A retry starts new work, unlike a late usage adjustment. Neither
	// reuse an expired reservation nor charge a later token window.
	for _, item := range l.items {
		if item.rule.Metric == Tokens && item.end <= now {
			return nil, errors.New("token reservation expired")
		}
	}
	total := l.previous + l.current
	if !l.sent {
		// Reuse the original budget, but verify Redis still holds it.
		return l.apply(ctx, now, "retry", total, total, 1)
	}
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

// Each in-flight lease owns one hash field. Write absolute amounts so a
// transport replay cannot apply the same delta twice. Close drops the field
// but keeps the settled total until the original window expires.
var applyScript = redis.NewScript(`
local op, id = ARGV[1], ARGV[2]
local denied, totals, amounts = {}, {}, {}
for i,key in ipairs(KEYS) do
 local offset = 3*(i-1)+2
 local amount = tonumber(ARGV[offset+1])
 local limit = tonumber(ARGV[offset+2])
 local old = redis.call('HGET',key,id)
 if (op=='renew' or op=='retry') and not old then return redis.error_reply('missing rate limit reservation') end
 if op=='reserve' or old then
  local used = tonumber(redis.call('HGET',key,'used') or '0')
  local delta = amount - tonumber(old or '0')
  if (op=='reserve' or op=='retry' or op=='renew') and delta>0 and used+delta>limit then
   table.insert(denied,i)
  end
  totals[i]=math.min(4503599627370496,used+delta)
  amounts[i]=amount
 end
end
if #denied>0 then return denied end
for i,key in ipairs(KEYS) do
 if totals[i] then
  redis.call('HSET',key,'used',string.format('%.0f',totals[i]))
  if op=='close' then
   redis.call('HDEL',key,id)
  else
   redis.call('HSET',key,id,string.format('%.0f',amounts[i]))
  end
  if op=='reserve' then redis.call('EXPIREAT',key,ARGV[3*i+2]) end
 end
end
return denied
`)

func (l *Lease) redisApply(ctx context.Context, now int64, op string, tokens, rpm int64) (*Denial, error) {
	var keys []string
	var items []allocation
	args := []any{op, l.id}
	for _, item := range l.items {
		if item.end <= now {
			continue
		}
		amount := tokens
		if item.rule.Metric == Requests {
			amount = rpm
		}
		keys = append(keys, item.key)
		items = append(items, item)
		args = append(args, amount, item.rule.Limit, item.end)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	result, err := applyScript.Run(ctx, l.engine.client, keys, args...).Slice()
	if err != nil || len(result) == 0 {
		return nil, err
	}
	deny := &Denial{}
	for _, v := range result {
		index, ok := v.(int64)
		if !ok || index < 1 || index > int64(len(items)) {
			return nil, errors.New("invalid rate limit reply")
		}
		item := items[index-1]
		deny.Rules = append(deny.Rules, item.rule)
		deny.RetryAfter = max(deny.RetryAfter, item.end-now)
	}
	return deny, nil
}
