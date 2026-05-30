package cache

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"openai-proxy/internal/store"

	"github.com/rs/zerolog"
)

// ModelCache 模型缓存
// 维护上游ID→模型列表 和 模型→上游ID列表 的双向索引
type ModelCache struct {
	// upstreamID → []modelName
	models atomic.Value // map[uint][]string
	// model(小写) → []upstreamID
	index atomic.Value // map[string][]uint
	// upstreamID → 最后更新时间
	updated sync.Map // map[uint]time.Time
	// 上游列表引用（用于刷新）
	upstreamCache *UpstreamCache
	client        *http.Client
	logger        zerolog.Logger
	// 刷新锁（防止并发刷新）
	refreshMu sync.Mutex
}

func NewModelCache(upstreamCache *UpstreamCache, logger zerolog.Logger) *ModelCache {
	mc := &ModelCache{
		upstreamCache: upstreamCache,
		client: &http.Client{
			Timeout: 15 * time.Second,
		},
		logger: logger,
	}
	mc.models.Store(make(map[uint][]string))
	mc.index.Store(make(map[string][]uint))
	return mc
}

// GetUpstreamsForModel 返回支持指定模型的上游ID列表
func (mc *ModelCache) GetUpstreamsForModel(model string) []uint {
	idx := mc.index.Load().(map[string][]uint)
	if ids, ok := idx[toLowerCase(model)]; ok {
		return ids
	}
	return nil
}

// GetModelsForUpstream 返回指定上游支持的模型列表
func (mc *ModelCache) GetModelsForUpstream(upstreamID uint) []string {
	m := mc.models.Load().(map[uint][]string)
	return m[upstreamID]
}

// GetAllModels 返回所有已知模型（去重）
func (mc *ModelCache) GetAllModels() []string {
	idx := mc.index.Load().(map[string][]uint)
	models := make([]string, 0, len(idx))
	for model := range idx {
		models = append(models, model)
	}
	return models
}

// GetLastUpdated 返回指定上游的最后更新时间
func (mc *ModelCache) GetLastUpdated(upstreamID uint) time.Time {
	if t, ok := mc.updated.Load(upstreamID); ok {
		return t.(time.Time)
	}
	return time.Time{}
}

// RefreshAll 刷新所有上游的模型列表
func (mc *ModelCache) RefreshAll() {
	mc.refreshMu.Lock()
	defer mc.refreshMu.Unlock()

	upstreams := mc.upstreamCache.GetAll()
	if len(upstreams) == 0 {
		return
	}

	mc.logger.Info().Int("count", len(upstreams)).Msg("refreshing model lists")

	// 并发获取
	var wg sync.WaitGroup
	results := make(chan modelResult, len(upstreams))

	for _, u := range upstreams {
		wg.Add(1)
		go func(upstream store.Upstream) {
			defer wg.Done()
			models, err := mc.fetchModels(upstream)
			results <- modelResult{
				UpstreamID: upstream.ID,
				Models:     models,
				Err:        err,
			}
		}(u)
	}

	// 等待所有完成
	go func() {
		wg.Wait()
		close(results)
	}()

	// 收集结果
	modelMap := make(map[uint][]string)
	for r := range results {
		if r.Err != nil {
			mc.logger.Warn().Uint("upstream_id", r.UpstreamID).Err(r.Err).Msg("failed to fetch models")
			// 保留旧缓存
			oldModels := mc.GetModelsForUpstream(r.UpstreamID)
			if len(oldModels) > 0 {
				modelMap[r.UpstreamID] = oldModels
			}
			continue
		}
		modelMap[r.UpstreamID] = r.Models
		mc.updated.Store(r.UpstreamID, time.Now())
		mc.logger.Info().
			Uint("upstream_id", r.UpstreamID).
			Int("models", len(r.Models)).
			Msg("models fetched")
	}

	// 构建反向索引
	indexMap := make(map[string][]uint)
	for uid, models := range modelMap {
		for _, m := range models {
			key := toLowerCase(m)
			indexMap[key] = append(indexMap[key], uid)
		}
	}

	// 原子替换
	mc.models.Store(modelMap)
	mc.index.Store(indexMap)

	mc.logger.Info().
		Int("upstreams", len(modelMap)).
		Int("unique_models", len(indexMap)).
		Msg("model cache refreshed")
}

// RefreshUpstream 刷新单个上游的模型列表
func (mc *ModelCache) RefreshUpstream(upstream store.Upstream) {
	mc.refreshMu.Lock()
	defer mc.refreshMu.Unlock()

	models, err := mc.fetchModels(upstream)
	if err != nil {
		mc.logger.Warn().Uint("upstream_id", upstream.ID).Err(err).Msg("failed to fetch models")
		return
	}

	// 更新该上游的模型列表
	m := mc.models.Load().(map[uint][]string)
	newModels := make(map[uint][]string, len(m)+1)
	for k, v := range m {
		newModels[k] = v
	}
	newModels[upstream.ID] = models
	mc.updated.Store(upstream.ID, time.Now())

	// 重建索引
	indexMap := make(map[string][]uint)
	for uid, ms := range newModels {
		for _, modelName := range ms {
			key := toLowerCase(modelName)
			indexMap[key] = append(indexMap[key], uid)
		}
	}

	mc.models.Store(newModels)
	mc.index.Store(indexMap)
}

// fetchModels 从上游获取模型列表
func (mc *ModelCache) fetchModels(upstream store.Upstream) ([]string, error) {
	req, err := http.NewRequest("GET", upstream.BaseURL+"/v1/models", nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	if upstream.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+upstream.APIKey)
	}

	resp, err := mc.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("status %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	models := make([]string, 0, len(result.Data))
	for _, m := range result.Data {
		if m.ID != "" {
			models = append(models, m.ID)
		}
	}
	return models, nil
}

// modelResult 获取模型结果
type modelResult struct {
	UpstreamID uint
	Models     []string
	Err        error
}

// toLowerCase 转小写
func toLowerCase(s string) string {
	return strings.ToLower(s)
}
