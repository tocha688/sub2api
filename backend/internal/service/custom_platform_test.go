//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/stretchr/testify/require"
)

// memSettingRepo 是 SettingRepository 的内存实现，只覆盖自定义平台用到的读写。
type memSettingRepo struct {
	mu      sync.Mutex
	values  map[string]string
	failGet bool
	failSet bool
}

func newMemSettingRepo() *memSettingRepo {
	return &memSettingRepo{values: make(map[string]string)}
}

func (r *memSettingRepo) Get(_ context.Context, key string) (*Setting, error) {
	v, err := r.GetValue(context.Background(), key)
	if err != nil {
		return nil, err
	}
	return &Setting{Key: key, Value: v}, nil
}

func (r *memSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failGet {
		return "", errors.New("boom")
	}
	v, ok := r.values[key]
	if !ok {
		return "", ErrSettingNotFound
	}
	return v, nil
}

func (r *memSettingRepo) Set(_ context.Context, key, value string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failSet {
		return errors.New("boom")
	}
	r.values[key] = value
	return nil
}

func (r *memSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := r.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (r *memSettingRepo) SetMultiple(_ context.Context, settings map[string]string) error {
	for k, v := range settings {
		r.values[k] = v
	}
	return nil
}

func (r *memSettingRepo) GetAll(_ context.Context) (map[string]string, error) {
	out := make(map[string]string, len(r.values))
	for k, v := range r.values {
		out[k] = v
	}
	return out, nil
}

func (r *memSettingRepo) Delete(_ context.Context, key string) error {
	delete(r.values, key)
	return nil
}

// TestCustomPlatformValidate 覆盖 ID 规则、保留字与字段规范化。
func TestCustomPlatformValidate(t *testing.T) {
	t.Run("accepts a well formed platform and normalizes fields", func(t *testing.T) {
		p := &CustomPlatform{
			ID:          "  NVIDIA  ",
			DisplayName: "  NVIDIA NIM ",
			BaseURL:     "  https://integrate.api.nvidia.com/v1 ",
			Models:      []string{" m1 ", "", "m2", "m1"},
		}
		require.NoError(t, p.Validate())
		require.Equal(t, "nvidia", p.ID)
		require.Equal(t, "NVIDIA NIM", p.DisplayName)
		require.Equal(t, "https://integrate.api.nvidia.com/v1", p.BaseURL)
		require.Equal(t, []string{"m1", "m2"}, p.Models, "去空白、去空项、去重且保留顺序")
		require.Equal(t, string(domain.PlatformGatewayOpenAI), p.Gateway, "gateway 缺省为 openai")
	})

	t.Run("rejects invalid ids", func(t *testing.T) {
		for _, id := range []string{"", "A", "1abc", "has space", "with-dash", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
			p := &CustomPlatform{ID: id, DisplayName: "x", BaseURL: "https://a.b"}
			require.Error(t, p.Validate(), "id %q should be rejected", id)
		}
	})

	t.Run("rejects built-in platform ids", func(t *testing.T) {
		for _, id := range []string{PlatformOpenAI, PlatformAnthropic, PlatformCline, PlatformComposite} {
			p := &CustomPlatform{ID: id, DisplayName: "x", BaseURL: "https://a.b"}
			require.Error(t, p.Validate(), "built-in id %q must be reserved", id)
		}
	})

	t.Run("rejects unsupported gateway and bad base url", func(t *testing.T) {
		p := &CustomPlatform{ID: "acme", DisplayName: "x", BaseURL: "https://a.b", Gateway: "gemini"}
		require.Error(t, p.Validate())

		p2 := &CustomPlatform{ID: "acme", DisplayName: "x", BaseURL: "ftp://a.b"}
		require.Error(t, p2.Validate())
	})

	t.Run("rejects default test model outside the declared catalog", func(t *testing.T) {
		p := &CustomPlatform{
			ID: "acme", DisplayName: "x", BaseURL: "https://a.b",
			Models: []string{"m1"}, DefaultTestModel: "m2",
		}
		require.Error(t, p.Validate())
	})
}

// TestCustomPlatformProviderProfile 确认 profile 只登记 Chat Completions 端点。
func TestCustomPlatformProviderProfile(t *testing.T) {
	p := &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://api.acme.test/v1",
		Models: []string{"m1"}, Enabled: true,
	}
	profile := p.ProviderProfile()
	require.NotNil(t, profile)
	require.Equal(t, AccountModePayG, profile.DefaultMode)
	require.Equal(t, "https://api.acme.test/v1", profile.DefaultBaseURL(AccountModePayG, APIProtocolChatCompletions))
	require.False(t, profile.SupportsProtocol(AccountModePayG, APIProtocolResponses),
		"自定义平台不提供原生 Responses 端点，应走协议转换")
	require.False(t, profile.SupportsProtocol(AccountModePayG, APIProtocolAnthropic))
}

