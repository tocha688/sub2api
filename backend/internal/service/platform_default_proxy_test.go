//go:build unit

package service

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

// platformProxyStubRepo 是 ProxyRepository 的最小内存实现，覆盖默认代理解析用到的读写。
type platformProxyStubRepo struct {
	ProxyRepository
	mu         sync.Mutex
	proxies    []Proxy
	nextID     int64
	selectedID int64
	selectMode string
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

func (r *platformProxyStubRepo) SelectAccountProxy(_ context.Context, mode string) (int64, error) {
	r.selectMode = mode
	return r.selectedID, nil
}

func installTestCustomPlatform(t *testing.T, p *CustomPlatform) *platformProxyStubRepo {
	t.Helper()
	t.Cleanup(func() { InitCustomPlatforms(nil) })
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

	t.Run("defaults to none and clears proxy id", func(t *testing.T) {
		id := int64(9)
		p := base()
		p.DefaultProxyID = &id
		require.NoError(t, p.Validate())
		require.Equal(t, PlatformDefaultProxyModeNone, p.DefaultProxyMode)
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

func TestParseProxyEndpoint(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    proxyEndpointRef
		wantErr bool
	}{
		{
			name: "http url with auth",
			raw:  "http://user:pass@1.2.3.4:8080",
			want: proxyEndpointRef{Protocol: "http", Host: "1.2.3.4", Port: 8080, Username: "user", Password: "pass"},
		},
		{
			name: "socks5 url with auth",
			raw:  "socks5://u:p@gate.example:1080",
			want: proxyEndpointRef{Protocol: "socks5", Host: "gate.example", Port: 1080, Username: "u", Password: "p"},
		},
		{
			name: "userinfo shorthand defaults to http",
			raw:  "user:pass@gate.example:10000",
			want: proxyEndpointRef{Protocol: "http", Host: "gate.example", Port: 10000, Username: "user", Password: "pass"},
		},
		{
			name: "host port user pass shorthand",
			raw:  "gate.example:10000:user:pass",
			want: proxyEndpointRef{Protocol: "http", Host: "gate.example", Port: 10000, Username: "user", Password: "pass"},
		},
		{
			name: "host port shorthand",
			raw:  "gate.example:10000",
			want: proxyEndpointRef{Protocol: "http", Host: "gate.example", Port: 10000},
		},
		{
			name: "https default port",
			raw:  "https://gate.example",
			want: proxyEndpointRef{Protocol: "https", Host: "gate.example", Port: 443},
		},
		{
			name: "socks5 default port",
			raw:  "socks5h://gate.example",
			want: proxyEndpointRef{Protocol: "socks5h", Host: "gate.example", Port: 1080},
		},
		{
			name:    "rejects unsupported scheme",
			raw:     "ftp://gate.example:21",
			wantErr: true,
		},
		{
			name:    "rejects bad port",
			raw:     "http://gate.example:99999",
			wantErr: true,
		},
		{
			name:    "rejects whitespace",
			raw:     "http://gate.example:8080 extra",
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseProxyEndpoint(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, *got)
		})
	}
}

func TestApplyPlatformDefaultProxy(t *testing.T) {
	ctx := context.Background()

	t.Run("none leaves account direct", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b"})
		svc := &adminServiceImpl{proxyRepo: repo}
		input := &CreateAccountInput{Platform: "acme"}
		require.NoError(t, svc.applyPlatformDefaultProxy(ctx, input))
		require.Nil(t, input.ProxyID)
	})

	t.Run("specified binds the configured proxy", func(t *testing.T) {
		id := int64(42)
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeSpecified, DefaultProxyID: &id,
		})
		svc := &adminServiceImpl{proxyRepo: repo}
		input := &CreateAccountInput{Platform: "acme"}
		require.NoError(t, svc.applyPlatformDefaultProxy(ctx, input))
		require.NotNil(t, input.ProxyID)
		require.Equal(t, int64(42), *input.ProxyID)
	})

	t.Run("specified proxy missing fails loudly", func(t *testing.T) {
		id := int64(999)
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeSpecified, DefaultProxyID: &id,
		})
		svc := &adminServiceImpl{proxyRepo: repo}
		input := &CreateAccountInput{Platform: "acme"}
		require.Error(t, svc.applyPlatformDefaultProxy(ctx, input))
	})

	t.Run("pool picks least used proxy", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModePool,
		})
		repo.selectedID = 43
		svc := &adminServiceImpl{proxyRepo: repo}
		input := &CreateAccountInput{Platform: "acme"}
		require.NoError(t, svc.applyPlatformDefaultProxy(ctx, input))
		require.NotNil(t, input.ProxyID)
		require.Equal(t, int64(43), *input.ProxyID)
		require.Equal(t, "least_used", repo.selectMode)
	})

	t.Run("rotate binds a pool proxy at creation", func(t *testing.T) {
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeRotate,
		})
		repo.selectedID = 43
		svc := &adminServiceImpl{proxyRepo: repo}
		input := &CreateAccountInput{Platform: "acme"}
		require.NoError(t, svc.applyPlatformDefaultProxy(ctx, input))
		require.NotNil(t, input.ProxyID)
		require.Equal(t, int64(43), *input.ProxyID)
		require.Equal(t, "least_used", repo.selectMode)
	})

	t.Run("explicit proxy id wins over platform default", func(t *testing.T) {
		id := int64(42)
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeSpecified, DefaultProxyID: &id,
		})
		svc := &adminServiceImpl{proxyRepo: repo}
		explicit := int64(43)
		input := &CreateAccountInput{Platform: "acme", ProxyID: &explicit}
		require.NoError(t, svc.applyPlatformDefaultProxy(ctx, input))
		require.NotNil(t, input.ProxyID)
		require.Equal(t, int64(43), *input.ProxyID)
	})

	t.Run("explicit direct skips platform default", func(t *testing.T) {
		id := int64(42)
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeSpecified, DefaultProxyID: &id,
		})
		svc := &adminServiceImpl{proxyRepo: repo}

		zero := int64(0)
		input := &CreateAccountInput{Platform: "acme", ProxyID: &zero}
		require.NoError(t, svc.applyPlatformDefaultProxy(ctx, input))
		require.Nil(t, input.ProxyID, "proxy_id=0 means explicit direct")

		input = &CreateAccountInput{Platform: "acme", ProxyMode: "direct"}
		require.NoError(t, svc.applyPlatformDefaultProxy(ctx, input))
		require.Nil(t, input.ProxyID)
	})

	t.Run("proxy string wins over platform default and creates missing proxy", func(t *testing.T) {
		id := int64(42)
		repo := installTestCustomPlatform(t, &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
			DefaultProxyMode: PlatformDefaultProxyModeSpecified, DefaultProxyID: &id,
		})
		svc := &adminServiceImpl{proxyRepo: repo}
		raw := "socks5://u:p@new-gate.example:1080"
		input := &CreateAccountInput{Platform: "acme", Proxy: &raw}
		require.NoError(t, svc.applyPlatformDefaultProxy(ctx, input))
		require.NotNil(t, input.ProxyID)
		require.NotEqual(t, int64(42), *input.ProxyID)
		require.Len(t, repo.proxies, 3)
		created := repo.proxies[2]
		require.Equal(t, *input.ProxyID, created.ID)
		require.Equal(t, "socks5", created.Protocol)
		require.Equal(t, "new-gate.example", created.Host)
		require.Equal(t, 1080, created.Port)
		require.Equal(t, "u", created.Username)
		require.Equal(t, "p", created.Password)
		require.Equal(t, StatusActive, created.Status)
		require.Equal(t, FallbackModeNone, created.FallbackMode)
	})
}

