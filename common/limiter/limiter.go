package limiter

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

//go:embed lua/rate_limit.lua
var rateLimitScript string

type RedisLimiter struct {
	client         *redis.Client
	mu             sync.RWMutex
	limitScriptSHA string
}

var (
	instance *RedisLimiter
	once     sync.Once
)

func New(ctx context.Context, r *redis.Client) *RedisLimiter {
	once.Do(func() {
		// 预加载脚本
		limitSHA, err := r.ScriptLoad(ctx, rateLimitScript).Result()
		if err != nil {
			common.SysLog(fmt.Sprintf("Failed to load rate limit script: %v", err))
		}
		instance = &RedisLimiter{
			client:         r,
			limitScriptSHA: limitSHA,
		}
	})

	return instance
}

func (rl *RedisLimiter) scriptSHA(ctx context.Context) (string, error) {
	rl.mu.RLock()
	sha := rl.limitScriptSHA
	rl.mu.RUnlock()
	if sha != "" {
		return sha, nil
	}
	return rl.reloadScript(ctx, "")
}

func (rl *RedisLimiter) reloadScript(ctx context.Context, staleSHA string) (string, error) {
	sha, err := rl.client.ScriptLoad(ctx, rateLimitScript).Result()
	if err != nil {
		return "", err
	}
	rl.mu.Lock()
	if rl.limitScriptSHA == "" || rl.limitScriptSHA == staleSHA {
		rl.limitScriptSHA = sha
	}
	current := rl.limitScriptSHA
	rl.mu.Unlock()
	return current, nil
}

func (rl *RedisLimiter) Allow(ctx context.Context, key string, opts ...Option) (bool, error) {
	// 默认配置
	config := &Config{
		Capacity:  10,
		Rate:      1,
		Requested: 1,
	}

	// 应用选项模式
	for _, opt := range opts {
		opt(config)
	}

	sha, err := rl.scriptSHA(ctx)
	if err != nil {
		return false, fmt.Errorf("rate limit failed: %w", err)
	}
	var result int
	for attempt := 0; attempt < 2; attempt++ {
		result, err = rl.client.EvalSha(
			ctx,
			sha,
			[]string{key},
			config.Requested,
			config.Rate,
			config.Capacity,
		).Int()
		if err == nil {
			return result == 1, nil
		}
		if !strings.Contains(err.Error(), "NOSCRIPT") {
			break
		}
		sha, err = rl.reloadScript(ctx, sha)
		if err != nil {
			break
		}
	}
	if err != nil {
		return false, fmt.Errorf("rate limit failed: %w", err)
	}
	return result == 1, nil
}

// Config 配置选项模式
type Config struct {
	Capacity  int64
	Rate      int64
	Requested int64
}

type Option func(*Config)

func WithCapacity(c int64) Option {
	return func(cfg *Config) { cfg.Capacity = c }
}

func WithRate(r int64) Option {
	return func(cfg *Config) { cfg.Rate = r }
}

func WithRequested(n int64) Option {
	return func(cfg *Config) { cfg.Requested = n }
}
