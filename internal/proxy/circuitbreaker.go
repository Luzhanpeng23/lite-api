package proxy

import (
	"sync"
	"time"

	"openai-proxy/internal/config"

	"github.com/sony/gobreaker/v2"
)

// CircuitBreakerManager 管理每个上游独立的熔断器
type CircuitBreakerManager struct {
	breakers sync.Map // uint (upstreamID) → *gobreaker.CircuitBreaker[struct{}]
	cfg      config.CircuitConfig
}

func NewCircuitBreakerManager(cfg config.CircuitConfig) *CircuitBreakerManager {
	return &CircuitBreakerManager{cfg: cfg}
}

// Get 获取指定上游的熔断器，不存在则创建
func (m *CircuitBreakerManager) Get(upstreamID uint) *gobreaker.CircuitBreaker[struct{}] {
	if v, ok := m.breakers.Load(upstreamID); ok {
		return v.(*gobreaker.CircuitBreaker[struct{}])
	}

	cb := gobreaker.NewCircuitBreaker[struct{}](gobreaker.Settings{
		Name:        "upstream-" + string(rune(upstreamID+'0')),
		MaxRequests: uint32(m.cfg.HalfOpenMaxRequests),
		Interval:    time.Duration(m.cfg.OpenTimeoutSec) * time.Second,
		Timeout:     time.Duration(m.cfg.OpenTimeoutSec) * time.Second,
		ReadyToTrip: func(counts gobreaker.Counts) bool {
			if counts.Requests < uint32(m.cfg.MinRequests) {
				return false
			}
			failureRate := float64(counts.TotalFailures) / float64(counts.Requests)
			return failureRate >= m.cfg.FailureRateThreshold
		},
		OnStateChange: func(name string, from gobreaker.State, to gobreaker.State) {
			// 可选：记录状态变更日志
		},
	})

	actual, _ := m.breakers.LoadOrStore(upstreamID, cb)
	return actual.(*gobreaker.CircuitBreaker[struct{}])
}

// Execute 通过熔断器执行请求
func (m *CircuitBreakerManager) Execute(upstreamID uint, fn func() (struct{}, error)) (struct{}, error) {
	return m.Get(upstreamID).Execute(fn)
}

// Delete 删除指定上游的熔断器（热加载用）
func (m *CircuitBreakerManager) Delete(upstreamID uint) {
	m.breakers.Delete(upstreamID)
}

// GetState 获取指定上游的熔断器状态
func (m *CircuitBreakerManager) GetState(upstreamID uint) gobreaker.State {
	if v, ok := m.breakers.Load(upstreamID); ok {
		return v.(*gobreaker.CircuitBreaker[struct{}]).State()
	}
	return gobreaker.StateClosed
}

// GetCounts 获取指定上游的熔断器计数
func (m *CircuitBreakerManager) GetCounts(upstreamID uint) gobreaker.Counts {
	if v, ok := m.breakers.Load(upstreamID); ok {
		return v.(*gobreaker.CircuitBreaker[struct{}]).Counts()
	}
	return gobreaker.Counts{}
}
