package domain

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 重构前各处手写的平台列表，作为平台清单派生结果的等价基准；重构后新登记的平台
// （Command Code、Cline）按同类平台（OpenCode）的位置补入。
var (
	legacyDisplayOrder = []string{
		PlatformAnthropic, PlatformOpenAI, PlatformGemini, PlatformAntigravity, PlatformGrok,
		PlatformKimi, PlatformZhipu, PlatformDeepseek, PlatformMiniMax, PlatformOpenCodeGo, PlatformTypeSafe,
		PlatformCommandCode,
		PlatformCline,
		PlatformAMDTokenLab, PlatformNVIDIANIM, PlatformOpenRouter, PlatformTokenRouter, PlatformMoonMath,
	}
	legacyCompositePrecedence = []string{
		PlatformAnthropic, PlatformGemini, PlatformOpenAI, PlatformAntigravity, PlatformGrok,
		PlatformKimi, PlatformZhipu, PlatformDeepseek, PlatformMiniMax, PlatformOpenCodeGo, PlatformTypeSafe,
		PlatformCommandCode,
		PlatformCline,
		PlatformAMDTokenLab, PlatformNVIDIANIM, PlatformOpenRouter, PlatformTokenRouter, PlatformMoonMath,
	}
	legacyOpenAIGateway = []string{
		PlatformOpenAI, PlatformGrok, PlatformKimi, PlatformZhipu, PlatformDeepseek, PlatformMiniMax, PlatformOpenCodeGo,
		PlatformCommandCode,
		PlatformCline,
		PlatformAMDTokenLab, PlatformNVIDIANIM, PlatformOpenRouter, PlatformTokenRouter, PlatformMoonMath,
	}
	legacyCNProviders    = []string{PlatformKimi, PlatformZhipu, PlatformDeepseek, PlatformMiniMax}
	legacyLiteLLMByPlatf = map[string]string{
		PlatformAnthropic: "anthropic", PlatformOpenAI: "openai", PlatformGemini: "gemini",
		PlatformAntigravity: "anthropic", PlatformGrok: "xai", PlatformKimi: "moonshot",
		PlatformZhipu: "zhipu", PlatformDeepseek: "deepseek", PlatformMiniMax: "minimax",
		PlatformOpenCodeGo: "opencode-go", PlatformTypeSafe: "typesafe", PlatformCommandCode: "", PlatformCline: "",
		PlatformAMDTokenLab: "", PlatformNVIDIANIM: "", PlatformOpenRouter: "", PlatformTokenRouter: "", PlatformMoonMath: "",
	}
)

func TestPlatformListMatchesLegacyLists(t *testing.T) {
	require.Equal(t, legacyDisplayOrder, ConcretePlatformIDs())
	require.Equal(t, legacyCompositePrecedence, CompositePrecedencePlatformIDs())
	require.Equal(t, legacyOpenAIGateway, PlatformIDsWhere(func(spec PlatformSpec) bool {
		return spec.Gateway == PlatformGatewayOpenAI
	}))
	require.Equal(t, legacyCNProviders, PlatformIDsWhere(func(spec PlatformSpec) bool { return spec.CNProvider }))
	for platform, provider := range legacyLiteLLMByPlatf {
		spec, ok := LookupPlatform(platform)
		require.True(t, ok, platform)
		require.Equal(t, provider, spec.LiteLLMProvider, platform)
	}
}

func TestPlatformListPredicates(t *testing.T) {
	for _, platform := range legacyDisplayOrder {
		require.True(t, IsConcretePlatform(platform), platform)
		require.True(t, IsGroupPlatform(platform), platform)
		spec, ok := LookupPlatform(platform)
		require.True(t, ok, platform)
		require.NotEmpty(t, spec.DisplayName, platform)
		require.NotEmpty(t, spec.Gateway, platform)
	}
	require.False(t, IsConcretePlatform(PlatformComposite))
	require.True(t, IsGroupPlatform(PlatformComposite))
	for _, invalid := range []string{"", "moonshot", "Kimi", "openai ", "glm", "bogus"} {
		require.False(t, IsConcretePlatform(invalid), invalid)
		require.False(t, IsGroupPlatform(invalid), invalid)
		require.False(t, UsesOpenAIGateway(invalid), invalid)
	}
}

func TestPlatformsReturnsCopy(t *testing.T) {
	platforms := Platforms()
	platforms[0].ID = "mutated"
	require.Equal(t, PlatformAnthropic, Platforms()[0].ID)
}

func TestSameGateway(t *testing.T) {
	require.True(t, SameGateway(PlatformOpenAI, PlatformOpenAI))
	require.True(t, SameGateway(PlatformOpenAI, PlatformKimi), "国产 OpenAI 兼容平台与 openai 同网关")
	require.True(t, SameGateway(PlatformAnthropic, PlatformAnthropic))
	require.False(t, SameGateway(PlatformOpenAI, PlatformAnthropic), "跨网关不匹配")
	require.False(t, SameGateway(PlatformOpenAI, PlatformComposite))
	require.False(t, SameGateway(PlatformOpenAI, "unregistered"), "未登记平台只与自身匹配")
	require.True(t, SameGateway("unregistered", "unregistered"))
}

func TestGatewayPlatformIDs(t *testing.T) {
	ids := GatewayPlatformIDs(PlatformOpenAI)
	require.Contains(t, ids, PlatformOpenAI)
	require.Contains(t, ids, PlatformKimi)
	require.NotContains(t, ids, PlatformAnthropic)
	require.NotContains(t, ids, PlatformComposite)

	require.Equal(t, []string{"no-such"}, GatewayPlatformIDs("no-such"))
}

func TestSameGatewayPoolingExclusions(t *testing.T) {
	require.False(t, SameGateway(PlatformAnthropic, PlatformTypeSafe),
		"TypeSafe 虽挂 anthropic 网关但走 systemone 协议，不参与池化")
	require.NotContains(t, GatewayPlatformIDs(PlatformAnthropic), PlatformTypeSafe)
}