// TestCustomPlatformDefaultModelMapping 覆盖「模型清单 → 恒等映射」与显式映射优先级。
func TestCustomPlatformDefaultModelMapping(t *testing.T) {
	t.Run("models become an identity whitelist", func(t *testing.T) {
		p := &CustomPlatform{Models: []string{"m1", "m2"}}
		mapping := p.DefaultModelMapping()
		require.Equal(t, map[string]string{"m1": "m1", "m2": "m2"}, mapping)
	})

	t.Run("explicit mapping wins over models", func(t *testing.T) {
		p := &CustomPlatform{
			Models:       []string{"alias"},
			ModelMapping: map[string]string{"alias": "upstream-model"},
		}
		mapping := p.DefaultModelMapping()
		require.Equal(t, map[string]string{"alias": "upstream-model"}, mapping)
	})

	t.Run("no models means no restriction", func(t *testing.T) {
		p := &CustomPlatform{}
		require.Nil(t, p.DefaultModelMapping())
	})
}

// TestCustomPlatformRegistryLifecycle 覆盖加载、增删改与快照刷新。
func TestCustomPlatformRegistryLifecycle(t *testing.T) {
	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Load(context.Background()))
	require.Empty(t, registry.List())

	ctx := context.Background()
	platform := &CustomPlatform{
		ID: "nvidia", DisplayName: "NVIDIA NIM",
		BaseURL: "https://integrate.api.nvidia.com/v1",
		Models:  []string{"deepseek-ai/deepseek-r1"},
		Enabled: true,
	}
	require.NoError(t, registry.Upsert(ctx, platform, true))

	got, ok := registry.Lookup("nvidia")
	require.True(t, ok)
	require.Equal(t, "NVIDIA NIM", got.DisplayName)
	require.Len(t, registry.List(), 1)

	// 重复创建应被拒绝，且错误信息不应误报为「与内置平台冲突」。
	err := registry.Upsert(ctx, platform, true)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "built-in platform",
		"重复创建同名自定义平台不应被误判为与内置平台冲突")

	// 更新生效且快照立即刷新。
	updated := *platform
	updated.DisplayName = "NVIDIA"
	require.NoError(t, registry.Upsert(ctx, &updated, false))
	got, _ = registry.Lookup("nvidia")
	require.Equal(t, "NVIDIA", got.DisplayName)

	// 停用后不再出现在启用清单中，但仍可解析（存量账号依赖）。
	disabled := updated
	disabled.Enabled = false
	require.NoError(t, registry.Upsert(ctx, &disabled, false))
	require.Empty(t, registry.List())
	_, ok = registry.Lookup("nvidia")
	require.True(t, ok, "disabled platform must still resolve for existing accounts")

	// 删除后彻底消失。
	require.NoError(t, registry.Delete(ctx, "nvidia"))
	_, ok = registry.Lookup("nvidia")
	require.False(t, ok)
	require.Error(t, registry.Delete(ctx, "nvidia"))
}

// TestCustomPlatformRegistryKeepsSnapshotOnLoadFailure 确认读失败不清空已有配置。
func TestCustomPlatformRegistryKeepsSnapshotOnLoadFailure(t *testing.T) {
	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	ctx := context.Background()

	require.NoError(t, registry.Upsert(ctx, &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
	}, true))
	require.Len(t, registry.List(), 1)

	repo.failGet = true
	require.NoError(t, registry.Load(ctx), "已成功加载过时，读失败不应返回错误")
	require.Len(t, registry.List(), 1, "读失败必须保留旧快照")
}

