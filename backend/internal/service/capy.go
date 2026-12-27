package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	coderws "github.com/coder/websocket"
	"github.com/google/uuid"
)

// capyDNSCache 缓存解析结果并落盘（os.TempDir/capy-dns-cache.json）：本机 DNS 会
// 整段不可用（gaierror 11001 / no such host），缓存命中时不依赖 DNS；DNS 恢复后
// 缓存 30 分钟内有效，过期但解析失败时继续用旧值兜底。
var capyDNSCache = struct {
	mu      sync.Mutex
	loaded  bool
	entries map[string]capyDNSRecord
}{entries: make(map[string]capyDNSRecord)}

type capyDNSRecord struct {
	IPs []string `json:"ips"`
	Exp int64    `json:"exp"`
}

func capyDNSCacheFile() string {
	return filepath.Join(os.TempDir(), "capy-dns-cache.json")
}

func capyLoadDNSCacheLocked() {
	if capyDNSCache.loaded {
		return
	}
	capyDNSCache.loaded = true
	data, err := os.ReadFile(capyDNSCacheFile())
	if err != nil {
		return
	}
	var saved map[string]capyDNSRecord
	if json.Unmarshal(data, &saved) != nil {
		return
	}
	for host, rec := range saved {
		if len(rec.IPs) > 0 {
			capyDNSCache.entries[host] = rec
		}
	}
}

func capySaveDNSCacheLocked() {
	data, err := json.Marshal(capyDNSCache.entries)
	if err != nil {
		return
	}
	_ = os.WriteFile(capyDNSCacheFile(), data, 0o600)
}

// capyPreferIPv4 把 IPv4 排在前面：本机没有可用的 IPv6 出口时，先拨 IPv6
// 会白等一次 20s 超时。
func capyPreferIPv4(ips []string) []string {
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() != nil {
			out = append(out, ip)
		}
	}
	for _, ip := range ips {
		if parsed := net.ParseIP(ip); parsed == nil || parsed.To4() == nil {
			out = append(out, ip)
		}
	}
	return out
}

func capyResolveHost(ctx context.Context, host string) ([]string, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []string{host}, nil
	}
	capyDNSCache.mu.Lock()
	capyLoadDNSCacheLocked()
	rec, ok := capyDNSCache.entries[host]
	capyDNSCache.mu.Unlock()
	if ok && len(rec.IPs) > 0 && time.Now().Unix() < rec.Exp {
		return rec.IPs, nil
	}
	var lastErr error
	for attempt := range 3 {
		lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		ips, err := net.DefaultResolver.LookupHost(lookupCtx, host)
		cancel()
		if err == nil && len(ips) > 0 {
			ips = capyPreferIPv4(ips)
			capyDNSCache.mu.Lock()
			capyDNSCache.entries[host] = capyDNSRecord{IPs: ips, Exp: time.Now().Add(30 * time.Minute).Unix()}
			capySaveDNSCacheLocked()
			capyDNSCache.mu.Unlock()
			return ips, nil
		}
		lastErr = err
		if attempt == 2 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, lastErr
		case <-time.After(time.Duration(attempt+1) * 300 * time.Millisecond):
		}
	}
	// DNS 暂时不可用：过期缓存兜底。
	if ok && len(rec.IPs) > 0 {
		return rec.IPs, nil
	}
	return nil, lastErr
}

// capyDialContext 是 Capy transport 的拨号函数：住宅代理（udealproxy 等）TCP 连接 +
// CONNECT 握手常超过共享 httpclient 的 5s 超时，这里放宽单次超时到 20s；DNS 走
// capyResolveHost（带缓存与重试），连接失败时清缓存重新解析后再试一轮。
func capyDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		dialer := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}
		return dialer.DialContext(ctx, network, addr)
	}
	ips, err := capyResolveHost(ctx, host)
	if err != nil {
		// 缓存解析失败时退回系统解析器（可能 DNS 刚好恢复）。
		dialer := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}
		return dialer.DialContext(ctx, network, addr)
	}
	var lastErr error
	for round := range 2 {
		conn, dialErr := capyDialIPs(ctx, network, ips, port)
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
		if ctx.Err() != nil || round == 1 {
			break
		}
		capyDNSCache.mu.Lock()
		delete(capyDNSCache.entries, host)
		capyDNSCache.mu.Unlock()
		if fresh, refreshErr := capyResolveHost(ctx, host); refreshErr == nil {
			ips = fresh
		}
		select {
		case <-ctx.Done():
			return nil, lastErr
		case <-time.After(300 * time.Millisecond):
		}
	}
	return nil, lastErr
}

// capyDialIPs 并发拨号所有已解析 IP（Happy Eyeballs 风格）：AWS ALB 返回的多个
// 地址里常有不可达的，串行拨号会逐个等满超时，并发后取最先成功的连接。
func capyDialIPs(ctx context.Context, network string, ips []string, port string) (net.Conn, error) {
	if len(ips) == 0 {
		return nil, errors.New("capy: no ip to dial")
	}
	dialCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type dialResult struct {
		conn net.Conn
		err  error
	}
	results := make(chan dialResult, len(ips))
	for _, ip := range ips {
		go func(ip string) {
			dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
			conn, err := dialer.DialContext(dialCtx, network, net.JoinHostPort(ip, port))
			results <- dialResult{conn: conn, err: err}
		}(ip)
	}
	var lastErr error
	for range ips {
		res := <-results
		if res.err == nil {
			if dialCtx.Err() != nil {
				// 本轮已超时/被取消：迟到的连接直接关掉。
				_ = res.conn.Close()
				continue
			}
			cancel()
			return res.conn, nil
		}
		lastErr = res.err
	}
	return nil, lastErr
}

