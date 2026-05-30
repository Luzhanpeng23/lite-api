package admin

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"

	"openai-proxy/internal/cache"
	"openai-proxy/internal/config"
	"openai-proxy/internal/middleware"
	"openai-proxy/internal/store"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// KeyHandler Key 管理处理器
type KeyHandler struct {
	db       *gorm.DB
	keyCache *cache.KeyCache
	rateLM   *middleware.RateLimitMiddleware
	concLM   *middleware.ConcurrencyMiddleware
	cfg      *config.RateConfig
}

func NewKeyHandler(db *gorm.DB, keyCache *cache.KeyCache, rateLM *middleware.RateLimitMiddleware, concLM *middleware.ConcurrencyMiddleware, cfg *config.RateConfig) *KeyHandler {
	return &KeyHandler{
		db:       db,
		keyCache: keyCache,
		rateLM:   rateLM,
		concLM:   concLM,
		cfg:      cfg,
	}
}

// GetKeys 分页列表
func (h *KeyHandler) GetKeys(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}

	query := h.db.Model(&store.APIKey{})

	// 过滤
	if enabled := c.Query("enabled"); enabled != "" {
		query = query.Where("enabled = ?", enabled == "true")
	}
	if name := c.Query("name"); name != "" {
		query = query.Where("name LIKE ?", "%"+name+"%")
	}

	// 总数
	var total int64
	query.Count(&total)

	// 排序
	sort := c.DefaultQuery("sort", "-created_at")
	if sort[0] == '-' {
		query = query.Order(sort[1:] + " DESC")
	} else {
		query = query.Order(sort + " ASC")
	}

	// 分页查询
	var keys []store.APIKey
	offset := (page - 1) * limit
	query.Offset(offset).Limit(limit).Find(&keys)

	// 脱敏处理
	type keyResponse struct {
		ID               uint    `json:"id"`
		Key              string  `json:"key"`
		Name             string  `json:"name"`
		RateLimit        float64 `json:"rate_limit"`
		ConcurrencyLimit int     `json:"concurrency_limit"`
		Enabled          bool    `json:"enabled"`
		CreatedAt        string  `json:"created_at"`
		UpdatedAt        string  `json:"updated_at"`
	}

	results := make([]keyResponse, len(keys))
	for i, k := range keys {
		results[i] = keyResponse{
			ID:               k.ID,
			Key:              maskKey(k.Key),
			Name:             k.Name,
			RateLimit:        k.RateLimit,
			ConcurrencyLimit: k.ConcurrencyLimit,
			Enabled:          k.Enabled,
			CreatedAt:        k.CreatedAt.Format("2006-01-02T15:04:05Z"),
			UpdatedAt:        k.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"data": results,
		"meta": gin.H{
			"page":  page,
			"limit": limit,
			"total": total,
		},
	})
}

// GetKey 获取详情
func (h *KeyHandler) GetKey(c *gin.Context) {
	id := c.Param("id")

	var key store.APIKey
	if err := h.db.First(&key, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"code": "NOT_FOUND", "message": "API key not found"},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"id":                key.ID,
			"key":               maskKey(key.Key),
			"name":              key.Name,
			"rate_limit":        key.RateLimit,
			"concurrency_limit": key.ConcurrencyLimit,
			"enabled":           key.Enabled,
			"created_at":        key.CreatedAt.Format("2006-01-02T15:04:05Z"),
			"updated_at":        key.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		},
	})
}

