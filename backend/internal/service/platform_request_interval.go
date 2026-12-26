package service

import (
	"context"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// platformRequestIntervalLimiter 记录每个账号下一次可发起请求的时刻，
// 用于按平台配置的「最小请求间隔」错开同一 Key 的连续请求。
type platformRequestIntervalLimiter struct {
	mu   sync.Mutex
	next map[int64]time.Time
}

var openAIAccountRequestInterval = &platformRequestIntervalLimiter{next: make(map[int64]time.Time)}

// platformMinRequestInterval 返回平台配置的最小请求间隔（秒）；未配置返回 0。
// 运行时直接读平台注册表，平台改配置后对所有账号立即生效。
func platformMinRequestInterval(platform string) time.Duration {
	registry := currentCustomPlatformRegistry()
	if registry == nil {
		return 0
	}
	p, ok := registry.Lookup(platform)
	if !ok || p == nil || p.DefaultMinRequestIntervalSeconds <= 0 {
		return 0
	}
	return time.Duration(p.DefaultMinRequestIntervalSeconds) * time.Second
}

// waitForAccountRequestInterval 保证同一账号两次上游请求之间至少间隔平台配置的秒数。
//
// 采用「预约下一个可用时刻」的方式：并发请求按预约顺序排队等待，互不重叠；
// 等待期间 ctx 取消会立即返回（由调用方按取消处理）。
func (s *OpenAIGatewayService) waitForAccountRequestInterval(ctx context.Context, account *Account) {
	if account == nil || account.ID <= 0 {
		return
	}
	interval := platformMinRequestInterval(account.Platform)
	if interval <= 0 {
		return
	}
	limiter := openAIAccountRequestInterval
	now := time.Now()
	limiter.mu.Lock()
	slot := now
	if next := limiter.next[account.ID]; next.After(slot) {
		slot = next
	}
	limiter.next[account.ID] = slot.Add(interval)
	limiter.mu.Unlock()

	wait := time.Until(slot)
	if wait <= 0 {
		return
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

// platformQuotaResetSeconds 返回自定义平台配置的「额度用尽（402）」处理策略：
//   - 0  = 未配置（走默认逻辑）
//   - -1 = 直接停止（永久 error，需人工恢复）
//   - >0 = 临时停调该秒数后自动恢复
func platformQuotaResetSeconds(platform string) int {
	registry := currentCustomPlatformRegistry()
	if registry == nil {
		return 0
	}
	p, ok := registry.Lookup(platform)
	if !ok || p == nil {
		return 0
	}
	return p.DefaultQuotaResetSeconds
}

// handleCustomPlatformQuotaExhausted 按平台配置处理「额度用尽（402 Payment Required）」。
// 返回 true 表示已按平台策略处理；false 表示平台未配置该策略，交给默认逻辑。
func (s *RateLimitService) handleCustomPlatformQuotaExhausted(ctx context.Context, account *Account, responseBody []byte) bool {
	if account == nil {
		return false
	}
	seconds := platformQuotaResetSeconds(account.Platform)
	if seconds == 0 {
		return false
	}
	upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(responseBody))
	upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
	if upstreamMsg != "" {
		upstreamMsg = truncateForLog([]byte(upstreamMsg), 512)
	}
	msg := "Payment required (402): insufficient balance or billing issue"
	if upstreamMsg != "" {
		msg = "Payment required (402): " + upstreamMsg
	}
	if seconds < 0 {
		// 平台配置为「没有额度直接停止」：永久标记错误，需人工恢复。
		s.handleAuthError(ctx, account, msg)
		return true
	}
	cooldown := time.Duration(seconds) * time.Second
	// 上游错误文案带了明确的重置倒计时（如 "It resets in 16h 13m"）时优先按它冷却。
	if hint, ok := parseQuotaResetHint(upstreamMsg); ok {
		cooldown = hint
	}
	until := time.Now().Add(cooldown)
	s.notifyAccountSchedulingBlocked(account, until, "quota_exhausted")
	if err := s.accountRepo.SetTempUnschedulable(ctx, account.ID, until, msg); err != nil {
		slog.Warn("quota_exhausted_set_temp_unschedulable_failed", "account_id", account.ID, "error", err)
		return false
	}
	slog.Info("custom_platform_quota_exhausted",
		"account_id", account.ID,
		"platform", account.Platform,
		"reset_seconds", seconds,
		"until", until.UTC(),
	)
	return true
}

var (
	quotaResetHintPattern   = regexp.MustCompile(`(?i)resets?\s+in\s+((?:\d+\s*[dhms]\s*)+)`)
	quotaResetHintPartRegex = regexp.MustCompile(`(\d+)\s*([dhms])`)
)

// parseQuotaResetHint 从上游 402 文案里解析重置倒计时，如
// "You've used today's Free usage. It resets in 16h 13m." → 16h13m + 1 分钟缓冲。
// 解析不到返回 (0, false)。上限 7 天。
func parseQuotaResetHint(msg string) (time.Duration, bool) {
	m := quotaResetHintPattern.FindStringSubmatch(msg)
	if len(m) < 2 {
		return 0, false
	}
	var total time.Duration
	for _, part := range quotaResetHintPartRegex.FindAllStringSubmatch(strings.ToLower(m[1]), -1) {
		n, err := strconv.Atoi(part[1])
		if err != nil {
			continue
		}
		switch part[2] {
		case "d":
			total += time.Duration(n) * 24 * time.Hour
		case "h":
			total += time.Duration(n) * time.Hour
		case "m":
			total += time.Duration(n) * time.Minute
		case "s":
			total += time.Duration(n) * time.Second
		}
	}
	if total <= 0 {
		return 0, false
	}
	// 加 1 分钟缓冲，避免刚好卡在重置点前又被判 402。
	total += time.Minute
	if max := 7 * 24 * time.Hour; total > max {
		total = max
	}
	return total, true
}
