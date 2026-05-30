package proxy

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"sync"
	"time"

	"openai-proxy/internal/cache"
	asynclog "openai-proxy/internal/log"
	"openai-proxy/internal/middleware"
	"openai-proxy/internal/store"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
)

// streamBufferPool 流式响应 buffer 池（高并发优化）
var streamBufferPool = sync.Pool{
	New: func() interface{} {
		buf := make([]byte, 64*1024) // 64KB buffer
		return buf
	},
}

// Handler 反向代理处理器
type Handler struct {
	executor   *RetryExecutor
	asyncLog   *asynclog.AsyncLogger
	keyCache   *cache.KeyCache
	modelCache *cache.ModelCache
	logger     zerolog.Logger
}

func NewHandler(executor *RetryExecutor, asyncLog *asynclog.AsyncLogger, keyCache *cache.KeyCache, modelCache *cache.ModelCache, logger zerolog.Logger) *Handler {
	return &Handler{
		executor:   executor,
		asyncLog:   asyncLog,
		keyCache:   keyCache,
		modelCache: modelCache,
		logger:     logger,
	}
}

// ServeHTTP 处理代理请求
func (h *Handler) ServeHTTP(c *gin.Context) {
	start := time.Now()
	keyInfo := middleware.GetKeyInfo(c)

	// 拦截 /v1/models 请求，返回缓存的合并模型列表
	if c.Request.URL.Path == "/v1/models" && c.Request.Method == "GET" {
		h.handleModelsRequest(c)
		return
	}

	// 读取请求体
	var reqBody []byte
	if c.Request.Body != nil {
		var err error
		reqBody, err = io.ReadAll(c.Request.Body)
		if err != nil {
			middleware.WriteOpenAIError(c, http.StatusBadRequest, "invalid_request_error",
				"Failed to read request body")
			return
		}
		c.Request.Body.Close()
	}

	// 判断是否为流式请求
	isStream := isStreamRequest(reqBody)

	// 提取模型名
	modelName := extractModel(reqBody)

	// 重建请求体
	c.Request.Body = io.NopCloser(bytes.NewReader(reqBody))

	// 执行代理请求（含重试 + 熔断 + 模型感知路由）
	result := h.executor.Execute(c.Request, modelName)

	if result.Err != nil {
		h.logger.Error().Err(result.Err).Str("path", c.Request.URL.Path).Msg("proxy request failed")

		// 记录错误日志
		h.logRequest(c, keyInfo, result.Upstream, modelName, 0, 0, 0, 0,
			http.StatusBadGateway, time.Since(start), result.Err.Error(), reqBody)

		middleware.WriteOpenAIError(c, http.StatusBadGateway, "server_error",
			"Failed to connect to upstream: "+result.Err.Error())
		return
	}

	resp := result.Response
	upstream := result.Upstream
	defer resp.Body.Close()

	// 转发响应头
	for k, v := range resp.Header {
		for _, vv := range v {
			c.Header(k, vv)
		}
	}
	c.Status(resp.StatusCode)

	if isStream {
		// 流式响应：逐块转发，同时收集数据用于 token 提取
		h.handleStreamResponse(c, resp.Body, keyInfo, upstream, modelName, start, reqBody)
	} else {
		// 非流式响应：读取完整响应后写入
		h.handleNormalResponse(c, resp.Body, keyInfo, upstream, modelName, start, reqBody)
	}
}

// handleStreamResponse 处理流式响应，逐块转发并收集 token 信息
func (h *Handler) handleStreamResponse(c *gin.Context, body io.Reader,
	keyInfo *cache.KeyInfo, upstream *store.Upstream, modelName string,
	start time.Time, reqBody []byte) {

	// 使用 sync.Pool 复用 buffer（高并发关键优化）
	buf := streamBufferPool.Get().([]byte)
	defer streamBufferPool.Put(buf)

	writer := c.Writer
	flusher, canFlush := writer.(http.Flusher)

	// 直接转发，不做 token 收集（压测模式下禁用日志）
	if h.asyncLog == nil {
		io.CopyBuffer(writer, body, buf)
		if canFlush {
			flusher.Flush()
		}
		return
	}

	// 正常模式：转发并收集
	pr, pw := io.Pipe()
	var collector bytes.Buffer

	var wg sync.WaitGroup
	wg.Add(1)

	go func() {
		defer wg.Done()
		scanner := bufio.NewScanner(pr)
		scanner.Buffer(make([]byte, 64*1024), 256*1024)
		for scanner.Scan() {
			line := scanner.Bytes()
			collector.Write(line)
			collector.WriteByte('\n')
		}
	}()

	for {
		n, err := body.Read(buf)
		if n > 0 {
			writer.Write(buf[:n])
			pw.Write(buf[:n])
			if canFlush {
				flusher.Flush()
			}
		}
		if err != nil {
			if err != io.EOF {
				h.logger.Error().Err(err).Msg("stream read error")
			}
			break
		}
	}
	pw.Close()
	wg.Wait()

	go func() {
		usage := ExtractTokenUsageFromStream(collector.Bytes())
		promptTokens, completionTokens, totalTokens, cachedTokens := 0, 0, 0, 0
		if usage != nil {
			promptTokens = usage.PromptTokens
			completionTokens = usage.CompletionTokens
			totalTokens = usage.TotalTokens
			cachedTokens = ParseCachedTokens(usage)
		}
		h.logRequest(c, keyInfo, upstream, modelName, promptTokens, completionTokens,
			totalTokens, cachedTokens, http.StatusOK, time.Since(start), "", reqBody)
	}()
}

