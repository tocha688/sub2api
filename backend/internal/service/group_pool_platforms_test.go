package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// —— 校验与平台集合 ——

func TestValidatePoolPlatforms(t *testing.T) {
	require.NoError(t, ValidatePoolPlatforms(PlatformOpenAI, nil))
	require.NoError(t, ValidatePoolPlatforms(PlatformOpenAI, []string{"cline"}), "同网关的内置平台可并入")

	require.ErrorContains(t, ValidatePoolPlatforms(PlatformOpenAI, []string{PlatformComposite}), "composite")
	require.ErrorContains(t, ValidatePoolPlatforms(PlatformOpenAI, []string{PlatformOpenAI}), "主平台")
	require.ErrorContains(t, ValidatePoolPlatforms(PlatformOpenAI, []string{PlatformAnthropic}), "不同网关")
	// antigravity 走独立网关（Antigravity Gateway），与 anthropic 不同网关：
	// 历史上的「混合调度」是内部机制，不由 pool_platforms 表达。
	require.ErrorContains(t, ValidatePoolPlatforms(PlatformAnthropic, []string{PlatformAntigravity}), "不同网关")
	require.ErrorContains(t, ValidatePoolPlatforms(PlatformAnthropic, []string{PlatformTypeSafe}), "不同网关", "TypeSafe 被排除出池化")
}

func TestGroupPlatformSet(t *testing.T) {
	g := &Group{Platform: PlatformOpenAI, PoolPlatforms: []string{"nvidia", "nvidia", " "}}
	require.Equal(t, []string{PlatformOpenAI, "nvidia"}, g.GroupPlatformSet())
	require.Nil(t, (*Group)(nil).GroupPlatformSet())
}

func TestNormalizePoolPlatformsList(t *testing.T) {
	require.Equal(t, []string{"a", "b"}, NormalizePoolPlatformsList([]string{" a", "b", "a", ""}))
	require.NotNil(t, NormalizePoolPlatformsList(nil), "nil 归一为空切片，落库不再是 NULL")
}

// —— 一次性迁移 ——
// 迁移必须把线上真实形态（openai 主平台 + nvidia 账号的归集池）原样翻译成 pool_platforms。

type fakeSettingRepoForMigration struct {
	values map[string]string
}

func (f *fakeSettingRepoForMigration) Get(ctx context.Context, key string) (*Setting, error) {
	v, err := f.GetValue(ctx, key)
	if err != nil {
		return nil, err
	}
	return &Setting{Key: key, Value: v}, nil
}
func (f *fakeSettingRepoForMigration) GetValue(_ context.Context, key string) (string, error) {
	v, ok := f.values[key]
	if !ok {
		return "", ErrSettingNotFound
	}
	return v, nil
}
func (f *fakeSettingRepoForMigration) Set(_ context.Context, key, value string) error {
	f.values[key] = value
	return nil
}
func (f *fakeSettingRepoForMigration) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := f.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}
func (f *fakeSettingRepoForMigration) SetMultiple(_ context.Context, settings map[string]string) error {
	for k, v := range settings {
		f.values[k] = v
	}
	return nil
}
func (f *fakeSettingRepoForMigration) Delete(_ context.Context, key string) error {
	delete(f.values, key)
	return nil
}
func (f *fakeSettingRepoForMigration) GetAll(_ context.Context) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range f.values {
		out[k] = v
	}
	return out, nil
}

type fakePoolStore struct {
	groups  []Group
	bound   map[int64][]string // groupID -> 绑定账号平台
	updated map[int64][]string // groupID -> 写入的 pool_platforms
	removed []string
}

func (f *fakePoolStore) ListAllIncludingDeleted(context.Context) ([]Group, error) {
	return f.groups, nil
}
func (f *fakePoolStore) DistinctBoundAccountPlatforms(_ context.Context, groupID int64) ([]string, error) {
	return f.bound[groupID], nil
}
func (f *fakePoolStore) UpdatePoolPlatforms(_ context.Context, groupID int64, platforms []string) error {
	f.updated[groupID] = platforms
	return nil
}
func (f *fakePoolStore) RemovePlatformFromAllPools(_ context.Context, platform string) error {
	f.removed = append(f.removed, platform)
	return nil
}

