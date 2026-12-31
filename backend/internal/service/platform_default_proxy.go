package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// proxyEndpointRef 是 `key|proxy` 导入串里解析出的代理端点。
type proxyEndpointRef struct {
	Protocol string
	Host     string
	Port     int
	Username string
	Password string
}

// applyPlatformDefaultProxy 在创建账号时补齐出口代理。优先级：
//  1. input.Proxy（导入串里的代理引用）——解析为现有代理或自动新建代理；
//  2. 显式 proxy_id（正数）或显式直连（proxy_id=0 / ProxyMode=direct）——以请求为准；
//  3. 平台默认代理（CustomPlatform.DefaultProxyMode）：specified / pool / none。
func (s *adminServiceImpl) applyPlatformDefaultProxy(ctx context.Context, input *CreateAccountInput) error {
	if input == nil {
		return nil
	}
	if input.Proxy != nil {
		if raw := strings.TrimSpace(*input.Proxy); raw != "" {
			id, err := s.resolveProxyReference(ctx, raw)
			if err != nil {
				return err
			}
			input.ProxyID = &id
			return nil
		}
	}
	if input.ProxyMode == "direct" {
		return nil
	}
	if input.ProxyID != nil {
		if *input.ProxyID == 0 {
			// 创建接口里 proxy_id=0 表示显式直连（更新接口用 0 清除既有绑定）。
			input.ProxyID = nil
		}
		return nil
	}

	registry := currentCustomPlatformRegistry()
	if registry == nil {
		return nil
	}
	platform, ok := registry.Lookup(input.Platform)
	if !ok || platform == nil {
		return nil
	}
	switch platform.DefaultProxyMode {
	case PlatformDefaultProxyModeSpecified:
		if platform.DefaultProxyID == nil || *platform.DefaultProxyID <= 0 {
			return nil
		}
		if s.proxyRepo == nil {
			return errors.New("proxy repository is not configured")
		}
		proxy, err := s.proxyRepo.GetByID(ctx, *platform.DefaultProxyID)
		if err != nil || proxy == nil {
			return infraerrors.BadRequest(
				"PLATFORM_DEFAULT_PROXY_NOT_FOUND",
				fmt.Sprintf("platform %q default proxy #%d not found", input.Platform, *platform.DefaultProxyID),
			)
		}
		id := proxy.ID
		input.ProxyID = &id
	case PlatformDefaultProxyModePool, PlatformDefaultProxyModeRotate:
		// rotate 模式在请求期还会按 IP 池轮换（applyPlatformProxyRotation）；
		// 建号时同样绑定一个池内代理，保证测试连接 / 探针等非网关路径也有出口。
		id, err := s.selectPoolProxy(ctx)
		if err != nil {
			return err
		}
		input.ProxyID = &id
	}
	return nil
}

