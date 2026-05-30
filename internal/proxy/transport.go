package proxy

import (
	"crypto/tls"
	"net"
	"net/http"
	"time"

	"openai-proxy/internal/config"
)

// NewTransport 创建优化的 HTTP Transport（单例共享）
func NewTransport(cfg config.ProxyConfig) *http.Transport {
	dialTimeout := time.Duration(cfg.DialTimeoutSec) * time.Second
	if dialTimeout == 0 {
		dialTimeout = 10 * time.Second
	}
	keepAlive := time.Duration(cfg.KeepAliveSec) * time.Second
	if keepAlive == 0 {
		keepAlive = 30 * time.Second
	}
	idleTimeout := time.Duration(cfg.IdleConnTimeoutSec) * time.Second
	if idleTimeout == 0 {
		idleTimeout = 90 * time.Second
	}
	respTimeout := time.Duration(cfg.ResponseHeaderTimeoutSec) * time.Second
	if respTimeout == 0 {
		respTimeout = 30 * time.Second
	}

	return &http.Transport{
		MaxIdleConns:        cfg.MaxIdleConns,
		MaxIdleConnsPerHost: cfg.MaxIdleConnsPerHost,
		MaxConnsPerHost:     cfg.MaxConnsPerHost,
		IdleConnTimeout:     idleTimeout,
		DisableKeepAlives:   false,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		DialContext: (&net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: keepAlive,
		}).DialContext,
		ResponseHeaderTimeout: respTimeout,
		ForceAttemptHTTP2:     true,
	}
}
