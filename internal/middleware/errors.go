package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// OpenAIError OpenAI 兼容的错误响应格式
type OpenAIError struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code,omitempty"`
	} `json:"error"`
}

// WriteOpenAIError 写入 OpenAI 格式的错误响应
func WriteOpenAIError(c *gin.Context, statusCode int, errType, message string) {
	resp := OpenAIError{}
	resp.Error.Message = message
	resp.Error.Type = errType
	c.JSON(statusCode, resp)
}

// WriteOpenAIErrorCode 写入带 code 的 OpenAI 格式错误响应
func WriteOpenAIErrorCode(c *gin.Context, statusCode int, errType, code, message string) {
	resp := OpenAIError{}
	resp.Error.Message = message
	resp.Error.Type = errType
	resp.Error.Code = code
	c.JSON(statusCode, resp)
}

// AbortWithError 中止请求并写入错误
func AbortWithError(c *gin.Context, statusCode int, errType, message string) {
	WriteOpenAIError(c, statusCode, errType, message)
	c.Abort()
}

// GetClientIP 获取客户端真实 IP
func GetClientIP(c *gin.Context) string {
	if ip := c.GetHeader("X-Forwarded-For"); ip != "" {
		return ip
	}
	if ip := c.GetHeader("X-Real-IP"); ip != "" {
		return ip
	}
	return c.ClientIP()
}

// HealthCheck 健康检查端点
func HealthCheck(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
