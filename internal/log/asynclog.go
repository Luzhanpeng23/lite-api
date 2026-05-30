package asynclog

import (
	"time"

	"openai-proxy/internal/store"

	"github.com/rs/zerolog"
	"gorm.io/gorm"
)

// RequestLogEntry 异步日志条目
type RequestLogEntry struct {
	APIKeyID           uint
	APIKeyName         string
	UpstreamID         uint
	UpstreamName       string
	Model              string
	Path               string
	Method             string
	StatusCode         int
	PromptTokens       int
	CompletionTokens   int
	TotalTokens        int
	CachedPromptTokens int
	LatencyMs          int64
	ErrorMessage       string
	ClientIP           string
}

// AsyncLogger 异步批量日志写入器
// 通过 channel 缓冲日志条目，后台 worker 批量写入数据库
type AsyncLogger struct {
	ch     chan *RequestLogEntry
	db     *gorm.DB
	logger zerolog.Logger
	done   chan struct{}
}

// New 创建异步日志写入器
func New(db *gorm.DB, bufferSize int, batchSize int, flushInterval time.Duration, logger zerolog.Logger) *AsyncLogger {
	l := &AsyncLogger{
		ch:     make(chan *RequestLogEntry, bufferSize),
		db:     db,
		logger: logger,
		done:   make(chan struct{}),
	}

	go l.worker(batchSize, flushInterval)

	return l
}

// Write 写入日志条目（非阻塞，channel 满则丢弃）
func (l *AsyncLogger) Write(entry *RequestLogEntry) {
	select {
	case l.ch <- entry:
	default:
		// channel 满，丢弃日志（不阻塞请求）
		l.logger.Warn().Msg("async log buffer full, dropping entry")
	}
}

// Close 优雅关闭，等待 channel drain
func (l *AsyncLogger) Close() {
	close(l.ch)
	<-l.done
}

// worker 后台批量写入 worker
func (l *AsyncLogger) worker(batchSize int, flushInterval time.Duration) {
	defer close(l.done)

	batch := make([]*RequestLogEntry, 0, batchSize)
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()

	flush := func() {
		if len(batch) == 0 {
			return
		}

		// 转换为数据库模型
		logs := make([]store.RequestLog, len(batch))
		for i, entry := range batch {
			logs[i] = store.RequestLog{
				APIKeyID:           entry.APIKeyID,
				APIKeyName:         entry.APIKeyName,
				UpstreamID:         entry.UpstreamID,
				UpstreamName:       entry.UpstreamName,
				Model:              entry.Model,
				Path:               entry.Path,
				Method:             entry.Method,
				StatusCode:         entry.StatusCode,
				PromptTokens:       entry.PromptTokens,
				CompletionTokens:   entry.CompletionTokens,
				TotalTokens:        entry.TotalTokens,
				CachedPromptTokens: entry.CachedPromptTokens,
				LatencyMs:          entry.LatencyMs,
				ErrorMessage:       entry.ErrorMessage,
				ClientIP:           entry.ClientIP,
				CreatedAt:          time.Now(),
			}
		}

		if err := l.db.CreateInBatches(logs, batchSize).Error; err != nil {
			l.logger.Error().Err(err).Int("count", len(logs)).Msg("failed to write request logs")
		}

		// 清空 batch
		batch = batch[:0]
	}

	for {
		select {
		case entry, ok := <-l.ch:
			if !ok {
				// channel 关闭，flush 剩余数据
				flush()
				return
			}
			batch = append(batch, entry)
			if len(batch) >= batchSize {
				flush()
			}

		case <-ticker.C:
			flush()
		}
	}
}