// TestCustomPlatformRegistryPersistsJSON 确认写入 settings 的是可回读的 JSON 数组。
func TestCustomPlatformRegistryPersistsJSON(t *testing.T) {
	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	ctx := context.Background()
	require.NoError(t, registry.Upsert(ctx, &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b",
		Models: []string{"m1"}, Enabled: true,
	}, true))

	raw, err := repo.GetValue(ctx, SettingKeyCustomPlatforms)
	require.NoError(t, err)
	var decoded []*CustomPlatform
	require.NoError(t, json.Unmarshal([]byte(raw), &decoded))
	require.Len(t, decoded, 1)
	require.Equal(t, "acme", decoded[0].ID)

	// 新注册表能从同一份配置恢复。
	second := NewCustomPlatformRegistry(repo)
	require.NoError(t, second.Load(ctx))
	_, ok := second.Lookup("acme")
	require.True(t, ok)
}

// TestInitCustomPlatformsDrivesDomain 确认注入后 domain 层立即看到自定义平台。
func TestInitCustomPlatformsDrivesDomain(t *testing.T) {
	// 每个用例结束后恢复为「无自定义平台」，避免影响同包其它测试。
	t.Cleanup(func() { InitCustomPlatforms(nil) })

	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	ctx := context.Background()
	require.NoError(t, registry.Upsert(ctx, &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
	}, true))

	InitCustomPlatforms(registry)

	require.True(t, domain.IsConcretePlatform("acme"))
	require.True(t, domain.UsesOpenAIGateway("acme"), "自定义平台一律走 OpenAI 网关")
	spec, ok := domain.LookupPlatform("acme")
	require.True(t, ok)
	require.Equal(t, "Acme", spec.DisplayName)
	require.Contains(t, domain.ConcretePlatformIDs(), "acme")
	require.Contains(t, AllowedQuotaPlatforms(), "acme")

	profile := LookupProviderProfile("acme")
	require.NotNil(t, profile, "自定义平台应解析出供应商 profile")

	// 恢复后不再可见。
	InitCustomPlatforms(nil)
	require.False(t, domain.IsConcretePlatform("acme"))
}

// TestCustomPlatformBuiltinIDOverrideRecord 覆盖「与内置平台同 ID 的平台记录」：
// 历史数据载入的记录可编辑（平台管理里编辑内置平台，如 tokenrouter），
// 编辑后默认出口代理为 IP 池轮换；记录优先于内置默认定义；新建仍禁止占用内置 ID。
func TestCustomPlatformBuiltinIDOverrideRecord(t *testing.T) {
	t.Cleanup(func() { InitCustomPlatforms(nil) })

	repo := newMemSettingRepo()
	ctx := context.Background()
	require.NoError(t, repo.Set(ctx, SettingKeyCustomPlatforms,
		`[{"id":"tokenrouter","display_name":"TokenRouter","base_url":"https://api.tokenrouter.com/v1","gateway":"openai","models":["openai/gpt-5"],"enabled":true}]`))
	registry := NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Load(ctx))

	// 新建占用内置 ID 仍被拒绝。
	err := registry.Upsert(ctx, &CustomPlatform{
		ID: "tokenrouter", DisplayName: "x", BaseURL: "https://a.b",
	}, true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "reserved by a built-in platform")

	// 更新已有记录放行；未指定 default_proxy_mode 时默认 IP 池轮换。
	updated := &CustomPlatform{
		ID: "tokenrouter", DisplayName: "TokenRouter", BaseURL: "https://api.tokenrouter.com/v1",
		Models: []string{"openai/gpt-5"}, Enabled: true,
	}
	require.NoError(t, registry.Upsert(ctx, updated, false))
	got, ok := registry.Lookup("tokenrouter")
	require.True(t, ok)
	require.Equal(t, PlatformDefaultProxyModeRotate, got.DefaultProxyMode)

	InitCustomPlatforms(registry)
	// 平台记录优先于内置定义：domain 清单与 provider profile 取平台配置。
	spec, ok := domain.LookupPlatform("tokenrouter")
	require.True(t, ok)
	require.Equal(t, "TokenRouter", spec.DisplayName)
	profile := LookupProviderProfile("tokenrouter")
	require.NotNil(t, profile)
	require.Equal(t, "https://api.tokenrouter.com/v1", profile.DefaultBaseURL(AccountModePayG, APIProtocolChatCompletions))
}

