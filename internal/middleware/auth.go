package middleware

import (
	"net/http"
	"strings"

	"openai-proxy/internal/cache"

	"github.com/gin-gonic/gin"
)

// context key 常量
const (
	CtxKeyInfo = "ctx_key_info"
)

// AuthMiddleware 鉴权中间件
// 从 Authorization: Bearer <key> 提取 key，内存缓存查询（零 DB 调用）
func AuthMiddleware(keyCache *cache.KeyCache) gin.HandlerFunc {
	return func(c *gin.Context) {
		auth := c.GetHeader("Authorization")
		if auth == "" {
			AbortWithError(c, http.StatusUnauthorized, "invalid_request_error",
				"Missing Authorization header")
			return
		}

		// 提取 Bearer token
		key := strings.TrimPrefix(auth, "Bearer ")
		if key == auth || key == "" {
			AbortWithError(c, http.StatusUnauthorized, "invalid_request_error",
				"Invalid Authorization header format, expected: Bearer <key>")
			return
		}

		// 内存缓存查询
		info := keyCache.Get(key)
		if info == nil {
			AbortWithError(c, http.StatusUnauthorized, "invalid_request_error",
				"Invalid API key")
			return
		}

		// 将 key 信息存入 context，后续中间件直接使用
		c.Set(CtxKeyInfo, info)
		c.Next()
	}
}

// GetKeyInfo 从 context 获取 key 信息
func GetKeyInfo(c *gin.Context) *cache.KeyInfo {
	val, exists := c.Get(CtxKeyInfo)
	if !exists {
		return nil
	}
	return val.(*cache.KeyInfo)
}
