// Package ratelimit 提供进程内令牌桶限流。
//
// 为什么不用 Redis：单实例部署下进程内计数就够；引入外部依赖会拖慢本地启动，
// 而且限流的目的是「防止某个客户端刷爆供应商额度」，不是精确计量。
// 多实例部署时每个实例各有配额，行为是「更宽松」而不是失效，可以接受。
package ratelimit

import (
	"math"
	"sync"
	"time"
)

// bucket 是标准令牌桶：capacity 个桶容量，每秒补充 rate 个。
type bucket struct {
	tokens float64
	last   time.Time
}

// Limiter 按 key 维护独立的令牌桶。
type Limiter struct {
	mu        sync.Mutex
	buckets   map[string]*bucket
	capacity  float64
	rate      float64 // tokens per second
	ttl       time.Duration
	lastSweep time.Time
}

// New 创建限流器。burst 是允许的瞬时突发量，perMinute 是稳态速率。
func New(burst int, perMinute int) *Limiter {
	if burst <= 0 {
		burst = 1
	}
	if perMinute <= 0 {
		perMinute = 60
	}
	return &Limiter{
		buckets:   make(map[string]*bucket),
		capacity:  float64(burst),
		rate:      float64(perMinute) / 60.0,
		ttl:       10 * time.Minute,
		lastSweep: time.Now(),
	}
}

// Allow 判断一次请求是否放行。
//
// 返回 allowed=false 时同时给出建议的重试等待时间，供 Retry-After 使用。
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	now := time.Now()

	l.mu.Lock()
	defer l.mu.Unlock()

	l.sweepLocked(now)

	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.capacity, last: now}
		l.buckets[key] = b
	}

	// 按经过的时间补充令牌
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(l.capacity, b.tokens+elapsed*l.rate)
		b.last = now
	}

	if b.tokens >= 1 {
		b.tokens -= 1
		return true, 0
	}

	// 距离下一个令牌还需要多久
	need := 1 - b.tokens
	wait := time.Duration(need / l.rate * float64(time.Second))
	if wait <= 0 {
		wait = time.Second
	}
	return false, wait
}

// sweepLocked 清理长期未使用的 key，避免 map 无限增长。
// 满桶等价于「没被限过」，删掉不影响行为。
func (l *Limiter) sweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for key, b := range l.buckets {
		if now.Sub(b.last) > l.ttl {
			delete(l.buckets, key)
		}
	}
}

// Size 供测试与运行观察使用。
func (l *Limiter) Size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
