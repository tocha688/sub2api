//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func newQuotaResetTestRegistry(t *testing.T, seconds int) {
	t.Helper()
	t.Cleanup(func() { InitCustomPlatforms(nil) })
	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Upsert(context.Background(), &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
		DefaultQuotaResetSeconds: seconds,
	}, true))
	InitCustomPlatforms(registry)
}

func TestPoolMode402UsesPlatformQuotaReset(t *testing.T) {
	newQuotaResetTestRegistry(t, 86400)

	scopeRepo := &tempUnschedScopeRepoStub{}
	svc := &RateLimitService{accountRepo: scopeRepo}
	account := &Account{
		ID: 901, Platform: "acme", Type: AccountTypeAPIKey,
		Credentials: map[string]any{"pool_mode": true},
	}

	shouldDisable := svc.HandleUpstreamError(context.Background(), account, http.StatusPaymentRequired, http.Header{},
		[]byte(`{"error":{"message":"You've used all your included credits. Top up to keep sending requests"}}`))

	require.True(t, shouldDisable)
	require.Zero(t, scopeRepo.errorCalls, "不应永久标记 error")
	require.Equal(t, 1, scopeRepo.tempCalls, "应临时停调到额度重置时间")
	require.Contains(t, scopeRepo.tempReasons[0], "Payment required (402)")
}

func TestPoolMode402PlatformStopMarksError(t *testing.T) {
	newQuotaResetTestRegistry(t, -1)

	scopeRepo := &tempUnschedScopeRepoStub{}
	svc := &RateLimitService{accountRepo: scopeRepo}
	account := &Account{
		ID: 902, Platform: "acme", Type: AccountTypeAPIKey,
		Credentials: map[string]any{"pool_mode": true},
	}

	shouldDisable := svc.HandleUpstreamError(context.Background(), account, http.StatusPaymentRequired, http.Header{},
		[]byte(`{"error":{"message":"insufficient quota"}}`))

	require.True(t, shouldDisable)
	require.Equal(t, 1, scopeRepo.errorCalls, "平台配置为停止时永久标记 error")
	require.Zero(t, scopeRepo.tempCalls)
}

func TestPoolMode402UnconfiguredKeepsSkip(t *testing.T) {
	newQuotaResetTestRegistry(t, 0)

	scopeRepo := &tempUnschedScopeRepoStub{}
	svc := &RateLimitService{accountRepo: scopeRepo}
	account := &Account{
		ID: 903, Platform: "acme", Type: AccountTypeAPIKey,
		Credentials: map[string]any{"pool_mode": true},
	}

	shouldDisable := svc.HandleUpstreamError(context.Background(), account, http.StatusPaymentRequired, http.Header{},
		[]byte(`{"error":{"message":"insufficient quota"}}`))

	require.False(t, shouldDisable)
	require.Zero(t, scopeRepo.errorCalls)
	require.Zero(t, scopeRepo.tempCalls)
}

func TestParseQuotaResetHint(t *testing.T) {
	cases := []struct {
		msg  string
		want time.Duration
		ok   bool
	}{
		{"Payment required (402): You've used today's Free usage. It resets in 16h 13m. Add a usage pack", 16*time.Hour + 13*time.Minute + time.Minute, true},
		{"resets in 5h", 5*time.Hour + time.Minute, true},
		{"Resets in 7d", 7 * 24 * time.Hour, true},
		{"resets in 30m 20s", 30*time.Minute + 20*time.Second + time.Minute, true},
		{"You've used all your included credits. Top up to keep sending requests", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseQuotaResetHint(tc.msg)
		require.Equal(t, tc.ok, ok, tc.msg)
		require.Equal(t, tc.want, got, tc.msg)
	}
}
