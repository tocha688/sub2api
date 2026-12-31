package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// platformProxyCacheTTL 是代理配置的内存缓存时长：热路径（每个请求）不触库，
// 代理增删改在 TTL 后生效。
const platformProxyCacheTTL = 30 * time.Second

type platformProxyEntry struct {
	proxy Proxy
	at    time.Time
}

// platformProxyResolver 在请求期为自定义平台的账号解析出口代理。
//
// 出口完全由平台配置（CustomPlatform.DefaultProxyMode）决定，账号不再保存代理绑定：
//   - none：直连（并清掉账号上任何账号级代理残留）
//   - specified：使用 DefaultProxyID 指定的代理
//   - pool / rotate：从 IP 池（启用且未过期的代理）按全局游标轮换
type platformProxyResolver struct {
	repo ProxyRepository

	mu       sync.Mutex
	active   []Proxy
	activeAt time.Time
	byID     map[int64]platformProxyEntry

	cursor atomic.Uint64
}

var platformProxyResolverState atomic.Pointer[platformProxyResolver]

// InitPlatformProxyRotation 注入代理仓库，供 OpenAI 网关在请求期执行平台级代理解析。
// nil 时（单测等未装配场景）不做任何代理覆盖。
func InitPlatformProxyRotation(repo ProxyRepository) {
	if repo == nil {
		platformProxyResolverState.Store(nil)
		return
	}
	platformProxyResolverState.Store(&platformProxyResolver{repo: repo})
}

// listActive 返回启用且未过期的代理列表；TTL 内复用缓存，读库失败时回退旧列表。
func (r *platformProxyResolver) listActive(ctx context.Context) []Proxy {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.active) > 0 && time.Since(r.activeAt) < platformProxyCacheTTL {
		return r.active
	}
	proxies, err := r.repo.ListActive(ctx)
	if err != nil {
		logger.LegacyPrintf("service.proxy_resolution", "list active proxies failed: %v", err)
		return r.active
	}
	now := time.Now()
	active := make([]Proxy, 0, len(proxies))
	for i := range proxies {
		if proxies[i].Status == StatusActive && !proxies[i].IsExpired(now) {
			active = append(active, proxies[i])
		}
	}
	r.active = active
	r.activeAt = now
	return r.active
}

// next 返回池中轮换到的下一个代理；池为空时返回 nil。
func (r *platformProxyResolver) next(ctx context.Context) *Proxy {
	proxies := r.listActive(ctx)
	if len(proxies) == 0 {
		return nil
	}
	idx := (r.cursor.Add(1) - 1) % uint64(len(proxies))
	selected := proxies[idx]
	return &selected
}

// proxyByID 按平台配置的默认代理 ID 取代理（TTL 缓存，读库失败返回 nil）。
func (r *platformProxyResolver) proxyByID(ctx context.Context, id int64) *Proxy {
	r.mu.Lock()
	if e, ok := r.byID[id]; ok && time.Since(e.at) < platformProxyCacheTTL {
		p := e.proxy
		r.mu.Unlock()
		return &p
	}
	r.mu.Unlock()

	proxy, err := r.repo.GetByID(ctx, id)
	if err != nil || proxy == nil {
		return nil
	}
	r.mu.Lock()
	if r.byID == nil {
		r.byID = make(map[int64]platformProxyEntry)
	}
	r.byID[id] = platformProxyEntry{proxy: *proxy, at: time.Now()}
	r.mu.Unlock()
	p := *proxy
	return &p
}

// applyPlatformProxy 用平台级代理配置决定本次请求账号的出口代理（账号级绑定不再生效）。
func applyPlatformProxy(ctx context.Context, account *Account) {
	if account == nil {
		return
	}
	registry := currentCustomPlatformRegistry()
	if registry == nil {
		return
	}
	platform, ok := registry.Lookup(account.Platform)
	if !ok || platform == nil {
		return
	}
	// 平台级配置是唯一出口来源：清掉账号级代理绑定残留。
	account.Proxy = nil
	account.ProxyID = nil

	resolver := platformProxyResolverState.Load()
	if resolver == nil {
		return
	}
	switch platform.EffectiveProxyMode() {
	case PlatformDefaultProxyModeSpecified:
		if platform.DefaultProxyID == nil || *platform.DefaultProxyID <= 0 {
			return
		}
		p := resolver.proxyByID(ctx, *platform.DefaultProxyID)
		if p == nil {
			return
		}
		id := p.ID
		account.Proxy = p
		account.ProxyID = &id
	case PlatformDefaultProxyModePool, PlatformDefaultProxyModeRotate:
		p := resolver.next(ctx)
		if p == nil {
			return
		}
		id := p.ID
		account.Proxy = p
		account.ProxyID = &id
	}
}
