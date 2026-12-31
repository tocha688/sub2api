package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// platformTestRepo 是 SettingRepository 的内存实现，供平台 handler 测试使用。
type platformTestRepo struct {
	mu     sync.Mutex
	values map[string]string
}

func newPlatformTestRepo() *platformTestRepo {
	return &platformTestRepo{values: make(map[string]string)}
}

func (r *platformTestRepo) Get(_ context.Context, key string) (*service.Setting, error) {
	v, _ := r.GetValue(context.Background(), key)
	return &service.Setting{Key: key, Value: v}, nil
}

func (r *platformTestRepo) GetValue(_ context.Context, key string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.values[key]
	if !ok {
		return "", service.ErrSettingNotFound
	}
	return v, nil
}

func (r *platformTestRepo) Set(_ context.Context, key, value string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.values[key] = value
	return nil
}

func (r *platformTestRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := r.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (r *platformTestRepo) SetMultiple(_ context.Context, settings map[string]string) error {
	for k, v := range settings {
		r.values[k] = v
	}
	return nil
}

func (r *platformTestRepo) GetAll(_ context.Context) (map[string]string, error) {
	out := make(map[string]string, len(r.values))
	for k, v := range r.values {
		out[k] = v
	}
	return out, nil
}

func (r *platformTestRepo) Delete(_ context.Context, key string) error {
	delete(r.values, key)
	return nil
}

// platformCountService 记录 ListAccounts 的 platform 过滤，用于验证删除前引用检查。
type platformCountService struct {
	*stubAdminService
	mu         sync.Mutex
	byPlatform map[string]int64
}

func (s *platformCountService) ListAccounts(
	_ context.Context, _, _ int, platform, _, _, _ string, _ int64, _, _, _ string,
) ([]service.Account, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return nil, s.byPlatform[platform], nil
}

func newPlatformRouter(t *testing.T) (*gin.Engine, *service.CustomPlatformRegistry) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	repo := newPlatformTestRepo()
	registry := service.NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Load(context.Background()))

	svc := &platformCountService{
		stubAdminService: &stubAdminService{},
		byPlatform:       map[string]int64{},
	}
	handler := NewPlatformHandler(registry, svc)

	router := gin.New()
	router.GET("/platforms", handler.List)
	router.GET("/platforms/catalog", handler.Catalog)
	router.POST("/platforms", handler.Create)
	router.PUT("/platforms/:id", handler.Update)
	router.DELETE("/platforms/:id", handler.Delete)
	return router, registry
}

func TestPlatformHandlerCreateAndList(t *testing.T) {
	router, registry := newPlatformRouter(t)

	body := `{"id":"nvidia","display_name":"NVIDIA NIM","base_url":"https://integrate.api.nvidia.com/v1","models":["deepseek-ai/deepseek-r1"],"enabled":true}`
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/platforms", bytes.NewBufferString(body)))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	_, ok := registry.Lookup("nvidia")
	require.True(t, ok)

	// 列表只包含平台管理页维护的自定义平台，不再下发编译期内置平台。
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/platforms", nil))
	require.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Data []map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotEmpty(t, resp.Data)

	var foundCustom, foundBuiltin bool
	for _, item := range resp.Data {
		switch item["id"] {
		case "nvidia":
			foundCustom = true
			require.Equal(t, false, item["builtin"])
		case "openai":
			foundBuiltin = true
		}
	}
	require.True(t, foundCustom)
	require.False(t, foundBuiltin, "内置平台不再出现在平台管理列表")
}

// 新建时不能占用内置平台 ID。
func TestPlatformHandlerRejectsCreatingBuiltinID(t *testing.T) {
	router, _ := newPlatformRouter(t)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/platforms",
		bytes.NewBufferString(`{"id":"openai","display_name":"hacked","base_url":"https://evil.test"}`)))
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "reserved by a built-in platform")
}

// 没有平台记录的内置平台（如 openai）在平台管理里没有条目，PUT/DELETE 找不到记录。
func TestPlatformHandlerRejectsMutationWithoutRecord(t *testing.T) {
	router, _ := newPlatformRouter(t)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/platforms/openai",
		bytes.NewBufferString(`{"display_name":"hacked","base_url":"https://evil.test"}`)))
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/platforms/openai", nil))
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
}

