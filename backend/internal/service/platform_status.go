package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
)

// SettingKeyPlatformStatusSnapshot 是平台状态快照在 settings 表中的键。
// 值为 JSON 数组（[]PlatformStatusSnapshot），由后台定时写入。
const SettingKeyPlatformStatusSnapshot = "platform_status_snapshot"

const (
	PlatformStatusOperational = "operational"
	PlatformStatusDegraded    = "degraded"
	PlatformStatusDown        = "down"
	PlatformStatusUnknown     = "unknown"

	// platformStatusWindowSeconds 是状态判定用的滚动窗口（秒）。
	platformStatusWindowSeconds = 600
	// platformStatusPersistInterval 是快照落库间隔。
	platformStatusPersistInterval = 15 * time.Second
)

// PlatformStatusSnapshot 是某个平台的被动探测状态（基于用户请求的真实结果）。
type PlatformStatusSnapshot struct {
	Platform       string     `json:"platform"`
	Status         string     `json:"status"`
	Total          int64      `json:"total"`
	Success        int64      `json:"success"`
	Failure        int64      `json:"failure"`
	SuccessRate    float64    `json:"success_rate"`
	AvgLatencyMs   int64      `json:"avg_latency_ms"`
	LastStatusCode int        `json:"last_status_code,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	LastSuccessAt  *time.Time `json:"last_success_at,omitempty"`
	LastFailureAt  *time.Time `json:"last_failure_at,omitempty"`
	LastRequestAt  *time.Time `json:"last_request_at,omitempty"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type platformStatusBucket struct {
	Total        int64
	Success      int64
	Failure      int64
	LatencySum   int64
	LatencyCount int64
}

type platformStatusState struct {
	buckets        map[int64]*platformStatusBucket
	lastStatus     string
	lastStatusCode int
	lastError      string
	lastSuccessAt  *time.Time
	lastFailureAt  *time.Time
	lastRequestAt  *time.Time
	updatedAt      time.Time
}

// PlatformStatusTracker 汇总用户请求的被动探测结果并保存平台状态。
//
// 每次上游请求结束（成功/失败）都会调用 Record；数据只保留最近 10 分钟的
// 分钟级桶用于判定状态，并每 15 秒把快照写回 settings 表（重启后先展示上次快照）。
type PlatformStatusTracker struct {
	mu          sync.Mutex
	states      map[string]*platformStatusState
	settingRepo SettingRepository
	dirty       bool
	stopCh      chan struct{}
	started     bool
}

var (
	platformStatusTrackerMu sync.RWMutex
	platformStatusTracker   *PlatformStatusTracker
)

// InitPlatformStatusTracker 在启动阶段注入持久化仓库并加载上次快照。
func InitPlatformStatusTracker(settingRepo SettingRepository) *PlatformStatusTracker {
	t := &PlatformStatusTracker{
		states:      make(map[string]*platformStatusState),
		settingRepo: settingRepo,
		stopCh:      make(chan struct{}),
	}
	if settingRepo != nil {
		t.load(context.Background())
		t.startFlusher()
	}
	platformStatusTrackerMu.Lock()
	platformStatusTracker = t
	platformStatusTrackerMu.Unlock()
	return t
}

// currentPlatformStatusTracker 返回当前进程的跟踪器（未初始化时为 nil）。
func currentPlatformStatusTracker() *PlatformStatusTracker {
	platformStatusTrackerMu.RLock()
	defer platformStatusTrackerMu.RUnlock()
	return platformStatusTracker
}

// RecordPlatformStatus 记录一次用户请求的上游结果（被动探测）。
// 未初始化跟踪器时（单测等场景）为空操作。
func RecordPlatformStatus(platform string, success bool, latencyMs int64, statusCode int, errMsg string) {
	if t := currentPlatformStatusTracker(); t != nil {
		t.Record(platform, success, latencyMs, statusCode, errMsg)
	}
}

// SnapshotPlatformStatus 返回当前各平台状态快照（按平台 ID 排序）。
// 平台管理里配置但暂无流量的平台也会列出（状态 unknown）。
func SnapshotPlatformStatus() []PlatformStatusSnapshot {
	t := currentPlatformStatusTracker()
	var items []PlatformStatusSnapshot
	if t != nil {
		items = t.Snapshot()
	}
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		seen[it.Platform] = struct{}{}
	}
	if registry := currentCustomPlatformRegistry(); registry != nil {
		for _, p := range registry.ListAll() {
			if p == nil || p.ID == "" {
				continue
			}
			if _, ok := seen[p.ID]; ok {
				continue
			}
			items = append(items, PlatformStatusSnapshot{Platform: p.ID, Status: PlatformStatusUnknown})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Platform < items[j].Platform })
	return items
}

