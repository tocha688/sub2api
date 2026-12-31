package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// platformProxyRotationTTL 是 IP 池列表的内存缓存时长：热路径（每个请求）不触库，
// 代理增删改在 TTL 后生效。
const platformProxyRotationTTL = 30 * time.Second

// platformProxyRotator 为 DefaultProxyMode=rotate 的平台在请求前从 IP 池
// （启用且未过期的代理）轮换选择一个出口代理。
//
// 轮换游标全局递增（跨账号共享），因此同一平台的所有请求按顺序在池内代理间轮转，
// 而不是每个账号固定绑定一个出口。
type platformProxyRotator struct {
	repo ProxyRepository

	mu       sync.Mutex
	proxies  []Proxy
	loadedAt time.Time

	cursor atomic.Uint64
}

var platformProxyRotatorState atomic.Pointer[platformProxyRotator]

// InitPlatformProxyRotation 注入代理仓库，供 OpenAI 网关在请求期执行 IP 池轮换。
// nil 时 rotate 模式退化为账号自身绑定的代理（等同 pool 模式建号时的选择）。
func InitPlatformProxyRotation(repo ProxyRepository) {
	if repo == nil {
		platformProxyRotatorState.Store(nil)
		return
	}
	platformProxyRotatorState.Store(&platformProxyRotator{repo: repo})
}

// listActive 返回启用且未过期的代理列表；30s 内复用缓存，读库失败时回退旧列表。
func (r *platformProxyRotator) listActive(ctx context.Context) []Proxy {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.proxies) > 0 && time.Since(r.loadedAt) < platformProxyRotationTTL {
		return r.proxies
	}
	proxies, err := r.repo.ListActive(ctx)
	if err != nil {
		logger.LegacyPrintf("service.proxy_rotation", "list active proxies failed: %v", err)
		return r.proxies
	}
	now := time.Now()
	active := make([]Proxy, 0, len(proxies))
	for i := range proxies {
		if proxies[i].Status == StatusActive && !proxies[i].IsExpired(now) {
			active = append(active, proxies[i])
		}
	}
	r.proxies = active
	r.loadedAt = now
	return r.proxies
}

// next 返回池中轮换到的下一个代理；池为空时返回 nil。
func (r *platformProxyRotator) next(ctx context.Context) *Proxy {
	proxies := r.listActive(ctx)
	if len(proxies) == 0 {
		return nil
	}
	idx := (r.cursor.Add(1) - 1) % uint64(len(proxies))
	selected := proxies[idx]
	return &selected
}

// applyPlatformProxyRotation 对 DefaultProxyMode=rotate 的平台，把本次请求选中的
// 账号出口代理替换为 IP 池中轮换到的下一个代理（ProxyID 同步覆盖，保证下游
// `account.ProxyID != nil && account.Proxy != nil` 的判定成立）。
func applyPlatformProxyRotation(ctx context.Context, account *Account) {
	if account == nil {
		return
	}
	registry := currentCustomPlatformRegistry()
	if registry == nil {
		return
	}
	platform, ok := registry.Lookup(account.Platform)
	if !ok || platform == nil || platform.DefaultProxyMode != PlatformDefaultProxyModeRotate {
		return
	}
	rotator := platformProxyRotatorState.Load()
	if rotator == nil {
		return
	}
	proxy := rotator.next(ctx)
	if proxy == nil {
		return
	}
	id := proxy.ID
	account.Proxy = proxy
	account.ProxyID = &id
}
