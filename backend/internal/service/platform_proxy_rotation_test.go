//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestApplyPlatformProxyRotation(t *testing.T) {
	ctx := context.Background()

	t.Run("rotate cycles through the ip pool in order", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeRotate,
		})
		InitPlatformProxyRotation(repo)
		t.Cleanup(func() { InitPlatformProxyRotation(nil) })

		account := &Account{ID: 1, Platform: "acme"}
		seen := make(map[int64]int)
		for range 6 {
			applyPlatformProxyRotation(ctx, account)
			require.NotNil(t, account.Proxy)
			require.NotNil(t, account.ProxyID)
			require.Equal(t, account.Proxy.ID, *account.ProxyID)
			seen[account.Proxy.ID]++
		}
		require.Equal(t, map[int64]int{42: 3, 43: 3}, seen)
	})

	t.Run("platform without rotate keeps its own proxy", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModePool,
		})
		InitPlatformProxyRotation(repo)
		t.Cleanup(func() { InitPlatformProxyRotation(nil) })

		account := &Account{ID: 2, Platform: "acme"}
		applyPlatformProxyRotation(ctx, account)
		require.Nil(t, account.Proxy)
		require.Nil(t, account.ProxyID)
	})

	t.Run("disabled and expired proxies are skipped", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeRotate,
		})
		expired := time.Now().Add(-time.Hour)
		repo.proxies = append(repo.proxies,
			Proxy{ID: 44, Name: "disabled", Status: StatusDisabled},
			Proxy{ID: 45, Name: "expired", Status: StatusActive, ExpiresAt: &expired},
		)
		InitPlatformProxyRotation(repo)
		t.Cleanup(func() { InitPlatformProxyRotation(nil) })

		account := &Account{ID: 3, Platform: "acme"}
		for range 4 {
			applyPlatformProxyRotation(ctx, account)
			require.NotNil(t, account.Proxy)
			require.Contains(t, []int64{42, 43}, account.Proxy.ID)
		}
	})

	t.Run("empty pool leaves the account binding untouched", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeRotate,
		})
		repo.proxies = nil
		InitPlatformProxyRotation(repo)
		t.Cleanup(func() { InitPlatformProxyRotation(nil) })

		account := &Account{ID: 4, Platform: "acme", ProxyID: nil}
		applyPlatformProxyRotation(ctx, account)
		require.Nil(t, account.Proxy)
		require.Nil(t, account.ProxyID)
	})
}