// TestCustomPlatformAccountDefaults 覆盖平台默认值注入到账号创建输入。
func TestCustomPlatformAccountDefaults(t *testing.T) {
	t.Cleanup(func() { InitCustomPlatforms(nil) })

	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	ctx := context.Background()

	priority := 7
	multiplier := 0.5
	loadFactor := 3
	probe := true
	require.NoError(t, registry.Upsert(ctx, &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
		DefaultConcurrency:        12,
		DefaultPriority:           &priority,
		DefaultRateMultiplier:     &multiplier,
		DefaultLoadFactor:         &loadFactor,
		DefaultBaseRPM:            60,
		DefaultProbeEnabled:       &probe,
		DefaultPoolModeRetryCount: 5,
		Notes:                     "平台备注",
	}, true))
	InitCustomPlatforms(registry)

	t.Run("fills every empty field", func(t *testing.T) {
		input := &CreateAccountInput{Platform: "acme"}
		applyCustomPlatformDefaults(input)
		require.Equal(t, 12, input.Concurrency)
		require.Equal(t, 7, input.Priority)
		require.NotNil(t, input.RateMultiplier)
		require.Equal(t, 0.5, *input.RateMultiplier)
		require.NotNil(t, input.LoadFactor)
		require.Equal(t, 3, *input.LoadFactor)
		require.NotNil(t, input.ProbeEnabled)
		require.True(t, *input.ProbeEnabled)
		require.Equal(t, 60, input.Extra["base_rpm"])
		require.NotNil(t, input.Notes)
		require.Equal(t, "平台备注", *input.Notes)
		require.Equal(t, 5, input.Credentials["pool_mode_retry_count"])
	})

	t.Run("platform values override account-level duplicates", func(t *testing.T) {
		own := 9.0
		ownNotes := "账号自己的备注"
		input := &CreateAccountInput{
			Platform:       "acme",
			Concurrency:    3,
			Priority:       1,
			RateMultiplier: &own,
			Extra:          map[string]any{"base_rpm": 5},
			Notes:          &ownNotes,
			Credentials:    map[string]any{"pool_mode_retry_count": 2},
		}
		applyCustomPlatformDefaults(input)
		require.Equal(t, 12, input.Concurrency, "并发以平台配置为准")
		require.Equal(t, 7, input.Priority, "优先级以平台配置为准")
		require.Equal(t, 0.5, *input.RateMultiplier, "倍率以平台配置为准")
		require.Equal(t, 60, input.Extra["base_rpm"], "RPM 以平台配置为准")
		require.Equal(t, "账号自己的备注", *input.Notes, "备注属账号信息，保留账号自己的值")
		require.Equal(t, 5, input.Credentials["pool_mode_retry_count"], "池重试次数以平台配置为准")
	})

	t.Run("built-in platform is untouched", func(t *testing.T) {
		input := &CreateAccountInput{Platform: PlatformOpenAI}
		applyCustomPlatformDefaults(input)
		require.Zero(t, input.Concurrency)
		require.Nil(t, input.RateMultiplier)
	})
}

// TestUpdateServiceDisabledForCustomBuilds 确认带后缀的版本号会关闭上游更新检查。
func TestUpdateServiceDisabledForCustomBuilds(t *testing.T) {
	svc := NewUpdateService(nil, nil, "0.2.23-platform", "release")
	svc.SetUpdatesDisabled(true)

	info, err := svc.CheckUpdate(context.Background(), true)
	require.NoError(t, err)
	require.False(t, info.HasUpdate, "自定义构建不应报告可更新")
	require.Equal(t, "0.2.23-platform", info.CurrentVersion)

	require.ErrorIs(t, svc.PerformUpdate(context.Background()), ErrNoUpdateAvailable,
		"自定义构建禁止在线替换二进制")
}

