package admin

import (
	"net/http"
	"strconv"
	"time"

	"openai-proxy/internal/store"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// LogHandler 日志查询处理器
type LogHandler struct {
	db *gorm.DB
}

func NewLogHandler(db *gorm.DB) *LogHandler {
	return &LogHandler{db: db}
}

// GetLogs 分页查询日志
func (h *LogHandler) GetLogs(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}

	query := h.db.Model(&store.RequestLog{})

	// 过滤条件
	if keyID := c.Query("api_key_id"); keyID != "" {
		query = query.Where("api_key_id = ?", keyID)
	}
	if keyName := c.Query("api_key_name"); keyName != "" {
		query = query.Where("api_key_name LIKE ?", "%"+keyName+"%")
	}
	if upstreamID := c.Query("upstream_id"); upstreamID != "" {
		query = query.Where("upstream_id = ?", upstreamID)
	}
	if model := c.Query("model"); model != "" {
		query = query.Where("model = ?", model)
	}
	if statusCode := c.Query("status_code"); statusCode != "" {
		query = query.Where("status_code = ?", statusCode)
	}
	if statusMin := c.Query("status_min"); statusMin != "" {
		query = query.Where("status_code >= ?", statusMin)
	}
	if statusMax := c.Query("status_max"); statusMax != "" {
		query = query.Where("status_code <= ?", statusMax)
	}
	if hasError := c.Query("has_error"); hasError == "true" {
		query = query.Where("error_message != ''")
	} else if hasError == "false" {
		query = query.Where("error_message = ''")
	}
	if minTokens := c.Query("min_tokens"); minTokens != "" {
		query = query.Where("total_tokens >= ?", minTokens)
	}
	if maxTokens := c.Query("max_tokens"); maxTokens != "" {
		query = query.Where("total_tokens <= ?", maxTokens)
	}
	if startTime := c.Query("start_time"); startTime != "" {
		query = query.Where("created_at >= ?", startTime)
	}
	if endTime := c.Query("end_time"); endTime != "" {
		query = query.Where("created_at <= ?", endTime)
	}

	var total int64
	query.Count(&total)

	// 排序
	sort := c.DefaultQuery("sort", "-created_at")
	if sort[0] == '-' {
		query = query.Order(sort[1:] + " DESC")
	} else {
		query = query.Order(sort + " ASC")
	}

	var logs []store.RequestLog
	offset := (page - 1) * limit
	query.Offset(offset).Limit(limit).Find(&logs)

	c.JSON(http.StatusOK, gin.H{
		"data": logs,
		"meta": gin.H{"page": page, "limit": limit, "total": total},
	})
}

