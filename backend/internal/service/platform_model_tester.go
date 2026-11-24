package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ModelTestResult 是单个模型的连通性测试结果。
type ModelTestResult struct {
	Model      string `json:"model"`
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMs  int64  `json:"latency_ms"`
	// Error 是失败原因（上游返回的错误摘要或网络错误）。
	Error string `json:"error,omitempty"`
	// TimedOut 表示没等到上游响应（单模型超时或整批到点），不等于模型不可用——
	// 免费上游排队时很常见，界面上要和「不可用」区分开。
	TimedOut bool `json:"timed_out,omitempty"`
}

// isTimeoutErr 判断请求错误是不是「等超时」：上下文到点，或 net/http 标记的超时。
func isTimeoutErr(err error) bool {
	var timeouter interface{ Timeout() bool }
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeouter) && timeouter.Timeout()
}

// PlatformModelTester 用平台配置 + 一个真实 key，逐个模型向上游发最小请求，
// 判断模型是否可用。
//
// 这是轻量探测：只发一次非流式 chat completions（max_tokens=1），
// 不解析回复内容，只看 HTTP 状态与是否返回了 choices。因此不会消耗多少额度，
// 也不需要走完整的网关计费链路。
type PlatformModelTester struct {
	httpClient *http.Client
	// maxConcurrency 限制并发，避免一次性打爆上游或触发限流。
	maxConcurrency int
	// overallTimeout 是整批测试的总时限；到点后还没轮到的模型直接记为「超时」。
	// 整批必须在一分钟内返回：线上反向代理（OpenResty/1Panel）的上游超时是 60 秒，
	// 超过就是 504，用户看到的是「测试失败」而不是结果。
	overallTimeout time.Duration
}

// 单个模型的探测时限。免费上游（如 NVIDIA 免费额度）排队时常见几十秒才响应，
// 时限太短会把「慢」误报成「不可用」；但它也要小于整批时限，否则整批必超时。
const platformModelTestRequestTimeout = 45 * time.Second

// NewPlatformModelTester 创建探测器。
func NewPlatformModelTester() *PlatformModelTester {
	return &PlatformModelTester{
		httpClient: &http.Client{
			Timeout: platformModelTestRequestTimeout,
			// 探测只关心状态码，不跟随重定向（上游不会重定向到别处）。
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		// 并发放宽到 8：绝大多数模型几百毫秒内就回（404 或 200），慢的只有三五个；
		// 并发太低时它们会占住名额，让后面的模型排不到。
		maxConcurrency: 8,
		overallTimeout: 50 * time.Second,
	}
}

// TestModels 并发测试一组模型，返回每个模型的结果（顺序与入参一致）。
//
// baseURL 是平台配置的 OpenAI 兼容端点；apiKey 是任意一个该平台账号的 key。
func (t *PlatformModelTester) TestModels(ctx context.Context, baseURL, apiKey string, models []string) []ModelTestResult {
	results := make([]ModelTestResult, len(models))
	if len(models) == 0 {
		return results
	}
	for i, model := range models {
		results[i] = ModelTestResult{Model: model}
	}
	if t.overallTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, t.overallTimeout)
		defer cancel()
	}

	sem := make(chan struct{}, t.maxConcurrency)
	var wg sync.WaitGroup
	for i, model := range models {
		wg.Add(1)
		go func(idx int, name string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				// 总时限到了还没轮到：如实标成超时，而不是留一个空结果。
				results[idx].TimedOut = true
				results[idx].Error = "not started before the overall time limit"
				return
			}
			defer func() { <-sem }()
			results[idx] = t.testOne(ctx, baseURL, apiKey, name)
		}(i, model)
	}
	wg.Wait()
	return results
}

