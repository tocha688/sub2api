//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// 自动默认组（{平台}-default）只接受本平台账号；手工建的归集分组可跨平台。
// 这是同网关池化的配套护栏：池化放开了挂同网关分组，但不能让默认组被污染。
func TestRejectForeignAccountsInDefaultGroups(t *testing.T) {
	ctx := context.Background()
	nvGroup := &Group{ID: 7, Name: "nvidia-default", Platform: "nvidia", Status: StatusActive}
	poolA := &Group{ID: 4, Name: "nvpool_a-default", Platform: "nvpool_a", Status: StatusActive}
	pool := &Group{ID: 3, Name: "归集池", Platform: "openai", Status: StatusActive}
	svc := &adminServiceImpl{groupRepo: &groupRepoStubForAdmin{getByIDByID: map[int64]*Group{
		7: nvGroup, 4: poolA, 3: pool,
	}}}

	t.Run("own default group is allowed", func(t *testing.T) {
		require.NoError(t, svc.rejectForeignAccountsInDefaultGroups(ctx, "nvidia", []int64{7}))
	})

	t.Run("hand-built pool group accepts any same-gateway platform", func(t *testing.T) {
		require.NoError(t, svc.rejectForeignAccountsInDefaultGroups(ctx, "nvidia", []int64{3}))
	})

	t.Run("another platform's default group is rejected", func(t *testing.T) {
		err := svc.rejectForeignAccountsInDefaultGroups(ctx, "nvidia", []int64{4})
		require.Error(t, err)
		require.Contains(t, err.Error(), "ACCOUNT_PLATFORM_DEFAULT_GROUP_MISMATCH")
	})

	t.Run("empty group list is a no-op", func(t *testing.T) {
		require.NoError(t, svc.rejectForeignAccountsInDefaultGroups(ctx, "nvidia", nil))
	})

	t.Run("unknown group id is left to binding validation", func(t *testing.T) {
		require.NoError(t, svc.rejectForeignAccountsInDefaultGroups(ctx, "nvidia", []int64{999}))
	})
}
