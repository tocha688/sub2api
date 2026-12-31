package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"golang.org/x/sync/singleflight"
)

// CustomPlatformRegistry 是自定义平台的运行时注册表。
//
// 读取走 atomic.Value 快照，热路径（账号解析、网关调度、模型清单）不加锁、
// 不查库；写操作（平台管理页的增删改）串行化并立即刷新快照。
//
// 与 setting_service.go 的 panelRateLimitCache 同一模式：进程内缓存 + singleflight
// 合并并发加载，读失败时保留旧快照（stale-while-revalidate）。
type CustomPlatformRegistry struct {
	repo SettingRepository

	mu       sync.Mutex // 串行化写操作，避免并发增删改互相覆盖
	snapshot atomic.Value
	sf       singleflight.Group

	// loaded 标记是否已成功加载过至少一次。未加载时 Lookup 返回未命中，
	// 让 domain 层行为退化为「只有内置平台」，与未启用该功能时一致。
	loaded atomic.Bool
}

// customPlatformSnapshot 是不可变快照，被 atomic.Value 整体替换。
type customPlatformSnapshot struct {
	byID  map[string]*CustomPlatform
	order []*CustomPlatform // 按配置顺序，已过滤 disabled
	// all 保留全部条目（含 disabled），供平台管理页编辑与账号解析使用。
	all []*CustomPlatform
}

// NewCustomPlatformRegistry 创建注册表。repo 用于读写 settings 表。
func NewCustomPlatformRegistry(repo SettingRepository) *CustomPlatformRegistry {
	r := &CustomPlatformRegistry{repo: repo}
	r.snapshot.Store(&customPlatformSnapshot{
		byID: make(map[string]*CustomPlatform),
	})
	return r
}

// Load 从 settings 读取并刷新快照。首次失败返回错误；后续失败只记录日志并
// 保留旧快照，避免一次 DB 抖动清空全部平台配置。
func (r *CustomPlatformRegistry) Load(ctx context.Context) error {
	if r == nil || r.repo == nil {
		return nil
	}
	_, err, _ := r.sf.Do("load", func() (any, error) {
		platforms, loadErr := r.readFromRepo(ctx)
		if loadErr != nil {
			if r.loaded.Load() {
				slog.Warn("custom_platform_registry_load_failed_keep_previous", "error", loadErr)
				return nil, nil
			}
			return nil, loadErr
		}
		r.store(platforms)
		r.loaded.Store(true)
		return nil, nil
	})
	return err
}

// EnsureLoaded 在首次读取时惰性加载。热路径调用方可以在快照为空时触发一次
// 加载，之后都命中缓存。
func (r *CustomPlatformRegistry) EnsureLoaded(ctx context.Context) {
	if r == nil || r.loaded.Load() {
		return
	}
	// 加载失败不阻塞请求：此时按「无自定义平台」处理，与未配置时行为一致。
	if err := r.Load(ctx); err != nil {
		slog.Warn("custom_platform_registry_ensure_loaded_failed", "error", err)
	}
}