// testOne 的返回值必须是具名的：延迟是在 defer 里写的，匿名返回值会在 defer 之前
// 就被拷走，结果里 latency_ms 永远是 0。
func (t *PlatformModelTester) testOne(ctx context.Context, baseURL, apiKey, model string) (result ModelTestResult) {
	result = ModelTestResult{Model: model}
	start := time.Now()
	defer func() { result.LatencyMs = time.Since(start).Milliseconds() }()

	endpoint := buildChatCompletionsEndpoint(baseURL)
	body, err := json.Marshal(map[string]any{
		"model":      model,
		"max_tokens": 1,
		"stream":     false,
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
	})
	if err != nil {
		result.Error = err.Error()
		return result
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		result.Error = err.Error()
		return result
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := t.httpClient.Do(req)
	if err != nil {
		result.Error = truncateErr(err.Error())
		result.TimedOut = isTimeoutErr(err)
		return result
	}
	defer func() { _ = resp.Body.Close() }()
	result.StatusCode = resp.StatusCode

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		result.Error = truncateErr(extractUpstreamError(raw, resp.StatusCode))
		return result
	}
	// 2xx 但响应体不含 choices，说明模型名不被上游接受（部分供应商这样返回）。
	if !bytes.Contains(raw, []byte(`"choices"`)) {
		result.Error = truncateErr(string(raw))
		return result
	}
	result.OK = true
	return result
}

// buildChatCompletionsEndpoint 把平台 base_url 归一成 chat/completions 端点。
// 兼容三种常见写法：以 /v1 结尾、已含 /chat/completions、裸域名。
func buildChatCompletionsEndpoint(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	if strings.HasSuffix(base, "/v1") {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

// extractUpstreamError 从上游错误响应里取一段可读的说明。
func extractUpstreamError(raw []byte, status int) string {
	var payload struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &payload); err == nil {
		if payload.Error.Message != "" {
			return payload.Error.Message
		}
		if payload.Message != "" {
			return payload.Message
		}
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return fmt.Sprintf("HTTP %d", status)
	}
	return text
}

func truncateErr(s string) string {
	s = strings.TrimSpace(s)
	const maxLen = 300
	if len(s) > maxLen {
		return s[:maxLen] + "…"
	}
	return s
}

// FetchUpstreamModelIDs 请求上游 /v1/models 并返回模型 ID 列表。
//
// 兼容两种响应形状：OpenAI 标准 {data:[{id}]}，以及部分供应商直接返回
// [{id}] 或 {models:[{id}]}。
func FetchUpstreamModelIDs(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	endpoint := base
	if !strings.HasSuffix(base, "/models") {
		if strings.HasSuffix(base, "/v1") {
			endpoint = base + "/models"
		} else {
			endpoint = base + "/v1/models"
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request upstream models: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("upstream returned HTTP %d: %s", resp.StatusCode, extractUpstreamError(raw, resp.StatusCode))
	}

	var openaiShape struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &openaiShape); err == nil && len(openaiShape.Data) > 0 {
		return dedupeModelIDs(collectModelIDs(openaiShape.Data, func(v struct {
			ID string `json:"id"`
		}) string {
			return v.ID
		})), nil
	}

	var altShape struct {
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &altShape); err == nil && len(altShape.Models) > 0 {
		out := make([]string, 0, len(altShape.Models))
		for _, m := range altShape.Models {
			if id := strings.TrimSpace(firstNonEmpty(m.ID, m.Name)); id != "" {
				out = append(out, id)
			}
		}
		return dedupeModelIDs(out), nil
	}

	var listShape []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &listShape); err == nil && len(listShape) > 0 {
		out := make([]string, 0, len(listShape))
		for _, m := range listShape {
			if id := strings.TrimSpace(firstNonEmpty(m.ID, m.Name)); id != "" {
				out = append(out, id)
			}
		}
		return dedupeModelIDs(out), nil
	}

	return nil, fmt.Errorf("unrecognized upstream models response")
}

func collectModelIDs[T any](items []T, get func(T) string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if id := strings.TrimSpace(get(item)); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func dedupeModelIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
