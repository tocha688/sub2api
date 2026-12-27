//go:build unit

package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func capyTestJWT(exp int64) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user_1","azp":"capy://app","exp":` + jsonNumber(exp) + `}`))
	return header + "." + payload + ".sig"
}

func jsonNumber(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestCapyPromptFromMessages(t *testing.T) {
	single := capyPromptFromMessages([]capyOpenAIMessage{{Role: "user", Content: json.RawMessage(`"hello"`)}})
	require.Equal(t, "hello", single)

	parts := capyPromptFromMessages([]capyOpenAIMessage{{Role: "user", Content: json.RawMessage(`[{"type":"text","text":"a"},{"type":"text","text":"b"}]`)}})
	require.Equal(t, "ab", parts)

	multi := capyPromptFromMessages([]capyOpenAIMessage{
		{Role: "system", Content: json.RawMessage(`"sys"`)},
		{Role: "user", Content: json.RawMessage(`"q1"`)},
		{Role: "assistant", Content: json.RawMessage(`"a1"`)},
		{Role: "user", Content: json.RawMessage(`"q2"`)},
	})
	require.Contains(t, multi, "### system\nsys")
	require.Contains(t, multi, "### user\nq1")
	require.Contains(t, multi, "### assistant\na1")
	require.True(t, strings.HasSuffix(multi, "### user\nq2"))

	require.Empty(t, capyPromptFromMessages(nil))
}

func TestCapyResolveModel(t *testing.T) {
	require.Equal(t, "particle/particle-1", capyResolveModel(""))
	require.Equal(t, "particle/particle-1", capyResolveModel("particle"))
	require.Equal(t, "deepseek/deepseek-v4.1-flash-1214-ads", capyResolveModel("deepseek-1214"))
	require.Equal(t, "zai/glm-5.3-flash-ads", capyResolveModel("GLM"))
	require.Equal(t, "custom/model", capyResolveModel("custom/model"))
}

func TestCapyJWTExpiry(t *testing.T) {
	exp := time.Now().Add(60 * time.Second).Unix()
	got := capyJWTExpiry(capyTestJWT(exp))
	require.Equal(t, exp, got.Unix())
	require.True(t, capyJWTExpiry("not-a-jwt").IsZero())
}

func TestCapyExtractReply(t *testing.T) {
	items := []capyEvent{
		{Kind: "assistant", Payload: json.RawMessage(`{"blocks":[{"type":"thinking","text":"hmm"},{"type":"tool_use","toolName":"message_user","args":{"text":"hel"}}],"usage":{"inputTokens":12,"outputTokens":3,"reasoningTokens":1}}`)},
		{Kind: "assistant", Payload: json.RawMessage(`{"blocks":[{"type":"tool_use","toolName":"message_user","args":{"text":"lo"}}],"usage":{"inputTokens":20,"outputTokens":5}}`)},
	}
	text, reasoning, usage, errMsg := capyExtractReply(items)
	require.Empty(t, errMsg)
	require.Equal(t, "lo", text)
	require.Equal(t, "hmm", reasoning)
	require.Equal(t, 20, usage.InputTokens)
	require.Equal(t, 8, usage.OutputTokens)
	require.Equal(t, 1, usage.ReasoningTokens)

	_, _, _, errMsg = capyExtractReply([]capyEvent{{Kind: "error", Payload: json.RawMessage(`{"message":"boom"}`)}})
	require.Equal(t, "boom", errMsg)
}

func TestCapyBuildChatCompletionAndSSE(t *testing.T) {
	reply := &capyThreadReply{ID: "chatcmpl-x", Text: "hello", Reasoning: "think", Usage: capyUsage{InputTokens: 9, OutputTokens: 4, ReasoningTokens: 2}}
	usage := capyUsageMap(reply.Usage, "hi", reply.Text)

	payload := capyBuildChatCompletion(reply, "particle/particle-1", usage)
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var decoded struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
	}
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, "chat.completion", decoded.Object)
	require.Len(t, decoded.Choices, 1)
	require.Equal(t, "hello", decoded.Choices[0].Message.Content)
	require.Equal(t, "stop", decoded.Choices[0].FinishReason)
	require.EqualValues(t, 9, decoded.Usage["prompt_tokens"])
	require.EqualValues(t, 4, decoded.Usage["completion_tokens"])

	sse := string(capyBuildSSE(reply, "particle/particle-1", true, usage))
	require.True(t, strings.HasSuffix(sse, "data: [DONE]\n\n"))
	require.Contains(t, sse, `"content":"hello"`)
	require.Contains(t, sse, `"reasoning_content":"think"`)
	require.Contains(t, sse, `"finish_reason":"stop"`)
	require.Contains(t, sse, `"usage":{"completion_tokens":4,`)

	noUsage := string(capyBuildSSE(reply, "particle/particle-1", false, usage))
	require.NotContains(t, noUsage, `"usage"`)
}

