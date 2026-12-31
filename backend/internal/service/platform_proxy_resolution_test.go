//go:build unit

package service

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

// platformProxyStubRepo 是 ProxyRepository 的最小内存实现，覆盖平台级代理解析用到的读操作。
type platformProxyStubRepo struct {
	ProxyRepository
	mu      sync.Mutex
	proxies []Proxy
	nextID  int64
}

func (r *platformProxyStubRepo) GetByID(_ context.Context, id int64) (*Proxy, error) {
	for i := range r.proxies {
		if r.proxies[i].ID == id {
			p := r.proxies[i]
			return &p, nil
		}
	}
	return nil, ErrProxyNotFound
}

func (r *platformProxyStubRepo) ListActive(_ context.Context) ([]Proxy, error) {
	out := make([]Proxy, 0, len(r.proxies))
	for _, p := range r.proxies {
		if p.Status == StatusActive {
			out = append(out, p)
		}
	}
	return out, nil
}

func (r *platformProxyStubRepo) Create(_ context.Context, p *Proxy) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.nextID == 0 {
		r.nextID = 100
	}
	r.nextID++
	p.ID = r.nextID
	r.proxies = append(r.proxies, *p)
	return nil
}

func installTestCustomPlatform(t *testing.T, p *CustomPlatform) *platformProxyStubRepo {
	t.Helper()
	t.Cleanup(func() {
		InitCustomPlatforms(nil)
		InitPlatformProxyRotation(nil)
	})
	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Upsert(context.Background(), p, true))
	InitCustomPlatforms(registry)
	return &platformProxyStubRepo{proxies: []Proxy{
		{ID: 42, Name: "residential-a", Protocol: "http", Host: "gate.example", Port: 10000, Status: StatusActive},
		{ID: 43, Name: "residential-b", Protocol: "socks5", Host: "gate2.example", Port: 1080, Status: StatusActive},
	}}
}

func TestCustomPlatformDefaultProxyValidation(t *testing.T) {
	base := func() *CustomPlatform {
		return &CustomPlatform{ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b"}
	}

	t.Run("defaults to rotate and clears proxy id", func(t *testing.T) {
		id := int64(9)
		p := base()
		p.DefaultProxyID = &id
		require.NoError(t, p.Validate())
		require.Equal(t, PlatformDefaultProxyModeRotate, p.DefaultProxyMode)
		require.Nil(t, p.DefaultProxyID)
	})

	t.Run("specified requires a positive proxy id", func(t *testing.T) {
		p := base()
		p.DefaultProxyMode = PlatformDefaultProxyModeSpecified
		require.Error(t, p.Validate())

		zero := int64(0)
		p.DefaultProxyID = &zero
		require.Error(t, p.Validate())

		id := int64(42)
		p.DefaultProxyID = &id
		require.NoError(t, p.Validate())
		require.Equal(t, int64(42), *p.DefaultProxyID)
	})

	t.Run("pool clears proxy id", func(t *testing.T) {
		id := int64(42)
		p := base()
		p.DefaultProxyMode = " POOL "
		p.DefaultProxyID = &id
		require.NoError(t, p.Validate())
		require.Equal(t, PlatformDefaultProxyModePool, p.DefaultProxyMode)
		require.Nil(t, p.DefaultProxyID)
	})

	t.Run("rotate clears proxy id", func(t *testing.T) {
		id := int64(42)
		p := base()
		p.DefaultProxyMode = " ROTATE "
		p.DefaultProxyID = &id
		require.NoError(t, p.Validate())
		require.Equal(t, PlatformDefaultProxyModeRotate, p.DefaultProxyMode)
		require.Nil(t, p.DefaultProxyID)
	})

	t.Run("rejects unknown mode", func(t *testing.T) {
		p := base()
		p.DefaultProxyMode = "rotating"
		require.Error(t, p.Validate())
	})
}

func TestApplyPlatformProxyUsesPlatformConfigOnly(t *testing.T) {
	ctx := context.Background()

	t.Run("rotate cycles through the ip pool regardless of account binding", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeRotate,
		})
		InitPlatformProxyRotation(repo)

		account := &Account{ID: 1, Platform: "acme"}
		seen := make(map[int64]int)
		for range 6 {
			applyPlatformProxy(ctx, account)
			require.NotNil(t, account.Proxy)
			require.NotNil(t, account.ProxyID)
			require.Equal(t, account.Proxy.ID, *account.ProxyID)
			seen[account.Proxy.ID]++
		}
		require.Equal(t, map[int64]int{42: 3, 43: 3}, seen)
	})

	t.Run("pool also resolves per request", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModePool,
		})
		InitPlatformProxyRotation(repo)

		account := &Account{ID: 2, Platform: "acme"}
		applyPlatformProxy(ctx, account)
		require.NotNil(t, account.Proxy)
		require.Contains(t, []int64{42, 43}, account.Proxy.ID)
	})

	t.Run("specified overrides any account-level binding", func(t *testing.T) {
		id := int64(43)
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeSpecified, DefaultProxyID: &id,
		})
		InitPlatformProxyRotation(repo)

		accountBound := int64(42)
		account := &Account{ID: 3, Platform: "acme", ProxyID: &accountBound, Proxy: &Proxy{ID: 42}}
		applyPlatformProxy(ctx, account)
		require.NotNil(t, account.Proxy)
		require.Equal(t, int64(43), account.Proxy.ID)
		require.Equal(t, int64(43), *account.ProxyID)
	})

	t.Run("none clears account-level proxy residue and stays direct", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeNone,
		})
		InitPlatformProxyRotation(repo)

		bound := int64(42)
		account := &Account{ID: 4, Platform: "acme", ProxyID: &bound, Proxy: &Proxy{ID: 42}}
		applyPlatformProxy(ctx, account)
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

		account := &Account{ID: 5, Platform: "acme"}
		for range 4 {
			applyPlatformProxy(ctx, account)
			require.NotNil(t, account.Proxy)
			require.Contains(t, []int64{42, 43}, account.Proxy.ID)
		}
	})

	t.Run("empty pool leaves the account direct", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeRotate,
		})
		repo.proxies = nil
		InitPlatformProxyRotation(repo)

		account := &Account{ID: 6, Platform: "acme", ProxyID: nil}
		applyPlatformProxy(ctx, account)
		require.Nil(t, account.Proxy)
		require.Nil(t, account.ProxyID)
	})
}

