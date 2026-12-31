package domain

// 平台清单：平台的单一数据来源。"所有平台"类列表（分组平台、用户额度、组合
// 路由目标、调度快照、定价匹配等）与"某网关族"类列表都从这里派生；新增平台
// 登记一条即可在这些位置生效，无需逐处修改或新增数据库约束迁移。
//
// 依赖具体实现的能力（OAuth、渠道监控、余额 / Coding Plan 探测、用量窗口、
// Codex 模型目录等）仍由各自的代码显式列出，不在此处声明。

// PlatformGateway 标识平台请求由哪个网关服务处理。
type PlatformGateway string

const (
	// PlatformGatewayAnthropic 由 GatewayService 处理（Claude Messages 协议，以及 TypeSafe 的 /v1/systemone）。
	PlatformGatewayAnthropic PlatformGateway = "anthropic"
	// PlatformGatewayOpenAI 由 OpenAIGatewayService 处理（OpenAI、Grok 与多协议 API Key 供应商）。
	PlatformGatewayOpenAI PlatformGateway = "openai"
	// PlatformGatewayGemini 由 Gemini 兼容网关处理。
	PlatformGatewayGemini PlatformGateway = "gemini"
	// PlatformGatewayAntigravity 由 Antigravity 网关处理。
	PlatformGatewayAntigravity PlatformGateway = "antigravity"
)

// PlatformSpec 描述一个具体（非 composite）平台。
type PlatformSpec struct {
	ID          string          `json:"id"`
	DisplayName string          `json:"display_name"`
	Gateway     PlatformGateway `json:"gateway"`
	// CNProvider 标识国产单一厂商（Kimi / 智谱 / DeepSeek / MiniMax），共享国产
	// 供应商的余额 / Coding Plan 等能力。
	CNProvider bool `json:"cn_provider"`
	// LiteLLMProvider 是定价目录中的 provider 名；空表示不支持从定价目录同步模型。
	LiteLLMProvider string `json:"litellm_provider,omitempty"`
}

// platformList 的顺序即平台的展示顺序。
var platformList = []PlatformSpec{
	{ID: PlatformAnthropic, DisplayName: "Anthropic", Gateway: PlatformGatewayAnthropic, LiteLLMProvider: "anthropic"},
	{ID: PlatformOpenAI, DisplayName: "OpenAI", Gateway: PlatformGatewayOpenAI, LiteLLMProvider: "openai"},
	{ID: PlatformGemini, DisplayName: "Gemini", Gateway: PlatformGatewayGemini, LiteLLMProvider: "gemini"},
	{ID: PlatformAntigravity, DisplayName: "Antigravity", Gateway: PlatformGatewayAntigravity, LiteLLMProvider: "anthropic"},
	{ID: PlatformGrok, DisplayName: "Grok", Gateway: PlatformGatewayOpenAI, LiteLLMProvider: "xai"},
	{ID: PlatformKimi, DisplayName: "Kimi", Gateway: PlatformGatewayOpenAI, CNProvider: true, LiteLLMProvider: "moonshot"},
	{ID: PlatformZhipu, DisplayName: "Zhipu GLM", Gateway: PlatformGatewayOpenAI, CNProvider: true, LiteLLMProvider: "zhipu"},
	{ID: PlatformDeepseek, DisplayName: "DeepSeek", Gateway: PlatformGatewayOpenAI, CNProvider: true, LiteLLMProvider: "deepseek"},
	{ID: PlatformMiniMax, DisplayName: "MiniMax", Gateway: PlatformGatewayOpenAI, CNProvider: true, LiteLLMProvider: "minimax"},
	{ID: PlatformOpenCodeGo, DisplayName: "OpenCode", Gateway: PlatformGatewayOpenAI, LiteLLMProvider: "opencode-go"},
	{ID: PlatformTypeSafe, DisplayName: "TypeSafe / Jev", Gateway: PlatformGatewayAnthropic, LiteLLMProvider: "typesafe"},
	{ID: PlatformCommandCode, DisplayName: "Command Code", Gateway: PlatformGatewayOpenAI},
	{ID: PlatformCline, DisplayName: "Cline", Gateway: PlatformGatewayOpenAI},
	{ID: PlatformAMDTokenLab, DisplayName: "AMD Token Lab", Gateway: PlatformGatewayOpenAI},
	{ID: PlatformNVIDIANIM, DisplayName: "NVIDIA NIM", Gateway: PlatformGatewayOpenAI},
	{ID: PlatformOpenRouter, DisplayName: "OpenRouter", Gateway: PlatformGatewayOpenAI},
	{ID: PlatformTokenRouter, DisplayName: "TokenRouter", Gateway: PlatformGatewayOpenAI},
	{ID: PlatformMoonMath, DisplayName: "MoonMath", Gateway: PlatformGatewayOpenAI},
}