func TestForwardCapyOpenAIRequestEndToEnd(t *testing.T) {
	prevAPI, prevClerk, prevTunnel := capyAPIBaseURL, capyClerkBaseURL, capyTunnelURL
	t.Cleanup(func() {
		capyAPIBaseURL, capyClerkBaseURL, capyTunnelURL = prevAPI, prevClerk, prevTunnel
		resetCapyAccountStates()
	})
	resetCapyAccountStates()

	var (
		mintCalls   int
		createCalls int
		pollCalls   int
		gotHello    bool
		gotReady    bool
	)
	jwt := capyTestJWT(time.Now().Add(60 * time.Second).Unix())

	// 假 device tunnel：收到 hello → session-config → 等 ready。
	tunnelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer dt_1", r.Header.Get("authorization"))
		require.Equal(t, "1", r.Header.Get("x-capy-device-sso-refusal"))
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(coderws.StatusNormalClosure, "")
		_, data, err := conn.Read(context.Background())
		if err != nil {
			return
		}
		var hello map[string]any
		if json.Unmarshal(data, &hello) == nil && hello["type"] == "hello" && hello["desktop"] == true {
			gotHello = true
		}
		_ = conn.Write(context.Background(), coderws.MessageText, []byte(`{"type":"session-config"}`))
		_, data, err = conn.Read(context.Background())
		if err == nil && strings.Contains(string(data), `"ready"`) {
			gotReady = true
		}
		for {
			if _, _, err := conn.Read(context.Background()); err != nil {
				return
			}
		}
	}))
	defer tunnelSrv.Close()
	capyTunnelURL = "ws" + strings.TrimPrefix(tunnelSrv.URL, "http")

	// 假 Clerk FAPI：校验 cookie + Origin，响应头带轮换 client token。
	clerkSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mintCalls++
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/v1/client/sessions/sess_1/tokens", r.URL.Path)
		require.Equal(t, "__client=client_1", r.Header.Get("Cookie"))
		require.Equal(t, "capy://app", r.Header.Get("Origin"))
		require.Equal(t, "2026-08-20", r.Header.Get("__clerk_api_version"))
		w.Header().Set("Authorization", "Bearer client_2")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jwt":"` + jwt + `"}`))
	}))
	defer clerkSrv.Close()
	capyClerkBaseURL = clerkSrv.URL

	// 假 Capy API：建 jam → events 返回 assistant 回复。
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer "+jwt, r.Header.Get("Authorization"))
		require.Equal(t, "capy://app", r.Header.Get("Origin"))
		require.Equal(t, "desktop", r.Header.Get("x-capy-client-surface"))
		require.Contains(t, r.Header.Get("x-capy-client-features"), "ads-models")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/orgs/org_1/jams":
			createCalls++
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.True(t, strings.HasPrefix(body["jamId"].(string), "jam_"))
			require.Len(t, body["jamId"].(string), 4+26)
			require.Equal(t, "hi there", body["message"])
			require.Equal(t, "particle/particle-1", body["model"].(map[string]any)["modelId"])
			require.Equal(t, "dev_1", body["device"].(map[string]any)["deviceId"])
			_, _ = w.Write([]byte(`{"id":"` + body["jamId"].(string) + `"}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/app/orgs/org_1/jams/jam_") && strings.HasSuffix(r.URL.Path, "/events"):
			pollCalls++
			require.Equal(t, "200", r.URL.Query().Get("limit"))
			_, _ = w.Write([]byte(`{"items":[{"kind":"assistant","payload":{"blocks":[{"type":"tool_use","toolName":"message_user","args":{"text":"pong from capy"}}],"usage":{"inputTokens":15,"outputTokens":6}}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apiSrv.Close()
	capyAPIBaseURL = apiSrv.URL

	account := &Account{
		ID:       4242,
		Platform: PlatformCapy,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":      "a@example.com",
			"email":        "a@example.com",
			"client_jwt":   "client_1",
			"session_id":   "sess_1",
			"org_id":       "org_1",
			"device_id":    "dev_1",
			"device_token": "dt_1",
			"install_id":   "inst_test",
		},
	}

	// 流式
	streamReq, err := http.NewRequest(http.MethodPost, "https://api.capy.ai/v1/chat/completions", strings.NewReader(`{"model":"particle","messages":[{"role":"user","content":"hi there"}],"stream":true,"stream_options":{"include_usage":true}}`))
	require.NoError(t, err)
	resp, err := forwardCapyOpenAIRequest(context.Background(), streamReq, "", account, nil)
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
	require.Contains(t, string(body), `"content":"pong from capy"`)
	require.Contains(t, string(body), `"prompt_tokens":15`)
	require.True(t, strings.HasSuffix(string(body), "data: [DONE]\n\n"))
	require.Equal(t, 1, createCalls)
	require.Equal(t, 1, mintCalls)
	require.Equal(t, "client_2", account.Credentials["client_jwt"])
	require.True(t, gotHello)
	require.True(t, gotReady)

	// 非流式：token 仍在 20s 余量内 → 不重复换票
	plainReq, err := http.NewRequest(http.MethodPost, "https://api.capy.ai/v1/chat/completions", strings.NewReader(`{"model":"particle","messages":[{"role":"user","content":"hi there"}]}`))
	require.NoError(t, err)
	resp, err = forwardCapyOpenAIRequest(context.Background(), plainReq, "", account, nil)
	require.NoError(t, err)
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	var decoded struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	require.NoError(t, json.Unmarshal(body, &decoded))
	require.Equal(t, "chat.completion", decoded.Object)
	require.Equal(t, "pong from capy", decoded.Choices[0].Message.Content)
	require.Equal(t, 1, mintCalls)
	require.Equal(t, 2, createCalls)
	require.GreaterOrEqual(t, pollCalls, 2)
}
