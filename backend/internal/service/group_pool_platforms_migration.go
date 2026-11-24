package service

import (
	"context"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// SettingKeyGroupPoolPlatformsMigrated 是 pool_platforms 一次性迁移的完成标记。
// 迁移从旧 account_groups 绑定反推每个分组并入的平台；只在标记缺失时执行一次，
// 之后管理员在界面上改平台列表，重跑也不会被旧绑定覆盖。
const SettingKeyGroupPoolPlatformsMigrated = "group_pool_platforms_migrated"

// GroupPoolPlatformsMigrator 把旧「账号挂分组」的绑定关系翻译成新模型
// 「分组勾选平台」的声明：每个分组的 pool_platforms = 已绑定账号的平台集合 - 主平台。
//
// 迁移后行为保持不变：调度、计数改为按声明的平台集合直查，得到与
// 旧 join 行 ∩ 同网关扩宽 完全一致的成员。跨网关的脏绑定（历史误操作）
// 无法用 pool_platforms 表达，会被丢弃并留日志——它们本来也调度不到。
type GroupPoolPlatformsMigrator struct {
	settingRepo SettingRepository
	groupRepo   GroupPoolPlatformStore
}

// NewGroupPoolPlatformsMigrator 创建迁移器。
func NewGroupPoolPlatformsMigrator(settingRepo SettingRepository, groupRepo GroupPoolPlatformStore) *GroupPoolPlatformsMigrator {
	return &GroupPoolPlatformsMigrator{settingRepo: settingRepo, groupRepo: groupRepo}
}

// Run 执行一次性迁移（幂等：标记存在时直接返回）。
func (m *GroupPoolPlatformsMigrator) Run(ctx context.Context) error {
	if m == nil || m.settingRepo == nil || m.groupRepo == nil {
		return nil
	}
	if _, err := m.settingRepo.GetValue(ctx, SettingKeyGroupPoolPlatformsMigrated); err == nil {
		return nil
	} else if err != ErrSettingNotFound {
		return fmt.Errorf("read migration flag: %w", err)
	}

	groups, err := m.groupRepo.ListAllIncludingDeleted(ctx)
	if err != nil {
		return fmt.Errorf("list groups for pool_platforms migration: %w", err)
	}
	for _, g := range groups {
		bound, err := m.groupRepo.DistinctBoundAccountPlatforms(ctx, g.ID)
		if err != nil {
			return fmt.Errorf("load bound platforms for group %d: %w", g.ID, err)
		}
		pools := make([]string, 0, len(bound))
		for _, p := range bound {
			if p == g.Platform {
				continue
			}
			if !domain.SameGateway(p, g.Platform) {
				logger.LegacyPrintf("service.group_pool_platforms",
					"migration: drop cross-gateway binding group=%d(%s) platform=%s", g.ID, g.Name, p)
				continue
			}
			pools = append(pools, p)
		}
		if g.PoolPlatforms == nil && len(pools) == 0 {
			// 没有并入平台：仍写空切片，把 NULL 变成明确的「已迁移」。
			pools = []string{}
		}
		if g.PoolPlatforms == nil || !equalStringSlices(g.PoolPlatforms, pools) {
			if err := m.groupRepo.UpdatePoolPlatforms(ctx, g.ID, NormalizePoolPlatformsList(pools)); err != nil {
				return fmt.Errorf("update pool platforms for group %d: %w", g.ID, err)
			}
		}
	}

	if err := m.settingRepo.Set(ctx, SettingKeyGroupPoolPlatformsMigrated, "1"); err != nil {
		return fmt.Errorf("set migration flag: %w", err)
	}
	logger.LegacyPrintf("service.group_pool_platforms", "migration done: %d groups", len(groups))
	return nil
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
