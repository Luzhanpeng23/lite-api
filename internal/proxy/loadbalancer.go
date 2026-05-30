package proxy

import (
	"sync"
	"sync/atomic"

	"openai-proxy/internal/cache"
	"openai-proxy/internal/store"
)

// LoadBalancer 加权轮询负载均衡器
// 从 UpstreamCache 原子读取快照，自动跳过熔断中的上游
// 支持按模型路由：优先选择支持指定模型的上游
type LoadBalancer struct {
	upstreamCache *cache.UpstreamCache
	modelCache    *cache.ModelCache
	cbManager     *CircuitBreakerManager

	// 加权轮询状态（per-upstream 权重计数器）
	mu       sync.Mutex
	currents map[uint]*int64 // upstreamID → 当前权重计数
}

func NewLoadBalancer(upstreamCache *cache.UpstreamCache, modelCache *cache.ModelCache, cbManager *CircuitBreakerManager) *LoadBalancer {
	return &LoadBalancer{
		upstreamCache: upstreamCache,
		modelCache:    modelCache,
		cbManager:     cbManager,
		currents:      make(map[uint]*int64),
	}
}

// Next 选择下一个可用的上游（加权轮询，跳过熔断中的上游）
func (lb *LoadBalancer) Next() *store.Upstream {
	return lb.NextForModel("")
}

// NextForModel 选择支持指定模型的下一个可用上游
// model 为空时，选择任意可用上游
func (lb *LoadBalancer) NextForModel(model string) *store.Upstream {
	upstreams := lb.upstreamCache.GetAll()
	if len(upstreams) == 0 {
		return nil
	}

	// 构建上游ID→上游的映射
	upstreamMap := make(map[uint]store.Upstream, len(upstreams))
	for _, u := range upstreams {
		upstreamMap[u.ID] = u
	}

	// 按模型过滤
	var candidates []store.Upstream
	if model != "" && lb.modelCache != nil {
		supportedIDs := lb.modelCache.GetUpstreamsForModel(model)
		if len(supportedIDs) > 0 {
			// 有上游明确支持该模型
			candidates = make([]store.Upstream, 0, len(supportedIDs))
			for _, id := range supportedIDs {
				if u, ok := upstreamMap[id]; ok {
					candidates = append(candidates, u)
				}
			}
		}
		// supportedIDs 为空时，回退到全量上游（兼容未上报模型的情况）
	}

	// 没有按模型过滤到候选，使用全量
	if len(candidates) == 0 {
		candidates = upstreams
	}

	// 过滤掉熔断中的上游
	available := make([]store.Upstream, 0, len(candidates))
	for _, u := range candidates {
		state := lb.cbManager.GetState(u.ID)
		if state != 2 { // gobreaker.StateOpen = 2
			available = append(available, u)
		}
	}

	if len(available) == 0 {
		return nil // 所有上游都熔断了
	}

	// 加权轮询选择
	return lb.weightedRoundRobin(available)
}

// weightedRoundRobin 加权轮询算法（Nginx 平滑加权轮询）
func (lb *LoadBalancer) weightedRoundRobin(upstreams []store.Upstream) *store.Upstream {
	lb.mu.Lock()
	defer lb.mu.Unlock()

	// 确保每个 upstream 都有 current 计数器
	for i := range upstreams {
		id := upstreams[i].ID
		if _, ok := lb.currents[id]; !ok {
			lb.currents[id] = new(int64)
		}
	}

	// 计算总权重
	totalWeight := 0
	for _, u := range upstreams {
		w := u.Weight
		if w <= 0 {
			w = 1
		}
		totalWeight += w
	}

	// 选择 current 最大的
	var selected *store.Upstream
	var maxCurrent int64

	for i := range upstreams {
		u := &upstreams[i]
		w := int64(u.Weight)
		if w <= 0 {
			w = 1
		}

		current := atomic.AddInt64(lb.currents[u.ID], w)

		if selected == nil || current > maxCurrent {
			selected = u
			maxCurrent = current
		}
	}

	// 选中的减去总权重
	if selected != nil {
		atomic.AddInt64(lb.currents[selected.ID], -int64(totalWeight))
	}

	return selected
}

// Reset 重置所有轮询状态（热加载时调用）
func (lb *LoadBalancer) Reset() {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	lb.currents = make(map[uint]*int64)
}
