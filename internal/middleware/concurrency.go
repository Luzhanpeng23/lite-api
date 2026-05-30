package middleware

import (
	"context"
	"net/http"
	"sync"

	"openai-proxy/internal/cache"
	"openai-proxy/internal/config"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/semaphore"
)

// ConcurrencyMiddleware per-key 并发控制
// 使用 golang.org/x/sync/semaphore 信号量
type ConcurrencyMiddleware struct {
	semaphores sync.Map // uint (keyID) → *semaphore.Weighted
	cfg        *config.RateConfig
	keyCache   *cache.KeyCache
}

func NewConcurrencyMiddleware(cfg *config.RateConfig, keyCache *cache.KeyCache) *ConcurrencyMiddleware {
	return &ConcurrencyMiddleware{
		cfg:      cfg,
		keyCache: keyCache,
	}
}

// getOrCreateSemaphore 获取或创建 per-key 的信号量
func (m *ConcurrencyMiddleware) getOrCreateSemaphore(keyID uint, limit int) *semaphore.Weighted {
	if v, ok := m.semaphores.Load(keyID); ok {
		return v.(*semaphore.Weighted)
	}

	if limit <= 0 {
		limit = m.cfg.DefaultConcurrency
	}
	sem := semaphore.NewWeighted(int64(limit))
	actual, _ := m.semaphores.LoadOrStore(keyID, sem)
	return actual.(*semaphore.Weighted)
}

// UpdateSemaphore 更新指定 key 的信号量（热加载用）
func (m *ConcurrencyMiddleware) UpdateSemaphore(keyID uint, limit int) {
	if limit <= 0 {
		limit = m.cfg.DefaultConcurrency
	}
	m.semaphores.Store(keyID, semaphore.NewWeighted(int64(limit)))
}

// DeleteSemaphore 删除指定 key 的信号量（热加载用）
func (m *ConcurrencyMiddleware) DeleteSemaphore(keyID uint) {
	m.semaphores.Delete(keyID)
}

const CtxSemaphore = "ctx_semaphore"

// Handler 返回 gin 中间件
func (m *ConcurrencyMiddleware) Handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		info := GetKeyInfo(c)
		if info == nil {
			AbortWithError(c, http.StatusUnauthorized, "invalid_request_error",
				"Missing authentication")
			return
		}

		sem := m.getOrCreateSemaphore(info.ID, info.ConcurrencyLimit)

		// 尝试获取信号量，非阻塞
		if !sem.TryAcquire(1) {
			AbortWithError(c, http.StatusServiceUnavailable, "server_error",
				"Concurrency limit exceeded, please try again later")
			return
		}

		// 存入 context，请求结束时释放
		c.Set(CtxSemaphore, sem)

		// 确保请求结束时释放信号量
		c.Next()

		if s, exists := c.Get(CtxSemaphore); exists {
			s.(*semaphore.Weighted).Release(1)
		}
	}
}

// AcquireWithContext 带 context 的信号量获取（用于需要超时的场景）
func AcquireWithContext(ctx context.Context, sem *semaphore.Weighted) error {
	return sem.Acquire(ctx, 1)
}