var platformIndex = func() map[string]int {
	index := make(map[string]int, len(platformList))
	for i, spec := range platformList {
		index[spec.ID] = i
	}
	return index
}()

// customPlatformList / customPlatformLookup 是运行时自定义平台的数据源，
// 由 service 层在启动时通过 SetCustomPlatformSource 注入。未注入时（含全部
// 单元测试）为 nil，行为与只有内置平台时完全一致。
//
// 用函数注入而非直接持有切片，是为了让调用方每次都能拿到最新快照：
// service 层的注册表持有 atomic.Value 缓存，设置变更后立即生效。
var (
	customPlatformList   func() []PlatformSpec
	customPlatformLookup func(id string) (PlatformSpec, bool)
)

// SetCustomPlatformSource 注入运行时自定义平台数据源。传 nil 恢复为仅内置平台。
// 只应在进程启动阶段调用一次；之后通过注入的函数读取，无需再调用本函数。
func SetCustomPlatformSource(list func() []PlatformSpec, lookup func(string) (PlatformSpec, bool)) {
	customPlatformList = list
	customPlatformLookup = lookup
}

// BuiltinPlatforms 返回编译期登记的内置平台（不含运行时自定义平台）。
// 平台管理页据此区分「内置只读」与「自定义可编辑」。
func BuiltinPlatforms() []PlatformSpec {
	out := make([]PlatformSpec, len(platformList))
	copy(out, platformList)
	return out
}

// IsBuiltinPlatform 报告 id 是否为编译期登记的内置平台。
func IsBuiltinPlatform(id string) bool {
	_, ok := platformIndex[id]
	return ok
}

// Platforms 返回全部具体平台（副本），按展示顺序：内置平台在前，自定义平台追加在后。
//
// 与内置平台同 ID 的平台记录（平台管理里编辑过的内置平台，如 tokenrouter）
// 覆盖对应内置条目：平台记录是用户可修改的权威配置，内置登记只是编译期默认值。
func Platforms() []PlatformSpec {
	out := make([]PlatformSpec, len(platformList))
	copy(out, platformList)
	if customPlatformList == nil {
		return out
	}
	extra := customPlatformList()
	if len(extra) == 0 {
		return out
	}
	overrides := make(map[string]PlatformSpec, len(extra))
	for _, spec := range extra {
		overrides[spec.ID] = spec
	}
	for i, spec := range out {
		if override, ok := overrides[spec.ID]; ok {
			out[i] = override
			delete(overrides, spec.ID)
		}
	}
	seen := make(map[string]struct{}, len(out)+len(extra))
	for _, spec := range out {
		seen[spec.ID] = struct{}{}
	}
	for _, spec := range extra {
		if _, ok := seen[spec.ID]; ok {
			continue
		}
		out = append(out, spec)
	}
	return out
}

// LookupPlatform 返回具体平台的登记信息；composite 与未知值返回 false。
// 平台管理里保存的同 ID 平台记录优先，未命中时回退内置登记。
func LookupPlatform(id string) (PlatformSpec, bool) {
	if customPlatformLookup != nil {
		if spec, ok := customPlatformLookup(id); ok {
			return spec, true
		}
	}
	if i, ok := platformIndex[id]; ok {
		return platformList[i], true
	}
	return PlatformSpec{}, false
}

// IsConcretePlatform 报告 id 是否为已登记的具体平台（不含 composite）。
func IsConcretePlatform(id string) bool {
	if _, ok := platformIndex[id]; ok {
		return true
	}
	if customPlatformLookup == nil {
		return false
	}
	_, ok := customPlatformLookup(id)
	return ok
}

