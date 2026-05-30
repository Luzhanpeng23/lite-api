package admin

import (
	"net/http"

	"openai-proxy/internal/config"

	"github.com/gin-gonic/gin"
)

// AdminAuthMiddleware Admin API 鉴权中间件
func AdminAuthMiddleware(cfg *config.AdminConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.GetHeader("X-Admin-Token")
		if token == "" {
			// 也尝试 Authorization header
			token = c.GetHeader("Authorization")
			if len(token) > 7 && token[:7] == "Bearer " {
				token = token[7:]
			}
		}

		if token != cfg.Token {
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": gin.H{
					"code":    "UNAUTHORIZED",
					"message": "Invalid or missing admin token",
				},
			})
			c.Abort()
			return
		}

		c.Next()
	}
}
