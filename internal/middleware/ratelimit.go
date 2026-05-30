package middleware

import (
	"net/http"
	"sync"

	"openai-proxy/internal/cache"
	"openai-proxy/internal/config"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

// RateLimitMiddleware per-key 令牌桶限流
// sync.Map 存储每个 key 的 limiter，无锁并发
type RateLimitMiddleware struct {
	limiters sync.Map // string → *rate.Limiter
	cfg      *config.RateConfig
	keyCache *cache.KeyCache
}

func NewRateLimitMiddleware(cfg *config.RateConfig, keyCache *cache.KeyCache) *RateLimitMiddleware {
	return &RateLimitMiddleware{
		cfg:      cfg,
		keyCache: keyCache,
	}
}

// getOrCreateLimiter 获取或创建 per-key 的 limiter
func (m *RateLimitMiddleware) getOrCreateLimiter(keyID uint, rps float64) *rate.Limiter {
	id := keyID
	if v, ok := m.limiters.Load(id); ok {
		return v.(*rate.Limiter)
	}

	if rps <= 0 {
		rps = m.cfg.DefaultRPS
	}
	// burst = max(rps, 1)，允许突发
	burst := int(rps)
	if burst < 1 {
		burst = 1
	}
	limiter := rate.NewLimiter(rate.Limit(rps), burst)
	actual, _ := m.limiters.LoadOrStore(id, limiter)
	return actual.(*rate.Limiter)
}

// UpdateLimiter 更新指定 key 的 limiter（热加载用）
func (m *RateLimitMiddleware) UpdateLimiter(keyID uint, rps float64) {
	if rps <= 0 {
		rps = m.cfg.DefaultRPS
	}
	burst := int(rps)
	if burst < 1 {
		burst = 1
	}
	m.limiters.Store(keyID, rate.NewLimiter(rate.Limit(rps), burst))
}

// DeleteLimiter 删除指定 key 的 limiter（热加载用）
func (m *RateLimitMiddleware) DeleteLimiter(keyID uint) {
	m.limiters.Delete(keyID)
}

// Handler 返回 gin 中间件
func (m *RateLimitMiddleware) Handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		info := GetKeyInfo(c)
		if info == nil {
			AbortWithError(c, http.StatusUnauthorized, "invalid_request_error",
				"Missing authentication")
			return
		}

		limiter := m.getOrCreateLimiter(info.ID, info.RateLimit)
		if !limiter.Allow() {
			AbortWithError(c, http.StatusTooManyRequests, "rate_limit_error",
				"Rate limit exceeded")
			return
		}

		c.Next()
	}
}
