package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"
)

// PlatformModelTestJob 是一次后台模型连通性测试的状态。
//
// 为什么要后台任务：一个免费上游动辄上百个模型，逐个发最小请求要几分钟，
// 而站点反代有 60 秒上限。同步接口必然 504，所以测试改为「提交任务 + 轮询」。
type PlatformModelTestJob struct {
	ID     string
	Status string // running | done | failed

	Total    int
	Done     int
	Passed   int
	TimedOut int
	Failed   int

	Results []ModelTestResult
	Error   string

	StartedAt time.Time
	EndedAt   *time.Time
}

// PlatformModelTestJobs 保存进行中与刚结束的任务。
//
// 只放内存：这是一次性的诊断动作，重启后重跑即可，不值得落库。
// 保留最近 maxJobs 个，避免长期运行后无限增长。
type PlatformModelTestJobs struct {
	mu      sync.RWMutex
	jobs    map[string]*PlatformModelTestJob
	order   []string
	maxJobs int
	// finishedRetention 是任务结束后继续保留结果的时间（前端轮询拿到即可）。
	finishedRetention time.Duration
}

// NewPlatformModelTestJobs 创建任务表。
func NewPlatformModelTestJobs() *PlatformModelTestJobs {
	return &PlatformModelTestJobs{
		jobs:              make(map[string]*PlatformModelTestJob),
		maxJobs:           20,
		finishedRetention: 30 * time.Minute,
	}
}

func newModelTestJobID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(buf)
}

// Start 注册一个新任务并返回快照。
func (s *PlatformModelTestJobs) Start(total int) *PlatformModelTestJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()

	job := &PlatformModelTestJob{
		ID:        newModelTestJobID(),
		Status:    "running",
		Total:     total,
		Results:   make([]ModelTestResult, 0, total),
		StartedAt: time.Now(),
	}
	s.jobs[job.ID] = job
	s.order = append(s.order, job.ID)
	return cloneModelTestJob(job)
}

// Get 返回任务快照；不存在返回 nil。
func (s *PlatformModelTestJobs) Get(id string) *PlatformModelTestJob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	job, ok := s.jobs[id]
	if !ok {
		return nil
	}
	return cloneModelTestJob(job)
}

// Record 记录一个模型的结果并推进进度。
func (s *PlatformModelTestJobs) Record(id string, result ModelTestResult) {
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

// Finish 结束任务。errMsg 非空表示整批失败（例如拿不到 key）。
func (s *PlatformModelTestJobs) Finish(id, errMsg string) {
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
	// 结果按模型名排序，前端展示稳定（完成顺序取决于并发）。
	sort.Slice(job.Results, func(i, j int) bool { return job.Results[i].Model < job.Results[j].Model })
}

// pruneLocked 丢弃过期与超量的旧任务。
func (s *PlatformModelTestJobs) pruneLocked() {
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

func cloneModelTestJob(job *PlatformModelTestJob) *PlatformModelTestJob {
	out := *job
	out.Results = append([]ModelTestResult(nil), job.Results...)
	return &out
}

// RunModelTestJob 在后台跑完整批测试，进度写入 jobs。
//
// 与同步 TestModels 的区别：不设整批时限（用户就是在等一个完整答案），
// 只保留单模型时限；每个模型完成即记录，前端能实时看到进度。
func RunModelTestJob(jobs *PlatformModelTestJobs, jobID, baseURL, apiKey string, models []string) {
	tester := NewPlatformModelTester()
	tester.overallTimeout = 0 // 后台任务不受反代时限约束
	ctx := context.Background()

	sem := make(chan struct{}, tester.maxConcurrency)
	var wg sync.WaitGroup
	for _, model := range models {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			jobs.Record(jobID, tester.testOne(ctx, baseURL, apiKey, name))
		}(model)
	}
	wg.Wait()
	jobs.Finish(jobID, "")
}
