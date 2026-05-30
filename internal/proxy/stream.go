package proxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"strings"
)

// TokenUsage OpenAI 响应中的 token 使用信息
type TokenUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details,omitempty"`
}

// streamChunk SSE 流式响应中的单个 chunk
type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *TokenUsage `json:"usage,omitempty"`
}

// nonStreamResponse 非流式响应
type nonStreamResponse struct {
	Usage *TokenUsage `json:"usage,omitempty"`
}

// ExtractTokenUsageFromResponse 从非流式响应体中提取 token usage
func ExtractTokenUsageFromResponse(body []byte) *TokenUsage {
	var resp nonStreamResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil
	}
	return resp.Usage
}

// ExtractTokenUsageFromStream 从 SSE 流式数据中提取 token usage
// 扫描所有 data: 行，返回最后一个包含 usage 的 chunk
func ExtractTokenUsageFromStream(data []byte) *TokenUsage {
	var lastUsage *TokenUsage

	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()

		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			continue
		}

		var chunk streamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}

		if chunk.Usage != nil {
			lastUsage = chunk.Usage
		}
	}

	return lastUsage
}

// ParseCachedTokens 从 TokenUsage 中提取缓存 token 数
func ParseCachedTokens(usage *TokenUsage) int {
	if usage == nil {
		return 0
	}
	if usage.PromptTokensDetails != nil {
		return usage.PromptTokensDetails.CachedTokens
	}
	return 0
}

// StreamTokenExtractor SSE 流式 token 提取器
// 使用 TeeReader 模式：流数据同时转发给客户端和解析器
type StreamTokenExtractor struct {
	reader io.Reader
	usage  *TokenUsage
	buffer bytes.Buffer
}

func NewStreamTokenExtractor(reader io.Reader) *StreamTokenExtractor {
	return &StreamTokenExtractor{
		reader: reader,
	}
}

// Read 实现 io.Reader，同时捕获 token usage
func (e *StreamTokenExtractor) Read(p []byte) (int, error) {
	n, err := e.reader.Read(p)

	if n > 0 {
		// 将读到的数据追加到缓冲区
		e.buffer.Write(p[:n])

		// 尝试从已缓冲的数据中解析 usage
		e.tryExtractUsage()
	}

	return n, err
}

// tryExtractUsage 尝试从缓冲区中提取 usage
func (e *StreamTokenExtractor) tryExtractUsage() {
	data := e.buffer.Bytes()

	// 扫描所有完整的 SSE 行
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()

		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			continue
		}

		var chunk streamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}

		if chunk.Usage != nil {
			e.usage = chunk.Usage
		}
	}

	// 保留未处理的数据（不完整的行）
	// 找到最后一个换行符的位置
	lastNewline := bytes.LastIndexByte(data, '\n')
	if lastNewline >= 0 {
		remaining := make([]byte, len(data)-lastNewline-1)
		copy(remaining, data[lastNewline+1:])
		e.buffer.Reset()
		e.buffer.Write(remaining)
	}
}

// GetUsage 获取最终提取到的 token usage
func (e *StreamTokenExtractor) GetUsage() *TokenUsage {
	return e.usage
}
