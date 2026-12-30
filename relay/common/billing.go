package common

import (
	"errors"
	"fmt"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

var ErrTaskBillingBusy = errors.New("task billing temporarily unavailable")

// A personal task can try two funding sources (token and wallet, including
// rollback), increase both reservations once, then settle or refund both.
// Midjourney publishes at most one wallet and one token change.
const (
	TaskRetryCapacity    = 10000
	TaskRetrySlots       = 10
	MidjourneyRetrySlots = 2
)

type taskRetryPool struct {
	sync.Mutex
	limit, pause, resume int
	used, pending        int
	paused               bool
	rejected             uint64
}

var taskRetries = taskRetryPool{limit: TaskRetryCapacity, pause: 8000, resume: 5000}

// TaskRetryBudget owns capacity from before the first debit or upstream
// request until the last retry finishes. Moving work between queues never
// needs a second admission and does not create an unaccounted window.
type TaskRetryBudget struct {
	pool   *taskRetryPool
	parent *TaskRetryBudget
	slots  int
	queued bool
	closed bool
}

func ReserveTaskRetries(slots int) *TaskRetryBudget {
	return taskRetries.reserve(slots)
}

func (p *taskRetryPool) reserve(slots int) *TaskRetryBudget {
	p.Lock()
	defer p.Unlock()
	if slots <= 0 || p.paused || slots > p.limit-p.used {
		p.rejected++
		return nil
	}
	p.used += slots
	return &TaskRetryBudget{pool: p, slots: slots}
}

// Take allocates a single billing operation. Direct callers without an
// enclosing submission must acquire capacity before any side effect.
func (b *TaskRetryBudget) Take() *TaskRetryBudget {
	if b == nil {
		return ReserveTaskRetries(1)
	}
	p := b.pool
	p.Lock()
	defer p.Unlock()
	if b.slots == 0 || b.queued {
		return nil
	}
	b.slots--
	return &TaskRetryBudget{pool: p, parent: b, slots: 1}
}

// Queue transfers a single slot to a worker. A SQL credit can subsequently
// become a Redis publication while still counting as one pending operation.
// A repeated handoff of the same slot has no work left to enqueue.
func (b *TaskRetryBudget) Queue() *TaskRetryBudget {
	p := b.pool
	p.Lock()
	if b.slots == 0 {
		p.Unlock()
		return nil
	}
	b.slots--
	var notice string
	if !b.queued {
		p.pending++
		if p.pending == p.limit*7/10 && !p.paused {
			notice = fmt.Sprintf("task billing retry backlog high (pending=%d capacity=%d)", p.pending, p.limit)
		}
		if !p.paused && p.pending >= p.pause {
			p.paused = true
			notice = fmt.Sprintf("pausing new task submissions (pending=%d capacity=%d)", p.pending, p.limit)
		}
	}
	p.Unlock()
	if notice != "" {
		common.SysError(notice)
	}
	return &TaskRetryBudget{pool: p, slots: 1, queued: true}
}

func (b *TaskRetryBudget) Release() {
	if b == nil {
		return
	}
	p := b.pool
	p.Lock()
	b.closed = true
	if b.parent != nil && !b.parent.closed {
		// Synchronous success makes the slot available to later legs,
		// including a funding fallback or a refund after a channel retry.
		b.parent.slots += b.slots
	} else {
		p.used -= b.slots
	}
	var notice string
	if b.queued {
		p.pending -= b.slots
		if p.paused && p.pending < p.resume {
			p.paused = false
			notice = fmt.Sprintf("resuming task submissions (pending=%d rejected=%d)", p.pending, p.rejected)
			p.rejected = 0
		}
	}
	b.slots = 0
	p.Unlock()
	if notice != "" {
		common.SysLog(notice)
	}
}

// BillingSettler 抽象计费会话的生命周期操作。
// 由 service.BillingSession 实现，存储在 RelayInfo 上以避免循环引用。
type BillingSettler interface {
	// Settle 根据实际消耗额度进行结算，计算 delta = actualQuota - preConsumedQuota，
	// 同时调整资金来源（钱包/订阅）和令牌额度。
	Settle(actualQuota int) error

	// Refund 退还所有预扣费额度（资金来源 + 令牌），幂等安全。
	// 个人异步任务在返回前确认退款结果。其他请求仍通过 gopool 异步执行。
	Refund(c *gin.Context) error

	// NeedsRefund 返回会话是否存在需要退还的预扣状态（未结算且未退款）。
	NeedsRefund() bool

	// GetPreConsumedQuota 返回实际预扣的额度值（信任用户可能为 0）。
	GetPreConsumedQuota() int

	// Reserve 将预扣额度补到目标值；若目标值不高于当前预扣额度则不做任何事。
	Reserve(targetQuota int) error
}