// selectPoolProxy 从 IP 池（启用且未过期）选一个代理，最少使用优先。
func (s *adminServiceImpl) selectPoolProxy(ctx context.Context) (int64, error) {
	selector, ok := s.proxyRepo.(interface {
		SelectAccountProxy(context.Context, string) (int64, error)
	})
	if !ok {
		return 0, errors.New("proxy pool selection is not available")
	}
	selectWith := func(txctx context.Context) (int64, error) {
		id, err := selector.SelectAccountProxy(txctx, "least_used")
		if err != nil {
			return 0, err
		}
		if id <= 0 {
			return 0, infraerrors.BadRequest("PROXY_POOL_EMPTY", "no active, unexpired proxy in pool")
		}
		return id, nil
	}
	// 受限写入路径本身已在事务里：复用事务上下文，避免嵌套事务/锁顺序问题。
	if dbent.TxFromContext(ctx) != nil {
		return selectWith(ctx)
	}
	if s.entClient == nil {
		// 测试装配（无 ent client）：交给选择器自己处理，生产路径必有 entClient。
		return selectWith(ctx)
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	id, err := selectWith(dbent.NewTxContext(ctx, tx))
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// resolveProxyReference 把导入串里的代理引用解析成代理 ID：
//   - 纯数字：现有代理 ID
//   - 现有启用代理的名称
//   - 代理 URL：http(s)://、socks5(h)://、[user:pass@]host:port、host:port:user:pass
//
// 端点与现有启用代理一致（协议+host+port+账密）时复用，否则新建一条代理记录。
func (s *adminServiceImpl) resolveProxyReference(ctx context.Context, raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, infraerrors.BadRequest("PROXY_REFERENCE_EMPTY", "proxy is empty")
	}
	if s.proxyRepo == nil {
		return 0, errors.New("proxy repository is not configured")
	}
	if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
		proxy, err := s.proxyRepo.GetByID(ctx, id)
		if err != nil || proxy == nil {
			return 0, infraerrors.BadRequest("PROXY_REFERENCE_NOT_FOUND", fmt.Sprintf("proxy #%d not found", id))
		}
		return proxy.ID, nil
	}

	active, err := s.proxyRepo.ListActive(ctx)
	if err != nil {
		return 0, err
	}
	for i := range active {
		if active[i].Name == raw {
			return active[i].ID, nil
		}
	}

	ref, err := parseProxyEndpoint(raw)
	if err != nil {
		return 0, infraerrors.BadRequest("PROXY_REFERENCE_INVALID", err.Error())
	}
	for i := range active {
		p := &active[i]
		if strings.EqualFold(p.Protocol, ref.Protocol) &&
			strings.EqualFold(p.Host, ref.Host) &&
			p.Port == ref.Port &&
			p.Username == ref.Username &&
			p.Password == ref.Password {
			return p.ID, nil
		}
	}

	created := &Proxy{
		Name:           proxyAutoName(ref),
		Protocol:       ref.Protocol,
		Host:           ref.Host,
		Port:           ref.Port,
		Username:       ref.Username,
		Password:       ref.Password,
		Status:         StatusActive,
		FallbackMode:   FallbackModeNone,
		ExpiryWarnDays: 7,
	}
	if err := s.proxyRepo.Create(ctx, created); err != nil {
		return 0, fmt.Errorf("create proxy from reference: %w", err)
	}
	if created.ID <= 0 {
		return 0, errors.New("create proxy from reference: missing proxy id")
	}
	return created.ID, nil
}

// parseProxyEndpoint 解析代理 URL / 简写形式。
// 无 scheme 时按 http 处理，并兼容 host:port:user:pass 与 user:pass@host:port 写法。
func parseProxyEndpoint(raw string) (*proxyEndpointRef, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("proxy is empty")
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return nil, errors.New("proxy must not contain whitespace")
	}
	normalized := raw
	if !strings.Contains(raw, "://") {
		if !strings.Contains(raw, "@") {
			if parts := strings.SplitN(raw, ":", 4); len(parts) == 4 {
				host := parts[0]
				port := parts[1]
				if _, err := strconv.Atoi(port); err == nil && host != "" {
					normalized = "http://" + url.UserPassword(parts[2], parts[3]).String() + "@" + host + ":" + port
				} else {
					normalized = "http://" + raw
				}
			} else {
				normalized = "http://" + raw
			}
		} else {
			normalized = "http://" + raw
		}
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return nil, fmt.Errorf("invalid proxy: %v", err)
	}
	protocol := strings.ToLower(u.Scheme)
	switch protocol {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("unsupported proxy protocol %q (allowed: http, https, socks5, socks5h)", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("proxy host is required")
	}
	if len(host) > 255 {
		return nil, errors.New("proxy host must be at most 255 characters")
	}
	port := 0
	if ps := u.Port(); ps != "" {
		p, err := strconv.Atoi(ps)
		if err != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("invalid proxy port %q", ps)
		}
		port = p
	} else {
		switch protocol {
		case "http":
			port = 80
		case "https":
			port = 443
		default:
			port = 1080
		}
	}
	var username, password string
	if u.User != nil {
		username = u.User.Username()
		password, _ = u.User.Password()
	}
	if len(username) > 100 || len(password) > 100 {
		return nil, errors.New("proxy username/password must be at most 100 characters")
	}
	return &proxyEndpointRef{
		Protocol: protocol,
		Host:     host,
		Port:     port,
		Username: username,
		Password: password,
	}, nil
}

// proxyAutoName 为 `key|proxy` 自动新建的代理生成可读名称（≤100 字符）。
func proxyAutoName(ref *proxyEndpointRef) string {
	name := ref.Host + ":" + strconv.Itoa(ref.Port)
	if ref.Username != "" {
		name += " (" + ref.Username + ")"
	}
	runes := []rune(name)
	if len(runes) > 100 {
		name = string(runes[:100])
	}
	return name
}
