//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPlatformStatusTrackerStatuses(t *testing.T) {
	t.Cleanup(func() { InitPlatformStatusTracker(nil) })
	tracker := InitPlatformStatusTracker(nil)

	// 成功 10 次、失败 0 次 → operational
	for i := 0; i < 10; i++ {
		tracker.Record("nvidia", true, 100, 0, "")
	}
	snaps := tracker.Snapshot()
	require.Len(t, snaps, 1)
	require.Equal(t, "nvidia", snaps[0].Platform)
	require.Equal(t, PlatformStatusOperational, snaps[0].Status)
	require.Equal(t, int64(10), snaps[0].Total)
	require.Equal(t, int64(100), snaps[0].AvgLatencyMs)
	require.InDelta(t, 1.0, snaps[0].SuccessRate, 0.0001)

	// 失败占比升高 → degraded → down
	tracker.Record("nvidia", false, 0, 429, "rate limited")
	snaps = tracker.Snapshot()
	require.Equal(t, PlatformStatusDegraded, snaps[0].Status, "1/11 失败 ≈ 9% → 部分异常")
	require.Equal(t, 429, snaps[0].LastStatusCode)
	require.Contains(t, snaps[0].LastError, "rate limited")

	for i := 0; i < 20; i++ {
		tracker.Record("nvidia", false, 0, 502, "bad gateway")
	}
	snaps = tracker.Snapshot()
	require.Equal(t, PlatformStatusDown, snaps[0].Status, "失败占多数 → 异常")
	require.Equal(t, int64(31), snaps[0].Total)
	require.Equal(t, int64(21), snaps[0].Failure)
}

func TestPlatformStatusTrackerPersistsSnapshot(t *testing.T) {
	t.Cleanup(func() { InitPlatformStatusTracker(nil) })
	repo := newMemSettingRepo()
	tracker := InitPlatformStatusTracker(repo)

	tracker.Record("openrouter", true, 50, 0, "")
	tracker.Record("openrouter", false, 0, 503, "upstream down")
	tracker.flush(context.Background())

	raw, err := repo.GetValue(context.Background(), SettingKeyPlatformStatusSnapshot)
	require.NoError(t, err)
	require.Contains(t, raw, "openrouter")

	// 重启：新 tracker 从 settings 快照恢复上次状态。
	restored := InitPlatformStatusTracker(repo)
	snaps := restored.Snapshot()
	require.Len(t, snaps, 1)
	require.Equal(t, "openrouter", snaps[0].Platform)
	require.Equal(t, PlatformStatusDegraded, snaps[0].Status)
	require.Equal(t, 503, snaps[0].LastStatusCode)
	require.NotNil(t, snaps[0].LastRequestAt)
}

func TestPlatformStatusTrackerPrunesOldBuckets(t *testing.T) {
	t.Cleanup(func() { InitPlatformStatusTracker(nil) })
	tracker := InitPlatformStatusTracker(nil)

	now := time.Now()
	old := now.Add(-2 * platformStatusWindowSeconds * time.Second)
	tracker.mu.Lock()
	tracker.states["amd"] = &platformStatusState{
		buckets: map[int64]*platformStatusBucket{
			old.Unix() / 60: {Total: 5, Failure: 5},
		},
	}
	tracker.mu.Unlock()

	snaps := tracker.Snapshot()
	require.Len(t, snaps, 1)
	require.Equal(t, int64(0), snaps[0].Total, "窗口外的桶应被清理")
	require.Equal(t, PlatformStatusUnknown, snaps[0].Status)
}

func TestPlatformStatusTrackerSamplesAndUsage(t *testing.T) {
	t.Cleanup(func() { InitPlatformStatusTracker(nil) })
	tracker := InitPlatformStatusTracker(nil)

	tracker.Record("nvidia", true, 100, 0, "")
	tracker.RecordUsage("nvidia", 1000, 200, 600, 2000)
	tracker.Record("nvidia", false, 0, 429, "rate limited")

	snaps := tracker.Snapshot()
	require.Len(t, snaps[0].Samples, 2)
	okSample := snaps[0].Samples[0]
	require.True(t, okSample.OK)
	require.Equal(t, 1000, okSample.InputTokens)
	require.Equal(t, 200, okSample.OutputTokens)
	require.Equal(t, 600, okSample.CacheReadTokens)
	require.InDelta(t, 100.0, okSample.TokensPerSec, 0.01, "200 tokens / 2s")
	require.InDelta(t, 0.6, snaps[0].CacheHitRate, 0.001)
	require.InDelta(t, 100.0, snaps[0].TokensPerSec, 0.01)

	failed := snaps[0].Samples[1]
	require.False(t, failed.OK)
	require.Equal(t, 429, failed.StatusCode)
	require.Equal(t, "rate limited", failed.Error)

	// 只保留最近 100 条样本。
	for i := 0; i < 120; i++ {
		tracker.Record("nvidia", true, 10, 0, "")
	}
	snaps = tracker.Snapshot()
	require.Len(t, snaps[0].Samples, platformStatusRecentSamples)
}
