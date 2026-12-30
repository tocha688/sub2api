//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func capyTestAccountFixture(id int64, sessionID, deviceToken, email string) *Account {
	return &Account{
		ID:       id,
		Platform: PlatformCapy,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":      email,
			"email":        email,
			"client_jwt":   "client_" + sessionID,
			"session_id":   sessionID,
			"org_id":       "org_1",
			"device_id":    "dev_" + sessionID,
			"device_token": deviceToken,
			"install_id":   "inst_" + sessionID,
		},
	}
}

// startCapyFakeTunnel 起一个假 device tunnel：hello → session-config → 等 ready。
func startCapyFakeTunnel(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(coderws.StatusNormalClosure, "")
		if _, _, err := conn.Read(context.Background()); err != nil {
			return
		}
		_ = conn.Write(context.Background(), coderws.MessageText, []byte(`{"type":"session-config"}`))
		if _, _, err := conn.Read(context.Background()); err != nil {
			return
		}
		for {
			if _, _, err := conn.Read(context.Background()); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

// startCapyFakeClerk 起一个假 Clerk FAPI，返回未过期 jwt；返回调用计数。
func startCapyFakeClerk(t *testing.T) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jwt":"` + capyTestJWT(time.Now().Add(60*time.Second).Unix()) + `"}`))
	}))
	t.Cleanup(srv.Close)
	capyClerkBaseURL = srv.URL
	return &calls
}

func resetCapyTestGlobals(t *testing.T) {
	t.Helper()
	prevAPI, prevClerk, prevTunnel := capyAPIBaseURL, capyClerkBaseURL, capyTunnelURL
	t.Cleanup(func() {
		capyAPIBaseURL, capyClerkBaseURL, capyTunnelURL = prevAPI, prevClerk, prevTunnel
		resetCapyAccountStates()
	})
	resetCapyAccountStates()
}

func TestCapyFetchModelIDsFiltersFreeModels(t *testing.T) {
	resetCapyTestGlobals(t)
	startCapyFakeClerk(t)

	var (
		mu         sync.Mutex
		gotPath    string
		gotOrgID   string
		gotAuth    string
		gotFeature string
	)
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotPath = r.URL.Path
		gotOrgID = r.URL.Query().Get("orgId")
		gotAuth = r.Header.Get("Authorization")
		gotFeature = r.Header.Get("x-capy-client-features")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"id":"deepseek/deepseek-v4.1-flash-1214-ads","pricing":{"input":0,"output":0},"unavailable":null},
			{"id":"particle/particle-1","pricing":{"input":0,"output":0},"unavailable":null},
			{"id":"paid/model","pricing":{"input":1,"output":3},"unavailable":null},
			{"id":"blocked/free","pricing":{"input":0,"output":0},"unavailable":"plan"},
			{"id":"deepseek/deepseek-v4.1-flash-1214-ads","pricing":{"input":0,"output":0},"unavailable":null}
		]`))
	}))
	defer apiSrv.Close()
	capyAPIBaseURL = apiSrv.URL

	acc := capyTestAccountFixture(901, "sess_901", "dt_901", "a@example.com")
	models, err := CapyFetchModelIDs(context.Background(), acc, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"deepseek/deepseek-v4.1-flash-1214-ads", "particle/particle-1"}, models)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, "/app/models", gotPath)
	require.Equal(t, "org_1", gotOrgID)
	require.True(t, strings.HasPrefix(gotAuth, "Bearer "))
	require.Contains(t, gotFeature, "ads-models")
}

func TestCapyFetchModelIDsRequiresOrgID(t *testing.T) {
	acc := &Account{ID: 902, Platform: PlatformCapy, Credentials: map[string]any{"client_jwt": "c", "session_id": "s"}}
	_, err := CapyFetchModelIDs(context.Background(), acc, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "org_id")
}

func TestCapyTestModelsRunsThroughTransport(t *testing.T) {
	resetCapyTestGlobals(t)
	startCapyFakeClerk(t)
	capyTunnelURL = startCapyFakeTunnel(t)

	var (
		mu        sync.Mutex
		jamModels = map[string]string{}
	)
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/orgs/org_1/jams":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			jamID, _ := body["jamId"].(string)
			model := ""
			if m, ok := body["model"].(map[string]any); ok {
				model, _ = m["modelId"].(string)
			}
			mu.Lock()
			jamModels[jamID] = model
			mu.Unlock()
			_, _ = w.Write([]byte(`{"id":"` + jamID + `"}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/jams/") && strings.HasSuffix(r.URL.Path, "/events"):
			segments := strings.Split(r.URL.Path, "/")
			jamID := segments[len(segments)-2]
			mu.Lock()
			model := jamModels[jamID]
			mu.Unlock()
			if model == "bad/model" {
				_, _ = w.Write([]byte(`{"items":[{"kind":"error","payload":{"message":"model is not available"}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"kind":"assistant","payload":{"blocks":[{"type":"tool_use","toolName":"message_user","args":{"text":"ok"}}]}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apiSrv.Close()
	capyAPIBaseURL = apiSrv.URL

	accounts := []*Account{
		capyTestAccountFixture(911, "sess_911", "dt_911", "a@example.com"),
		capyTestAccountFixture(912, "sess_912", "dt_912", "b@example.com"),
	}
	results := CapyTestModels(context.Background(), accounts, nil, []string{"particle/particle-1", "bad/model"}, 20*time.Second)
	require.Len(t, results, 2)
	require.Equal(t, "particle/particle-1", results[0].Model)
	require.True(t, results[0].OK)
	require.Equal(t, http.StatusOK, results[0].StatusCode)
	require.False(t, results[1].OK)
	require.Equal(t, http.StatusBadGateway, results[1].StatusCode)
	require.Contains(t, results[1].Error, "model is not available")
}

func TestCapyTestModelsWithoutAccounts(t *testing.T) {
	results := CapyTestModels(context.Background(), nil, nil, []string{"particle/particle-1"}, 0)
	require.Len(t, results, 1)
	require.False(t, results[0].OK)
	require.Contains(t, results[0].Error, "no usable capy account")
}

func TestRunCapyModelTestJobRecordsResults(t *testing.T) {
	resetCapyTestGlobals(t)
	startCapyFakeClerk(t)
	capyTunnelURL = startCapyFakeTunnel(t)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/orgs/org_1/jams":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, _ = w.Write([]byte(`{"id":"` + body["jamId"].(string) + `"}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
			_, _ = w.Write([]byte(`{"items":[{"kind":"assistant","payload":{"blocks":[{"type":"tool_use","toolName":"message_user","args":{"text":"ok"}}]}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apiSrv.Close()
	capyAPIBaseURL = apiSrv.URL

	jobs := NewPlatformModelTestJobs()
	job := jobs.Start(1)
	accounts := []*Account{capyTestAccountFixture(921, "sess_921", "dt_921", "a@example.com")}
	RunCapyModelTestJob(jobs, job.ID, accounts, nil, []string{"particle/particle-1"})

	got := jobs.Get(job.ID)
	require.NotNil(t, got)
	require.Equal(t, "done", got.Status)
	require.Equal(t, 1, got.Passed)
	require.Equal(t, 0, got.Failed)
	require.Len(t, got.Results, 1)
	require.True(t, got.Results[0].OK)
}
