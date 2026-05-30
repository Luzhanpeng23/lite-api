package store

import "time"

// APIKey 下游 API Key（客户端使用此 key 访问代理）
type APIKey struct {
	ID               uint      `json:"id" gorm:"primaryKey"`
	Key              string    `json:"key" gorm:"uniqueIndex;size:64;not null"`
	Name             string    `json:"name" gorm:"size:128;not null"`
	RateLimit        float64   `json:"rate_limit" gorm:"default:0"`        // RPS，0 使用全局默认
	ConcurrencyLimit int       `json:"concurrency_limit" gorm:"default:0"` // 并发数，0 使用全局默认
	Enabled          bool      `json:"enabled" gorm:"default:true;index"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// Upstream 上游服务配置
type Upstream struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	Name      string    `json:"name" gorm:"size:128;not null"`
	BaseURL   string    `json:"base_url" gorm:"size:512;not null"`
	APIKey    string    `json:"api_key" gorm:"size:256;not null"` // 上游 API Key
	Weight    int       `json:"weight" gorm:"default:1"`          // 负载均衡权重
	Enabled   bool      `json:"enabled" gorm:"default:true;index"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// RequestLog 请求日志
type RequestLog struct {
	ID                 uint      `json:"id" gorm:"primaryKey"`
	APIKeyID           uint      `json:"api_key_id" gorm:"index"`
	APIKeyName         string    `json:"api_key_name" gorm:"size:128"`
	UpstreamID         uint      `json:"upstream_id" gorm:"index"`
	UpstreamName       string    `json:"upstream_name" gorm:"size:128"`
	Model              string    `json:"model" gorm:"size:128;index"`
	Path               string    `json:"path" gorm:"size:256"`
	Method             string    `json:"method" gorm:"size:10"`
	StatusCode         int       `json:"status_code" gorm:"index"`
	PromptTokens       int       `json:"prompt_tokens"`
	CompletionTokens   int       `json:"completion_tokens"`
	TotalTokens        int       `json:"total_tokens"`
	CachedPromptTokens int       `json:"cached_prompt_tokens"`
	LatencyMs          int64     `json:"latency_ms"`
	ErrorMessage       string    `json:"error_message" gorm:"type:text"`
	ClientIP           string    `json:"client_ip" gorm:"size:64"`
	CreatedAt          time.Time `json:"created_at" gorm:"index"`
}