// Record 记录一次请求结果。
func (t *PlatformStatusTracker) Record(platform string, success bool, latencyMs int64, statusCode int, errMsg string) {
	if t == nil {
		return
	}
	platform = strings.TrimSpace(platform)
	if platform == "" {
		return
	}
	now := time.Now()
	minute := now.Unix() / 60

	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.states[platform]
	if st == nil {
		st = &platformStatusState{buckets: make(map[int64]*platformStatusBucket)}
		t.states[platform] = st
	}
	b := st.buckets[minute]
	if b == nil {
		b = &platformStatusBucket{}
		st.buckets[minute] = b
	}
	b.Total++
	if success {
		b.Success++
		if latencyMs > 0 {
			b.LatencySum += latencyMs
			b.LatencyCount++
		}
		successAt := now
		st.lastSuccessAt = &successAt
	} else {
		b.Failure++
		st.lastStatusCode = statusCode
		st.lastError = truncateForLog([]byte(errMsg), 300)
		failureAt := now
		st.lastFailureAt = &failureAt
	}
	requestAt := now
	st.lastRequestAt = &requestAt
	st.updatedAt = now
	t.pruneLocked(st, now)
	t.dirty = true
}

func (t *PlatformStatusTracker) pruneLocked(st *platformStatusState, now time.Time) {
	if st == nil {
		return
	}
	cutoff := now.Unix()/60 - platformStatusWindowSeconds/60
	for minute := range st.buckets {
		if minute < cutoff {
			delete(st.buckets, minute)
		}
	}
}

func (t *PlatformStatusTracker) snapshotLocked() []PlatformStatusSnapshot {
	out := make([]PlatformStatusSnapshot, 0, len(t.states))
	now := time.Now()
	for platform, st := range t.states {
		t.pruneLocked(st, now)
		var total, success, failure, latSum, latCnt int64
		for _, b := range st.buckets {
			total += b.Total
			success += b.Success
			failure += b.Failure
			latSum += b.LatencySum
			latCnt += b.LatencyCount
		}
		snap := PlatformStatusSnapshot{
			Platform:       platform,
			Total:          total,
			Success:        success,
			Failure:        failure,
			LastStatusCode: st.lastStatusCode,
			LastError:      st.lastError,
			LastSuccessAt:  st.lastSuccessAt,
			LastFailureAt:  st.lastFailureAt,
			LastRequestAt:  st.lastRequestAt,
			UpdatedAt:      st.updatedAt,
		}
		if latCnt > 0 {
			snap.AvgLatencyMs = latSum / latCnt
		}
		if total > 0 {
			snap.SuccessRate = float64(success) / float64(total)
		}
		switch {
		case total > 0:
			status := computePlatformStatus(success, failure)
			snap.Status = status
			st.lastStatus = status
		case st.lastStatus != "":
			// 窗口内没有流量：保留上次判定，避免页面在低峰期全部变成未知。
			snap.Status = st.lastStatus
		default:
			snap.Status = PlatformStatusUnknown
		}
		out = append(out, snap)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Platform < out[j].Platform })
	return out
}

// computePlatformStatus 按窗口内成功率判定平台状态。
func computePlatformStatus(success, failure int64) string {
	total := success + failure
	if total == 0 {
		return PlatformStatusUnknown
	}
	rate := float64(failure) / float64(total)
	switch {
	case rate <= 0.05:
		return PlatformStatusOperational
	case rate <= 0.5:
		return PlatformStatusDegraded
	default:
		return PlatformStatusDown
	}
}

// Snapshot 返回当前各平台状态快照。
func (t *PlatformStatusTracker) Snapshot() []PlatformStatusSnapshot {
	if t == nil {
		return []PlatformStatusSnapshot{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.snapshotLocked()
}

// load 从 settings 表读取上次快照，作为启动后、新流量到达前的初始状态。
func (t *PlatformStatusTracker) load(ctx context.Context) {
	if t == nil || t.settingRepo == nil {
		return
	}
	raw, err := t.settingRepo.GetValue(ctx, SettingKeyPlatformStatusSnapshot)
	if err != nil || strings.TrimSpace(raw) == "" {
		return
	}
	var snaps []PlatformStatusSnapshot
	if err := json.Unmarshal([]byte(raw), &snaps); err != nil {
		slog.Warn("platform_status_snapshot_decode_failed", "error", err)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, snap := range snaps {
		platform := strings.TrimSpace(snap.Platform)
		if platform == "" {
			continue
		}
		st := &platformStatusState{
			buckets:        make(map[int64]*platformStatusBucket),
			lastStatus:     snap.Status,
			lastStatusCode: snap.LastStatusCode,
			lastError:      snap.LastError,
			lastSuccessAt:  snap.LastSuccessAt,
			lastFailureAt:  snap.LastFailureAt,
			lastRequestAt:  snap.LastRequestAt,
			updatedAt:      snap.UpdatedAt,
		}
		t.states[platform] = st
	}
}

func (t *PlatformStatusTracker) startFlusher() {
	if t.started {
		return
	}
	t.started = true
	go func() {
		ticker := time.NewTicker(platformStatusPersistInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				t.flush(context.Background())
			case <-t.stopCh:
				return
			}
		}
	}()
}

func (t *PlatformStatusTracker) flush(ctx context.Context) {
	if t == nil || t.settingRepo == nil {
		return
	}
	t.mu.Lock()
	if !t.dirty {
		t.mu.Unlock()
		return
	}
	snaps := t.snapshotLocked()
	t.dirty = false
	t.mu.Unlock()

	raw, err := json.Marshal(snaps)
	if err != nil {
		return
	}
	flushCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := t.settingRepo.Set(flushCtx, SettingKeyPlatformStatusSnapshot, string(raw)); err != nil {
		slog.Warn("platform_status_persist_failed", "error", err)
		t.mu.Lock()
		t.dirty = true
		t.mu.Unlock()
	}
}