// CreateKey 创建单个
func (h *KeyHandler) CreateKey(c *gin.Context) {
	var req struct {
		Name             string  `json:"name" binding:"required"`
		Key              string  `json:"key"`
		RateLimit        float64 `json:"rate_limit"`
		ConcurrencyLimit int     `json:"concurrency_limit"`
		Enabled          *bool   `json:"enabled"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"code": "INVALID_PARAM", "message": err.Error()},
		})
		return
	}

	// 生成 key
	keyStr := req.Key
	if keyStr == "" {
		keyStr = generateKey()
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	key := store.APIKey{
		Key:              keyStr,
		Name:             req.Name,
		RateLimit:        req.RateLimit,
		ConcurrencyLimit: req.ConcurrencyLimit,
		Enabled:          enabled,
	}

	if err := h.db.Create(&key).Error; err != nil {
		c.JSON(http.StatusConflict, gin.H{
			"error": gin.H{"code": "CONFLICT", "message": "Key already exists or database error"},
		})
		return
	}

	// 热加载：更新内存缓存
	h.reloadKey(key)

	c.JSON(http.StatusCreated, gin.H{
		"data": gin.H{
			"id":                key.ID,
			"key":               key.Key, // 创建时返回完整 key
			"name":              key.Name,
			"rate_limit":        key.RateLimit,
			"concurrency_limit": key.ConcurrencyLimit,
			"enabled":           key.Enabled,
			"created_at":        key.CreatedAt.Format("2006-01-02T15:04:05Z"),
			"updated_at":        key.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		},
	})
}

// BatchCreateKeys 批量创建
func (h *KeyHandler) BatchCreateKeys(c *gin.Context) {
	var req struct {
		Count            int     `json:"count" binding:"required,min=1,max=100"`
		NamePrefix       string  `json:"name_prefix"`
		RateLimit        float64 `json:"rate_limit"`
		ConcurrencyLimit int     `json:"concurrency_limit"`
		Enabled          *bool   `json:"enabled"`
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

	keys := make([]store.APIKey, 0, req.Count)
	for i := 0; i < req.Count; i++ {
		name := fmt.Sprintf("%s-%d", req.NamePrefix, i+1)
		if req.NamePrefix == "" {
			name = fmt.Sprintf("key-%d", i+1)
		}

		keys = append(keys, store.APIKey{
			Key:              generateKey(),
			Name:             name,
			RateLimit:        req.RateLimit,
			ConcurrencyLimit: req.ConcurrencyLimit,
			Enabled:          enabled,
		})
	}

	if err := h.db.CreateInBatches(keys, 100).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{"code": "DB_ERROR", "message": "Failed to create keys"},
		})
		return
	}

	// 热加载
	for _, key := range keys {
		h.reloadKey(key)
	}

	// 构建响应
	results := make([]gin.H, len(keys))
	for i, key := range keys {
		results[i] = gin.H{
			"id":                key.ID,
			"key":               key.Key,
			"name":              key.Name,
			"rate_limit":        key.RateLimit,
			"concurrency_limit": key.ConcurrencyLimit,
			"enabled":           key.Enabled,
		}
	}

	c.JSON(http.StatusCreated, gin.H{
		"data": results,
		"meta": gin.H{"created": len(keys)},
	})
}

// UpdateKey 全量更新
func (h *KeyHandler) UpdateKey(c *gin.Context) {
	id := c.Param("id")

	var key store.APIKey
	if err := h.db.First(&key, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"code": "NOT_FOUND", "message": "API key not found"},
		})
		return
	}

	var req struct {
		Name             string  `json:"name" binding:"required"`
		RateLimit        float64 `json:"rate_limit"`
		ConcurrencyLimit int     `json:"concurrency_limit"`
		Enabled          bool    `json:"enabled"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"code": "INVALID_PARAM", "message": err.Error()},
		})
		return
	}

	key.Name = req.Name
	key.RateLimit = req.RateLimit
	key.ConcurrencyLimit = req.ConcurrencyLimit
	key.Enabled = req.Enabled

	h.db.Save(&key)

	// 热加载
	h.reloadKey(key)

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"id":                key.ID,
			"key":               maskKey(key.Key),
			"name":              key.Name,
			"rate_limit":        key.RateLimit,
			"concurrency_limit": key.ConcurrencyLimit,
			"enabled":           key.Enabled,
			"created_at":        key.CreatedAt.Format("2006-01-02T15:04:05Z"),
			"updated_at":        key.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		},
	})
}

