package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 小白点「测试模型」看到的就是这份结果：延迟、超时、不可用必须分得清。
func TestPlatformModelTesterReportsLatency(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(30 * time.Millisecond)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hi"}}]}`))
	}))
	defer srv.Close()

	tester := NewPlatformModelTester()
	results := tester.TestModels(context.Background(), srv.URL, "k", []string{"m1"})

	require.True(t, results[0].OK)
	// 延迟写在 defer 里：返回值不是具名的话这里永远是 0。
	require.GreaterOrEqual(t, results[0].LatencyMs, int64(25))
	require.False(t, results[0].TimedOut)
}

func TestPlatformModelTesterSeparatesTimeoutFromUnavailable(t *testing.T) {
	var slowStarted atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body.Model {
		case "slow":
			// 一直不回，直到客户端放弃。
			slowStarted.Store(true)
			<-r.Context().Done()
		case "missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":404,"title":"Not Found","detail":"Function 'x': Not found for account"}`))
		default:
			_, _ = w.Write([]byte(`{"choices":[]}`))
		}
	}))
	defer srv.Close()

	tester := NewPlatformModelTester()
	tester.httpClient.Timeout = 300 * time.Millisecond
	tester.overallTimeout = 0
	results := tester.TestModels(context.Background(), srv.URL, "k", []string{"ok", "missing", "slow"})

	require.True(t, results[0].OK, "可用")
	require.False(t, results[1].OK)
	require.False(t, results[1].TimedOut, "404 是真的不可用，不能标成超时")
	require.Contains(t, results[1].Error, "Not found for account")
	require.False(t, results[2].OK)
	require.True(t, results[2].TimedOut, "等不到上游响应是超时：模型未必不可用，界面上要和不可用分开")
	require.True(t, slowStarted.Load())
}

func TestPlatformModelTesterOverallDeadlineFlagsUnstarted(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()
	defer close(release)

	tester := NewPlatformModelTester()
	tester.maxConcurrency = 1
	tester.overallTimeout = 200 * time.Millisecond
	results := tester.TestModels(context.Background(), srv.URL, "k", []string{"first", "second"})

	require.Len(t, results, 2)
	require.False(t, results[0].OK)
	require.True(t, results[0].TimedOut, "进行中的那个被整批时限打断")
	// 排在后面的没轮到：必须也有结果，不能是空的（模型名都没有）。
	require.Equal(t, "second", results[1].Model)
	require.False(t, results[1].OK)
	require.True(t, results[1].TimedOut)
}

func TestPlatformModelTesterKeepsInputOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model == "broken" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()

	results := NewPlatformModelTester().TestModels(context.Background(), srv.URL, "k", []string{"a", "broken", "c"})
	require.Equal(t, []string{"a", "broken", "c"}, []string{results[0].Model, results[1].Model, results[2].Model})
	require.Equal(t, []bool{true, false, true}, []bool{results[0].OK, results[1].OK, results[2].OK})
}

func TestPickDefaultTestModel(t *testing.T) {
	nvidiaList := []string{
		"nvidia/embed-qa-4",
		"nvidia/llama-3.2-nv-embedqa-1b-v1",
		"nvidia/nemotron-3.5-content-safety",
		"bigcode/starcoder2-15b",
		"z-ai/glm-5.3-flash",
	}

	t.Run("skips non-chat models", func(t *testing.T) {
		require.Equal(t, "bigcode/starcoder2-15b", pickDefaultTestModel(nvidiaList, nil))
	})
	t.Run("falls back to the first when nothing looks like chat", func(t *testing.T) {
		require.Equal(t, "nvidia/embed-qa-4", pickDefaultTestModel(nvidiaList[:2], nil))
	})
	t.Run("returns the client-side name when the pick is a mapping target", func(t *testing.T) {
		got := pickDefaultTestModel([]string{"meta/llama-3.3"}, map[string]string{"llama-3.3": "meta/llama-3.3"})
		require.Equal(t, "llama-3.3", got)
	})
	t.Run("empty list", func(t *testing.T) {
		require.Equal(t, "", pickDefaultTestModel(nil, nil))
	})
}

// 默认测试模型留空时不能再回落到内置的 gpt-5.4：在自定义上游上必然失败。
func TestCustomPlatformEffectiveDefaultTestModel(t *testing.T) {
	t.Run("fills it in on validate", func(t *testing.T) {
		p := &CustomPlatform{
			ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://integrate.api.nvidia.com/v1", Enabled: true,
			Models: []string{"nvidia/embed-qa-4", "z-ai/glm-5.3-flash"},
		}
		require.NoError(t, p.Validate())
		require.Equal(t, "z-ai/glm-5.3-flash", p.DefaultTestModel)
		require.Equal(t, "z-ai/glm-5.3-flash", p.ProviderProfile().DefaultTestModel)
	})

	t.Run("works for platforms saved before the fallback existed", func(t *testing.T) {
		// 存量配置：default_test_model 为空，且不会再经过 Validate。
		p := &CustomPlatform{
			ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://integrate.api.nvidia.com/v1", Enabled: true,
			Models: []string{"z-ai/glm-5.3-flash"},
		}
		require.Equal(t, "z-ai/glm-5.3-flash", p.EffectiveDefaultTestModel())
		require.Equal(t, "z-ai/glm-5.3-flash", p.ProviderProfile().DefaultTestModel)
	})

	t.Run("keeps an explicit choice", func(t *testing.T) {
		p := &CustomPlatform{
			ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://integrate.api.nvidia.com/v1", Enabled: true,
			Models: []string{"a", "b"}, DefaultTestModel: "b",
		}
		require.NoError(t, p.Validate())
		require.Equal(t, "b", p.DefaultTestModel)
	})

	t.Run("mapping-only platform uses a client-side mapping name", func(t *testing.T) {
		// 去前缀映射、没有模型清单：可用模型就是映射左侧的客户端名，测试请求会再过一次映射。
		p := &CustomPlatform{
			ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true,
			ModelMapping: map[string]string{
				"embed-qa-4":    "nvidia/embed-qa-4",
				"glm-5.3-flash": "z-ai/glm-5.3-flash",
			},
		}
		require.NoError(t, p.Validate())
		require.Equal(t, "glm-5.3-flash", p.DefaultTestModel)
		require.Equal(t, "glm-5.3-flash", p.ProviderProfile().DefaultTestModel)

		// 存量配置（没再经过 Validate）同样生效。
		p2 := &CustomPlatform{
			ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true,
			ModelMapping: map[string]string{"glm-5.3-flash": "z-ai/glm-5.3-flash", "embed-qa-4": "nvidia/embed-qa-4"},
		}
		require.Equal(t, "glm-5.3-flash", p2.EffectiveDefaultTestModel())
	})

	t.Run("no models at all", func(t *testing.T) {
		p := &CustomPlatform{ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true}
		require.NoError(t, p.Validate())
		require.Equal(t, "", p.DefaultTestModel)
	})
}

// 只配了映射（比如去前缀）时，测试要发给上游的是映射右侧的名字。
func TestCustomPlatformDefaultModelIDsUseUpstreamNames(t *testing.T) {
	p := &CustomPlatform{
		ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true,
		ModelMapping: map[string]string{"glm": "z-ai/glm-5.3-flash", "kimi": "moonshotai/kimi-k3.1-pro", "glm-alias": "z-ai/glm-5.3-flash"},
	}
	require.Equal(t, []string{"moonshotai/kimi-k3.1-pro", "z-ai/glm-5.3-flash"}, p.DefaultModelIDs())

	p.Models = []string{"meta/llama-3.3"}
	require.Equal(t, []string{"meta/llama-3.3"}, p.DefaultModelIDs(), "有清单时用清单")
}
