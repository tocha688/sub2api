//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func newPoolModeInvalidKeyAccount(accountType string) *Account {
	return &Account{
		ID:          9001,
		Platform:    "nvidia",
		Type:        accountType,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":   "nvapi-test",
			"pool_mode": true,
		},
	}
}

func TestHandleUpstreamError_PoolModeInvalidKey(t *testing.T) {
	t.Run("401 标记 API Key 账号错误", func(t *testing.T) {
		repo := &tempUnschedScopeRepoStub{}
		svc := &RateLimitService{accountRepo: repo}
		account := newPoolModeInvalidKeyAccount(AccountTypeAPIKey)

		shouldDisable := svc.HandleUpstreamError(context.Background(), account, http.StatusUnauthorized,
			http.Header{}, []byte(`{"error":{"message":"Invalid API key"}}`), "nvidia/nemotron-3-nano-omni-30b-a3b-reasoning")

		require.True(t, shouldDisable)
		require.Equal(t, 1, repo.errorCalls, "池模式下 401 也必须把无效 Key 标记为错误")
	})

	t.Run("429 仍然跳过不标记", func(t *testing.T) {
		repo := &tempUnschedScopeRepoStub{}
		svc := &RateLimitService{accountRepo: repo}
		account := newPoolModeInvalidKeyAccount(AccountTypeAPIKey)

		shouldDisable := svc.HandleUpstreamError(context.Background(), account, http.StatusTooManyRequests,
			http.Header{}, []byte(`{"error":{"message":"rate limit"}}`), "nvidia/nemotron-3-nano-omni-30b-a3b-reasoning")

		require.False(t, shouldDisable)
		require.Zero(t, repo.errorCalls)
	})

	t.Run("403 仍然跳过不标记", func(t *testing.T) {
		repo := &tempUnschedScopeRepoStub{}
		svc := &RateLimitService{accountRepo: repo}
		account := newPoolModeInvalidKeyAccount(AccountTypeAPIKey)

		shouldDisable := svc.HandleUpstreamError(context.Background(), account, http.StatusForbidden,
			http.Header{}, []byte(`{"error":{"message":"forbidden"}}`), "nvidia/nemotron-3-nano-omni-30b-a3b-reasoning")

		require.False(t, shouldDisable)
		require.Zero(t, repo.errorCalls)
	})
}