// handleNormalResponse 处理非流式响应
func (h *Handler) handleNormalResponse(c *gin.Context, body io.Reader,
	keyInfo *cache.KeyInfo, upstream *store.Upstream, modelName string,
	start time.Time, reqBody []byte) {

	respBody, err := io.ReadAll(body)
	if err != nil {
		middleware.WriteOpenAIError(c, http.StatusBadGateway, "server_error",
			"Failed to read upstream response")
		return
	}

	// 提取 token usage
	usage := ExtractTokenUsageFromResponse(respBody)
	promptTokens, completionTokens, totalTokens, cachedTokens := 0, 0, 0, 0
	if usage != nil {
		promptTokens = usage.PromptTokens
		completionTokens = usage.CompletionTokens
		totalTokens = usage.TotalTokens
		cachedTokens = ParseCachedTokens(usage)
	}

	h.logRequest(c, keyInfo, upstream, modelName, promptTokens, completionTokens,
		totalTokens, cachedTokens, http.StatusOK, time.Since(start), "", reqBody)

	c.Writer.Write(respBody)
}

// handleModelsRequest 处理 /v1/models 请求，返回缓存的合并模型列表
func (h *Handler) handleModelsRequest(c *gin.Context) {
	models := h.modelCache.GetAllModels()

	// 构建 OpenAI 兼容的响应格式
	type modelObject struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	}

	data := make([]modelObject, 0, len(models))
	for _, m := range models {
		data = append(data, modelObject{
			ID:      m,
			Object:  "model",
			Created: time.Now().Unix(),
			OwnedBy: "proxy",
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"object": "list",
		"data":   data,
	})
}

// logRequest 异步记录请求日志
func (h *Handler) logRequest(c *gin.Context, keyInfo *cache.KeyInfo, upstream *store.Upstream,
	model string, promptTokens, completionTokens, totalTokens, cachedTokens int,
	statusCode int, latency time.Duration, errMsg string, reqBody []byte) {

	if h.asyncLog == nil {
		return
	}

	keyID := uint(0)
	keyName := ""
	if keyInfo != nil {
		keyID = keyInfo.ID
		keyName = keyInfo.Name
	}

	upstreamID := uint(0)
	upstreamName := ""
	if upstream != nil {
		upstreamID = upstream.ID
		upstreamName = upstream.Name
	}

	h.asyncLog.Write(&asynclog.RequestLogEntry{
		APIKeyID:           keyID,
		APIKeyName:         keyName,
		UpstreamID:         upstreamID,
		UpstreamName:       upstreamName,
		Model:              model,
		Path:               c.Request.URL.Path,
		Method:             c.Request.Method,
		StatusCode:         statusCode,
		PromptTokens:       promptTokens,
		CompletionTokens:   completionTokens,
		TotalTokens:        totalTokens,
		CachedPromptTokens: cachedTokens,
		LatencyMs:          latency.Milliseconds(),
		ErrorMessage:       errMsg,
		ClientIP:           middleware.GetClientIP(c),
	})
}

// isStreamRequest 判断请求是否为流式
func isStreamRequest(body []byte) bool {
	// 简单查找 "stream": true 或 "stream":true
	// 避免完整 JSON 解析的开销
	s := string(body)
	return bytes.Contains([]byte(s), []byte(`"stream"`)) &&
		(bytes.Contains([]byte(s), []byte(`"stream":true`)) ||
			bytes.Contains([]byte(s), []byte(`"stream": true`)))
}

// extractModel 从请求体中提取模型名
func extractModel(body []byte) string {
	// 使用简单的字符串查找避免完整解析
	// 格式: "model":"xxx" 或 "model": "xxx"
	idx := bytes.Index(body, []byte(`"model"`))
	if idx < 0 {
		return ""
	}

	rest := body[idx+7:]
	// 跳过冒号和空格
	i := 0
	for i < len(rest) && (rest[i] == ':' || rest[i] == ' ' || rest[i] == '\t') {
		i++
	}

	if i >= len(rest) || rest[i] != '"' {
		return ""
	}
	i++ // 跳过开头引号

	// 找到结束引号
	start := i
	for i < len(rest) && rest[i] != '"' {
		i++
	}

	return string(rest[start:i])
}
