package main

import (
	"os"
	"runtime"
	"time"

	"openai-proxy/internal/cache"
	"openai-proxy/internal/config"
	asynclog "openai-proxy/internal/log"
	"openai-proxy/internal/middleware"
	"openai-proxy/internal/proxy"
	"openai-proxy/internal/router"
	"openai-proxy/internal/store"

	"github.com/rs/zerolog"
	"gorm.io/gorm"
)

func main() {
	// 高并发优化：使用所有 CPU 核心
	runtime.GOMAXPROCS(runtime.NumCPU())

	// 初始化日志
	logger := zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: "15:04:05"}).
		With().Timestamp().Logger()

	// 加载配置
	cfg, err := config.Load("config.yaml")
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to load config")
	}

	logger.Info().Str("driver", cfg.Database.Driver).Msg("initializing database")

	// 初始化数据库
	db, err := store.Init(cfg.Database)
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to initialize database")
	}

	// 初始化内存缓存
	keyCache := cache.NewKeyCache()
	upstreamCache := cache.NewUpstreamCache()
	modelCache := cache.NewModelCache(upstreamCache, logger)

	// 从数据库加载缓存
	loadCaches(db, keyCache, upstreamCache, &logger)

	// 初始化中间件
	rateLM := middleware.NewRateLimitMiddleware(&cfg.Rate, keyCache)
	concLM := middleware.NewConcurrencyMiddleware(&cfg.Rate, keyCache)

	// 为已有的 key 创建 limiter 和 semaphore
	initLimiters(db, rateLM, concLM, &cfg.Rate)

	// 初始化代理层
	transport := proxy.NewTransport(cfg.Proxy)
	cbManager := proxy.NewCircuitBreakerManager(cfg.Circuit)
	lb := proxy.NewLoadBalancer(upstreamCache, modelCache, cbManager)
	executor := proxy.NewRetryExecutor(cfg.Retry, lb, cbManager, transport)

	// 初始化异步日志
	asyncLog := asynclog.New(
		db,
		cfg.Log.BufferSize,
		cfg.Log.BatchSize,
		time.Duration(cfg.Log.FlushIntervalMs)*time.Millisecond,
		logger,
	)

	// 初始化代理 handler
	proxyHandler := proxy.NewHandler(executor, asyncLog, keyCache, modelCache, logger)

	// 启动时异步刷新模型列表
	go func() {
		time.Sleep(2 * time.Second) // 等待服务启动
		modelCache.RefreshAll()
		// 定时刷新（每5分钟）
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			modelCache.RefreshAll()
		}
	}()

	// 组装路由
	srv := router.Setup(&router.Deps{
		Config:        cfg,
		DB:            db,
		KeyCache:      keyCache,
		UpstreamCache: upstreamCache,
		ModelCache:    modelCache,
		RateLM:        rateLM,
		ConcLM:        concLM,
		CBManager:     cbManager,
		LB:            lb,
		Executor:      executor,
		ProxyHandler:  proxyHandler,
		AsyncLog:      asyncLog,
		Logger:        logger,
	})

	// 启动服务器
	router.Run(srv, asyncLog, logger)
}

// loadCaches 从数据库加载缓存
func loadCaches(db *gorm.DB, keyCache *cache.KeyCache, upstreamCache *cache.UpstreamCache, logger *zerolog.Logger) {
	// 加载 API Keys
	var keys []store.APIKey
	db.Find(&keys)
	keyCache.Load(keys)
	logger.Info().Int("count", len(keys)).Msg("loaded API keys")

	// 加载上游
	var upstreams []store.Upstream
	db.Find(&upstreams)
	upstreamCache.Load(upstreams)
	logger.Info().Int("count", len(upstreams)).Msg("loaded upstreams")
}

// initLimiters 为已有的 key 初始化限流器和信号量
func initLimiters(db *gorm.DB, rateLM *middleware.RateLimitMiddleware, concLM *middleware.ConcurrencyMiddleware, cfg *config.RateConfig) {
	var keys []store.APIKey
	db.Where("enabled = ?", true).Find(&keys)

	for _, key := range keys {
		rateLM.UpdateLimiter(key.ID, key.RateLimit)
		concLM.UpdateSemaphore(key.ID, key.ConcurrencyLimit)
	}
}
