package proxy

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"openai-proxy/internal/config"
	"openai-proxy/internal/store"

	"github.com/cenkalti/backoff/v5"
)

// RetryableError 可重试的错误类型
type RetryableError struct {
	Err error
}

func (e *RetryableError) Error() string { return e.Err.Error() }

// RetryExecutor 重试执行器，整合负载均衡 + 熔断 + 重试
type RetryExecutor struct {
	cfg       config.RetryConfig
	lb        *LoadBalancer
	cbManager *CircuitBreakerManager
	transport *http.Transport
}

func NewRetryExecutor(cfg config.RetryConfig, lb *LoadBalancer, cbManager *CircuitBreakerManager, transport *http.Transport) *RetryExecutor {
	return &RetryExecutor{
		cfg:       cfg,
		lb:        lb,
		cbManager: cbManager,
		transport: transport,
	}
}

// ProxyResult 代理请求结果
type ProxyResult struct {
	Response *http.Response
	Upstream *store.Upstream
	Err      error
}

// Execute 执行代理请求，含负载均衡 + 熔断 + 重试
// model 用于模型感知路由，为空时使用普通负载均衡
func (r *RetryExecutor) Execute(req *http.Request, model string) *ProxyResult {
	initialInterval := time.Duration(r.cfg.InitialIntervalMs) * time.Millisecond
	maxInterval := time.Duration(r.cfg.MaxIntervalSec) * time.Second

	bo := backoff.NewExponentialBackOff()
	bo.InitialInterval = initialInterval
	bo.MaxInterval = maxInterval
	bo.Multiplier = 1.5

	var lastResult *ProxyResult

	operation := func() (struct{}, error) {
		upstream := r.lb.NextForModel(model)
		if upstream == nil {
			return struct{}{}, backoff.Permanent(errors.New("all upstreams unavailable"))
		}

		upstreamReq := r.buildUpstreamRequest(req, upstream)

		resp, err := r.cbManager.Execute(upstream.ID, func() (struct{}, error) {
			client := &http.Client{
				Transport: r.transport,
				Timeout:   120 * time.Second,
			}
			resp, err := client.Do(upstreamReq)
			if err != nil {
				return struct{}{}, err
			}

			if resp.StatusCode >= 500 {
				resp.Body.Close()
				return struct{}{}, fmt.Errorf("upstream returned %d", resp.StatusCode)
			}

			lastResult = &ProxyResult{Response: resp, Upstream: upstream}
			return struct{}{}, nil
		})

		_ = resp

		if err != nil {
			lastResult = &ProxyResult{Upstream: upstream, Err: err}
			return struct{}{}, err
		}

		return struct{}{}, nil
	}

	_, err := backoff.Retry(
		context.Background(),
		operation,
		backoff.WithBackOff(bo),
		backoff.WithMaxTries(uint(r.cfg.MaxRetries)+1),
	)

	if err != nil && lastResult == nil {
		return &ProxyResult{Err: errors.New("all retry attempts failed: " + err.Error())}
	}

	return lastResult
}

// buildUpstreamRequest 构建发往上游的请求
func (r *RetryExecutor) buildUpstreamRequest(req *http.Request, upstream *store.Upstream) *http.Request {
	upstreamReq := req.Clone(req.Context())
	// http.Client 不允许设置 RequestURI，必须清除
	upstreamReq.RequestURI = ""

	parsedURL, err := url.Parse(upstream.BaseURL)
	if err != nil {
		return req
	}

	upstreamReq.URL.Scheme = parsedURL.Scheme
	upstreamReq.URL.Host = parsedURL.Host
	upstreamReq.Host = parsedURL.Host
	upstreamReq.URL.Path = parsedURL.Path + req.URL.Path
	upstreamReq.URL.RawQuery = req.URL.RawQuery

	if upstream.APIKey != "" {
		upstreamReq.Header.Set("Authorization", "Bearer "+upstream.APIKey)
	}

	upstreamReq.Header.Del("Connection")
	upstreamReq.Header.Del("Keep-Alive")
	upstreamReq.Header.Set("X-Forwarded-For", req.RemoteAddr)

	return upstreamReq
}