func TestResolveProxyReference(t *testing.T) {
	ctx := context.Background()
	repo := &platformProxyStubRepo{proxies: []Proxy{
		{ID: 42, Name: "residential-a", Protocol: "http", Host: "gate.example", Port: 10000, Username: "u", Password: "p", Status: StatusActive},
		{ID: 43, Name: "residential-b", Protocol: "socks5", Host: "gate2.example", Port: 1080, Status: StatusActive},
	}}
	svc := &adminServiceImpl{proxyRepo: repo}

	t.Run("numeric id", func(t *testing.T) {
		id, err := svc.resolveProxyReference(ctx, "42")
		require.NoError(t, err)
		require.Equal(t, int64(42), id)
	})

	t.Run("existing proxy name", func(t *testing.T) {
		id, err := svc.resolveProxyReference(ctx, "residential-b")
		require.NoError(t, err)
		require.Equal(t, int64(43), id)
	})

	t.Run("matching url reuses existing proxy", func(t *testing.T) {
		id, err := svc.resolveProxyReference(ctx, "http://u:p@gate.example:10000")
		require.NoError(t, err)
		require.Equal(t, int64(42), id)
		require.Len(t, repo.proxies, 2)
	})

	t.Run("unknown url creates proxy", func(t *testing.T) {
		id, err := svc.resolveProxyReference(ctx, "gate3.example:20000:user:pass")
		require.NoError(t, err)
		require.Greater(t, id, int64(43))
		require.Len(t, repo.proxies, 3)
		created := repo.proxies[2]
		require.Equal(t, id, created.ID)
		require.Equal(t, "http", created.Protocol)
		require.Equal(t, "gate3.example", created.Host)
		require.Equal(t, 20000, created.Port)
		require.Equal(t, "user", created.Username)
		require.Equal(t, "pass", created.Password)
	})

	t.Run("unknown id fails", func(t *testing.T) {
		_, err := svc.resolveProxyReference(ctx, "999")
		require.Error(t, err)
	})

	t.Run("invalid reference fails", func(t *testing.T) {
		_, err := svc.resolveProxyReference(ctx, "ftp://gate.example:21")
		require.Error(t, err)
	})
}

func TestCreateAccountAppliesPlatformDefaultProxyAndKeepsReuseFlag(t *testing.T) {
	t.Cleanup(func() { InitCustomPlatforms(nil) })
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
	require.NotNil(t, created.ProxyID)
	require.Equal(t, int64(42), *created.ProxyID, "new account inherits the platform default proxy")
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