// 与内置平台同 ID 的平台记录（平台管理里编辑内置平台，如 tokenrouter）可更新，
// 未指定 default_proxy_mode 时默认 IP 池轮换。
func TestPlatformHandlerEditsBuiltinPlatformRecord(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newPlatformTestRepo()
	require.NoError(t, repo.Set(context.Background(), service.SettingKeyCustomPlatforms,
		`[{"id":"tokenrouter","display_name":"TokenRouter","base_url":"https://api.tokenrouter.com/v1","gateway":"openai","enabled":true}]`))
	registry := service.NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Load(context.Background()))

	svc := &platformCountService{
		stubAdminService: &stubAdminService{},
		byPlatform:       map[string]int64{},
	}
	handler := NewPlatformHandler(registry, svc)
	router := gin.New()
	router.PUT("/platforms/:id", handler.Update)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/platforms/tokenrouter",
		bytes.NewBufferString(`{"display_name":"TokenRouter","base_url":"https://api.tokenrouter.com/v1","models":["openai/gpt-5"],"enabled":true}`)))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	got, ok := registry.Lookup("tokenrouter")
	require.True(t, ok)
	require.Equal(t, "https://api.tokenrouter.com/v1", got.BaseURL)
	require.Equal(t, service.PlatformDefaultProxyModeRotate, got.DefaultProxyMode, "编辑后默认出口代理为 IP 池轮换")
}

func TestPlatformHandlerDeleteBlockedByAccounts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newPlatformTestRepo()
	registry := service.NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Load(context.Background()))
	require.NoError(t, registry.Upsert(context.Background(), &service.CustomPlatform{
		ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true,
	}, true))

	svc := &platformCountService{
		stubAdminService: &stubAdminService{},
		byPlatform:       map[string]int64{"nvidia": 7},
	}
	handler := NewPlatformHandler(registry, svc)
	router := gin.New()
	router.DELETE("/platforms/:id", handler.Delete)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/platforms/nvidia", nil))
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "CUSTOM_PLATFORM_IN_USE")

	// 平台仍在。
	_, ok := registry.Lookup("nvidia")
	require.True(t, ok)
}

// 平台删掉后，自动创建的 {platform}-default 分组要一起清掉；同平台下别的分组、
// 名字对不上的分组一律不动。
func TestPlatformHandlerDeleteRemovesEmptyDefaultGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newPlatformTestRepo()
	registry := service.NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Load(context.Background()))
	require.NoError(t, registry.Upsert(context.Background(), &service.CustomPlatform{
		ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true,
	}, true))

	stub := &stubAdminService{groups: []service.Group{
		{ID: 7, Name: "nvidia-default", Platform: "nvidia"},
		{ID: 5, Name: "pool", Platform: "nvidia"},
		{ID: 6, Name: "renamed-pool", Platform: "nvidia"},
	}}
	handler := NewPlatformHandler(registry, &platformCountService{stubAdminService: stub})
	router := gin.New()
	router.DELETE("/platforms/:id", handler.Delete)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/platforms/nvidia", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []int64{7}, stub.guardedDeletedGroupIDs, "只清自动创建的那个")
	require.Empty(t, stub.deletedGroupIDs, "不按「非空也删」的方式删分组")
	_, ok := registry.Lookup("nvidia")
	require.False(t, ok)
}

// 默认分组里还有用户 Key 时删不掉：平台照样删成功，不能因为这个报错。
func TestPlatformHandlerDeleteSucceedsWhenDefaultGroupStillInUse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newPlatformTestRepo()
	registry := service.NewCustomPlatformRegistry(repo)
	require.NoError(t, registry.Load(context.Background()))
	require.NoError(t, registry.Upsert(context.Background(), &service.CustomPlatform{
		ID: "nvidia", DisplayName: "NVIDIA", BaseURL: "https://a.b", Enabled: true,
	}, true))

	stub := &stubAdminService{
		groups:                []service.Group{{ID: 7, Name: "nvidia-default", Platform: "nvidia"}},
		deleteGroupIfEmptyErr: errors.New("group still has keys"),
	}
	handler := NewPlatformHandler(registry, &platformCountService{stubAdminService: stub})
	router := gin.New()
	router.DELETE("/platforms/:id", handler.Delete)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/platforms/nvidia", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	_, ok := registry.Lookup("nvidia")
	require.False(t, ok)
}

func TestPlatformHandlerCatalogIncludesCustomPlatform(t *testing.T) {
	router, registry := newPlatformRouter(t)
	// Catalog 走 domain.Platforms()，需要把注册表接到 domain 数据源上
	// （生产环境由 ProvideCustomPlatformRegistry 完成）。
	service.InitCustomPlatforms(registry)
	t.Cleanup(func() { service.InitCustomPlatforms(nil) })

	require.NoError(t, registry.Upsert(context.Background(), &service.CustomPlatform{
		ID: "acme", DisplayName: "Acme", BaseURL: "https://a.b", Enabled: true,
	}, true))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/platforms/catalog", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"acme"`)
	require.Contains(t, w.Body.String(), `"Acme"`)
}
