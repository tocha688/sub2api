package service

// Capy 平台管理「测试模型 / 拉取模型」的后端支持。
//
// Capy 上游没有 OpenAI 兼容的 /v1/models 与 /v1/chat/completions：账号存的是
// Clerk 会话凭据（client_jwt + session_id + org/device），模型调用必须走
// jam 流程。平台管理里直接拿 base_url + api_key 发 OpenAI 请求会全部 404，
// 因此这几个入口对 capy 平台改走账号凭据 + Capy transport。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// capyProxyURLForAccount 返回账号绑定的出口代理 URL；未绑定时为空串（直连）。
func capyProxyURLForAccount(account *Account) string {
	if account == nil || account.Proxy == nil {
		return ""
	}
	return account.Proxy.URL()
}

// capyPlatformModelItem 是 GET /app/models?orgId=… 返回数组里的条目子集。
type capyPlatformModelItem struct {
	ID      string `json:"id"`
	Pricing *struct {
		Input  float64 `json:"input"`
		Output float64 `json:"output"`
	} `json:"pricing"`
	Unavailable json.RawMessage `json:"unavailable"`
}

// CapyFetchModelIDs 用 Capy 账号凭据调 GET /app/models?orgId=…，返回零价模型
// （ads + particle）的 ID 列表。
//
// 上游返回全部 80 个模型，但免费账号没有 credits，付费模型调不通也不该拿去做
// 连通性测试；且 jam 测试每个模型要十几秒，只保零价模型才有实际意义。
func CapyFetchModelIDs(ctx context.Context, account *Account, repo AccountRepository) ([]string, error) {
	if account == nil {
		return nil, errors.New("capy: no account for fetching models")
	}
	orgID := capyCredential(account, capyCredOrgID, "orgId")
	if orgID == "" {
		return nil, errors.New("capy: account credentials missing org_id")
	}
	proxyURL := capyProxyURLForAccount(account)
	client, err := capyHTTPClient(proxyURL, capyAPITimeout)
	if err != nil {
		return nil, fmt.Errorf("capy: build api http client: %w", err)
	}
	state := capyStateFor(account.ID)
	status, body, err := state.authedCall(ctx, client, account, proxyURL, repo, http.MethodGet, "/app/models?orgId="+url.QueryEscape(orgID), nil)
	if err != nil {
		return nil, fmt.Errorf("capy: fetch models failed: %w", err)
	}
	if status < 200 || status >= 300 {
		return nil, capyParseAPIError(status, body)
	}
	var items []capyPlatformModelItem
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, fmt.Errorf("capy: parse models response: %w", err)
	}
	models := make([]string, 0, 8)
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		if item.Pricing == nil || item.Pricing.Input != 0 || item.Pricing.Output != 0 {
			continue
		}
		if raw := strings.TrimSpace(string(item.Unavailable)); raw != "" && raw != "null" && raw != "false" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		models = append(models, id)
	}
	return models, nil
}

// capyTestModelOne 通过 Capy transport 跑一次极简 chat 请求，判断模型是否可用。
// 只看 HTTP 状态与是否返回 choices，与 PlatformModelTester 的判定口径一致。
func capyTestModelOne(ctx context.Context, account *Account, repo AccountRepository, model string) (result ModelTestResult) {
	result = ModelTestResult{Model: model}
	start := time.Now()
	defer func() { result.LatencyMs = time.Since(start).Milliseconds() }()

	if account == nil {
		result.Error = "capy: no account available"
		return result
	}
	body, err := json.Marshal(map[string]any{
		"model":      model,
		"stream":     false,
		"max_tokens": 1,
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
	})
	if err != nil {
		result.Error = err.Error()
		return result
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://capy.local/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		result.Error = err.Error()
		return result
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := forwardCapyOpenAIRequest(ctx, req, capyProxyURLForAccount(account), account, repo)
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
	if !bytes.Contains(raw, []byte(`"choices"`)) {
		result.Error = truncateErr(string(raw))
		return result
	}
	result.OK = true
	return result
}

// capyAccountForIndex 按模型下标轮转分配测试账号：一个账号同一时刻只能跑一个
// jam（串行闸门），分配多个账号才能让模型测试并发起来。
func capyAccountForIndex(accounts []*Account, index int) *Account {
	if len(accounts) == 0 {
		return nil
	}
	return accounts[index%len(accounts)]
}

// capyTestModelWithRetry 先测一次；失败且非超时时换下一个账号再测一次。
// 住宅代理每次新建连接的出口 IP 不同，ads 模型偶尔会因出口地区抖动被上游
// 地区门拒绝（"available only in United States, ..."）；换账号重试一次即可。
func capyTestModelWithRetry(ctx context.Context, accounts []*Account, repo AccountRepository, model string, accountIndex int) ModelTestResult {
	result := capyTestModelOne(ctx, capyAccountForIndex(accounts, accountIndex), repo, model)
	if result.OK || result.TimedOut || len(accounts) < 2 || ctx.Err() != nil {
		return result
	}
	return capyTestModelOne(ctx, capyAccountForIndex(accounts, accountIndex+1), repo, model)
}

// CapyTestModels 同步测试一组 Capy 模型（平台管理「测试」按钮）。
// overallTimeout>0 时整批到点仍未完成的结果记为超时（前端请求超时前必须返回）。
func CapyTestModels(ctx context.Context, accounts []*Account, repo AccountRepository, models []string, overallTimeout time.Duration) []ModelTestResult {
	results := make([]ModelTestResult, len(models))
	if len(models) == 0 {
		return results
	}
	if len(accounts) == 0 {
		for i := range results {
			results[i] = ModelTestResult{Model: models[i], Error: "no usable capy account found for this platform"}
		}
		return results
	}
	if overallTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, overallTimeout)
		defer cancel()
	}
	var wg sync.WaitGroup
	for i, model := range models {
		wg.Add(1)
		go func(idx int, name string) {
			defer wg.Done()
			results[idx] = capyTestModelWithRetry(ctx, accounts, repo, name, idx)
		}(i, model)
	}
	wg.Wait()
	return results
}

// RunCapyModelTestJob 在后台测试一组 Capy 模型并逐条写入任务进度
// （平台管理「测试全部模型」按钮）。
func RunCapyModelTestJob(jobs *PlatformModelTestJobs, jobID string, accounts []*Account, repo AccountRepository, models []string) {
	ctx := context.Background()
	var wg sync.WaitGroup
	for i, model := range models {
		wg.Add(1)
		go func(idx int, name string) {
			defer wg.Done()
			jobs.Record(jobID, capyTestModelWithRetry(ctx, accounts, repo, name, idx))
		}(i, model)
	}
	wg.Wait()
	jobs.Finish(jobID, "")
}