// TestCustomPlatformModelPricing 覆盖平台定价的校验与匹配。
func TestCustomPlatformModelPricing(t *testing.T) {
	price := func(v float64) *float64 { return &v }

	t.Run("validates and stamps platform", func(t *testing.T) {
		p := &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
			ModelPricing: []ChannelModelPricing{
				{Models: []string{" m1 ", "m2"}, InputPrice: price(0.5), OutputPrice: price(1.5)},
			},
		}
		require.NoError(t, p.Validate())
		require.Equal(t, "acme", p.ModelPricing[0].Platform, "平台定价条目的平台由平台 ID 决定")
		require.Equal(t, []string{"m1", "m2"}, p.ModelPricing[0].Models)
	})

	t.Run("rejects empty model list", func(t *testing.T) {
		p := &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
			ModelPricing: []ChannelModelPricing{{Models: nil}},
		}
		require.Error(t, p.Validate())
	})

	t.Run("exact and wildcard match", func(t *testing.T) {
		p := &CustomPlatform{
			ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
			ModelPricing: []ChannelModelPricing{
				{Models: []string{"glm-*"}, InputPrice: price(1)},
				{Models: []string{"nemotron-3-ultra"}, InputPrice: price(9)},
			},
		}
		require.NoError(t, p.Validate())
		exact := p.ModelPricingFor("nemotron-3-ultra")
		require.NotNil(t, exact)
		require.Equal(t, 9.0, *exact.InputPrice)
		wild := p.ModelPricingFor("glm-5.3-flash")
		require.NotNil(t, wild)
		require.Equal(t, 1.0, *wild.InputPrice)
		require.Nil(t, p.ModelPricingFor("other-model"))
	})

	// 平台页的「全部模型统一价」写入的就是 `*`；它必须能和个别模型的例外价并存，
	// 且精确模型名优先——渠道定价的「任何覆盖都算冲突」规则在这里不适用。
	t.Run("catch-all star coexists with exact exceptions and loses to them", func(t *testing.T) {
		p := &CustomPlatform{
			ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true,
			ModelPricing: []ChannelModelPricing{
				{Models: []string{"*"}, InputPrice: price(0.2), OutputPrice: price(0.4)},
				{Models: []string{"Meta/Llama-3.3"}, InputPrice: price(5)},
			},
		}
		require.NoError(t, p.Validate())
		exception := p.ModelPricingFor("meta/llama-3.3")
		require.NotNil(t, exception)
		require.Equal(t, 5.0, *exception.InputPrice)
		for _, model := range []string{"z-ai/glm-5.3-flash", "qwen/qwen3-235b-a22b", "anything-else"} {
			got := p.ModelPricingFor(model)
			require.NotNil(t, got, model)
			require.Equal(t, 0.2, *got.InputPrice, model)
			require.Equal(t, 0.4, *got.OutputPrice, model)
		}
	})

	t.Run("rejects duplicate exact model across entries", func(t *testing.T) {
		p := &CustomPlatform{
			ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true,
			ModelPricing: []ChannelModelPricing{
				{Models: []string{"m1"}, InputPrice: price(1)},
				{Models: []string{"M1 "}, InputPrice: price(2)},
			},
		}
		err := p.Validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "priced more than once")
	})

	t.Run("rejects overlapping wildcards", func(t *testing.T) {
		p := &CustomPlatform{
			ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true,
			ModelPricing: []ChannelModelPricing{
				{Models: []string{"*"}, InputPrice: price(1)},
				{Models: []string{"meta/*"}, InputPrice: price(2)},
			},
		}
		err := p.Validate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "overlap")
	})

	t.Run("still rejects bad prices in platform pricing", func(t *testing.T) {
		p := &CustomPlatform{
			ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true,
			ModelPricing: []ChannelModelPricing{
				{Models: []string{"*"}, InputPrice: price(-1)},
			},
		}
		require.Error(t, p.Validate())
	})
}