// capyHTTPClient 构造 Capy transport 专用 HTTP 客户端（见 capyDialContext）。
// timeout 为整个请求的总超时；隧道拨号传 0（由 dialCtx 控制）。
func capyHTTPClient(proxyURL string, timeout time.Duration) (*http.Client, error) {
	transport := &http.Transport{
		DialContext:           capyDialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 120 * time.Second,
	}
	if trimmed := strings.TrimSpace(proxyURL); trimmed != "" {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return nil, fmt.Errorf("capy: parse proxy url: %w", err)
		}
		transport.Proxy = http.ProxyURL(parsed)
	}
	return &http.Client{Transport: transport, Timeout: timeout}, nil
}

// Capy 平台适配层。
//
// Capy 的账号不是 API Key，而是 Clerk 会话凭据（client_jwt + session_id + org/device）。
// 调用链：Clerk FAPI 换 60s session JWT → 打开 device tunnel WS（设备在线才允许跑模型）
// → POST /app/orgs/{org}/jams 建线程 → 轮询 /events 取 assistant 回复。
// 本文件在 doOpenAIUpstream 处接管 capy 账号的上游 HTTP 请求：把 OpenAI Chat
// Completions 请求翻成 Capy jam 流程，再合成标准 OpenAI Chat Completions 响应
// （非流式 JSON / 流式 SSE），计费、SSE 解析与错误 failover 仍走现有核心链。

// 变量（而非 const）只是为了单元测试能替换成 httptest 地址。
var (
	capyAPIBaseURL   = "https://api.capy.ai"
	capyClerkBaseURL = "https://clerk.capy.ai"
	capyTunnelURL    = "wss://device-tunnel-production.cloud.capy.ai/tunnel"
)

const (
	capyOriginHeader   = "capy://app"
	capyClientSurface  = "desktop"
	capyClientFeatures = "message-edit,visual,ads-models,needs-you,tolerant-models"
	capyClerkAPIVer    = "2026-08-20"
	capyClerkJSVer     = "6.43.1"

	capyTokenRefreshMargin = 20 * time.Second
	capyMintTimeout        = 60 * time.Second
	capyAPITimeout         = 90 * time.Second
	capyReplyTimeout       = 180 * time.Second
	capyReplyPollInterval  = 1200 * time.Millisecond
	capyTunnelReadyTimeout = 45 * time.Second
	capyTunnelHelloClient  = "desktop 0.13.3"
	capyTunnelHostname     = "DESKTOP-NE8RHO9"

	capyMaxRequestBytes  = 8 << 20
	capyMaxResponseBytes = 4 << 20

	// capyDefaultModel 是请求未带模型时使用的默认模型。
	capyDefaultModel = "particle/particle-1"
)

// 账号 credentials 里的 Capy 字段。同时兼容导入 jsonl 的 camelCase 字段名。
const (
	capyCredClientJWT   = "client_jwt"
	capyCredSessionID   = "session_id"
	capyCredOrgID       = "org_id"
	capyCredDeviceID    = "device_id"
	capyCredDeviceToken = "device_token"
	capyCredUserID      = "user_id"
	capyCredInstallID   = "install_id"
	capyCredAPIProtocol = "api_protocol"
)

// Capy 模型别名（与桌面端客户端一致）。
var capyModelAliases = map[string]string{
	"particle":                     "particle/particle-1",
	"particle-1":                   "particle/particle-1",
	"deepseek-1214":                "deepseek/deepseek-v4.1-flash-1214-ads",
	"deepseek-v4.1-flash-1214-ads": "deepseek/deepseek-v4.1-flash-1214-ads",
	"deepseek-1017":                "deepseek/deepseek-v4.1-flash-ads",
	"deepseek-v4.1-flash-ads":      "deepseek/deepseek-v4.1-flash-ads",
	"glm":                          "zai/glm-5.3-flash-ads",
	"glm-5.3-flash":                "zai/glm-5.3-flash-ads",
	"glm-5.3-flash-ads":            "zai/glm-5.3-flash-ads",
}

func capyResolveModel(requested string) string {
	model := strings.TrimSpace(requested)
	if model == "" {
		return capyDefaultModel
	}
	if mapped, ok := capyModelAliases[strings.ToLower(model)]; ok {
		return mapped
	}
	return model
}

