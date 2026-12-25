//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAccountKeyTestJobsLifecycle(t *testing.T) {
	jobs := NewAccountKeyTestJobs()
	job := jobs.Start(2)
	require.Equal(t, "running", job.Status)
	require.Equal(t, 2, job.Total)

	jobs.Record(job.ID, AccountKeyTestResult{AccountID: 20, Name: "b", OK: false, Error: "401"})
	jobs.Record(job.ID, AccountKeyTestResult{AccountID: 10, Name: "a", OK: true})
	jobs.Finish(job.ID, "")

	got := jobs.Get(job.ID)
	require.NotNil(t, got)
	require.Equal(t, "done", got.Status)
	require.Equal(t, 2, got.Done)
	require.Equal(t, 1, got.Passed)
	require.Equal(t, 1, got.Failed)
	require.Equal(t, int64(10), got.Results[0].AccountID, "结果按账号 ID 排序")
	require.Equal(t, int64(20), got.Results[1].AccountID)
	require.Nil(t, jobs.Get("missing"))
}

func TestAccountKeyTestModel(t *testing.T) {
	t.Cleanup(func() { InitCustomPlatforms(nil) })
	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Upsert(context.Background(), &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
		Models: []string{"DeepSeek-V4.1-Flash", "Qwen4-35B-A3B"},
	}, true))
	InitCustomPlatforms(registry)

	account := &Account{Platform: "acme"}
	require.Equal(t, "DeepSeek-V4.1-Flash", accountKeyTestModel(account), "优先用平台模型清单的上游名")

	require.NoError(t, registry.Upsert(context.Background(), &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
		ModelMapping: map[string]string{"alias": "upstream-model"},
	}, false))
	require.Equal(t, "upstream-model", accountKeyTestModel(account), "只有映射时用映射目标")
}
