package admin

import (
	"net/http"
	"strconv"
	"time"

	"openai-proxy/internal/cache"
	"openai-proxy/internal/proxy"
	"openai-proxy/internal/store"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"gorm.io/gorm"
)

// UpstreamHandler 上游管理处理器
type UpstreamHandler struct {
	db            *gorm.DB
	upstreamCache *cache.UpstreamCache
	modelCache    *cache.ModelCache
	lb            *proxy.LoadBalancer
	cbManager     *proxy.CircuitBreakerManager
	logger        zerolog.Logger
}

func NewUpstreamHandler(db *gorm.DB, upstreamCache *cache.UpstreamCache, modelCache *cache.ModelCache, lb *proxy.LoadBalancer, cbManager *proxy.CircuitBreakerManager, logger zerolog.Logger) *UpstreamHandler {
	return &UpstreamHandler{
		db:            db,
		upstreamCache: upstreamCache,
		modelCache:    modelCache,
		lb:            lb,
		cbManager:     cbManager,
		logger:        logger,
	}
}

// GetUpstreams 分页列表
func (h *UpstreamHandler) GetUpstreams(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}

	query := h.db.Model(&store.Upstream{})

	if enabled := c.Query("enabled"); enabled != "" {
		query = query.Where("enabled = ?", enabled == "true")
	}
	if name := c.Query("name"); name != "" {
		query = query.Where("name LIKE ?", "%"+name+"%")
	}

	var total int64
	query.Count(&total)

	var upstreams []store.Upstream
	offset := (page - 1) * limit
	query.Offset(offset).Limit(limit).Order("created_at DESC").Find(&upstreams)

	// 构建响应
	type upstreamResp struct {
		ID        uint   `json:"id"`
		Name      string `json:"name"`
		BaseURL   string `json:"base_url"`
		APIKey    string `json:"api_key"`
		Weight    int    `json:"weight"`
		Enabled   bool   `json:"enabled"`
		CreatedAt string `json:"created_at"`
		UpdatedAt string `json:"updated_at"`
	}

	results := make([]upstreamResp, len(upstreams))
	for i, u := range upstreams {
		results[i] = upstreamResp{
			ID:        u.ID,
			Name:      u.Name,
			BaseURL:   u.BaseURL,
			APIKey:    maskKey(u.APIKey),
			Weight:    u.Weight,
			Enabled:   u.Enabled,
			CreatedAt: u.CreatedAt.Format("2006-01-02T15:04:05Z"),
			UpdatedAt: u.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"data": results,
		"meta": gin.H{"page": page, "limit": limit, "total": total},
	})
}

// GetUpstream 获取详情
func (h *UpstreamHandler) GetUpstream(c *gin.Context) {
	id := c.Param("id")

	var u store.Upstream
	if err := h.db.First(&u, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"code": "NOT_FOUND", "message": "Upstream not found"},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"id":         u.ID,
			"name":       u.Name,
			"base_url":   u.BaseURL,
			"api_key":    maskKey(u.APIKey),
			"weight":     u.Weight,
			"enabled":    u.Enabled,
			"created_at": u.CreatedAt.Format("2006-01-02T15:04:05Z"),
			"updated_at": u.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		},
	})
}

// CreateUpstream 创建上游
func (h *UpstreamHandler) CreateUpstream(c *gin.Context) {
	var req struct {
		Name    string `json:"name" binding:"required"`
		BaseURL string `json:"base_url" binding:"required"`
		APIKey  string `json:"api_key" binding:"required"`
		Weight  int    `json:"weight"`
		Enabled *bool  `json:"enabled"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"code": "INVALID_PARAM", "message": err.Error()},
		})
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	weight := req.Weight
	if weight <= 0 {
		weight = 1
	}

	u := store.Upstream{
		Name:    req.Name,
		BaseURL: req.BaseURL,
		APIKey:  req.APIKey,
		Weight:  weight,
		Enabled: enabled,
	}

	if err := h.db.Create(&u).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{"code": "DB_ERROR", "message": "Failed to create upstream"},
		})
		return
	}

	// 热加载
	h.reloadUpstreams()

	c.JSON(http.StatusCreated, gin.H{
		"data": gin.H{
			"id":         u.ID,
			"name":       u.Name,
			"base_url":   u.BaseURL,
			"api_key":    maskKey(u.APIKey),
			"weight":     u.Weight,
			"enabled":    u.Enabled,
			"created_at": u.CreatedAt.Format("2006-01-02T15:04:05Z"),
			"updated_at": u.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		},
	})
}

// UpdateUpstream 全量更新
func (h *UpstreamHandler) UpdateUpstream(c *gin.Context) {
	id := c.Param("id")

	var u store.Upstream
	if err := h.db.First(&u, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"code": "NOT_FOUND", "message": "Upstream not found"},
		})
		return
	}

	var req struct {
		Name    string `json:"name" binding:"required"`
		BaseURL string `json:"base_url" binding:"required"`
		APIKey  string `json:"api_key" binding:"required"`
		Weight  int    `json:"weight"`
		Enabled bool   `json:"enabled"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"code": "INVALID_PARAM", "message": err.Error()},
		})
		return
	}

	u.Name = req.Name
	u.BaseURL = req.BaseURL
	u.APIKey = req.APIKey
	u.Weight = req.Weight
	if u.Weight <= 0 {
		u.Weight = 1
	}
	u.Enabled = req.Enabled

	h.db.Save(&u)
	h.reloadUpstreams()

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"id":         u.ID,
			"name":       u.Name,
			"base_url":   u.BaseURL,
			"api_key":    maskKey(u.APIKey),
			"weight":     u.Weight,
			"enabled":    u.Enabled,
			"created_at": u.CreatedAt.Format("2006-01-02T15:04:05Z"),
			"updated_at": u.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		},
	})
}

