package admin

import (
	"net/http"
	"time"

	"openai-proxy/internal/cache"
	"openai-proxy/internal/proxy"
	"openai-proxy/internal/store"

	"github.com/gin-gonic/gin"
	"github.com/sony/gobreaker/v2"
	"gorm.io/gorm"
)

// StatusHandler 系统状态处理器
type StatusHandler struct {
	db            *gorm.DB
	keyCache      *cache.KeyCache
	upstreamCache *cache.UpstreamCache
	cbManager     *proxy.CircuitBreakerManager
	startTime     time.Time
}

func NewStatusHandler(db *gorm.DB, keyCache *cache.KeyCache, upstreamCache *cache.UpstreamCache, cbManager *proxy.CircuitBreakerManager) *StatusHandler {
	return &StatusHandler{
		db:            db,
		keyCache:      keyCache,
		upstreamCache: upstreamCache,
		cbManager:     cbManager,
		startTime:     time.Now(),
	}
}

// GetStatus 系统总览
func (h *StatusHandler) GetStatus(c *gin.Context) {
	var totalKeys, enabledKeys int64
	h.db.Model(&store.APIKey{}).Count(&totalKeys)
	h.db.Model(&store.APIKey{}).Where("enabled = ?", true).Count(&enabledKeys)

	var totalUpstreams, enabledUpstreams int64
	h.db.Model(&store.Upstream{}).Count(&totalUpstreams)
	h.db.Model(&store.Upstream{}).Where("enabled = ?", true).Count(&enabledUpstreams)

	// 今日统计
	today := time.Now().Format("2006-01-02")
	var todayRequests int64
	var todayTokens int64
	h.db.Model(&store.RequestLog{}).Where("created_at >= ?", today).Count(&todayRequests)
	h.db.Model(&store.RequestLog{}).Where("created_at >= ?", today).
		Select("COALESCE(SUM(total_tokens), 0)").Scan(&todayTokens)

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"version":              "1.0.0",
			"uptime_seconds":       int(time.Since(h.startTime).Seconds()),
			"total_keys":           totalKeys,
			"enabled_keys":         enabledKeys,
			"total_upstreams":      totalUpstreams,
			"enabled_upstreams":    enabledUpstreams,
			"total_requests_today": todayRequests,
			"total_tokens_today":   todayTokens,
		},
	})
}

// GetUpstreamStatus 上游健康与熔断状态
func (h *StatusHandler) GetUpstreamStatus(c *gin.Context) {
	upstreams := h.upstreamCache.GetAll()

	type upstreamStatus struct {
		ID             uint   `json:"id"`
		Name           string `json:"name"`
		BaseURL        string `json:"base_url"`
		Enabled        bool   `json:"enabled"`
		Weight         int    `json:"weight"`
		CircuitBreaker struct {
			State                    string  `json:"state"`
			TotalRequests            uint32  `json:"total_requests"`
			TotalSuccesses           uint32  `json:"total_successes"`
			TotalFailures            uint32  `json:"total_failures"`
			FailureRate              float64 `json:"failure_rate"`
			ConsecutiveSuccesses     uint32  `json:"consecutive_successes"`
			ConsecutiveFailures      uint32  `json:"consecutive_failures"`
			RemainingRecoverySeconds int     `json:"remaining_recovery_seconds"`
		} `json:"circuit_breaker"`
	}

	results := make([]upstreamStatus, len(upstreams))
	for i, u := range upstreams {
		state := h.cbManager.GetState(u.ID)
		counts := h.cbManager.GetCounts(u.ID)

		stateStr := "closed"
		switch state {
		case gobreaker.StateOpen:
			stateStr = "open"
		case gobreaker.StateHalfOpen:
			stateStr = "half-open"
		}

		failureRate := float64(0)
		if counts.Requests > 0 {
			failureRate = float64(counts.TotalFailures) / float64(counts.Requests)
		}

		results[i] = upstreamStatus{
			ID:      u.ID,
			Name:    u.Name,
			BaseURL: u.BaseURL,
			Enabled: u.Enabled,
			Weight:  u.Weight,
		}
		results[i].CircuitBreaker.State = stateStr
		results[i].CircuitBreaker.TotalRequests = counts.Requests
		results[i].CircuitBreaker.TotalSuccesses = counts.TotalSuccesses
		results[i].CircuitBreaker.TotalFailures = counts.TotalFailures
		results[i].CircuitBreaker.FailureRate = failureRate
		results[i].CircuitBreaker.ConsecutiveSuccesses = counts.ConsecutiveSuccesses
		results[i].CircuitBreaker.ConsecutiveFailures = counts.ConsecutiveFailures
	}

	c.JSON(http.StatusOK, gin.H{"data": results})
}