// PatchKey 部分更新
func (h *KeyHandler) PatchKey(c *gin.Context) {
	id := c.Param("id")

	var key store.APIKey
	if err := h.db.First(&key, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"code": "NOT_FOUND", "message": "API key not found"},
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

	// 只更新传入的字段
	updates := make(map[string]interface{})
	allowedFields := map[string]bool{
		"name": true, "rate_limit": true, "concurrency_limit": true, "enabled": true,
	}
	for k, v := range req {
		if allowedFields[k] {
			updates[k] = v
		}
	}

	if len(updates) > 0 {
		h.db.Model(&key).Updates(updates)
		h.db.First(&key, id) // 重新加载
	}

	// 热加载
	h.reloadKey(key)

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"id":                key.ID,
			"key":               maskKey(key.Key),
			"name":              key.Name,
			"rate_limit":        key.RateLimit,
			"concurrency_limit": key.ConcurrencyLimit,
			"enabled":           key.Enabled,
			"created_at":        key.CreatedAt.Format("2006-01-02T15:04:05Z"),
			"updated_at":        key.UpdatedAt.Format("2006-01-02T15:04:05Z"),
		},
	})
}

// DeleteKey 删除
func (h *KeyHandler) DeleteKey(c *gin.Context) {
	id := c.Param("id")

	var key store.APIKey
	if err := h.db.First(&key, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"code": "NOT_FOUND", "message": "API key not found"},
		})
		return
	}

	h.db.Delete(&key)

	// 热加载：从缓存删除
	h.keyCache.Delete(key.Key)
	h.rateLM.DeleteLimiter(key.ID)
	h.concLM.DeleteSemaphore(key.ID)

	c.Status(http.StatusNoContent)
}

// BatchDeleteKeys 批量删除
func (h *KeyHandler) BatchDeleteKeys(c *gin.Context) {
	var req struct {
		IDs []uint `json:"ids" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"code": "INVALID_PARAM", "message": err.Error()},
		})
		return
	}

	// 先查出要删除的 key，用于清理缓存
	var keys []store.APIKey
	h.db.Where("id IN ?", req.IDs).Find(&keys)

	// 删除数据库
	result := h.db.Where("id IN ?", req.IDs).Delete(&store.APIKey{})

	// 热加载：清理缓存
	for _, key := range keys {
		h.keyCache.Delete(key.Key)
		h.rateLM.DeleteLimiter(key.ID)
		h.concLM.DeleteSemaphore(key.ID)
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "ok",
		"meta":    gin.H{"deleted": result.RowsAffected},
	})
}

// reloadKey 热加载单个 key 到缓存
func (h *KeyHandler) reloadKey(key store.APIKey) {
	if key.Enabled {
		h.keyCache.Set(key.Key, &cache.KeyInfo{
			ID:               key.ID,
			Name:             key.Name,
			RateLimit:        key.RateLimit,
			ConcurrencyLimit: key.ConcurrencyLimit,
			Enabled:          true,
		})
		h.rateLM.UpdateLimiter(key.ID, key.RateLimit)
		h.concLM.UpdateSemaphore(key.ID, key.ConcurrencyLimit)
	} else {
		h.keyCache.Delete(key.Key)
		h.rateLM.DeleteLimiter(key.ID)
		h.concLM.DeleteSemaphore(key.ID)
	}
}

// maskKey 脱敏显示 key
func maskKey(key string) string {
	if len(key) <= 8 {
		return "****"
	}
	return key[:4] + "****" + key[len(key)-4:]
}

// generateKey 生成 32 字节随机 key
func generateKey() string {
	b := make([]byte, 32)
	rand.Read(b)
	return "sk-" + hex.EncodeToString(b)
}