// IsGroupPlatform 报告 id 是否可作为分组平台（具体平台或 composite）。
func IsGroupPlatform(id string) bool {
	return id == PlatformComposite || IsConcretePlatform(id)
}

// ConcretePlatformIDs 返回全部具体平台标识，按展示顺序。
func ConcretePlatformIDs() []string {
	return PlatformIDsWhere(func(PlatformSpec) bool { return true })
}

// PlatformIDsWhere 返回满足条件的具体平台标识，按展示顺序。
func PlatformIDsWhere(match func(PlatformSpec) bool) []string {
	specs := Platforms()
	out := make([]string, 0, len(specs))
	for _, spec := range specs {
		if match(spec) {
			out = append(out, spec.ID)
		}
	}
	return out
}

// compositePrecedenceHead 是组合分组查找顺序的固定前缀（历史顺序：Gemini 先于 OpenAI）。
var compositePrecedenceHead = []string{PlatformAnthropic, PlatformGemini, PlatformOpenAI}

// CompositePrecedencePlatformIDs 返回按平台依次回退时的顺序：组合分组在请求目标
// 解析前逐平台查找定价 / 模型映射（先命中者生效）、拼接默认模型列表，以及调度快照
// 遍历。沿用历史顺序 anthropic、gemini、openai，其余按展示顺序，新登记的平台追加在末尾。
func CompositePrecedencePlatformIDs() []string {
	specs := Platforms()
	out := make([]string, 0, len(specs))
	seen := make(map[string]struct{}, len(specs))
	for _, id := range compositePrecedenceHead {
		if IsConcretePlatform(id) {
			out = append(out, id)
			seen[id] = struct{}{}
		}
	}
	for _, spec := range specs {
		if _, ok := seen[spec.ID]; !ok {
			out = append(out, spec.ID)
		}
	}
	return out
}

// UsesOpenAIGateway 报告平台是否由 OpenAI 网关处理。
func UsesOpenAIGateway(id string) bool {
	spec, ok := LookupPlatform(id)
	return ok && spec.Gateway == PlatformGatewayOpenAI
}

// IsCNProviderPlatform 报告平台是否为国产单一厂商。
func IsCNProviderPlatform(id string) bool {
	spec, ok := LookupPlatform(id)
	return ok && spec.CNProvider
}

// gatewayPoolingExcluded 列出虽与某平台同网关、但不参与「同网关池化」的平台。
// TypeSafe 挂在 Anthropic 网关下，但走独立的 /v1/systemone 协议，
// 与普通 Anthropic 账号不共享请求路径，拉进池子只会被准入过滤丢弃。
var gatewayPoolingExcluded = map[string]struct{}{
	PlatformTypeSafe: {},
}

// SameGateway 报告两个平台是否经同一网关族处理。
// 用于「同网关池化」：分组的账号池与准入可以包含同网关的其它平台账号，
// 例如 openai 分组里的 nvidia/kimi 账号（都是 OpenAI 兼容上游）。
// 未登记的平台只与自身同网关。
func SameGateway(a, b string) bool {
	if a == b {
		return true
	}
	if _, excluded := gatewayPoolingExcluded[a]; excluded {
		return false
	}
	if _, excluded := gatewayPoolingExcluded[b]; excluded {
		return false
	}
	specA, okA := LookupPlatform(a)
	specB, okB := LookupPlatform(b)
	if !okA || !okB {
		return false
	}
	return specA.Gateway == specB.Gateway
}

// GatewayPlatformIDs 返回与指定平台同网关的全部具体平台（含自身），按展示顺序。
// 未登记的平台返回仅含自身的列表。
func GatewayPlatformIDs(platformID string) []string {
	spec, ok := LookupPlatform(platformID)
	if !ok {
		return []string{platformID}
	}
	if _, excluded := gatewayPoolingExcluded[platformID]; excluded {
		return []string{platformID}
	}
	return PlatformIDsWhere(func(s PlatformSpec) bool {
		if _, excluded := gatewayPoolingExcluded[s.ID]; excluded {
			return false
		}
		return s.Gateway == spec.Gateway
	})
}
