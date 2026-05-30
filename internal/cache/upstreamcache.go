package cache

import (
	"sync/atomic"

	"openai-proxy/internal/store"
)

// UpstreamCache 基于 atomic.Value 的上游快照缓存
// 读操作无锁，写操作原子替换整个快照
type UpstreamCache struct {
	snapshot atomic.Value // 存储 []store.Upstream
}

func NewUpstreamCache() *UpstreamCache {
	uc := &UpstreamCache{}
	uc.snapshot.Store(make([]store.Upstream, 0))
	return uc
}

// Load 全量加载上游列表
func (c *UpstreamCache) Load(upstreams []store.Upstream) {
	// 只保留启用的
	enabled := make([]store.Upstream, 0, len(upstreams))
	for _, u := range upstreams {
		if u.Enabled {
			enabled = append(enabled, u)
		}
	}
	c.snapshot.Store(enabled)
}

// GetAll 获取所有启用的上游快照（无锁）
func (c *UpstreamCache) GetAll() []store.Upstream {
	return c.snapshot.Load().([]store.Upstream)
}

// Replace 原子替换整个上游快照（热加载用）
func (c *UpstreamCache) Replace(upstreams []store.Upstream) {
	enabled := make([]store.Upstream, 0, len(upstreams))
	for _, u := range upstreams {
		if u.Enabled {
			enabled = append(enabled, u)
		}
	}
	c.snapshot.Store(enabled)
}
