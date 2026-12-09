// Package ratelimit 提供轻量级令牌桶限流器.
// 用于 HTTP 接口限流与 agent 单连接消息频率限制.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter 令牌桶限流器.
// 以固定速率补充 token, 最多保留 burst 个; Allow 方法判断当前是否有可用 token.
type Limiter struct {
	mu     sync.Mutex
	rate   float64   // 每秒补充的 token 数
	burst  int       // 桶容量(突发大小)
	tokens float64   // 当前可用 token 数
	last   time.Time // 上次补充时间
}

// New 创建限流器.
// rate: 每秒生成的 token 数; burst: 桶容量(允许的突发请求数).
func New(rate float64, burst int) *Limiter {
	if rate <= 0 {
		rate = 1
	}
	if burst < 1 {
		burst = 1
	}
	return &Limiter{
		rate:   rate,
		burst:  burst,
		tokens: float64(burst),
		last:   time.Now(),
	}
}

// refill 按时间差补充 token.
func (l *Limiter) refill(now time.Time) {
	if !l.last.IsZero() {
		delta := now.Sub(l.last).Seconds() * l.rate
		if delta > 0 {
			l.tokens += delta
			if l.tokens > float64(l.burst) {
				l.tokens = float64(l.burst)
			}
		}
	}
	l.last = now
}

// Allow 判断是否允许通过, 通过则消耗一个 token.
func (l *Limiter) Allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	l.refill(now)
	if l.tokens >= 1 {
		l.tokens -= 1
		return true
	}
	return false
}

// AllowN 判断是否允许通过 n 个 token.
func (l *Limiter) AllowN(n int) bool {
	if n < 1 {
		n = 1
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	l.refill(now)
	if l.tokens >= float64(n) {
		l.tokens -= float64(n)
		return true
	}
	return false
}

// IPManger 按 IP 维度管理限流器.
// 适合 HTTP 接口按 IP 限流.
type IPManger struct {
	mu       sync.Mutex
	limiters map[string]*Limiter
	rate     float64
	burst    int
}

// NewIPManger 创建 IP 限流器管理器.
func NewIPManger(rate float64, burst int) *IPManger {
	return &IPManger{
		limiters: make(map[string]*Limiter),
		rate:     rate,
		burst:    burst,
	}
}

// Get 获取指定 IP 的限流器, 不存在则创建.
func (m *IPManger) Get(ip string) *Limiter {
	m.mu.Lock()
	defer m.mu.Unlock()

	if l, ok := m.limiters[ip]; ok {
		return l
	}
	l := New(m.rate, m.burst)
	m.limiters[ip] = l
	return l
}

// Allow 直接判断指定 IP 是否允许.
func (m *IPManger) Allow(ip string) bool {
	return m.Get(ip).Allow()
}
