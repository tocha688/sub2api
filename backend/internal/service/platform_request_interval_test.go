//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPlatformMinRequestInterval(t *testing.T) {
	t.Cleanup(func() { InitCustomPlatforms(nil) })
	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Upsert(context.Background(), &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
		DefaultMinRequestIntervalSeconds: 2,
	}, true))
	InitCustomPlatforms(registry)

	require.Equal(t, 2*time.Second, platformMinRequestInterval("acme"))
	require.Zero(t, platformMinRequestInterval("unknown"))
}

func TestWaitForAccountRequestInterval(t *testing.T) {
	t.Cleanup(func() { InitCustomPlatforms(nil) })
	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Upsert(context.Background(), &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
		DefaultMinRequestIntervalSeconds: 1,
	}, true))
	InitCustomPlatforms(registry)

	svc := &OpenAIGatewayService{}
	account := &Account{ID: 990001, Platform: "acme"}

	start := time.Now()
	svc.waitForAccountRequestInterval(context.Background(), account)
	require.Less(t, time.Since(start), 200*time.Millisecond, "首次请求不等待")

	svc.waitForAccountRequestInterval(context.Background(), account)
	require.GreaterOrEqual(t, time.Since(start), 900*time.Millisecond, "同一账号第二次请求需等待最小间隔")
}
