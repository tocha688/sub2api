package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// SettingKeyCustomPlatforms 是自定义平台配置在 settings 表中的键。
// 值为 JSON 数组（[]CustomPlatform），由平台管理页维护。
const SettingKeyCustomPlatforms = "custom_platforms"

// 平台默认出口代理模式（CustomPlatform.DefaultProxyMode）。
const (
	// PlatformDefaultProxyModeNone 不使用代理，账号直连。
	PlatformDefaultProxyModeNone = "none"
	// PlatformDefaultProxyModeSpecified 使用 DefaultProxyID 指定的代理。
	PlatformDefaultProxyModeSpecified = "specified"
	// PlatformDefaultProxyModePool 从 IP 池（启用且未过期的代理）自动选择，最少使用优先。
	PlatformDefaultProxyModePool = "pool"
	// PlatformDefaultProxyModeRotate IP 池轮换（默认）：每次上游请求从 IP 池
	// （启用且未过期的代理）轮换选择一个出口代理。
	PlatformDefaultProxyModeRotate = "rotate"
)

// CustomPlatform 是运行时可增删改的平台配置。
//
// 设计约束：自定义平台一律经 OpenAI 网关转发（Gateway 恒为 openai），只提供
// Chat Completions 端点——与内置的 Cline 形态一致，因此不需要 responses /
// anthropic 原生端点，也不需要任何平台专属代码。
//
// 模型清单有两种表达方式，二选一或并用：
//   - Models：上游模型 ID 白名单。账号未配置 model_mapping 时按「模型名→自身」
//     生成默认映射，等价于只允许这些模型。
//   - ModelMapping：显式别名映射（客户端模型名 → 上游模型名），优先级高于 Models。
type CustomPlatform struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	BaseURL     string `json:"base_url"`
	// Gateway 目前只允许 "openai"。保留字段是为了未来扩展（如 Gemini 兼容端点）。
	Gateway string `json:"gateway"`
	// Models 是上游模型 ID 清单，按展示顺序。
	Models []string `json:"models,omitempty"`
	// ModelMapping 是客户端模型名 → 上游模型名的映射，优先级高于 Models。
	ModelMapping map[string]string `json:"model_mapping,omitempty"`
	// DefaultTestModel 是管理端连接测试未指定模型时使用的模型。
	DefaultTestModel string `json:"default_test_model,omitempty"`
	// Enabled 为 false 时该平台不出现在平台清单中，但已存在的账号仍可解析。
	Enabled bool `json:"enabled"`

	// ---- 账号默认值 ----
	// 账号创建时只填名字 + key，下列字段留空则继承平台配置。账号上显式填写
	// 的值优先，因此单个账号仍可单独调优。

	// DefaultConcurrency 是新建账号的并发上限；0 表示沿用系统默认。
	DefaultConcurrency int `json:"default_concurrency,omitempty"`
	// DefaultPriority 是新建账号的调度优先级；nil 表示沿用系统默认（0）。
	DefaultPriority *int `json:"default_priority,omitempty"`
	// DefaultRateMultiplier 是新建账号的倍率；nil 表示沿用系统默认（1）。
	DefaultRateMultiplier *float64 `json:"default_rate_multiplier,omitempty"`
	// DefaultLoadFactor 是新建账号的负载系数；nil 表示沿用系统默认。
	DefaultLoadFactor *int `json:"default_load_factor,omitempty"`
	// DefaultBaseRPM 是新建账号的每分钟请求上限；0 表示不限制。
	DefaultBaseRPM int `json:"default_base_rpm,omitempty"`
	// DefaultProbeEnabled 控制新建账号是否默认开启上游倍率探测。
	DefaultProbeEnabled *bool `json:"default_probe_enabled,omitempty"`
	// DefaultPoolModeRetryCount 是池模式同账号重试次数的默认值，写入新建账号的
	// credentials.pool_mode_retry_count；0 表示不设置（账号沿用系统默认 3）。
	DefaultPoolModeRetryCount int `json:"default_pool_mode_retry_count,omitempty"`
	// DefaultMinRequestIntervalSeconds 是同一账号（Key）两次上游请求之间的最小间隔（秒）。
	// 0 表示不限制；运行时按平台配置生效，改平台配置对所有账号立即生效。
	DefaultMinRequestIntervalSeconds int `json:"default_min_request_interval_seconds,omitempty"`
	// DefaultQuotaResetSeconds 是「额度用尽（402 Payment Required）」后的处理方式：
	//   - 0  = 不处理（沿用现状：池模式跳过，非池模式标记错误）
	//   - -1 = 直接停止（永久标记错误，需人工恢复）
	//   - >0 = 临时停调到 now + 该秒数，到期自动恢复（如 5h=18000、24h=86400、7d=604800）
	DefaultQuotaResetSeconds int `json:"default_quota_reset_seconds,omitempty"`
	// DefaultProxyMode 控制该平台全部账号的出口代理（账号不再单独绑定代理）：
	//   - "rotate"（默认）：IP 池轮换，每次上游请求在 IP 池（启用且未过期的代理）间轮换出口
	//   - "pool"：从 IP 池（启用且未过期的代理）自动选择，最少使用优先
	//   - "specified"：使用 DefaultProxyID 指定的代理
	//   - "none"：不使用代理，账号直连
	DefaultProxyMode string `json:"default_proxy_mode,omitempty"`
	// DefaultProxyID 是 DefaultProxyMode=specified 时绑定的代理 ID。
	DefaultProxyID *int64 `json:"default_proxy_id,omitempty"`
	// Notes 是平台备注；账号创建时继承为账号备注（账号上已填写的优先）。
	Notes string `json:"notes,omitempty"`

	// ---- 平台级定价 ----
	// ModelPricing 是平台层模型定价。解析顺序为
	// 平台 → 分组 → 渠道 → LiteLLM → Fallback，平台层是最低优先级的显式配置：
	// 分组或渠道为该模型单独定价时以它们为准，否则使用这里的价格。
	//
	// 复用 ChannelModelPricing 结构（含区间、分时、多档倍率），因此计费路径
	// 与分组/渠道定价完全一致，无需额外适配。
	ModelPricing []ChannelModelPricing `json:"model_pricing,omitempty"`
}

