package handlers

import (
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/godyy/ggs/app/platform/internal/app"
	"github.com/godyy/ggs/app/platform/internal/base/errs"
	cginutils "github.com/godyy/ggs/internal/utils/ginutils"
	"github.com/godyy/ggs/internal/utils/ratelimit"
	ggserrs "github.com/godyy/ggskit/base/errs"
)

// httpRateLimiter 全局 HTTP 限流器(按 IP 维度).
var (
	httpRateLimiter *ratelimit.IPManger
	rateLimiterOnce sync.Once
)

// getRateLimiter 懒加载限流器(并发安全).
func getRateLimiter() *ratelimit.IPManger {
	rateLimiterOnce.Do(func() {
		cfg := app.Config().RateLimit
		httpRateLimiter = ratelimit.NewIPManger(cfg.Rate, cfg.Burst)
	})
	return httpRateLimiter
}

// RateLimit HTTP 请求限流中间件(按 IP 维度令牌桶).
// 未启用配置时直接放行.
func RateLimit(c *gin.Context) {
	if !app.Config().RateLimit.Enable {
		c.Next()
		return
	}

	ip := c.ClientIP()
	if !getRateLimiter().Allow(ip) {
		cginutils.AbortWithStatusError(c, http.StatusTooManyRequests, ggserrs.WithErrCodeMsg(errs.ErrCodeTooManyRequests.Code(), "rate limit exceeded"))
		return
	}

	c.Next()
}
