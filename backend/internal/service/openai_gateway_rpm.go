package service

import (
	"context"
	"sync/atomic"
)

// OpenAI 网关账号的每分钟请求上限（base_rpm）门。
//
// 与 GatewayService 的 Anthropic OAuth RPM 门同构：账号 extra.base_rpm > 0 时，
// 按 Redis 计数器 rpm:{accountID}:{minute} 的当前分钟计数分三档：
//   - count < base_rpm                 → 正常调度
//   - base_rpm ≤ count < base+buffer   → 仅粘性会话可命中
//   - count ≥ base_rpm + buffer        → 不可调度
//
// 区别：本门对所有 OpenAI 网关平台生效（nvidia / openrouter / tokenrouter 等 API Key 平台）。

type openAIRPMPrefetchContextKeyType struct{}

var openAIRPMPrefetchContextKey = openAIRPMPrefetchContextKeyType{}

func openAIRPMFromPrefetchContext(ctx context.Context, accountID int64) (int, bool) {
	if v, ok := ctx.Value(openAIRPMPrefetchContextKey).(map[int64]int); ok {
		count, found := v[accountID]
		return count, found
	}
	return 0, false
}

// sharedRPMCache 是进程级共享的 RPM 计数缓存。
//
// wire 生成的装配代码通过 NewOpenAIGatewayService 创建实例（构造签名保持不变），
// repository.NewRPMCache 在创建缓存实例时登记到此；OpenAIGatewayService 在未显式
// SetRPMCache 时回退使用它。
var sharedRPMCache atomic.Pointer[RPMCache]

// SetSharedRPMCache 登记进程级共享 RPM 计数缓存（供 OpenAI 网关 RPM 门使用）。
func SetSharedRPMCache(c RPMCache) {
	if c == nil {
		return
	}
	sharedRPMCache.Store(&c)
}

func (s *OpenAIGatewayService) rpmCounterCache() RPMCache {
	if s != nil && s.rpmCache != nil {
		return s.rpmCache
	}
	if p := sharedRPMCache.Load(); p != nil {
		return *p
	}
	return nil
}

// withOpenAIRPMPrefetch 批量预取配置了 base_rpm 的候选账号的本分钟 RPM 计数。
func (s *OpenAIGatewayService) withOpenAIRPMPrefetch(ctx context.Context, accounts []Account) context.Context {
	cache := s.rpmCounterCache()
	if cache == nil {
		return ctx
	}
	var ids []int64
	for i := range accounts {
		if accounts[i].GetBaseRPM() > 0 {
			ids = append(ids, accounts[i].ID)
		}
	}
	if len(ids) == 0 {
		return ctx
	}
	counts, err := cache.GetRPMBatch(ctx, ids)
	if err != nil {
		return ctx // 失败开放
	}
	return context.WithValue(ctx, openAIRPMPrefetchContextKey, counts)
}

// isOpenAIAccountSchedulableForRPM 按 base_rpm 检查 OpenAI 网关账号的 RPM 门。
// isSticky 表示本次调度来自粘性会话命中（黄区仍允许）。
func (s *OpenAIGatewayService) isOpenAIAccountSchedulableForRPM(ctx context.Context, account *Account, isSticky bool) bool {
	if account == nil {
		return false
	}
	baseRPM := account.GetBaseRPM()
	if baseRPM <= 0 {
		return true
	}

	var currentRPM int
	if count, ok := openAIRPMFromPrefetchContext(ctx, account.ID); ok {
		currentRPM = count
	} else if cache := s.rpmCounterCache(); cache != nil {
		if count, err := cache.GetRPM(ctx, account.ID); err == nil {
			currentRPM = count
		}
		// 失败开放：GetRPM 错误时允许调度
	}

	switch account.CheckRPMSchedulability(currentRPM) {
	case WindowCostSchedulable:
		return true
	case WindowCostStickyOnly:
		return isSticky
	case WindowCostNotSchedulable:
		return false
	}
	return true
}

// IncrementOpenAIAccountRPM 递增 OpenAI 网关账号的本分钟请求计数。
// 与 GatewayService.IncrementAccountRPM 相同的 soft-limit 权衡：读取计数与递增之间
// 存在时间窗口，高并发下可能短暂超出 RPM 限制。
func (s *OpenAIGatewayService) IncrementOpenAIAccountRPM(ctx context.Context, account *Account) error {
	if account == nil || account.GetBaseRPM() <= 0 {
		return nil
	}
	cache := s.rpmCounterCache()
	if cache == nil {
		return nil
	}
	_, err := cache.IncrementRPM(ctx, account.ID)
	return err
}