// PatchUpstream 部分更新
func (h *UpstreamHandler) PatchUpstream(c *gin.Context) {
	id := c.Param("id")

	var u store.Upstream
	if err := h.db.First(&u, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"code": "NOT_FOUND", "message": "Upstream not found"},
		})
		return
	}

	var req map[string]interface{}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"code": "INVALID_PARAM", "message": err.Error()},
		})
		return
	}

	updates := make(map[string]interface{})
	allowedFields := map[string]bool{
		"name": true, "base_url": true, "api_key": true, "weight": true, "enabled": true,
	}
	for k, v := range req {
		if allowedFields[k] {
			updates[k] = v
		}
	}

	if len(updates) > 0 {
		h.db.Model(&u).Updates(updates)
		h.db.First(&u, id)
	}

	h.reloadUpstreams()

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"id":         u.ID,
			"name":       u.Name,
			"base_url":   u.BaseURL,
			"api_key":    maskKey(u.APIKey),
			"weight":     u.Weight,
			"enabled":    u.Enabled,
			"created_at": u.CreatedAt.Format("2006-01-02T15:04:05Z"),
			"updated_at": u.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		},
	})
}

// DeleteUpstream 删除上游
func (h *UpstreamHandler) DeleteUpstream(c *gin.Context) {
	id := c.Param("id")

	var u store.Upstream
	if err := h.db.First(&u, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"code": "NOT_FOUND", "message": "Upstream not found"},
		})
		return
	}

	h.db.Delete(&u)
	h.reloadUpstreams()

	c.Status(http.StatusNoContent)
}

// BatchDeleteUpstreams 批量删除上游
func (h *UpstreamHandler) BatchDeleteUpstreams(c *gin.Context) {
	var req struct {
		IDs []uint `json:"ids" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"code": "INVALID_PARAM", "message": err.Error()},
		})
		return
	}

	result := h.db.Where("id IN ?", req.IDs).Delete(&store.Upstream{})
	h.reloadUpstreams()

	c.JSON(http.StatusOK, gin.H{
		"message": "ok",
		"meta":    gin.H{"deleted": result.RowsAffected},
	})
}

// TestUpstream 测试上游连通性
func (h *UpstreamHandler) TestUpstream(c *gin.Context) {
	id := c.Param("id")

	var u store.Upstream
	if err := h.db.First(&u, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"code": "NOT_FOUND", "message": "Upstream not found"},
		})
		return
	}

	start := time.Now()

	// 发送测试请求到 /v1/models
	client := &http.Client{Timeout: 10 * time.Second}
	req, _ := http.NewRequest("GET", u.BaseURL+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+u.APIKey)

	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()

	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"data": gin.H{
				"status":     "error",
				"latency_ms": latency,
				"error":      err.Error(),
			},
		})
		return
	}
	defer resp.Body.Close()

	status := "ok"
	if resp.StatusCode >= 400 {
		status = "error"
	}

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"status":      status,
			"latency_ms":  latency,
			"status_code": resp.StatusCode,
		},
	})
}

// reloadUpstreams 热加载上游配置
func (h *UpstreamHandler) reloadUpstreams() {
	var upstreams []store.Upstream
	h.db.Find(&upstreams)

	h.upstreamCache.Replace(upstreams)
	h.lb.Reset()

	h.logger.Info().Int("count", len(upstreams)).Msg("upstreams reloaded")
}

// GetUpstreamModels 获取指定上游支持的模型列表
func (h *UpstreamHandler) GetUpstreamModels(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"code": "INVALID_PARAM", "message": "invalid upstream id"},
		})
		return
	}

	// 检查上游是否存在
	var upstream store.Upstream
	if err := h.db.First(&upstream, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"code": "NOT_FOUND", "message": "upstream not found"},
		})
		return
	}

	models := h.modelCache.GetModelsForUpstream(uint(id))
	lastUpdated := h.modelCache.GetLastUpdated(uint(id))

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"upstream_id":   id,
			"upstream_name": upstream.Name,
			"models":        models,
			"count":         len(models),
			"last_updated":  lastUpdated,
		},
	})
}

// GetAllModels 获取所有已知模型（去重）
func (h *UpstreamHandler) GetAllModels(c *gin.Context) {
	models := h.modelCache.GetAllModels()
	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"models": models,
			"count":  len(models),
		},
	})
}

// RefreshModels 手动刷新所有上游的模型列表
func (h *UpstreamHandler) RefreshModels(c *gin.Context) {
	go h.modelCache.RefreshAll()

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"message": "model list refresh started",
		},
	})
}