func TestCreateAccountDoesNotBindAccountLevelProxy(t *testing.T) {
	t.Cleanup(func() { InitCustomPlatforms(nil); InitPlatformProxyRotation(nil) })
	registryRepo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(registryRepo)
	proxyID := int64(42)
	require.NoError(t, registry.Upsert(context.Background(), &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
		DefaultProxyMode: PlatformDefaultProxyModeSpecified, DefaultProxyID: &proxyID,
	}, true))
	InitCustomPlatforms(registry)

	accountRepo := &upstreamBillingProbeAccountRepo{}
	proxyRepo := &platformProxyStubRepo{proxies: []Proxy{
		{ID: 42, Name: "residential-a", Protocol: "http", Host: "gate.example", Port: 10000, Status: StatusActive},
	}}
	svc := &adminServiceImpl{accountRepo: accountRepo, proxyRepo: proxyRepo}

	created, err := svc.CreateAccount(context.Background(), &CreateAccountInput{
		Name:        "acme-1",
		Platform:    "acme",
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test"},
		Extra:       map[string]any{ConnectionReuseExtraKey: false},
	})
	require.NoError(t, err)
	require.Nil(t, created.ProxyID, "account no longer stores a proxy binding; the platform config resolves it per request")
	require.True(t, created.ConnectionReuseDisabled(), "connection_reuse=false survives account creation")
}

func TestAccountConnectionReuseDisabled(t *testing.T) {
	require.False(t, (*Account)(nil).ConnectionReuseDisabled())
	require.False(t, (&Account{}).ConnectionReuseDisabled())
	require.False(t, (&Account{Extra: map[string]any{ConnectionReuseExtraKey: true}}).ConnectionReuseDisabled())
	require.True(t, (&Account{Extra: map[string]any{ConnectionReuseExtraKey: false}}).ConnectionReuseDisabled())
}

type connectionPolicyUpstreamStub struct {
	called   bool
	disabled bool
	account  int64
}

func (u *connectionPolicyUpstreamStub) Do(*http.Request, string, int64, int) (*http.Response, error) {
	return nil, nil
}

func (u *connectionPolicyUpstreamStub) DoWithTLS(*http.Request, string, int64, int, *tlsfingerprint.Profile) (*http.Response, error) {
	return nil, nil
}

func (u *connectionPolicyUpstreamStub) SetAccountConnectionReuseDisabled(accountID int64, disabled bool) {
	u.called = true
	u.account = accountID
	u.disabled = disabled
}

func TestRegisterAccountConnectionPolicy(t *testing.T) {
	upstream := &connectionPolicyUpstreamStub{}
	registerAccountConnectionPolicy(upstream, &Account{ID: 7, Extra: map[string]any{ConnectionReuseExtraKey: false}})
	require.True(t, upstream.called)
	require.Equal(t, int64(7), upstream.account)
	require.True(t, upstream.disabled)

	upstream = &connectionPolicyUpstreamStub{}
	registerAccountConnectionPolicy(upstream, &Account{ID: 8})
	require.True(t, upstream.called)
	require.False(t, upstream.disabled)

	// 不支持该能力的 HTTPUpstream 实现（测试桩）直接跳过。
	registerAccountConnectionPolicy(&connectionPolicyNoopUpstream{}, &Account{ID: 9})
}

type connectionPolicyNoopUpstream struct{}

func (u *connectionPolicyNoopUpstream) Do(*http.Request, string, int64, int) (*http.Response, error) {
	return nil, nil
}

func (u *connectionPolicyNoopUpstream) DoWithTLS(*http.Request, string, int64, int, *tlsfingerprint.Profile) (*http.Response, error) {
	return nil, nil
}
