package robot

import (
	"context"
	"time"
)

// rateLimiter 简易令牌桶, 以固定间隔匀速发放令牌, 用于限制全局请求速率.
// 不引入第三方依赖, 精度满足压测节流需求.
type rateLimiter struct {
	tokens chan struct{} // 令牌通道, 容量 1
	stop   chan struct{} // 关闭信号
}

// newRateLimiter 以每秒 rate 个令牌的速率创建令牌桶.
func newRateLimiter(rate float64) *rateLimiter {
	l := &rateLimiter{
		tokens: make(chan struct{}, 1),
		stop:   make(chan struct{}),
	}

	interval := time.Duration(float64(time.Second) / rate)
	if interval <= 0 {
		interval = time.Nanosecond
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-l.stop:
				return
			case <-ticker.C:
				// 非阻塞投递, 令牌通道最多缓存 1 个.
				select {
				case l.tokens <- struct{}{}:
				default:
				}
			}
		}
	}()
	return l
}

// wait 等待一个令牌, 上下文结束时返回 false.
func (l *rateLimiter) wait(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-l.tokens:
		return true
	}
}

// close 停止令牌发放.
func (l *rateLimiter) close() {
	close(l.stop)
}