// TestPlatformPricingPrecedence 确认平台层定价低于分组、高于模型目录。
func TestPlatformPricingPrecedence(t *testing.T) {
	t.Cleanup(func() { InitCustomPlatforms(nil) })

	repo := newMemSettingRepo()
	registry := NewCustomPlatformRegistry(repo)
	ctx := context.Background()
	price := func(v float64) *float64 { return &v }

	require.NoError(t, registry.Upsert(ctx, &CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
		ModelPricing: []ChannelModelPricing{
			{Models: []string{"m1"}, InputPrice: price(0.5), OutputPrice: price(1.5)},
		},
	}, true))
	InitCustomPlatforms(registry)

	// 用真实 BillingService，平台/分组分支不会走到模型目录，但仍需非 nil 兜底。
	billing := NewBillingService(nil, nil)
	resolver := NewModelPricingResolver(nil, billing)

	t.Run("platform pricing applies when group has none", func(t *testing.T) {
		resolved := resolver.Resolve(ctx, PricingInput{
			Model: "m1",
			Group: &Group{Platform: "acme"},
		})
		require.Equal(t, PricingSourcePlatform, resolved.Source)
	})

	t.Run("group pricing wins over platform", func(t *testing.T) {
		group := &Group{
			Platform: "acme",
			ModelPricing: []ChannelModelPricing{
				{Models: []string{"m1"}, InputPrice: price(9), OutputPrice: price(9)},
			},
		}
		resolved := resolver.Resolve(ctx, PricingInput{Model: "m1", Group: group})
		require.Equal(t, PricingSourceGroup, resolved.Source, "分组定价优先于平台定价")
	})

	t.Run("no platform pricing falls through", func(t *testing.T) {
		resolved := resolver.Resolve(ctx, PricingInput{
			Model: "unpriced-model",
			Group: &Group{Platform: "acme"},
		})
		require.NotEqual(t, PricingSourcePlatform, resolved.Source)
	})

	t.Run("composite group skips platform layer", func(t *testing.T) {
		resolved := resolver.Resolve(ctx, PricingInput{
			Model: "m1",
			Group: &Group{Platform: PlatformComposite},
		})
		require.NotEqual(t, PricingSourcePlatform, resolved.Source,
			"composite 分组没有单一平台，不应命中平台层定价")
	})

	t.Run("explicit platform input is honored", func(t *testing.T) {
		resolved := resolver.Resolve(ctx, PricingInput{
			Model:    "m1",
			Group:    &Group{Platform: PlatformComposite},
			Platform: "acme",
		})
		require.Equal(t, PricingSourcePlatform, resolved.Source,
			"composite 分组传入已解析目标平台时应命中平台层定价")
	})
}

// TestBuildChatCompletionsEndpoint 覆盖 base_url 归一化的三种常见写法。
func TestBuildChatCompletionsEndpoint(t *testing.T) {
	cases := map[string]string{
		"https://integrate.api.nvidia.com/v1":         "https://integrate.api.nvidia.com/v1/chat/completions",
		"https://api.example.com":                     "https://api.example.com/v1/chat/completions",
		"https://api.example.com/v1/":                 "https://api.example.com/v1/chat/completions",
		"https://api.example.com/v1/chat/completions": "https://api.example.com/v1/chat/completions",
	}
	for input, want := range cases {
		require.Equal(t, want, buildChatCompletionsEndpoint(input), "input %q", input)
	}
}

// TestDedupeModelIDs 确认模型清单去重保序。
func TestDedupeModelIDs(t *testing.T) {
	require.Equal(t,
		[]string{"a", "b", "c"},
		dedupeModelIDs([]string{"a", "b", "a", "c", "b"}))
}

// TestExtractUpstreamError 覆盖上游错误响应的解析。
func TestExtractUpstreamError(t *testing.T) {
	require.Equal(t, "model not found",
		extractUpstreamError([]byte(`{"error":{"message":"model not found","type":"invalid_request"}}`), 404))
	require.Equal(t, "plain text",
		extractUpstreamError([]byte(`plain text`), 500))
	require.Equal(t, "HTTP 502",
		extractUpstreamError([]byte(``), 502))
}
