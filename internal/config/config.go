package config

import (
	"os"

	"gopkg.in/yaml.v3"
)

// Config 应用全局配置
type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Database DatabaseConfig `yaml:"database"`
	Admin    AdminConfig    `yaml:"admin"`
	Rate     RateConfig     `yaml:"rate"`
	Proxy    ProxyConfig    `yaml:"proxy"`
	Retry    RetryConfig    `yaml:"retry"`
	Circuit  CircuitConfig  `yaml:"circuit"`
	Log      LogConfig      `yaml:"log"`
}

type ServerConfig struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
}

type DatabaseConfig struct {
	Driver string `yaml:"driver"` // sqlite 或 postgres
	DSN    string `yaml:"dsn"`
}

type AdminConfig struct {
	Token string `yaml:"token"`
}

type RateConfig struct {
	DefaultRPS         float64 `yaml:"default_rps"`         // 默认每秒请求数
	DefaultConcurrency int     `yaml:"default_concurrency"` // 默认并发数
}

type ProxyConfig struct {
	MaxIdleConns             int `yaml:"max_idle_conns"`
	MaxIdleConnsPerHost      int `yaml:"max_idle_conns_per_host"`
	MaxConnsPerHost          int `yaml:"max_conns_per_host"`
	IdleConnTimeoutSec       int `yaml:"idle_conn_timeout_sec"`
	KeepAliveSec             int `yaml:"keep_alive_sec"`
	ResponseHeaderTimeoutSec int `yaml:"response_header_timeout_sec"`
	DialTimeoutSec           int `yaml:"dial_timeout_sec"`
}

type RetryConfig struct {
	MaxRetries        int `yaml:"max_retries"`
	InitialIntervalMs int `yaml:"initial_interval_ms"`
	MaxIntervalSec    int `yaml:"max_interval_sec"`
	MaxElapsedTimeSec int `yaml:"max_elapsed_time_sec"`
}

type CircuitConfig struct {
	FailureRateThreshold float64 `yaml:"failure_rate_threshold"` // 触发熔断的失败率
	MinRequests          int     `yaml:"min_requests"`           // 最小请求数才计算失败率
	OpenTimeoutSec       int     `yaml:"open_timeout_sec"`       // 熔断恢复超时
	HalfOpenMaxRequests  int     `yaml:"half_open_max_requests"` // 半开状态最大请求数
}

type LogConfig struct {
	BufferSize      int `yaml:"buffer_size"`       // 日志 channel 缓冲大小
	BatchSize       int `yaml:"batch_size"`        // 批量写入大小
	FlushIntervalMs int `yaml:"flush_interval_ms"` // flush 间隔
}

// DefaultConfig 返回默认配置
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Host: "0.0.0.0",
			Port: 8080,
		},
		Database: DatabaseConfig{
			Driver: "sqlite",
			DSN:    "openai-proxy.db",
		},
		Admin: AdminConfig{
			Token: "change-me-to-a-secure-token",
		},
		Rate: RateConfig{
			DefaultRPS:         10.0,
			DefaultConcurrency: 5,
		},
		Proxy: ProxyConfig{
			MaxIdleConns:             1000,
			MaxIdleConnsPerHost:      100,
			MaxConnsPerHost:          300,
			IdleConnTimeoutSec:       90,
			KeepAliveSec:             30,
			ResponseHeaderTimeoutSec: 30,
			DialTimeoutSec:           10,
		},
		Retry: RetryConfig{
			MaxRetries:        3,
			InitialIntervalMs: 500,
			MaxIntervalSec:    5,
			MaxElapsedTimeSec: 10,
		},
		Circuit: CircuitConfig{
			FailureRateThreshold: 0.6,
			MinRequests:          5,
			OpenTimeoutSec:       30,
			HalfOpenMaxRequests:  3,
		},
		Log: LogConfig{
			BufferSize:      10000,
			BatchSize:       100,
			FlushIntervalMs: 2000,
		},
	}
}

// Load 从 YAML 文件加载配置，未覆盖的字段使用默认值
func Load(path string) (*Config, error) {
	cfg := DefaultConfig()

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil // 文件不存在，使用默认配置
		}
		return nil, err
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, err
	}

	return cfg, nil
}
