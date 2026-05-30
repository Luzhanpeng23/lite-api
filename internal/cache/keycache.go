package cache

import (
	"sync"

	"openai-proxy/internal/store"
)

// KeyInfo 缓存在内存中的 key 信息（不含完整 key 值，用于鉴权匹配）
type KeyInfo struct {
	ID               uint
	Name             string
	RateLimit        float64
	ConcurrencyLimit int
	Enabled          bool
}

// KeyCache 基于 sync.Map 的 API Key 内存缓存
// 请求路径通过 key 字符串直接查询，零数据库调用
type KeyCache struct {
	mu    sync.RWMutex
	store map[string]*KeyInfo // key字符串 → KeyInfo
}

func NewKeyCache() *KeyCache {
	return &KeyCache{
		store: make(map[string]*KeyInfo),
	}
}

// Load 从数据库全量加载到缓存
func (c *KeyCache) Load(keys []store.APIKey) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.store = make(map[string]*KeyInfo, len(keys))
	for _, k := range keys {
		if k.Enabled {
			c.store[k.Key] = &KeyInfo{
				ID:               k.ID,
				Name:             k.Name,
				RateLimit:        k.RateLimit,
				ConcurrencyLimit: k.ConcurrencyLimit,
				Enabled:          true,
			}
		}
	}
}

// Get 查询 key 信息，返回 nil 表示不存在或已禁用
func (c *KeyCache) Get(key string) *KeyInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.store[key]
}

// Set 更新单个 key（热加载用）
func (c *KeyCache) Set(key string, info *KeyInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store[key] = info
}

// Delete 删除单个 key（热加载用）
func (c *KeyCache) Delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.store, key)
}

// Count 返回缓存中的 key 数量
func (c *KeyCache) Count() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.store)
}