// GetLogStats 汇总统计
func (h *LogHandler) GetLogStats(c *gin.Context) {
	query := h.db.Model(&store.RequestLog{})

	// 时间范围
	period := c.DefaultQuery("period", "24h")
	var since time.Time
	switch period {
	case "1h":
		since = time.Now().Add(-1 * time.Hour)
	case "6h":
		since = time.Now().Add(-6 * time.Hour)
	case "24h":
		since = time.Now().Add(-24 * time.Hour)
	case "7d":
		since = time.Now().Add(-7 * 24 * time.Hour)
	case "30d":
		since = time.Now().Add(-30 * 24 * time.Hour)
	default:
		since = time.Now().Add(-24 * time.Hour)
	}
	query = query.Where("created_at >= ?", since)

	// 其他过滤
	if keyID := c.Query("api_key_id"); keyID != "" {
		query = query.Where("api_key_id = ?", keyID)
	}
	if model := c.Query("model"); model != "" {
		query = query.Where("model = ?", model)
	}
	if upstreamID := c.Query("upstream_id"); upstreamID != "" {
		query = query.Where("upstream_id = ?", upstreamID)
	}

	// 基础统计
	var stats struct {
		TotalRequests         int64   `json:"total_requests"`
		SuccessfulRequests    int64   `json:"successful_requests"`
		FailedRequests        int64   `json:"failed_requests"`
		TotalPromptTokens     int64   `json:"total_prompt_tokens"`
		TotalCompletionTokens int64   `json:"total_completion_tokens"`
		TotalCachedTokens     int64   `json:"total_cached_prompt_tokens"`
		TotalTokens           int64   `json:"total_tokens"`
		AvgLatencyMs          float64 `json:"avg_latency_ms"`
	}

	query.Count(&stats.TotalRequests)
	query.Where("status_code < 400").Count(&stats.SuccessfulRequests)
	query.Where("status_code >= 400").Count(&stats.FailedRequests)

	h.db.Model(&store.RequestLog{}).Where("created_at >= ?", since).
		Select("COALESCE(SUM(prompt_tokens), 0)").Scan(&stats.TotalPromptTokens)
	h.db.Model(&store.RequestLog{}).Where("created_at >= ?", since).
		Select("COALESCE(SUM(completion_tokens), 0)").Scan(&stats.TotalCompletionTokens)
	h.db.Model(&store.RequestLog{}).Where("created_at >= ?", since).
		Select("COALESCE(SUM(cached_prompt_tokens), 0)").Scan(&stats.TotalCachedTokens)
	h.db.Model(&store.RequestLog{}).Where("created_at >= ?", since).
		Select("COALESCE(SUM(total_tokens), 0)").Scan(&stats.TotalTokens)
	h.db.Model(&store.RequestLog{}).Where("created_at >= ?", since).
		Select("COALESCE(AVG(latency_ms), 0)").Scan(&stats.AvgLatencyMs)

	successRate := float64(0)
	if stats.TotalRequests > 0 {
		successRate = float64(stats.SuccessfulRequests) / float64(stats.TotalRequests)
	}

	// 分组统计
	groupBy := c.Query("group_by")
	if groupBy == "" {
		c.JSON(http.StatusOK, gin.H{
			"data": gin.H{
				"total_requests":             stats.TotalRequests,
				"successful_requests":        stats.SuccessfulRequests,
				"failed_requests":            stats.FailedRequests,
				"success_rate":               successRate,
				"total_prompt_tokens":        stats.TotalPromptTokens,
				"total_completion_tokens":    stats.TotalCompletionTokens,
				"total_cached_prompt_tokens": stats.TotalCachedTokens,
				"total_tokens":               stats.TotalTokens,
				"avg_latency_ms":             stats.AvgLatencyMs,
			},
		})
		return
	}

	// 分组查询
	var groupField string
	switch groupBy {
	case "model":
		groupField = "model"
	case "api_key":
		groupField = "api_key_name"
	case "upstream":
		groupField = "upstream_name"
	default:
		groupField = "model"
	}

	type GroupResult struct {
		Group            string  `json:"group"`
		Requests         int64   `json:"requests"`
		PromptTokens     int64   `json:"prompt_tokens"`
		CompletionTokens int64   `json:"completion_tokens"`
		CachedTokens     int64   `json:"cached_prompt_tokens"`
		TotalTokens      int64   `json:"total_tokens"`
		AvgLatencyMs     float64 `json:"avg_latency_ms"`
	}

	var groups []GroupResult
	h.db.Model(&store.RequestLog{}).Where("created_at >= ?", since).
		Select(groupField + " as `group`, COUNT(*) as requests, " +
			"COALESCE(SUM(prompt_tokens), 0) as prompt_tokens, " +
			"COALESCE(SUM(completion_tokens), 0) as completion_tokens, " +
			"COALESCE(SUM(cached_prompt_tokens), 0) as cached_tokens, " +
			"COALESCE(SUM(total_tokens), 0) as total_tokens, " +
			"COALESCE(AVG(latency_ms), 0) as avg_latency_ms").
		Group(groupField).
		Order("requests DESC").
		Find(&groups)

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"total_requests":             stats.TotalRequests,
			"successful_requests":        stats.SuccessfulRequests,
			"failed_requests":            stats.FailedRequests,
			"success_rate":               successRate,
			"total_prompt_tokens":        stats.TotalPromptTokens,
			"total_completion_tokens":    stats.TotalCompletionTokens,
			"total_cached_prompt_tokens": stats.TotalCachedTokens,
			"total_tokens":               stats.TotalTokens,
			"avg_latency_ms":             stats.AvgLatencyMs,
			"groups":                     groups,
		},
	})
}

// DeleteLogs 清理历史日志
func (h *LogHandler) DeleteLogs(c *gin.Context) {
	var req struct {
		Before   string `json:"before"`
		KeepDays int    `json:"keep_days"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"code": "INVALID_PARAM", "message": err.Error()},
		})
		return
	}

	query := h.db.Model(&store.RequestLog{})

	if req.Before != "" {
		query = query.Where("created_at < ?", req.Before)
	} else if req.KeepDays > 0 {
		since := time.Now().AddDate(0, 0, -req.KeepDays)
		query = query.Where("created_at < ?", since)
	} else {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"code": "INVALID_PARAM", "message": "Must specify 'before' or 'keep_days'"},
		})
		return
	}

	result := query.Delete(&store.RequestLog{})

	c.JSON(http.StatusOK, gin.H{
		"message": "ok",
		"meta":    gin.H{"deleted": result.RowsAffected},
	})
}
