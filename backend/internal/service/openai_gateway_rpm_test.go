package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type openAIRPMTestCache struct {
	counts map[int64]int
	inc    []int64
}

func (c *openAIRPMTestCache) IncrementRPM(_ context.Context, accountID int64) (int, error) {
	c.inc = append(c.inc, accountID)
	if c.counts == nil {
		c.counts = map[int64]int{}
	}
	c.counts[accountID]++
	return c.counts[accountID], nil
}

func (c *openAIRPMTestCache) GetRPM(_ context.Context, accountID int64) (int, error) {
	return c.counts[accountID], nil
}

func (c *openAIRPMTestCache) GetRPMBatch(_ context.Context, accountIDs []int64) (map[int64]int, error) {
	out := make(map[int64]int, len(accountIDs))
	for _, id := range accountIDs {
		out[id] = c.counts[id]
	}
	return out, nil
}

func openAITestRPMAccount(id int64, baseRPM int) *Account {
	acc := &Account{ID: id, Platform: PlatformOpenAI, Extra: map[string]any{}}
	if baseRPM > 0 {
		acc.Extra["base_rpm"] = baseRPM
	}
	return acc
}

func TestIsOpenAIAccountSchedulableForRPM(t *testing.T) {
	cache := &openAIRPMTestCache{counts: map[int64]int{7: 0}}
	svc := &OpenAIGatewayService{rpmCache: cache}
	ctx := context.Background()

	// 未配置 base_rpm：不限流
	require.True(t, svc.isOpenAIAccountSchedulableForRPM(ctx, openAITestRPMAccount(1, 0), false))

	acc := openAITestRPMAccount(7, 5)
	cache.counts[7] = 0
	require.True(t, svc.isOpenAIAccountSchedulableForRPM(ctx, acc, false))
	cache.counts[7] = 4
	require.True(t, svc.isOpenAIAccountSchedulableForRPM(ctx, acc, false))
	// count == base：黄区，仅粘性会话可命中
	cache.counts[7] = 5
	require.False(t, svc.isOpenAIAccountSchedulableForRPM(ctx, acc, false))
	require.True(t, svc.isOpenAIAccountSchedulableForRPM(ctx, acc, true))
	// 红区：base + buffer 及以上全部拒绝
	buffer := acc.GetRPMStickyBuffer()
	cache.counts[7] = 5 + buffer
	require.False(t, svc.isOpenAIAccountSchedulableForRPM(ctx, acc, true))
	require.False(t, svc.isOpenAIAccountSchedulableForRPM(ctx, acc, false))
}

func TestOpenAIGatewayRPMPrefetchAndIncrement(t *testing.T) {
	cache := &openAIRPMTestCache{counts: map[int64]int{11: 2}}
	svc := &OpenAIGatewayService{rpmCache: cache}
	ctx := context.Background()
	acc := openAITestRPMAccount(11, 3)

	prefetched := svc.withOpenAIRPMPrefetch(ctx, []Account{*acc})
	require.True(t, svc.isOpenAIAccountSchedulableForRPM(prefetched, acc, false)) // 预取计数 2 < 3

	cache.counts[11] = 99
	require.True(t, svc.isOpenAIAccountSchedulableForRPM(prefetched, acc, false)) // 仍使用预取计数 2
	require.False(t, svc.isOpenAIAccountSchedulableForRPM(ctx, acc, true))        // 实时计数 99 → 红区

	// Increment 仅对 base_rpm > 0 的账号生效
	require.NoError(t, svc.IncrementOpenAIAccountRPM(ctx, openAITestRPMAccount(12, 0)))
	require.Empty(t, cache.inc)
	require.NoError(t, svc.IncrementOpenAIAccountRPM(ctx, acc))
	require.Equal(t, []int64{11}, cache.inc)
}

func TestOpenAIGatewayService_RPMGateSkipsExhaustedAccount(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()

	ctx := context.Background()
	groupID := int64(10108)
	accounts := []Account{
		{
			ID:          36101,
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 1,
			Priority:    0,
			Extra:       map[string]any{"base_rpm": 2},
		},
		{
			ID:          36102,
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 1,
			Priority:    1,
			Extra:       map[string]any{"base_rpm": 2},
		},
	}
	svc := &OpenAIGatewayService{
		accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts},
		cache:       &schedulerTestGatewayCache{},
		cfg:         &config.Config{},
		rpmCache:    &openAIRPMTestCache{counts: map[int64]int{36101: 2}},
	}

	// 36101 优先级更高但已达到 base_rpm（黄区、非粘性）→ 跳过，选中 36102
	acc, err := svc.SelectAccountForModelWithExclusions(ctx, &groupID, "", "gpt-5.1", nil)
	require.NoError(t, err)
	require.NotNil(t, acc)
	require.Equal(t, int64(36102), acc.ID)
}