// readFromRepo 从 settings 表读取原始 JSON 并解析。
func (r *CustomPlatformRegistry) readFromRepo(ctx context.Context) ([]*CustomPlatform, error) {
	value, err := r.repo.GetValue(ctx, SettingKeyCustomPlatforms)
	if err != nil {
		if errors.Is(err, ErrSettingNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("get custom platforms: %w", err)
	}
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var platforms []*CustomPlatform
	if err := json.Unmarshal([]byte(value), &platforms); err != nil {
		return nil, fmt.Errorf("parse custom platforms: %w", err)
	}
	return platforms, nil
}

// store 构造新快照并原子替换。入参的切片元素会被复制，调用方后续修改不影响快照。
func (r *CustomPlatformRegistry) store(platforms []*CustomPlatform) {
	snap := &customPlatformSnapshot{
		byID:  make(map[string]*CustomPlatform, len(platforms)),
		order: make([]*CustomPlatform, 0, len(platforms)),
		all:   make([]*CustomPlatform, 0, len(platforms)),
	}
	for _, p := range platforms {
		if p == nil || p.ID == "" {
			continue
		}
		cloned := cloneCustomPlatform(p)
		snap.all = append(snap.all, cloned)
		snap.byID[cloned.ID] = cloned
		if cloned.Enabled {
			snap.order = append(snap.order, cloned)
		}
	}
	r.snapshot.Store(snap)
}

func cloneCustomPlatform(p *CustomPlatform) *CustomPlatform {
	out := *p
	if p.DefaultProxyID != nil {
		proxyID := *p.DefaultProxyID
		out.DefaultProxyID = &proxyID
	}
	if len(p.Models) > 0 {
		out.Models = make([]string, len(p.Models))
		copy(out.Models, p.Models)
	}
	if len(p.ModelMapping) > 0 {
		out.ModelMapping = make(map[string]string, len(p.ModelMapping))
		for k, v := range p.ModelMapping {
			out.ModelMapping[k] = v
		}
	}
	return &out
}

func (r *CustomPlatformRegistry) current() *customPlatformSnapshot {
	if r == nil {
		return &customPlatformSnapshot{byID: map[string]*CustomPlatform{}}
	}
	if snap, ok := r.snapshot.Load().(*customPlatformSnapshot); ok && snap != nil {
		return snap
	}
	return &customPlatformSnapshot{byID: map[string]*CustomPlatform{}}
}

// List 返回启用的自定义平台（按配置顺序）。用于拼进平台清单。
func (r *CustomPlatformRegistry) List() []*CustomPlatform {
	snap := r.current()
	out := make([]*CustomPlatform, len(snap.order))
	copy(out, snap.order)
	return out
}

// ListAll 返回全部自定义平台（含 disabled），供平台管理页展示。
func (r *CustomPlatformRegistry) ListAll() []*CustomPlatform {
	snap := r.current()
	out := make([]*CustomPlatform, len(snap.all))
	copy(out, snap.all)
	return out
}

// Lookup 按 ID 查找自定义平台。disabled 的平台同样能被查到——已存在的账号
// 仍需解析端点与模型映射，否则停用平台会连带让存量账号失效。
func (r *CustomPlatformRegistry) Lookup(id string) (*CustomPlatform, bool) {
	snap := r.current()
	p, ok := snap.byID[strings.TrimSpace(id)]
	return p, ok
}

// PlatformSpecs 返回启用的自定义平台对应的清单条目，供 domain 层拼接。
func (r *CustomPlatformRegistry) PlatformSpecs() []domain.PlatformSpec {
	platforms := r.List()
	if len(platforms) == 0 {
		return nil
	}
	out := make([]domain.PlatformSpec, 0, len(platforms))
	for _, p := range platforms {
		out = append(out, p.ToSpec())
	}
	return out
}

// LookupPlatformSpec 返回自定义平台的清单条目（含 disabled）。
func (r *CustomPlatformRegistry) LookupPlatformSpec(id string) (domain.PlatformSpec, bool) {
	p, ok := r.Lookup(id)
	if !ok {
		return domain.PlatformSpec{}, false
	}
	return p.ToSpec(), true
}

// ProviderProfile 返回自定义平台的供应商 profile；非自定义平台返回 nil。
func (r *CustomPlatformRegistry) ProviderProfile(platform string) *ProviderProfile {
	p, ok := r.Lookup(platform)
	if !ok {
		return nil
	}
	return p.ProviderProfile()
}

// DefaultModelMapping 返回自定义平台的默认模型映射；非自定义平台返回 nil。
func (r *CustomPlatformRegistry) DefaultModelMapping(platform string) map[string]string {
	p, ok := r.Lookup(platform)
	if !ok {
		return nil
	}
	return p.DefaultModelMapping()
}

// DefaultModelIDs 返回自定义平台的模型 ID 清单；非自定义平台返回 nil。
func (r *CustomPlatformRegistry) DefaultModelIDs(platform string) []string {
	p, ok := r.Lookup(platform)
	if !ok {
		return nil
	}
	return p.DefaultModelIDs()
}

// ---- 写操作 ----

// Upsert 新增或更新一个自定义平台，并立即刷新快照。
func (r *CustomPlatformRegistry) Upsert(ctx context.Context, platform *CustomPlatform, isCreate bool) error {
	if r == nil || r.repo == nil {
		return errors.New("custom platform registry is not configured")
	}
	if isCreate {
		if err := platform.Validate(); err != nil {
			return err
		}
	} else if err := platform.validateForUpdate(); err != nil {
		// 编辑内置平台对应的覆盖记录（如 tokenrouter / openrouter）时允许同 ID。
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	platforms, err := r.readFromRepo(ctx)
	if err != nil {
		return err
	}
	if isCreate {
		for _, existing := range platforms {
			if existing != nil && existing.ID == platform.ID {
				return fmt.Errorf("platform %q already exists", platform.ID)
			}
		}
	} else {
		found := false
		for i, existing := range platforms {
			if existing != nil && existing.ID == platform.ID {
				platforms[i] = platform
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("platform %q not found", platform.ID)
		}
	}
	if isCreate {
		platforms = append(platforms, platform)
	}
	if err := r.writeToRepo(ctx, platforms); err != nil {
		return err
	}
	r.store(platforms)
	r.loaded.Store(true)
	return nil
}

// Delete 删除一个自定义平台。调用方负责先校验无账号引用。
func (r *CustomPlatformRegistry) Delete(ctx context.Context, id string) error {
	if r == nil || r.repo == nil {
		return errors.New("custom platform registry is not configured")
	}
	id = strings.TrimSpace(id)
	r.mu.Lock()
	defer r.mu.Unlock()

	platforms, err := r.readFromRepo(ctx)
	if err != nil {
		return err
	}
	out := make([]*CustomPlatform, 0, len(platforms))
	found := false
	for _, p := range platforms {
		if p != nil && p.ID == id {
			found = true
			continue
		}
		out = append(out, p)
	}
	if !found {
		return fmt.Errorf("platform %q not found", id)
	}
	if err := r.writeToRepo(ctx, out); err != nil {
		return err
	}
	r.store(out)
	r.loaded.Store(true)
	return nil
}

// writeToRepo 把平台列表序列化写入 settings。空列表写成空数组而非删除键，
// 便于区分「从未配置」与「已清空」。
func (r *CustomPlatformRegistry) writeToRepo(ctx context.Context, platforms []*CustomPlatform) error {
	if platforms == nil {
		platforms = []*CustomPlatform{}
	}
	// 按 ID 排序保证序列化稳定，避免无意义的设置变更触发缓存失效。
	sorted := make([]*CustomPlatform, len(platforms))
	copy(sorted, platforms)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i] == nil {
			return false
		}
		if sorted[j] == nil {
			return true
		}
		return sorted[i].ID < sorted[j].ID
	})
	raw, err := json.Marshal(sorted)
	if err != nil {
		return fmt.Errorf("encode custom platforms: %w", err)
	}
	if err := r.repo.Set(ctx, SettingKeyCustomPlatforms, string(raw)); err != nil {
		return fmt.Errorf("save custom platforms: %w", err)
	}
	return nil
}

// CustomPlatformDefaultModelIDs 返回运行时自定义平台的模型 ID 清单。
// 供 handler 层的 /v1/models 兜底使用；非自定义平台返回 nil。
func CustomPlatformDefaultModelIDs(platform string) []string {
	registry := currentCustomPlatformRegistry()
	if registry == nil {
		return nil
	}
	return registry.DefaultModelIDs(platform)
}