func capyCredential(account *Account, key string, aliases ...string) string {
	if account == nil {
		return ""
	}
	if v := strings.TrimSpace(account.GetCredential(key)); v != "" {
		return v
	}
	for _, alias := range aliases {
		if v := strings.TrimSpace(account.GetCredential(alias)); v != "" {
			return v
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// 每账号运行态：token 缓存、device tunnel、串行闸门（一账号同一时刻只跑一个 jam）
// ---------------------------------------------------------------------------

type capyAccountState struct {
	tokenMu  sync.Mutex
	token    string
	tokenExp time.Time

	tunnelMu sync.Mutex
	tunnel   *capyTunnel

	gate chan struct{}
}

var capyAccountStates sync.Map // accountID(int64) -> *capyAccountState

func capyStateFor(accountID int64) *capyAccountState {
	if v, ok := capyAccountStates.Load(accountID); ok {
		return v.(*capyAccountState)
	}
	st := &capyAccountState{gate: make(chan struct{}, 1)}
	actual, _ := capyAccountStates.LoadOrStore(accountID, st)
	return actual.(*capyAccountState)
}

// resetCapyAccountStates 仅供单测清理进程级状态。
func resetCapyAccountStates() {
	capyAccountStates.Range(func(key, value any) bool {
		if st, ok := value.(*capyAccountState); ok {
			st.closeTunnel()
		}
		capyAccountStates.Delete(key)
		return true
	})
}

func (st *capyAccountState) acquireGate(ctx context.Context) error {
	select {
	case st.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (st *capyAccountState) releaseGate() { <-st.gate }

func (st *capyAccountState) invalidateToken() {
	st.tokenMu.Lock()
	st.token = ""
	st.tokenExp = time.Time{}
	st.tokenMu.Unlock()
}

// sessionToken 返回可用的 Clerk session JWT；距过期不足 20s 时用 client_jwt +
// session_id 重新换票。Clerk 响应头里的轮换 client token 会回写账号 credentials。
func (st *capyAccountState) sessionToken(ctx context.Context, account *Account, proxyURL string, repo AccountRepository, force bool) (string, error) {
	if account == nil {
		return "", errors.New("capy: nil account")
	}
	st.tokenMu.Lock()
	defer st.tokenMu.Unlock()

	if force {
		st.token = ""
		st.tokenExp = time.Time{}
	}
	if st.token != "" && time.Until(st.tokenExp) > capyTokenRefreshMargin {
		return st.token, nil
	}

	clientJWT := capyCredential(account, capyCredClientJWT, "clientJwt")
	sessionID := capyCredential(account, capyCredSessionID, "sessionId")
	if clientJWT == "" || sessionID == "" {
		return "", errors.New("capy: account credentials missing client_jwt or session_id")
	}

	token, rotated, err := capyMintSessionToken(ctx, sessionID, clientJWT, proxyURL)
	if err != nil {
		return "", err
	}
	exp := capyJWTExpiry(token)
	if exp.IsZero() {
		exp = time.Now().Add(30 * time.Second)
	}
	st.token = token
	st.tokenExp = exp

	if rotated != "" && rotated != clientJWT {
		if account.Credentials == nil {
			account.Credentials = make(map[string]any)
		}
		account.Credentials[capyCredClientJWT] = rotated
		if repo != nil {
			_ = persistAccountCredentials(ctx, repo, account, account.Credentials)
		}
	}
	return token, nil
}

func capyMintSessionToken(ctx context.Context, sessionID, clientJWT, proxyURL string) (string, string, error) {
	client, err := capyHTTPClient(proxyURL, capyMintTimeout)
	if err != nil {
		return "", "", fmt.Errorf("capy: build clerk http client: %w", err)
	}
	mintCtx, cancel := context.WithTimeout(ctx, capyMintTimeout)
	defer cancel()

	endpoint := capyClerkBaseURL + "/v1/client/sessions/" + url.PathEscape(sessionID) + "/tokens"
	var resp *http.Response
	// 住宅代理偶发连接被中途掐断（unexpected EOF / reset）：传输层失败重试 3 次。
	for attempt := range 3 {
		req, reqErr := http.NewRequestWithContext(mintCtx, http.MethodPost, endpoint, strings.NewReader("{}"))
		if reqErr != nil {
			return "", "", fmt.Errorf("capy: build clerk mint request: %w", reqErr)
		}
		req.Header.Set("Cookie", "__client="+clientJWT)
		req.Header.Set("Origin", capyOriginHeader)
		req.Header.Set("__clerk_api_version", capyClerkAPIVer)
		req.Header.Set("_clerk_js_version", capyClerkJSVer)
		req.Header.Set("Content-Type", "application/json")

		resp, err = client.Do(req)
		if err == nil {
			break
		}
		if attempt == 2 || mintCtx.Err() != nil {
			return "", "", fmt.Errorf("capy: clerk mint request failed: %w", err)
		}
		select {
		case <-mintCtx.Done():
			return "", "", fmt.Errorf("capy: clerk mint request failed: %w", err)
		case <-time.After(time.Duration(attempt+1) * 500 * time.Millisecond):
		}
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		logger.LegacyPrintf("service.capy", "[Capy] token mint failed session=%s status=%d body=%s", sessionID, resp.StatusCode, capyTruncate(strings.TrimSpace(string(body)), 200))
		return "", "", &capyAPIError{
			StatusCode: http.StatusBadGateway,
			Code:       "capy_token_mint_failed",
			Message:    fmt.Sprintf("clerk session token mint returned %d: %s", resp.StatusCode, capyTruncate(strings.TrimSpace(string(body)), 200)),
		}
	}
	var parsed struct {
		JWT string `json:"jwt"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || strings.TrimSpace(parsed.JWT) == "" {
		return "", "", errors.New("capy: clerk session token response missing jwt")
	}
	return strings.TrimSpace(parsed.JWT), capyRotatedClientToken(resp), nil
}

func capyRotatedClientToken(resp *http.Response) string {
	if resp == nil {
		return ""
	}
	if v := strings.TrimSpace(resp.Header.Get("Authorization")); v != "" {
		if len(v) >= 7 && strings.EqualFold(v[:7], "Bearer ") {
			return strings.TrimSpace(v[7:])
		}
		return v
	}
	for _, cookie := range resp.Cookies() {
		if cookie.Name == "__client" && strings.TrimSpace(cookie.Value) != "" {
			return strings.TrimSpace(cookie.Value)
		}
	}
	return ""
}

func capyJWTExpiry(token string) time.Time {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return time.Time{}
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp <= 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0)
}

// ---------------------------------------------------------------------------
// device tunnel（设备在线才能创建 jam 跑模型）
// ---------------------------------------------------------------------------

type capyTunnel struct {
	accountID int64
	conn      *coderws.Conn
	ready     chan struct{}
	readyOnce sync.Once
	done      chan struct{}
	closeOnce sync.Once
}

func (t *capyTunnel) writeJSON(payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return t.conn.Write(ctx, coderws.MessageText, data)
}

func (t *capyTunnel) close() {
	if t == nil {
		return
	}
	t.closeOnce.Do(func() {
		if t.conn != nil {
			_ = t.conn.Close(coderws.StatusNormalClosure, "capy tunnel closed")
		}
	})
}

func (t *capyTunnel) readLoop() {
	defer func() {
		t.close()
		close(t.done)
	}()
	for {
		_, data, err := t.conn.Read(context.Background())
		if err != nil {
			logger.LegacyPrintf("service.capy", "[Capy] tunnel read loop exit account=%d err=%v", t.accountID, err)
			return
		}
		var msg struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "ping":
			_ = t.writeJSON(map[string]string{"type": "pong"})
		case "session-config":
			_ = t.writeJSON(map[string]string{"type": "ready"})
			logger.LegacyPrintf("service.capy", "[Capy] tunnel session-config received account=%d", t.accountID)
			t.readyOnce.Do(func() { close(t.ready) })
		}
	}
}

func (st *capyAccountState) closeTunnel() {
	st.tunnelMu.Lock()
	defer st.tunnelMu.Unlock()
	if st.tunnel != nil {
		st.tunnel.close()
		st.tunnel = nil
	}
}

func (st *capyAccountState) ensureTunnel(ctx context.Context, account *Account, proxyURL string) error {
	if account == nil {
		return errors.New("capy: nil account")
	}
	st.tunnelMu.Lock()
	defer st.tunnelMu.Unlock()

	if st.tunnel != nil {
		select {
		case <-st.tunnel.done:
			st.tunnel = nil
		default:
			return nil
		}
	}

	deviceToken := capyCredential(account, capyCredDeviceToken, "deviceToken")
	deviceID := capyCredential(account, capyCredDeviceID, "deviceId")
	if deviceToken == "" || deviceID == "" {
		return errors.New("capy: account credentials missing device_token or device_id")
	}
	installID := capyCredential(account, capyCredInstallID, "installId")
	if installID == "" {
		installID = capyDerivedInstallID(account)
	}

	// 隧道是设备在线通道（长连接 WS），不走账号代理：住宅代理会在 30-90s 内
	// 掐断长连接，导致 jam 执行中设备掉线；地区门禁作用于 API 请求（走代理）。
	_ = proxyURL
	client, err := capyHTTPClient("", 0)
	if err != nil {
		return fmt.Errorf("capy: build tunnel http client: %w", err)
	}

	dialCtx, cancel := context.WithTimeout(ctx, capyTunnelReadyTimeout)
	defer cancel()

	header := http.Header{}
	header.Set("authorization", "Bearer "+deviceToken)
	header.Set("x-capy-device-sso-refusal", "1")

	var conn *coderws.Conn
	var dialErr error
	for attempt := range 3 {
		conn, _, dialErr = coderws.Dial(dialCtx, capyTunnelURL, &coderws.DialOptions{
			HTTPHeader: header,
			HTTPClient: client,
		})
		if dialErr == nil {
			break
		}
		if attempt == 2 || dialCtx.Err() != nil {
			break
		}
		select {
		case <-dialCtx.Done():
		case <-time.After(time.Duration(attempt+1) * 600 * time.Millisecond):
		}
	}
	if dialErr != nil {
		logger.LegacyPrintf("service.capy", "[Capy] tunnel dial failed account=%d err=%v", account.ID, dialErr)
		return fmt.Errorf("capy: device tunnel dial failed: %w", dialErr)
	}
	logger.LegacyPrintf("service.capy", "[Capy] tunnel dialed account=%d", account.ID)
	conn.SetReadLimit(1 << 20)

	tunnel := &capyTunnel{
		accountID: account.ID,
		conn:      conn,
		ready:     make(chan struct{}),
		done:      make(chan struct{}),
	}
	go tunnel.readLoop()

	hello := map[string]any{
		"type":            "hello",
		"contractVersion": 2,
		"deviceId":        deviceID,
		"hostname":        capyTunnelHostname,
		"os":              "win32",
		"workspaces":      []any{},
		"worktreeBase":    filepath.Join(os.TempDir(), "capy-worktrees"),
		"clientVersion":   capyTunnelHelloClient,
		"desktop":         true,
		"installId":       installID,
	}
	if err := tunnel.writeJSON(hello); err != nil {
		tunnel.close()
		return fmt.Errorf("capy: device tunnel hello failed: %w", err)
	}

	select {
	case <-tunnel.ready:
		st.tunnel = tunnel
		logger.LegacyPrintf("service.capy", "[Capy] tunnel ready account=%d", account.ID)
		return nil
	case <-tunnel.done:
		logger.LegacyPrintf("service.capy", "[Capy] tunnel closed before ready account=%d", account.ID)
		return errors.New("capy: device tunnel closed before ready")
	case <-dialCtx.Done():
		tunnel.close()
		logger.LegacyPrintf("service.capy", "[Capy] tunnel ready timeout account=%d", account.ID)
		return errors.New("capy: device tunnel ready timeout")
	}
}

func capyDerivedInstallID(account *Account) string {
	seed := capyCredential(account, "email") + "|" + capyCredential(account, capyCredDeviceID, "deviceId")
	sum := sha256.Sum256([]byte(seed))
	return "inst_" + hex.EncodeToString(sum[:16])
}

// ---------------------------------------------------------------------------
// Capy API 调用
// ---------------------------------------------------------------------------

type capyAPIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *capyAPIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code != "" {
		return fmt.Sprintf("capy: %s (HTTP %d): %s", e.Code, e.StatusCode, e.Message)
	}
	return fmt.Sprintf("capy: HTTP %d: %s", e.StatusCode, e.Message)
}

func capyDoJSON(ctx context.Context, client *http.Client, method, path, token string, body any) (int, []byte, error) {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
	}
	var lastErr error
	for attempt := range 3 {
		var reader io.Reader
		if payload != nil {
			reader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, capyAPIBaseURL+path, reader)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Origin", capyOriginHeader)
		req.Header.Set("x-capy-client-surface", capyClientSurface)
		req.Header.Set("x-capy-client-features", capyClientFeatures)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err == nil {
			defer func() { _ = resp.Body.Close() }()
			data, readErr := io.ReadAll(io.LimitReader(resp.Body, capyMaxResponseBytes))
			return resp.StatusCode, data, readErr
		}
		lastErr = err
		if ctx.Err() != nil || attempt == 2 {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(attempt+1) * 300 * time.Millisecond):
		}
	}
	return 0, nil, lastErr
}

func (st *capyAccountState) authedCall(
	ctx context.Context,
	client *http.Client,
	account *Account,
	proxyURL string,
	repo AccountRepository,
	method, path string,
	body any,
) (int, []byte, error) {
	token, err := st.sessionToken(ctx, account, proxyURL, repo, false)
	if err != nil {
		return 0, nil, err
	}
	status, respBody, err := capyDoJSON(ctx, client, method, path, token, body)
	if err != nil {
		return 0, nil, err
	}
	if status == http.StatusUnauthorized {
		// session JWT 可能刚好失效或已被并发刷新：强制换票一次再重试。
		token, err = st.sessionToken(ctx, account, proxyURL, repo, true)
		if err != nil {
			return 0, nil, err
		}
		return capyDoJSON(ctx, client, method, path, token, body)
	}
	return status, respBody, nil
}

func capyDeviceUnavailableMessage(message string) bool {
	lower := strings.ToLower(strings.TrimSpace(message))
	return strings.Contains(lower, "device not found") || strings.Contains(lower, "device is offline")
}

func capyParseAPIError(status int, body []byte) *capyAPIError {
	var parsed struct {
		Tag     string `json:"_tag"`
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   any    `json:"error"`
	}
	code, message := "", ""
	if json.Unmarshal(body, &parsed) == nil {
		code = strings.TrimSpace(parsed.Code)
		if code == "" {
			code = strings.TrimSpace(parsed.Tag)
		}
		message = strings.TrimSpace(parsed.Message)
		if message == "" && parsed.Error != nil {
			switch e := parsed.Error.(type) {
			case string:
				message = strings.TrimSpace(e)
			case map[string]any:
				if m, ok := e["message"].(string); ok {
					message = strings.TrimSpace(m)
				}
			}
		}
	}
	if message == "" {
		message = capyTruncate(strings.TrimSpace(string(body)), 300)
	}
	if message == "" {
		message = fmt.Sprintf("capy upstream returned HTTP %d", status)
	}
	return &capyAPIError{StatusCode: status, Code: code, Message: message}
}

// ---------------------------------------------------------------------------
// jam 线程：建线程 → 轮询 events 取 assistant 回复
// ---------------------------------------------------------------------------

type capyUsage struct {
	InputTokens     int
	OutputTokens    int
	ReasoningTokens int
	CacheReadTokens int
}

type capyThreadReply struct {
	ID        string
	JamID     string
	Text      string
	Reasoning string
	Usage     capyUsage
}

type capyEvent struct {
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload"`
	Message string          `json:"message"`
}

type capyEventBlock struct {
	Type     string          `json:"type"`
	ToolName string          `json:"toolName"`
	Text     string          `json:"text"`
	Args     json.RawMessage `json:"args"`
}

type capyEventPayload struct {
	Blocks []capyEventBlock `json:"blocks"`
	Usage  *struct {
		InputTokens     int `json:"inputTokens"`
		OutputTokens    int `json:"outputTokens"`
		ReasoningTokens int `json:"reasoningTokens"`
		CacheReadTokens int `json:"cacheReadTokens"`
	} `json:"usage"`
}

func capyExtractReply(items []capyEvent) (text, reasoning string, usage capyUsage, errMsg string) {
	for _, ev := range items {
		switch ev.Kind {
		case "error":
			var payload struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(ev.Payload, &payload)
			msg := strings.TrimSpace(payload.Message)
			if msg == "" {
				msg = strings.TrimSpace(ev.Message)
			}
			if msg == "" {
				msg = strings.TrimSpace(string(ev.Payload))
			}
			errMsg = msg
		case "assistant":
			var payload capyEventPayload
			if json.Unmarshal(ev.Payload, &payload) != nil {
				continue
			}
			var sb strings.Builder
			for _, block := range payload.Blocks {
				switch {
				case block.Type == "tool_use" && block.ToolName == "message_user":
					var args struct {
						Text string `json:"text"`
					}
					if json.Unmarshal(block.Args, &args) == nil {
						sb.WriteString(args.Text)
					}
				case block.Type == "thinking":
					reasoning += block.Text
				}
			}
			if sb.Len() > 0 {
				text = sb.String()
			}
			if payload.Usage != nil {
				usage.OutputTokens += payload.Usage.OutputTokens
				usage.ReasoningTokens += payload.Usage.ReasoningTokens
				if payload.Usage.InputTokens > 0 {
					usage.InputTokens = payload.Usage.InputTokens
				}
				if payload.Usage.CacheReadTokens > 0 {
					usage.CacheReadTokens = payload.Usage.CacheReadTokens
				}
			}
		}
	}
	return text, reasoning, usage, errMsg
}

func capyAsk(
	ctx context.Context,
	st *capyAccountState,
	account *Account,
	proxyURL string,
	repo AccountRepository,
	model, prompt string,
) (*capyThreadReply, error) {
	client, err := capyHTTPClient(proxyURL, capyAPITimeout)
	if err != nil {
		return nil, fmt.Errorf("capy: build api http client: %w", err)
	}
	orgID := capyCredential(account, capyCredOrgID, "orgId")
	deviceID := capyCredential(account, capyCredDeviceID, "deviceId")
	if orgID == "" || deviceID == "" {
		return nil, errors.New("capy: account credentials missing org_id or device_id")
	}

	// 先换票（走代理，住宅代理下可能较慢）再开设备隧道：隧道是长连接，建好后
	// 若长时间无流量（等换票的 10-30s）会被对端/网络掐断，建线程时设备就离线了。
	if _, err := st.sessionToken(ctx, account, proxyURL, repo, false); err != nil {
		return nil, err
	}
	if err := st.ensureTunnel(ctx, account, proxyURL); err != nil {
		return nil, err
	}

	jamID := "jam_" + capyULID()
	createBody := map[string]any{
		"jamId":     jamID,
		"requestId": capyULID(),
		"title":     nil,
		"message":   prompt,
		"model": map[string]any{
			"modelId":       model,
			"reasoningMode": nil,
			"modes":         nil,
		},
		"mentions":    nil,
		"files":       nil,
		"clientKey":   uuid.NewString(),
		"machineSize": nil,
		"device": map[string]any{
			"deviceId": deviceID,
			"workspace": map[string]any{
				"kind":            "worktree",
				"repos":           nil,
				"startFromOrigin": nil,
			},
		},
		"dock":                 nil,
		"cloud":                nil,
		"branches":             nil,
		"environmentVariables": nil,
		"slackChannelId":       nil,
		"promptVariant":        nil,
		"personal":             nil,
		"memberIds":            nil,
	}

	createPath := fmt.Sprintf("/app/orgs/%s/jams", url.PathEscape(orgID))
	status, respBody, err := st.authedCall(ctx, client, account, proxyURL, repo, http.MethodPost, createPath, createBody)
	if err != nil {
		logger.LegacyPrintf("service.capy", "[Capy] create jam transport error account=%d err=%v", account.ID, err)
		return nil, fmt.Errorf("capy: create jam request failed: %w", err)
	}
	logger.LegacyPrintf("service.capy", "[Capy] jam created account=%d jam=%s status=%d", account.ID, jamID, status)
	if status < 200 || status >= 300 {
		logger.LegacyPrintf("service.capy", "[Capy] create jam failed account=%d model=%s status=%d body=%s", account.ID, model, status, capyTruncate(string(respBody), 300))
		apiErr := capyParseAPIError(status, respBody)
		// 设备级错误（该账号设备离线/不存在）属于账号问题：转成 503 让网关换号重试，
		// 而不是把 400 直接抛给客户端（400 不会触发 failover）。
		if apiErr.StatusCode == http.StatusBadRequest && capyDeviceUnavailableMessage(apiErr.Message) {
			apiErr.StatusCode = http.StatusServiceUnavailable
			apiErr.Code = "capy_device_unavailable"
		}
		return nil, apiErr
	}

	eventsPath := fmt.Sprintf("/app/orgs/%s/jams/%s/events?limit=200", url.PathEscape(orgID), url.PathEscape(jamID))
	deadline := time.Now().Add(capyReplyTimeout)
	reply := &capyThreadReply{
		ID:    "chatcmpl-" + capyULIDLower(),
		JamID: jamID,
	}
	for {
		status, eventsBody, err := st.authedCall(ctx, client, account, proxyURL, repo, http.MethodGet, eventsPath, nil)
		if err != nil {
			logger.LegacyPrintf("service.capy", "[Capy] poll events transport error account=%d jam=%s err=%v", account.ID, jamID, err)
			return nil, fmt.Errorf("capy: poll jam events failed: %w", err)
		}
		if status == http.StatusNotFound {
			// jam 还没落库：继续轮询直到超时
		} else if status < 200 || status >= 300 {
			return nil, capyParseAPIError(status, eventsBody)
		} else {
			var envelope struct {
				Items []capyEvent `json:"items"`
			}
			if json.Unmarshal(eventsBody, &envelope) == nil {
				text, reasoning, usage, errMsg := capyExtractReply(envelope.Items)
				if errMsg != "" && text == "" {
					return nil, &capyAPIError{StatusCode: http.StatusBadGateway, Code: "capy_jam_error", Message: errMsg}
				}
				if text != "" {
					reply.Text = text
					reply.Reasoning = reasoning
					reply.Usage = usage
					capyFireAdImpression(client, account, orgID, jamID, proxyURL, st, repo)
					return reply, nil
				}
			}
		}

		if time.Now().After(deadline) {
			return nil, &capyAPIError{
				StatusCode: http.StatusGatewayTimeout,
				Code:       "capy_reply_timeout",
				Message:    fmt.Sprintf("capy jam %s did not finish within %s", jamID, capyReplyTimeout),
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(capyReplyPollInterval):
		}
	}
}

// capyFireAdImpression 在 ads 模型回合结束后打曝光（有广告库存才打，best-effort）。
func capyFireAdImpression(client *http.Client, account *Account, orgID, jamID, proxyURL string, st *capyAccountState, repo AccountRepository) {
	go func() {
		defer func() { _ = recover() }()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		adPath := fmt.Sprintf("/app/orgs/%s/jams/%s/ad", url.PathEscape(orgID), url.PathEscape(jamID))
		status, body, err := st.authedCall(ctx, client, account, proxyURL, repo, http.MethodGet, adPath, nil)
		if err != nil || status != http.StatusOK {
			return
		}
		var ad struct {
			ImpURL string `json:"impUrl"`
		}
		if json.Unmarshal(body, &ad) != nil || strings.TrimSpace(ad.ImpURL) == "" {
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ad.ImpURL, nil)
		if err != nil {
			return
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 Capy/0.13.3")
		resp, err := client.Do(req)
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
	}()
}

// ---------------------------------------------------------------------------
// OpenAI Chat Completions 请求 → prompt，回复 → OpenAI 响应
// ---------------------------------------------------------------------------

type capyOpenAIMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type capyOpenAIRequest struct {
	Model         string              `json:"model"`
	Stream        bool                `json:"stream"`
	StreamOptions *capyStreamOptions  `json:"stream_options"`
	Messages      []capyOpenAIMessage `json:"messages"`
}

type capyStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

func capyMessageText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return s
		}
		return ""
	}
	if trimmed[0] == '[' {
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(trimmed, &parts) == nil {
			var sb strings.Builder
			for _, p := range parts {
				switch p.Type {
				case "text", "input_text", "output_text", "":
					sb.WriteString(p.Text)
				default:
					sb.WriteString("[image]")
				}
			}
			return sb.String()
		}
	}
	return ""
}

func capyPromptFromMessages(msgs []capyOpenAIMessage) string {
	if len(msgs) == 0 {
		return ""
	}
	textOf := func(m capyOpenAIMessage) string {
		return capyMessageText(m.Content)
	}
	if len(msgs) == 1 && strings.EqualFold(strings.TrimSpace(msgs[0].Role), "user") {
		return strings.TrimSpace(textOf(msgs[0]))
	}
	var sb strings.Builder
	for _, m := range msgs {
		role := strings.TrimSpace(m.Role)
		if role == "" {
			role = "user"
		}
		text := textOf(m)
		if strings.TrimSpace(text) == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString("\n\n")
		}
		sb.WriteString("### ")
		sb.WriteString(role)
		sb.WriteString("\n")
		sb.WriteString(text)
	}
	return strings.TrimSpace(sb.String())
}

func capyEstimateTokens(s string) int {
	n := len([]rune(strings.TrimSpace(s)))
	if n <= 0 {
		return 0
	}
	if n < 3 {
		return 1
	}
	return n / 3
}

func capyUsageMap(u capyUsage, prompt, completion string) map[string]any {
	inTok, outTok := u.InputTokens, u.OutputTokens
	if inTok <= 0 {
		inTok = capyEstimateTokens(prompt)
	}
	if outTok <= 0 {
		outTok = capyEstimateTokens(completion)
	}
	if inTok <= 0 {
		inTok = 1
	}
	if outTok <= 0 {
		outTok = 1
	}
	m := map[string]any{
		"prompt_tokens":     inTok,
		"completion_tokens": outTok,
		"total_tokens":      inTok + outTok,
	}
	if u.ReasoningTokens > 0 {
		m["completion_tokens_details"] = map[string]any{"reasoning_tokens": u.ReasoningTokens}
	}
	return m
}

func capyBuildChatCompletion(reply *capyThreadReply, model string, usage map[string]any) map[string]any {
	message := map[string]any{
		"role":    "assistant",
		"content": reply.Text,
	}
	if reply.Reasoning != "" {
		message["reasoning_content"] = reply.Reasoning
	}
	return map[string]any{
		"id":      reply.ID,
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       message,
				"finish_reason": "stop",
			},
		},
		"usage": usage,
	}
}

func capySplitRunes(s string, max int) []string {
	if s == "" {
		return nil
	}
	if max <= 0 {
		return []string{s}
	}
	runes := []rune(s)
	out := make([]string, 0, (len(runes)+max-1)/max)
	for len(runes) > 0 {
		n := max
		if len(runes) < n {
			n = len(runes)
		}
		out = append(out, string(runes[:n]))
		runes = runes[n:]
	}
	return out
}

func capyBuildSSE(reply *capyThreadReply, model string, includeUsage bool, usage map[string]any) []byte {
	var buf bytes.Buffer
	created := time.Now().Unix()
	emit := func(payload any) {
		data, err := json.Marshal(payload)
		if err != nil {
			return
		}
		buf.WriteString("data: ")
		buf.Write(data)
		buf.WriteString("\n\n")
	}
	chunk := func(delta map[string]any, finishReason any) map[string]any {
		return map[string]any{
			"id":      reply.ID,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{
				{"index": 0, "delta": delta, "finish_reason": finishReason},
			},
		}
	}

	emit(chunk(map[string]any{"role": "assistant"}, nil))
	for _, piece := range capySplitRunes(reply.Reasoning, 256) {
		emit(chunk(map[string]any{"reasoning_content": piece}, nil))
	}
	for _, piece := range capySplitRunes(reply.Text, 256) {
		emit(chunk(map[string]any{"content": piece}, nil))
	}
	emit(chunk(map[string]any{}, "stop"))
	if includeUsage && usage != nil {
		emit(map[string]any{
			"id":      reply.ID,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []any{},
			"usage":   usage,
		})
	}
	buf.WriteString("data: [DONE]\n\n")
	return buf.Bytes()
}

func capyRawResponse(status int, contentType string, body []byte) *http.Response {
	header := make(http.Header, 3)
	header.Set("Content-Type", contentType)
	header.Set("x-request-id", "capy_"+capyULIDLower())
	statusText := http.StatusText(status)
	return &http.Response{
		StatusCode:    status,
		Status:        fmt.Sprintf("%d %s", status, statusText),
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func capyJSONResponse(status int, payload any) *http.Response {
	data, err := json.Marshal(payload)
	if err != nil {
		data = []byte(`{"error":{"message":"capy: marshal response failed","type":"api_error"}}`)
		status = http.StatusInternalServerError
	}
	return capyRawResponse(status, "application/json", data)
}

func capyErrorResponse(status int, code, message string) *http.Response {
	errType := "upstream_error"
	switch status {
	case http.StatusBadRequest:
		errType = "invalid_request_error"
	case http.StatusUnauthorized:
		errType = "authentication_error"
	case http.StatusForbidden:
		errType = "permission_error"
	case http.StatusTooManyRequests:
		errType = "rate_limit_error"
	case http.StatusGatewayTimeout:
		errType = "api_timeout"
	}
	return capyJSONResponse(status, map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    errType,
			"code":    code,
		},
	})
}

// forwardCapyOpenAIRequest 是 Capy 账号在 OpenAI 网关里的上游出口：读走上游
// Chat Completions 请求体、走 Capy jam 流程、合成 OpenAI Chat Completions 响应
// （stream=true 时合成 SSE）。返回 *http.Response 让现有 SSE 解析、计费与错误
// failover 链路原样工作。
func forwardCapyOpenAIRequest(ctx context.Context, request *http.Request, proxyURL string, account *Account, repo AccountRepository) (*http.Response, error) {
	if account == nil || request == nil {
		return nil, errors.New("capy: missing account or request")
	}
	rawBody, err := io.ReadAll(io.LimitReader(request.Body, capyMaxRequestBytes))
	if request.Body != nil {
		_ = request.Body.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("capy: read request body: %w", err)
	}

	var chatReq capyOpenAIRequest
	if err := json.Unmarshal(rawBody, &chatReq); err != nil {
		return capyErrorResponse(http.StatusBadRequest, "invalid_request", "capy: failed to parse chat completions request body"), nil
	}

	prompt := capyPromptFromMessages(chatReq.Messages)
	if strings.TrimSpace(prompt) == "" {
		return capyErrorResponse(http.StatusBadRequest, "invalid_request", "capy: messages must contain text content"), nil
	}
	model := capyResolveModel(chatReq.Model)
	requestedModel := strings.TrimSpace(chatReq.Model)
	if requestedModel == "" {
		requestedModel = model
	}

	state := capyStateFor(account.ID)
	if err := state.acquireGate(ctx); err != nil {
		return nil, err
	}
	defer state.releaseGate()

	reply, err := capyAsk(ctx, state, account, proxyURL, repo, model, prompt)
	if err != nil {
		var apiErr *capyAPIError
		if errors.As(err, &apiErr) {
			return capyErrorResponse(apiErr.StatusCode, apiErr.Code, apiErr.Message), nil
		}
		return nil, err
	}

	usage := capyUsageMap(reply.Usage, prompt, reply.Text)
	if chatReq.Stream {
		includeUsage := chatReq.StreamOptions != nil && chatReq.StreamOptions.IncludeUsage
		sse := capyBuildSSE(reply, requestedModel, includeUsage, usage)
		resp := capyRawResponse(http.StatusOK, "text/event-stream", sse)
		resp.Header.Set("Cache-Control", "no-cache")
		return resp, nil
	}
	return capyJSONResponse(http.StatusOK, capyBuildChatCompletion(reply, requestedModel, usage)), nil
}

// ---------------------------------------------------------------------------
// ULID / UUID 小工具
// ---------------------------------------------------------------------------

const capyULIDAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func capyULID() string {
	var out [26]byte
	ms := uint64(time.Now().UnixMilli())
	for i := 9; i >= 0; i-- {
		out[i] = capyULIDAlphabet[ms&31]
		ms >>= 5
	}
	var rb [10]byte
	_, _ = rand.Read(rb[:])
	bitPos := 0
	for i := range 16 {
		var v byte
		for range 5 {
			byteIdx := bitPos / 8
			bitIdx := 7 - bitPos%8
			v = (v << 1) | ((rb[byteIdx] >> bitIdx) & 1)
			bitPos++
		}
		out[10+i] = capyULIDAlphabet[v]
	}
	return string(out[:])
}

func capyULIDLower() string {
	return strings.ToLower(capyULID())
}

func capyTruncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}