func TestGroupPoolPlatformsMigration(t *testing.T) {
	// nvidia 是运行时自定义平台：要让 SameGateway 认识它，先注册进 domain。
	registry := NewCustomPlatformRegistry(newMemSettingRepo())
	require.NoError(t, registry.Load(context.Background()))
	require.NoError(t, registry.Upsert(context.Background(), &CustomPlatform{
		ID: "nvidia", DisplayName: "NVIDIA NIM", BaseURL: "https://integrate.api.nvidia.com/v1", Enabled: true,
	}, true))
	InitCustomPlatforms(registry)
	t.Cleanup(func() { InitCustomPlatforms(nil) })

	store := &fakePoolStore{
		groups: []Group{
			{ID: 5, Name: "英伟达", Platform: PlatformOpenAI},                                    // 线上的归集池：openai 主平台 + nvidia 账号
			{ID: 7, Name: "nvidia-default", Platform: "nvidia"},                               // 平台默认组：只有本平台账号
			{ID: 8, Name: "脏数据", Platform: PlatformOpenAI},                                    // 跨网关脏绑定应被丢弃
			{ID: 9, Name: "已声明", Platform: PlatformOpenAI, PoolPlatforms: []string{"nvidia"}}, // 与绑定一致，不重写
		},
		bound: map[int64][]string{
			5: {PlatformOpenAI, "nvidia"},
			7: {"nvidia"},
			8: {PlatformOpenAI, PlatformGemini},
			9: {PlatformOpenAI, "nvidia"},
		},
		updated: map[int64][]string{},
	}
	settings := &fakeSettingRepoForMigration{values: map[string]string{}}

	require.NoError(t, NewGroupPoolPlatformsMigrator(settings, store).Run(context.Background()))
	require.Equal(t, []string{"nvidia"}, store.updated[5], "归集池从绑定反推出 pool_platforms=[nvidia]")
	require.Equal(t, []string{}, store.updated[7], "没有并入平台的写空切片")
	require.Empty(t, store.updated[8], "跨网关脏绑定被丢弃")
	require.NotContains(t, store.updated, 9, "已一致的不重写")

	require.Equal(t, "1", settings.values[SettingKeyGroupPoolPlatformsMigrated], "完成标记写入")

	// 幂等：再跑一次不产生任何新的写入。
	before := map[int64][]string{}
	for k, v := range store.updated {
		before[k] = v
	}
	require.NoError(t, NewGroupPoolPlatformsMigrator(settings, store).Run(context.Background()))
	require.Equal(t, before, store.updated)
}

func TestGroupPoolPlatformsMigrationSkipsWhenFlagExists(t *testing.T) {
	store := &fakePoolStore{groups: []Group{{ID: 5, Platform: PlatformOpenAI}}, bound: map[int64][]string{5: {"nvidia"}}, updated: map[int64][]string{}}
	settings := &fakeSettingRepoForMigration{values: map[string]string{SettingKeyGroupPoolPlatformsMigrated: "1"}}
	require.NoError(t, NewGroupPoolPlatformsMigrator(settings, store).Run(context.Background()))
	require.Empty(t, store.updated, "标记存在时不迁移")
}

func TestGroupPoolPlatformsMigrationPropagatesStoreError(t *testing.T) {
	settings := &fakeSettingRepoForMigration{values: map[string]string{}}
	m := NewGroupPoolPlatformsMigrator(settings, &failingPoolStore{})
	require.Error(t, m.Run(context.Background()))
}

type failingPoolStore struct{ fakePoolStore }

func (failingPoolStore) ListAllIncludingDeleted(context.Context) ([]Group, error) {
	return nil, errors.New("db down")
}