// platformIDPattern 限制自定义平台 ID 的形态：小写字母开头，只含小写字母、
// 数字和下划线，长度 2-32。与 ent/schema/user_platform_quota.go 的 MaxLen(32)
// 保持一致，避免通过校验却在落库时失败。
var platformIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,31}$`)

// reservedPlatformIDs 是编译期内置平台标识，自定义平台不得占用。
// 只用 BuiltinPlatforms 而非 Platforms：后者已包含运行时自定义平台，
// 会让「重复创建同名自定义平台」被误报为「与内置平台冲突」。
func reservedPlatformIDs() map[string]struct{} {
	specs := domain.BuiltinPlatforms()
	out := make(map[string]struct{}, len(specs)+1)
	for _, spec := range specs {
		out[spec.ID] = struct{}{}
	}
	// composite 不是具体平台，但同样不能作为自定义平台 ID。
	out[domain.PlatformComposite] = struct{}{}
	return out
}

// Validate 校验并规范化自定义平台配置。返回的错误面向管理端，可直接展示。
func (p *CustomPlatform) Validate() error {
	return p.validate(false)
}

// validateForUpdate 校验更新已有平台记录：允许与内置平台同 ID 的覆盖记录。
//
// 平台管理里保存的平台记录是用户可编辑的权威配置；同 ID 的内置平台只是编译期
// 默认定义（如 openrouter / tokenrouter），编辑这些平台就是更新它们的覆盖记录，
// 不能因为 ID 与内置平台重名而被拒绝。新建平台仍禁止占用内置平台 ID。
func (p *CustomPlatform) validateForUpdate() error {
	return p.validate(true)
}

// EffectiveProxyMode 返回生效的出口代理模式：历史记录（默认值改为 IP 池轮换之前保存）
// 没有写 default_proxy_mode 字段，按默认的 IP 池轮换处理。
func (p *CustomPlatform) EffectiveProxyMode() string {
	if p == nil {
		return PlatformDefaultProxyModeNone
	}
	if mode := strings.ToLower(strings.TrimSpace(p.DefaultProxyMode)); mode != "" {
		return mode
	}
	return PlatformDefaultProxyModeRotate
}

func (p *CustomPlatform) validate(allowBuiltinID bool) error {
	if p == nil {
		return errors.New("platform is required")
	}
	p.ID = strings.TrimSpace(strings.ToLower(p.ID))
	p.DisplayName = strings.TrimSpace(p.DisplayName)
	p.BaseURL = strings.TrimSpace(p.BaseURL)
	p.Gateway = strings.TrimSpace(strings.ToLower(p.Gateway))
	p.DefaultTestModel = strings.TrimSpace(p.DefaultTestModel)
	p.Notes = strings.TrimSpace(p.Notes)
	p.DefaultProxyMode = strings.ToLower(strings.TrimSpace(p.DefaultProxyMode))
	if p.DefaultProxyMode == "" {
		p.DefaultProxyMode = PlatformDefaultProxyModeRotate
	}
	switch p.DefaultProxyMode {
	case PlatformDefaultProxyModeNone:
		p.DefaultProxyID = nil
	case PlatformDefaultProxyModeSpecified:
		if p.DefaultProxyID == nil || *p.DefaultProxyID <= 0 {
			return errors.New("default_proxy_id is required when default_proxy_mode is specified")
		}
	case PlatformDefaultProxyModePool, PlatformDefaultProxyModeRotate:
		p.DefaultProxyID = nil
	default:
		return errors.New("default_proxy_mode must be one of: none, specified, pool, rotate")
	}

	if !platformIDPattern.MatchString(p.ID) {
		return fmt.Errorf("platform id must match %s (lowercase letters, digits, underscore; 2-32 chars)", platformIDPattern.String())
	}
	// 更新已存在的同 ID 覆盖记录（平台管理里的内置平台配置）时跳过保留 ID 检查。
	if !allowBuiltinID {
		if _, reserved := reservedPlatformIDs()[p.ID]; reserved {
			return fmt.Errorf("platform id %q is reserved by a built-in platform", p.ID)
		}
	}
	if p.DisplayName == "" {
		return errors.New("display name is required")
	}
	if len(p.DisplayName) > 100 {
		return errors.New("display name must be at most 100 characters")
	}
	if p.BaseURL == "" {
		return errors.New("base url is required")
	}
	if !strings.HasPrefix(p.BaseURL, "http://") && !strings.HasPrefix(p.BaseURL, "https://") {
		return errors.New("base url must start with http:// or https://")
	}
	if p.Gateway == "" {
		p.Gateway = string(domain.PlatformGatewayOpenAI)
	}
	if p.Gateway != string(domain.PlatformGatewayOpenAI) {
		return fmt.Errorf("gateway %q is not supported for custom platforms (only %q)", p.Gateway, domain.PlatformGatewayOpenAI)
	}

	// 规范化模型清单：去空白、去空项、去重，保留首次出现顺序。
	if len(p.Models) > 0 {
		seen := make(map[string]struct{}, len(p.Models))
		models := make([]string, 0, len(p.Models))
		for _, model := range p.Models {
			model = strings.TrimSpace(model)
			if model == "" {
				continue
			}
			if _, ok := seen[model]; ok {
				continue
			}
			seen[model] = struct{}{}
			models = append(models, model)
		}
		p.Models = models
	}
	// 规范化映射：去掉空键与空值。
	if len(p.ModelMapping) > 0 {
		mapping := make(map[string]string, len(p.ModelMapping))
		for from, to := range p.ModelMapping {
			from = strings.TrimSpace(from)
			to = strings.TrimSpace(to)
			if from == "" || to == "" {
				continue
			}
			mapping[from] = to
		}
		p.ModelMapping = mapping
	}
	if p.DefaultTestModel != "" && len(p.ModelMapping) == 0 && len(p.Models) > 0 {
		// 默认测试模型不在清单内会让「测试连接」必然失败，提前拒绝。
		if _, ok := p.modelSet()[p.DefaultTestModel]; !ok {
			return fmt.Errorf("default test model %q is not in the model list", p.DefaultTestModel)
		}
	}
	// 留空就自动选一个：否则账号页的「测试连接」会回落到内置的 gpt-5.4，
	// 在这些上游必然失败，新手会以为是自己加的 Key 有问题。
	p.DefaultTestModel = p.EffectiveDefaultTestModel()

	// 账号默认值校验：拒绝负数，避免把非法配置写进账号。
	if p.DefaultConcurrency < 0 {
		return errors.New("default_concurrency must be >= 0")
	}
	if p.DefaultPriority != nil && *p.DefaultPriority < 0 {
		return errors.New("default_priority must be >= 0")
	}
	if p.DefaultRateMultiplier != nil && *p.DefaultRateMultiplier < 0 {
		return errors.New("default_rate_multiplier must be >= 0")
	}
	if p.DefaultLoadFactor != nil && *p.DefaultLoadFactor < 0 {
		return errors.New("default_load_factor must be >= 0")
	}
	if p.DefaultBaseRPM < 0 {
		return errors.New("default_base_rpm must be >= 0")
	}
	if p.DefaultPoolModeRetryCount < 0 || p.DefaultPoolModeRetryCount > maxPoolModeRetryCount {
		return fmt.Errorf("default_pool_mode_retry_count must be between 0 and %d", maxPoolModeRetryCount)
	}
	if p.DefaultMinRequestIntervalSeconds < 0 || p.DefaultMinRequestIntervalSeconds > 3600 {
		return errors.New("default_min_request_interval_seconds must be between 0 and 3600")
	}
	if p.DefaultQuotaResetSeconds < -1 || p.DefaultQuotaResetSeconds > 604800 {
		return errors.New("default_quota_reset_seconds must be between -1 and 604800")
	}
	if len(p.Notes) > 500 {
		return errors.New("notes must be at most 500 characters")
	}

	// 平台定价校验：复用分组定价的校验规则（模型非空、价格有限且非负）。
	for i := range p.ModelPricing {
		entry := &p.ModelPricing[i]
		entry.ID = 0
		entry.ChannelID = 0
		// 平台定价按平台归属，不接受跨平台的 entry。
		entry.Platform = p.ID
		models := make([]string, 0, len(entry.Models))
		for _, model := range entry.Models {
			if trimmed := strings.TrimSpace(model); trimmed != "" {
				models = append(models, trimmed)
			}
		}
		if len(models) == 0 {
			return errors.New("model_pricing entry requires at least one model")
		}
		entry.Models = models
	}
	if err := validatePlatformPricingPatterns(p.ModelPricing); err != nil {
		return fmt.Errorf("model_pricing: %w", err)
	}
	if err := validatePricingEntryContents(p.ModelPricing); err != nil {
		return fmt.Errorf("model_pricing: %w", err)
	}
	return nil
}

// validatePlatformPricingPatterns 校验平台定价里模型模式之间的关系。
//
// 与渠道/分组定价的区别：允许「通配符 + 被它覆盖的精确模型名」并存。
// 「全部模型一个统一价，个别模型例外」是平台页最常见的配法，而 ModelPricingFor
// 本身就是精确优先、再取第一个命中的通配符，结果没有歧义。
//
// 仍然拒绝：同一个精确模型出现在两条定价里（不知道该用哪条），以及互相覆盖的
// 通配符（谁生效取决于书写顺序）。
func validatePlatformPricingPatterns(pricing []ChannelModelPricing) error {
	seenExact := make(map[string]struct{})
	var wildcards []modelEntry
	for i := range pricing {
		for _, model := range pricing[i].Models {
			entry := toPricingModelEntry(model)
			if !entry.wildcard {
				if _, dup := seenExact[entry.prefix]; dup {
					return infraerrors.BadRequest("MODEL_PATTERN_CONFLICT",
						fmt.Sprintf("model %q is priced more than once", model))
				}
				seenExact[entry.prefix] = struct{}{}
				continue
			}
			for _, existing := range wildcards {
				if conflictsBetween(existing, entry) {
					return infraerrors.BadRequest("MODEL_PATTERN_CONFLICT",
						fmt.Sprintf("wildcards '%s' and '%s' overlap", existing.pattern, entry.pattern))
				}
			}
			wildcards = append(wildcards, entry)
		}
	}
	return nil
}

// ModelPricingFor 返回匹配指定模型的平台定价条目；未配置时返回 nil。
//
// 匹配规则与分组定价一致（matchGroupModelPricing）：先精确匹配，再通配符。
func (p *CustomPlatform) ModelPricingFor(model string) *ChannelModelPricing {
	if p == nil || len(p.ModelPricing) == 0 {
		return nil
	}
	model = normalizeChannelPricingModelName(model)
	var wildcard *ChannelModelPricing
	for i := range p.ModelPricing {
		entry := &p.ModelPricing[i]
		for _, pattern := range entry.Models {
			normalized := normalizeChannelPricingModelName(pattern)
			if normalized == model {
				clone := entry.Clone()
				return &clone
			}
			if wildcard == nil && strings.HasSuffix(normalized, "*") &&
				strings.HasPrefix(model, strings.TrimSuffix(normalized, "*")) {
				clone := entry.Clone()
				wildcard = &clone
			}
		}
	}
	return wildcard
}

// modelSet 返回模型清单的集合视图（含映射的客户端侧键）。
func (p *CustomPlatform) modelSet() map[string]struct{} {
	out := make(map[string]struct{}, len(p.Models)+len(p.ModelMapping))
	for _, model := range p.Models {
		out[model] = struct{}{}
	}
	for from := range p.ModelMapping {
		out[from] = struct{}{}
	}
	return out
}

// ToSpec 转换为平台清单条目。自定义平台恒为 OpenAI 网关、非国产供应商，
// 且不登记定价目录 provider（无 LiteLLM 对应条目）。
func (p *CustomPlatform) ToSpec() domain.PlatformSpec {
	return domain.PlatformSpec{
		ID:          p.ID,
		DisplayName: p.DisplayName,
		Gateway:     domain.PlatformGateway(p.Gateway),
	}
}

// ProviderProfile 按自定义平台配置构造多协议供应商 profile，使该平台获得
// 默认端点解析、连接测试默认模型与 OpenAI 网关归属判定。
//
// 只登记 Chat Completions 端点：缺失 responses / anthropic 条目时，网关自动
// 走协议转换（与内置 Cline 行为一致）。
func (p *CustomPlatform) ProviderProfile() *ProviderProfile {
	if p == nil || p.BaseURL == "" {
		return nil
	}
	return &ProviderProfile{
		Platform:         p.ID,
		DefaultMode:      AccountModePayG,
		DefaultTestModel: p.EffectiveDefaultTestModel(),
		Routing:          ProviderRoutingByInbound,
		Modes: map[string]ProviderEndpoints{
			AccountModePayG: {
				BaseURLs: map[string]string{
					APIProtocolChatCompletions: p.BaseURL,
				},
			},
		},
	}
}

// EffectiveDefaultTestModel 返回「测试连接」用的模型。平台没配就取清单里第一个像对话
// 模型的——存量平台不用重新保存也能生效，不会再回落到内置的 gpt-5.4。
func (p *CustomPlatform) EffectiveDefaultTestModel() string {
	if p == nil {
		return ""
	}
	if p.DefaultTestModel != "" {
		return p.DefaultTestModel
	}
	if len(p.Models) > 0 {
		return pickDefaultTestModel(p.Models, p.ModelMapping)
	}
	// 只配了映射（比如去前缀）：映射左侧的客户端名就是全部可用模型。
	names := make([]string, 0, len(p.ModelMapping))
	for from := range p.ModelMapping {
		if from = strings.TrimSpace(from); from != "" {
			names = append(names, from)
		}
	}
	sort.Strings(names)
	return pickDefaultTestModel(names, nil)
}

// nonChatModelHints 出现在模型名里就基本不是对话模型（向量、审核、音视频、OCR 等），
// 拿它发 chat completions 测「连接」必然失败。
var nonChatModelHints = []string{
	"embed", "guard", "rerank", "classif", "pii", "detector", "safety", "moderation",
	"video", "audio", "tts", "asr", "translate", "whisper", "clip", "ocr", "depth",
	"segment", "image", "reward", "codec", "speech",
}

// pickDefaultTestModel 按清单顺序取第一个名字里没有非对话特征的模型；
// 它若是某个映射的目标，就返回映射左侧（客户端侧）的名字。
func pickDefaultTestModel(models []string, mapping map[string]string) string {
	if len(models) == 0 {
		return ""
	}
	isChatModel := func(model string) bool {
		lower := strings.ToLower(model)
		for _, hint := range nonChatModelHints {
			if strings.Contains(lower, hint) {
				return false
			}
		}
		return true
	}
	pick := models[0]
	for _, model := range models {
		if isChatModel(model) {
			pick = model
			break
		}
	}
	for from, to := range mapping {
		if strings.EqualFold(strings.TrimSpace(to), pick) {
			return from
		}
	}
	return pick
}

// DefaultModelMapping 返回账号未配置 model_mapping 时使用的平台默认映射。
// 显式映射优先；否则把模型清单展开为「模型名→自身」的恒等映射。
// 两者都为空时返回 nil（表示不限制模型）。
func (p *CustomPlatform) DefaultModelMapping() map[string]string {
	if p == nil {
		return nil
	}
	if len(p.ModelMapping) > 0 {
		out := make(map[string]string, len(p.ModelMapping))
		for from, to := range p.ModelMapping {
			out[from] = to
		}
		return out
	}
	if len(p.Models) == 0 {
		return nil
	}
	out := make(map[string]string, len(p.Models))
	for _, model := range p.Models {
		out[model] = model
	}
	return out
}

// DefaultModelIDs 返回可以直接发给上游去测试的模型名：有清单用清单（上游名），
// 只配了映射时用映射的目标。
func (p *CustomPlatform) DefaultModelIDs() []string {
	if p == nil {
		return nil
	}
	if len(p.Models) > 0 {
		out := make([]string, len(p.Models))
		copy(out, p.Models)
		return out
	}
	if len(p.ModelMapping) > 0 {
		// 只配了映射时，要测的是映射右侧（上游模型名）：左侧是给客户端看的别名，
		// 直接发给上游会得到一堆「模型不存在」的假失败。
		seen := make(map[string]struct{}, len(p.ModelMapping))
		out := make([]string, 0, len(p.ModelMapping))
		for _, to := range p.ModelMapping {
			if to = strings.TrimSpace(to); to == "" {
				continue
			}
			if _, ok := seen[to]; ok {
				continue
			}
			seen[to] = struct{}{}
			out = append(out, to)
		}
		sort.Strings(out)
		return out
	}
	return nil
}

// applyCustomPlatformDefaults 把平台配置的账号默认值写进账号创建输入。
//
// 账号级配置已删除：并发 / 优先级 / 倍率 / 负载系数 / base_rpm / 探测开关 /
// 池模式重试次数一律以平台配置为准（未配置回退系统默认），请求里携带的同名
// 账号级字段会被覆盖忽略。只有账号专属信息（名称/备注）保留账号自己的值。
func applyCustomPlatformDefaults(input *CreateAccountInput) {
	if input == nil {
		return
	}
	registry := currentCustomPlatformRegistry()
	if registry == nil {
		return
	}
	platform, ok := registry.Lookup(input.Platform)
	if !ok || platform == nil {
		return
	}

	input.Concurrency = platform.DefaultConcurrency
	if platform.DefaultPriority != nil {
		input.Priority = *platform.DefaultPriority
	} else {
		input.Priority = 0
	}
	if platform.DefaultRateMultiplier != nil {
		value := *platform.DefaultRateMultiplier
		input.RateMultiplier = &value
	} else {
		input.RateMultiplier = nil
	}
	if platform.DefaultLoadFactor != nil {
		value := *platform.DefaultLoadFactor
		input.LoadFactor = &value
	} else {
		input.LoadFactor = nil
	}
	if platform.DefaultProbeEnabled != nil {
		value := *platform.DefaultProbeEnabled
		input.ProbeEnabled = &value
	} else {
		input.ProbeEnabled = nil
	}
	if platform.Notes != "" && (input.Notes == nil || strings.TrimSpace(*input.Notes) == "") {
		notes := platform.Notes
		input.Notes = &notes
	}
	if input.Extra == nil {
		input.Extra = make(map[string]any, 1)
	}
	if platform.DefaultBaseRPM > 0 {
		input.Extra["base_rpm"] = platform.DefaultBaseRPM
	} else {
		delete(input.Extra, "base_rpm")
	}
	if input.Credentials == nil {
		input.Credentials = make(map[string]any, 1)
	}
	if platform.DefaultPoolModeRetryCount > 0 {
		input.Credentials["pool_mode_retry_count"] = platform.DefaultPoolModeRetryCount
	} else {
		delete(input.Credentials, "pool_mode_retry_count")
	}
}

// AccountDefaults 返回平台配置的账号设置（并发/优先级/倍率/负载系数/base_rpm/
// 探测开关/池模式重试次数）。未配置的字段返回零值，表示回退系统默认。
// 平台是这些设置的唯一来源：新建账号、请求期生效、存量账号同步都读它。
func (p *CustomPlatform) AccountDefaults() PlatformAccountDefaults {
	if p == nil {
		return PlatformAccountDefaults{}
	}
	return PlatformAccountDefaults{
		Concurrency:        p.DefaultConcurrency,
		Priority:           p.DefaultPriority,
		RateMultiplier:     p.DefaultRateMultiplier,
		LoadFactor:         p.DefaultLoadFactor,
		BaseRPM:            p.DefaultBaseRPM,
		ProbeEnabled:       p.DefaultProbeEnabled,
		PoolModeRetryCount: p.DefaultPoolModeRetryCount,
	}
}

// PlatformAccountDefaultsSyncer 是账号仓储的可选扩展：把平台级账号设置写入该平台
// 已存在的全部账号（实现见 repository.accountRepository）。
type PlatformAccountDefaultsSyncer interface {
	SyncPlatformAccountDefaults(ctx context.Context, platform string, defaults PlatformAccountDefaults) (int64, error)
}

// accountDefaults 返回平台配置的账号默认值；全部未配置时返回 nil，
// 让平台清单条目保持精简（内置平台不带该字段）。
func (p *CustomPlatform) accountDefaults() *PlatformAccountDefaults {
	if p == nil {
		return nil
	}
	hasAny := p.DefaultConcurrency > 0 ||
		p.DefaultPriority != nil ||
		p.DefaultRateMultiplier != nil ||
		p.DefaultLoadFactor != nil ||
		p.DefaultBaseRPM > 0 ||
		p.DefaultProbeEnabled != nil ||
		p.DefaultPoolModeRetryCount > 0
	if !hasAny {
		return nil
	}
	return &PlatformAccountDefaults{
		Concurrency:        p.DefaultConcurrency,
		Priority:           p.DefaultPriority,
		RateMultiplier:     p.DefaultRateMultiplier,
		LoadFactor:         p.DefaultLoadFactor,
		BaseRPM:            p.DefaultBaseRPM,
		ProbeEnabled:       p.DefaultProbeEnabled,
		PoolModeRetryCount: p.DefaultPoolModeRetryCount,
	}
}

// rejectForeignAccountsInDefaultGroups 拒绝把账号挂进「别的平台的自动默认组」。
//
// 默认组的命名约定是 {平台}-default（见 admin_account.go 的自动绑定逻辑），
// 它是某平台专属的落点。同网关池化允许账号挂同网关的任意手工分组，但默认组
// 混入其他平台账号属于配置错误，会让「每平台一个默认池」失去意义。
func (s *adminServiceImpl) rejectForeignAccountsInDefaultGroups(ctx context.Context, accountPlatform string, groupIDs []int64) error {
	if s.groupRepo == nil || len(groupIDs) == 0 {
		return nil
	}
	for _, groupID := range groupIDs {
		group, err := s.groupRepo.GetByIDLite(ctx, groupID)
		if err != nil {
			// 查不到的分组交给后续的绑定校验去报错，这里不重复。
			continue
		}
		if group.Platform == accountPlatform {
			continue
		}
		if group.Name != group.Platform+"-default" {
			continue
		}
		return infraerrors.BadRequest(
			"ACCOUNT_PLATFORM_DEFAULT_GROUP_MISMATCH",
			fmt.Sprintf("group %q is the default group of platform %q; accounts of platform %q cannot be bound to it", group.Name, group.Platform, accountPlatform),
		)
	}
	return nil
}
