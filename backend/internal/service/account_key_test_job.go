package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strings"
	"sync"
	"time"
)

// AccountKeyTestResult 是单个 API Key 账号的连通性测试结果。
type AccountKeyTestResult struct {
	AccountID  int64  `json:"account_id"`
	Name       string `json:"name"`
	Platform   string `json:"platform"`
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMs  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
	TimedOut   bool   `json:"timed_out,omitempty"`
}

// AccountKeyTestJob 是一次后台「测试全部 Key」任务的状态。
//
// 与平台模型测试一样采用「提交任务 + 轮询」：账号数量可能很多（几百个），
// 逐个发最小请求要几十秒到几分钟，同步接口会撞上反向代理的超时上限。
type AccountKeyTestJob struct {
	ID     string
	Status string // running | done | failed

	Total    int
	Done     int
	Passed   int
	Failed   int
	TimedOut int

	Results []AccountKeyTestResult
	Error   string

	StartedAt time.Time
	EndedAt   *time.Time
}

// AccountKeyTestJobs 保存进行中与刚结束的批量 Key 测试任务（仅内存）。
type AccountKeyTestJobs struct {
	mu      sync.RWMutex
	jobs    map[string]*AccountKeyTestJob
	order   []string
	maxJobs int
	// finishedRetention 是任务结束后继续保留结果的时间（前端轮询拿到即可）。
	finishedRetention time.Duration
}

// NewAccountKeyTestJobs 创建任务表。
func NewAccountKeyTestJobs() *AccountKeyTestJobs {
	return &AccountKeyTestJobs{
		jobs:              make(map[string]*AccountKeyTestJob),
		maxJobs:           20,
		finishedRetention: 30 * time.Minute,
	}
}

func newAccountKeyTestJobID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(buf)
}

// Start 注册一个新任务并返回快照。
func (s *AccountKeyTestJobs) Start(total int) *AccountKeyTestJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()

	job := &AccountKeyTestJob{
		ID:        newAccountKeyTestJobID(),
		Status:    "running",
		Total:     total,
		Results:   make([]AccountKeyTestResult, 0, total),
		StartedAt: time.Now(),
	}
	s.jobs[job.ID] = job
	s.order = append(s.order, job.ID)
	return cloneAccountKeyTestJob(job)
}

// Get 返回任务快照；不存在返回 nil。
func (s *AccountKeyTestJobs) Get(id string) *AccountKeyTestJob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	job, ok := s.jobs[id]
	if !ok {
		return nil
	}
	return cloneAccountKeyTestJob(job)
}

// Record 记录一个账号的结果并推进进度。
func (s *AccountKeyTestJobs) Record(id string, result AccountKeyTestResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return
	}
	job.Results = append(job.Results, result)
	job.Done++
	switch {
	case result.OK:
		job.Passed++
	case result.TimedOut:
		job.TimedOut++
	default:
		job.Failed++
	}
}

// Finish 结束任务。errMsg 非空表示整批失败。
func (s *AccountKeyTestJobs) Finish(id, errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return
	}
	now := time.Now()
	job.EndedAt = &now
	if errMsg != "" {
		job.Status = "failed"
		job.Error = errMsg
		return
	}
	job.Status = "done"
	// 结果按账号 ID 排序，前端展示稳定（完成顺序取决于并发）。
	sort.Slice(job.Results, func(i, j int) bool { return job.Results[i].AccountID < job.Results[j].AccountID })
}

// pruneLocked 丢弃过期与超量的旧任务。
func (s *AccountKeyTestJobs) pruneLocked() {
	now := time.Now()
	kept := s.order[:0]
	for _, id := range s.order {
		job, ok := s.jobs[id]
		if !ok {
			continue
		}
		expired := job.EndedAt != nil && now.Sub(*job.EndedAt) > s.finishedRetention
		if expired {
			delete(s.jobs, id)
			continue
		}
		kept = append(kept, id)
	}
	s.order = kept
	for len(s.order) > s.maxJobs {
		delete(s.jobs, s.order[0])
		s.order = s.order[1:]
	}
}

func cloneAccountKeyTestJob(job *AccountKeyTestJob) *AccountKeyTestJob {
	out := *job
	out.Results = append([]AccountKeyTestResult(nil), job.Results...)
	return &out
}

// accountKeyTestModel 返回该账号用于连通性测试的上游模型名。
//
// 优先用平台配置的模型清单（上游名），其次平台默认测试模型，最后回退供应商 profile。
func accountKeyTestModel(account *Account) string {
	if account == nil {
		return ""
	}
	if registry := currentCustomPlatformRegistry(); registry != nil {
		if p, ok := registry.Lookup(account.Platform); ok && p != nil {
			if ids := p.DefaultModelIDs(); len(ids) > 0 {
				return ids[0]
			}
			if m := strings.TrimSpace(p.EffectiveDefaultTestModel()); m != "" {
				return m
			}
		}
	}
	if profile := LookupProviderProfile(account.Platform); profile != nil {
		return strings.TrimSpace(profile.DefaultTestModel)
	}
	return ""
}

// testOneAccountKey 用最小 chat completions 请求测试一把 Key 是否可用。
func testOneAccountKey(ctx context.Context, tester *PlatformModelTester, account *Account) (result AccountKeyTestResult) {
	result = AccountKeyTestResult{AccountID: account.ID, Name: account.Name, Platform: account.Platform}
	apiKey := strings.TrimSpace(account.GetCredential("api_key"))
	if apiKey == "" {
		result.Error = "missing api_key"
		return result
	}
	baseURL := strings.TrimSpace(account.GetOpenAIBaseURL())
	if baseURL == "" {
		result.Error = "missing base_url"
		return result
	}
	model := accountKeyTestModel(account)
	if model == "" {
		result.Error = "no test model configured for platform"
		return result
	}
	r := tester.testOne(ctx, baseURL, apiKey, model)
	result.OK = r.OK
	result.StatusCode = r.StatusCode
	result.LatencyMs = r.LatencyMs
	result.Error = r.Error
	result.TimedOut = r.TimedOut
	return result
}

// RunAccountKeyTestJob 在后台并发测试一批 API Key 账号，进度写入 jobs。
func RunAccountKeyTestJob(jobs *AccountKeyTestJobs, jobID string, accounts []Account) {
	tester := NewPlatformModelTester()
	tester.overallTimeout = 0 // 后台任务不受反代时限约束
	tester.maxConcurrency = 16
	ctx := context.Background()

	sem := make(chan struct{}, tester.maxConcurrency)
	var wg sync.WaitGroup
	for i := range accounts {
		acc := accounts[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			jobs.Record(jobID, testOneAccountKey(ctx, tester, &acc))
		}()
	}
	wg.Wait()
	jobs.Finish(jobID, "")
}
