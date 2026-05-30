package router

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"openai-proxy/internal/admin"
	"openai-proxy/internal/cache"
	"openai-proxy/internal/config"
	asynclog "openai-proxy/internal/log"
	"openai-proxy/internal/middleware"
	"openai-proxy/internal/proxy"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"gorm.io/gorm"
)

// Deps 路由组装所需的依赖
type Deps struct {
	Config        *config.Config
	DB            *gorm.DB
	KeyCache      *cache.KeyCache
	UpstreamCache *cache.UpstreamCache
	ModelCache    *cache.ModelCache
	RateLM        *middleware.RateLimitMiddleware
	ConcLM        *middleware.ConcurrencyMiddleware
	CBManager     *proxy.CircuitBreakerManager
	LB            *proxy.LoadBalancer
	Executor      *proxy.RetryExecutor
	ProxyHandler  *proxy.Handler
	AsyncLog      *asynclog.AsyncLogger
	Logger        zerolog.Logger
}

// Setup 创建并配置 Gin 引擎
func Setup(deps *Deps) *http.Server {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()

	// 全局中间件
	r.Use(gin.Recovery())
	r.Use(accessLogMiddleware(deps.Logger))

	// 健康检查（无需鉴权）
	r.GET("/health", middleware.HealthCheck)

	// Admin 前端页面
	r.GET("/admin", func(c *gin.Context) {
		c.File("./admin.html")
	})

	// 代理路由组（需要 key 鉴权）
	v1 := r.Group("/v1")
	v1.Use(middleware.AuthMiddleware(deps.KeyCache))
	v1.Use(deps.RateLM.Handler())
	v1.Use(deps.ConcLM.Handler())
	{
		v1.Any("/*path", func(c *gin.Context) {
			deps.ProxyHandler.ServeHTTP(c)
		})
	}

	// Admin 路由组（需要 admin token 鉴权）
	adminGroup := r.Group("/admin")
	adminGroup.Use(admin.AdminAuthMiddleware(&deps.Config.Admin))
	{
		// Key 管理
		keyHandler := admin.NewKeyHandler(deps.DB, deps.KeyCache, deps.RateLM, deps.ConcLM, &deps.Config.Rate)
		adminGroup.GET("/keys", keyHandler.GetKeys)
		adminGroup.GET("/keys/:id", keyHandler.GetKey)
		adminGroup.POST("/keys", keyHandler.CreateKey)
		adminGroup.POST("/keys/batch", keyHandler.BatchCreateKeys)
		adminGroup.PUT("/keys/:id", keyHandler.UpdateKey)
		adminGroup.PATCH("/keys/:id", keyHandler.PatchKey)
		adminGroup.DELETE("/keys/:id", keyHandler.DeleteKey)
		adminGroup.POST("/keys/batch-delete", keyHandler.BatchDeleteKeys)

		// 上游管理
		upstreamHandler := admin.NewUpstreamHandler(deps.DB, deps.UpstreamCache, deps.ModelCache, deps.LB, deps.CBManager, deps.Logger)
		adminGroup.GET("/upstreams", upstreamHandler.GetUpstreams)
		adminGroup.GET("/upstreams/:id", upstreamHandler.GetUpstream)
		adminGroup.POST("/upstreams", upstreamHandler.CreateUpstream)
		adminGroup.PUT("/upstreams/:id", upstreamHandler.UpdateUpstream)
		adminGroup.PATCH("/upstreams/:id", upstreamHandler.PatchUpstream)
		adminGroup.DELETE("/upstreams/:id", upstreamHandler.DeleteUpstream)
		adminGroup.POST("/upstreams/batch-delete", upstreamHandler.BatchDeleteUpstreams)
		adminGroup.POST("/upstreams/:id/test", upstreamHandler.TestUpstream)
		adminGroup.GET("/upstreams/:id/models", upstreamHandler.GetUpstreamModels) // 获取上游模型列表

		// 模型管理
		adminGroup.GET("/models", upstreamHandler.GetAllModels)           // 所有已知模型
		adminGroup.POST("/models/refresh", upstreamHandler.RefreshModels) // 刷新模型列表

		// 日志查询
		logHandler := admin.NewLogHandler(deps.DB)
		adminGroup.GET("/logs", logHandler.GetLogs)
		adminGroup.GET("/logs/stats", logHandler.GetLogStats)
		adminGroup.DELETE("/logs", logHandler.DeleteLogs)

		// 系统状态
		statusHandler := admin.NewStatusHandler(deps.DB, deps.KeyCache, deps.UpstreamCache, deps.CBManager)
		adminGroup.GET("/status", statusHandler.GetStatus)
		adminGroup.GET("/status/overview", statusHandler.GetStatus) // 别名
		adminGroup.GET("/status/upstreams", statusHandler.GetUpstreamStatus)
		adminGroup.GET("/status/upstreams/health", statusHandler.GetUpstreamStatus) // 别名
	}

	srv := &http.Server{
		Addr:    fmt.Sprintf("%s:%d", deps.Config.Server.Host, deps.Config.Server.Port),
		Handler: r,
	}

	return srv
}

// Run 启动服务器并处理优雅关闭
func Run(srv *http.Server, asyncLog *asynclog.AsyncLogger, logger zerolog.Logger) {
	go func() {
		logger.Info().Str("addr", srv.Addr).Msg("server starting")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatal().Err(err).Msg("server failed")
		}
	}()

	// 等待中断信号
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info().Msg("shutting down server...")

	// 优雅关闭
	if asyncLog != nil {
		asyncLog.Close()
	}

	// 给正在处理的请求 5 秒时间完成
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		logger.Error().Err(err).Msg("server forced to shutdown")
	}

	logger.Info().Msg("server exited")
}

// accessLogMiddleware Gin 访问日志中间件
func accessLogMiddleware(logger zerolog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()

		c.Next()

		logger.Info().
			Str("method", c.Request.Method).
			Str("path", c.Request.URL.Path).
			Int("status", c.Writer.Status()).
			Dur("latency", time.Since(start)).
			Str("client", c.ClientIP()).
			Msg("request")
	}
}
