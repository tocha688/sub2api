package admin

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// PlatformHandler 提供运行时自定义平台的增删改查，以及平台清单下发。
//
// 平台配置存 settings 表（key = custom_platforms），由 CustomPlatformRegistry
// 缓存。内置平台只读：编辑/删除内置平台一律拒绝，避免破坏编译期登记的语义。
type PlatformHandler struct {
	registry       *service.CustomPlatformRegistry
	adminService   service.AdminService
	billingService *service.BillingService
	channelService *service.ChannelService
	// testJobs 保存后台模型测试任务（一次性诊断，内存即可）。
	testJobs *service.PlatformModelTestJobs
	// accountRepo 供 Capy 模型测试复用网关 transport（换票轮换后回写 client_jwt）。
	accountRepo service.AccountRepository
}

// SetPricingDeps 注入定价预览所需的服务（延迟装配，避免改动 wire 签名）。
func (h *PlatformHandler) SetPricingDeps(billing *service.BillingService, channel *service.ChannelService) {
	h.billingService = billing
	h.channelService = channel
}

// SetAccountRepository 注入账号仓储：Capy 平台管理的模型测试/拉取模型走账号
// 凭据 + Capy transport（和网关同一条链路），需要它持久化轮换后的 client_jwt。
func (h *PlatformHandler) SetAccountRepository(repo service.AccountRepository) {
	h.accountRepo = repo
}

// NewPlatformHandler 创建平台管理 handler。
func NewPlatformHandler(registry *service.CustomPlatformRegistry, adminService service.AdminService) *PlatformHandler {
	return &PlatformHandler{
		registry:     registry,
		adminService: adminService,
		testJobs:     service.NewPlatformModelTestJobs(),
	}
}

// SetAdminService 补充注入（用于测试与延迟装配）。
func (h *PlatformHandler) SetAdminService(adminService service.AdminService) {
	h.adminService = adminService
}

// platformResponse 是对外暴露的平台条目：内置平台与自定义平台形态统一。
type platformResponse struct {
	service.CustomPlatform
	Builtin bool `json:"builtin"`
	// AccountCount 仅自定义平台有值，用于前端提示删除风险。
	AccountCount int64 `json:"account_count,omitempty"`
}

// List 列出平台管理页展示的平台（运行时配置的平台）。
// 编译期内置平台（anthropic/openai/...）不再出现在平台管理里；它们的网关类型
// 仍保留在 domain 平台清单中，供请求路由与已有数据解析使用。
// GET /api/v1/admin/platforms
func (h *PlatformHandler) List(c *gin.Context) {
	ctx := c.Request.Context()
	out := make([]platformResponse, 0, 16)

	// 自定义平台：附带账号引用数，便于前端提示。
	for _, p := range h.registry.ListAll() {
		count := h.countAccounts(ctx, p.ID)
		out = append(out, platformResponse{
			CustomPlatform: *p,
			Builtin:        false,
			AccountCount:   count,
		})
	}
	response.Success(c, out)
}

// Create 新建自定义平台。
// POST /api/v1/admin/platforms
func (h *PlatformHandler) Create(c *gin.Context) {
	var req service.CustomPlatform
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if err := h.validateDefaultProxy(c.Request.Context(), &req); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if err := h.registry.Upsert(c.Request.Context(), &req, true); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("CUSTOM_PLATFORM_INVALID", err.Error()))
		return
	}
	// 自动创建 {platform}-default 分组：账号创建时按名字自动绑定该分组
	// （admin_account.go 的默认分组逻辑），缺了它新账号会变成无分组、不可调度。
	// 失败不阻断平台创建——管理员仍可手工建组，这里只记录。
	defaultGroupID, groupErr := h.ensureDefaultGroup(c.Request.Context(), req.ID, req.DisplayName)
	h.syncPlatformAccountSettings(c.Request.Context(), &req)
	h.reloadCatalogCache()
	response.Success(c, gin.H{
		"platform":            req,
		"default_group_id":    defaultGroupID,
		"default_group_error": errorString(groupErr),
	})
}

// syncPlatformAccountSettings 把平台级账号设置同步到该平台已有账号。
// 失败只记录告警，不撤销平台保存（请求 hydrate 仍会按平台值生效）。
func (h *PlatformHandler) syncPlatformAccountSettings(ctx context.Context, platform *service.CustomPlatform) {
	if h.accountRepo == nil || platform == nil {
		return
	}
	syncer, ok := h.accountRepo.(service.PlatformAccountDefaultsSyncer)
	if !ok {
		return
	}
	if _, err := syncer.SyncPlatformAccountDefaults(ctx, platform.ID, platform.AccountDefaults()); err != nil {
		slog.Warn("platform_account_defaults_sync_failed", "platform", platform.ID, "error", err)
	}
}

// ensureDefaultGroup 确保自定义平台存在 {platform}-default 分组。
// 已存在则直接返回其 ID；不存在则创建（倍率 1、无额度限制、不限模型）。
func (h *PlatformHandler) ensureDefaultGroup(ctx context.Context, platformID, displayName string) (int64, error) {
	if h.adminService == nil {
		return 0, nil
	}
	name := platformID + "-default"
	existing, err := h.adminService.GetAllGroupsByPlatform(ctx, platformID)
	if err == nil {
		for _, group := range existing {
			if group.Name == name {
				return group.ID, nil
			}
		}
	}
	rateMultiplier := 1.0
	created, createErr := h.adminService.CreateGroup(ctx, &service.CreateGroupInput{
		Name: name,
		// 描述会原样显示在用户的 Key 创建下拉里，必须是面向用户的文案。
		Description:    fmt.Sprintf("使用 %s 的账号池", displayName),
		Platform:       platformID,
		RateMultiplier: rateMultiplier,
	})
	if createErr != nil {
		return 0, createErr
	}
	return created.ID, nil
}

// validateDefaultProxy 校验 default_proxy_mode=specified 时指定的代理存在。
func (h *PlatformHandler) validateDefaultProxy(ctx context.Context, p *service.CustomPlatform) error {
	if p == nil || p.DefaultProxyID == nil {
		return nil
	}
	if strings.ToLower(strings.TrimSpace(p.DefaultProxyMode)) != service.PlatformDefaultProxyModeSpecified {
		return nil
	}
	if *p.DefaultProxyID <= 0 {
		return nil // 交给 CustomPlatform.Validate 报「specified 需要 proxy_id」
	}
	if h.adminService == nil {
		return nil
	}
	if _, err := h.adminService.GetProxy(ctx, *p.DefaultProxyID); err != nil {
		return infraerrors.BadRequest(
			"CUSTOM_PLATFORM_DEFAULT_PROXY_NOT_FOUND",
			fmt.Sprintf("default proxy #%d not found", *p.DefaultProxyID),
		)
	}
	return nil
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Update 编辑自定义平台。内置平台不可编辑。
// PUT /api/v1/admin/platforms/:id
func (h *PlatformHandler) Update(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		response.BadRequest(c, "platform id is required")
		return
	}
	if domain.IsBuiltinPlatform(id) {
		response.ErrorFrom(c, infraerrors.BadRequest(
			"CUSTOM_PLATFORM_BUILTIN_READONLY",
			"built-in platforms cannot be edited",
		))
		return
	}
	var req service.CustomPlatform
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	// 路径参数是权威 ID，请求体里的 ID 只用于校验，避免改 ID 造成孤儿账号。
	if req.ID != "" && req.ID != id {
		response.ErrorFrom(c, infraerrors.BadRequest(
			"CUSTOM_PLATFORM_ID_IMMUTABLE",
			"platform id cannot be changed",
		))
		return
	}
	req.ID = id
	if err := h.validateDefaultProxy(c.Request.Context(), &req); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if err := h.registry.Upsert(c.Request.Context(), &req, false); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("CUSTOM_PLATFORM_INVALID", err.Error()))
		return
	}
	// 平台级账号设置（并发/优先级/倍率/负载系数/base_rpm/池模式重试次数/探测开关）
	// 是账号的唯一来源：保存平台配置后立即写入该平台全部账号，账号列表与调度
	// 读到的就是平台值（账号不再单独维护这些字段）。
	h.syncPlatformAccountSettings(c.Request.Context(), &req)
	h.reloadCatalogCache()
	response.Success(c, req)
}

// Delete 删除自定义平台。存在账号引用时拒绝，避免留下无法解析的孤儿账号。
// DELETE /api/v1/admin/platforms/:id
func (h *PlatformHandler) Delete(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		response.BadRequest(c, "platform id is required")
		return
	}
	if domain.IsBuiltinPlatform(id) {
		response.ErrorFrom(c, infraerrors.BadRequest(
			"CUSTOM_PLATFORM_BUILTIN_READONLY",
			"built-in platforms cannot be deleted",
		))
		return
	}
	if count := h.countAccounts(c.Request.Context(), id); count > 0 {
		c.JSON(http.StatusConflict, gin.H{
			"error":   "CUSTOM_PLATFORM_IN_USE",
			"message": fmt.Sprintf("platform %q still has %d account(s); delete or migrate them first", id, count),
			"count":   count,
		})
		return
	}
	if err := h.registry.Delete(c.Request.Context(), id); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("CUSTOM_PLATFORM_DELETE_FAILED", err.Error()))
		return
	}
	h.removeDefaultGroup(c.Request.Context(), id)
	// 平台没了，把它从所有分组的并入平台里清洗掉，避免悬空引用。
	if h.adminService != nil {
		if err := h.adminService.RemovePlatformFromGroupPools(c.Request.Context(), id); err != nil {
			slog.Warn("platform left referenced in group pool_platforms after delete",
				"platform", id, "error", err)
		}
	}
	h.reloadCatalogCache()
	response.Success(c, gin.H{"id": id})
}

// removeDefaultGroup 平台删除后，顺带清掉它自动创建的 {platform}-default 分组：
// 平台都没了，这个分组只会变成用户建 Key 下拉里的「僵尸分组」。
//
// 只在分组还叫这个名字、还属于这个平台时才处理，并且只删「空的」（没有用户 Key
// 引用，DeleteGroupIfEmpty）。删不掉不算失败——平台已经删成功，不该因此报错。
func (h *PlatformHandler) removeDefaultGroup(ctx context.Context, platformID string) {
	if h.adminService == nil {
		return
	}
	name := platformID + "-default"
	groups, err := h.adminService.GetAllGroupsByPlatform(ctx, platformID)
	if err != nil {
		return
	}
	for _, group := range groups {
		if group.Name != name || group.Platform != platformID {
			continue
		}
		if err := h.adminService.DeleteGroupIfEmpty(ctx, group.ID); err != nil {
			slog.Warn("platform default group left in place after platform delete",
				"platform", platformID, "group_id", group.ID, "error", err)
		}
	}
}

// Catalog 下发完整平台清单，供前端启动时注入。
// GET /api/v1/admin/platforms/catalog
//
// 与 /platforms 的区别：这里返回前端渲染所需的 PlatformSpec + 多协议 profile，
// 不含账号引用数等管理字段。
func (h *PlatformHandler) Catalog(c *gin.Context) {
	response.Success(c, service.BuildPlatformCatalog())
}

// countAccounts 统计某平台下的账号数量。
// 复用 ListAccounts 的 total（pageSize=1，只取总数），避免为一次删除校验
// 在 AccountRepository 接口上新增方法、波及全部测试 stub。
func (h *PlatformHandler) countAccounts(ctx context.Context, platform string) int64 {
	if h.adminService == nil {
		return 0
	}
	_, total, err := h.adminService.ListAccounts(ctx, 1, 1, platform, "", "", "", 0, "", "id", "desc")
	if err != nil {
		// 统计失败时按「有引用」处理，宁可拒绝删除也不留孤儿账号。
		return 1
	}
	return total
}

// reloadCatalogCache 在平台配置变更后刷新平台清单缓存。
//
// 目前前端每次进入平台管理页或启动时都会重新拉取 catalog，因此这里只需确保
// 后端的 domain 层数据源已指向最新快照——registry 在 Upsert/Delete 内部已
// 完成快照替换，domain 通过注入的函数读取，天然即时生效。
func (h *PlatformHandler) reloadCatalogCache() {
	// registry 的快照替换已生效；此钩子保留给未来的额外缓存层（如 HTTP 缓存）。
}

// pricingLayer 是定价预览里某一层的配置情况。
type pricingLayer struct {
	Source      string   `json:"source"`
	Configured  bool     `json:"configured"`
	Input       *float64 `json:"input,omitempty"`
	Output      *float64 `json:"output,omitempty"`
	CacheRead   *float64 `json:"cache_read,omitempty"`
	BillingMode string   `json:"billing_mode,omitempty"`
}

// PricingPreview 返回某模型在每一层的定价配置与最终生效来源。
// GET /api/v1/admin/platforms/:id/pricing-preview?model=xxx&group_id=yyy
//
// 用于回答「这个模型到底按哪一层计价」。层顺序与计费链一致：
// 平台 → 分组 → 渠道 → 模型目录(LiteLLM/Fallback)。
func (h *PlatformHandler) PricingPreview(c *gin.Context) {
	platformID := strings.TrimSpace(c.Param("id"))
	model := strings.TrimSpace(c.Query("model"))
	if platformID == "" || model == "" {
		response.BadRequest(c, "platform id and model are required")
		return
	}
	ctx := c.Request.Context()

	layers := make([]pricingLayer, 0, 4)
	effective := ""

	// 1. 平台层
	if custom, ok := h.registry.Lookup(platformID); ok && custom != nil {
		if entry := custom.ModelPricingFor(model); entry != nil {
			layers = append(layers, pricingLayerFrom(entry, "platform"))
			effective = "platform"
		} else {
			layers = append(layers, pricingLayer{Source: "platform", Configured: false})
		}
	}

	// 2. 分组层（可选，需 group_id）
	var group *service.Group
	if raw := strings.TrimSpace(c.Query("group_id")); raw != "" {
		if groupID, err := strconv.ParseInt(raw, 10, 64); err == nil && h.adminService != nil {
			if loaded, getErr := h.adminService.GetGroup(ctx, groupID); getErr == nil {
				group = loaded
			}
		}
	}
	if group != nil {
		if entry := service.MatchGroupModelPricingForPreview(group, model); entry != nil {
			layers = append(layers, pricingLayerFrom(entry, "group"))
			if effective == "" {
				effective = "group"
			}
		} else {
			layers = append(layers, pricingLayer{Source: "group", Configured: false})
		}
	}

	// 3. 渠道层（可选，需 group_id）
	if group != nil && h.channelService != nil {
		if entry := h.channelService.GetChannelModelPricing(ctx, group.ID, model); entry != nil {
			layers = append(layers, pricingLayerFrom(entry, "channel"))
			if effective == "" {
				effective = "channel"
			}
		} else {
			layers = append(layers, pricingLayer{Source: "channel", Configured: false})
		}
	}

	// 4. 模型目录（LiteLLM / 内置回退）
	if h.billingService != nil {
		if pricing, err := h.billingService.GetModelPricing(model); err == nil && pricing != nil {
			layer := pricingLayer{
				Source:     "litellm",
				Configured: true,
				Input:      floatPtr(pricing.InputPricePerToken),
				Output:     floatPtr(pricing.OutputPricePerToken),
				CacheRead:  floatPtr(pricing.CacheReadPricePerToken),
			}
			layers = append(layers, layer)
			if effective == "" {
				effective = "litellm"
			}
		} else {
			layers = append(layers, pricingLayer{Source: "litellm", Configured: false})
		}
	}

	response.Success(c, gin.H{
		"platform":  platformID,
		"model":     model,
		"layers":    layers,
		"effective": effective,
	})
}

func pricingLayerFrom(entry *service.ChannelModelPricing, source string) pricingLayer {
	layer := pricingLayer{
		Source:      source,
		Configured:  true,
		BillingMode: string(entry.BillingMode),
		Input:       entry.InputPrice,
		Output:      entry.OutputPrice,
		CacheRead:   entry.CacheReadPrice,
	}
	return layer
}

func floatPtr(v float64) *float64 { return &v }

// TestModelsRequest 是批量模型连通性测试请求。
type TestModelsRequest struct {
	// Models 为空时使用平台配置的模型清单。
	Models []string `json:"models"`
	// APIKey 是用于测试的 key；为空时取该平台下第一个可用账号的 key。
	APIKey string `json:"api_key"`
}

// TestModels 逐个测试平台下的模型是否可用。
// POST /api/v1/admin/platforms/:id/test-models
//
// 只发最小请求（max_tokens=1）判断连通性，不解析回复内容。
func (h *PlatformHandler) TestModels(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		response.BadRequest(c, "platform id is required")
		return
	}
	var req TestModelsRequest
	_ = c.ShouldBindJSON(&req)

	platform, ok := h.registry.Lookup(id)
	if !ok || platform == nil {
		response.ErrorFrom(c, infraerrors.BadRequest("CUSTOM_PLATFORM_NOT_FOUND", "platform not found"))
		return
	}

	models := req.Models
	if len(models) == 0 {
		models = platform.DefaultModelIDs()
	}
	if len(models) == 0 {
		response.BadRequest(c, "no models to test; configure the platform model list or pass models explicitly")
		return
	}

	if id == service.PlatformCapy {
		// Capy 不是 OpenAI 兼容上游：拿 base_url + api_key 测会全部 404，
		// 必须用账号凭据走 Capy transport（Clerk 换票 + device tunnel + jam）。
		h.testCapyModels(c, models)
		return
	}

	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" {
		// 复用平台下已有账号的 key，省去用户每次手动粘贴。
		resolved, err := h.firstAPIKeyForPlatform(c.Request.Context(), id)
		if err != nil {
			response.ErrorFrom(c, infraerrors.BadRequest(
				"CUSTOM_PLATFORM_NO_TEST_KEY",
				"no usable account key found for this platform; pass api_key explicitly",
			))
			return
		}
		apiKey = resolved
	}

	tester := service.NewPlatformModelTester()
	results := tester.TestModels(c.Request.Context(), platform.BaseURL, apiKey, models)

	passed, timedOut := 0, 0
	for _, r := range results {
		if r.OK {
			passed++
		}
		if r.TimedOut {
			timedOut++
		}
	}
	response.Success(c, gin.H{
		"total":     len(results),
		"passed":    passed,
		"failed":    len(results) - passed,
		"timed_out": timedOut,
		"results":   results,
	})
}

// TestAllModelsRequest 是「测试上游全部模型」的请求。
type TestAllModelsRequest struct {
	// APIKey 为空时取该平台下第一个可用账号的 key。
	APIKey string `json:"api_key"`
	// BaseURL 为空时用平台配置的地址（新建流程可显式传入）。
	BaseURL string `json:"base_url"`
	// Refresh 为 true 时先向上游重新拉一次模型清单，而不是用平台已保存的清单。
	Refresh bool `json:"refresh"`
}

// StartTestAllModels 提交一次「上游全部模型」的连通性测试。
// POST /api/v1/admin/platforms/:id/test-all-models
//
// 模型清单来源：refresh=true 时实时向上游 /v1/models 拉取（这才是「上游到底有哪些模型」），
// 否则用平台清单。测试在后台跑，立即返回 job_id，前端轮询进度。
func (h *PlatformHandler) StartTestAllModels(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	var req TestAllModelsRequest
	_ = c.ShouldBindJSON(&req)

	var platform *service.CustomPlatform
	if id != "" {
		if found, ok := h.registry.Lookup(id); ok {
			platform = found
		}
	}
	if platform != nil && id == service.PlatformCapy {
		// Capy 没有 OpenAI 兼容的 /v1/models 与 /v1/chat/completions：模型清单
		// 用账号凭据调 /app/models，测试走 Capy transport 的 jam 流程。
		h.startCapyTestAllModels(c, platform, req)
		return
	}

	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" && platform != nil {
		baseURL = platform.BaseURL
	}
	if baseURL == "" {
		response.BadRequest(c, "base url is required")
		return
	}

	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" && platform != nil {
		if resolved, err := h.firstAPIKeyForPlatform(c.Request.Context(), id); err == nil {
			apiKey = resolved
		}
	}

	models := []string(nil)
	if req.Refresh || platform == nil {
		fetched, err := service.FetchUpstreamModelIDs(c.Request.Context(), baseURL, apiKey)
		if err != nil {
			msg := err.Error()
			if strings.Contains(msg, "HTTP 401") || strings.Contains(msg, "HTTP 403") {
				msg = "上游要求登录才能查询模型列表，请填写一个该平台的 Key 后重试"
			} else if strings.Contains(msg, "HTTP 404") {
				msg = "这个地址下没有模型列表，请确认 Base URL 是否正确（一般以 /v1 结尾）"
			}
			response.ErrorFrom(c, infraerrors.New(http.StatusBadGateway, "CUSTOM_PLATFORM_FETCH_MODELS_FAILED", msg))
			return
		}
		models = fetched
	} else {
		models = platform.DefaultModelIDs()
	}
	if len(models) == 0 {
		response.BadRequest(c, "upstream reported no models to test")
		return
	}
	if apiKey == "" {
		response.ErrorFrom(c, infraerrors.BadRequest(
			"CUSTOM_PLATFORM_NO_TEST_KEY",
			"no usable account key found for this platform; pass api_key explicitly",
		))
		return
	}

	job := h.testJobs.Start(len(models))
	go service.RunModelTestJob(h.testJobs, job.ID, baseURL, apiKey, models)

	response.Success(c, gin.H{
		"job_id": job.ID,
		"total":  len(models),
		"models": models,
	})
}

// GetTestJob 查询模型测试进度。
// GET /api/v1/admin/platforms/test-jobs/:job_id
func (h *PlatformHandler) GetTestJob(c *gin.Context) {
	jobID := strings.TrimSpace(c.Param("job_id"))
	if jobID == "" {
		response.BadRequest(c, "job id is required")
		return
	}
	job := h.testJobs.Get(jobID)
	if job == nil {
		response.ErrorFrom(c, infraerrors.New(http.StatusNotFound, "PLATFORM_TEST_JOB_NOT_FOUND", "test job not found or expired"))
		return
	}
	response.Success(c, job)
}

// firstAPIKeyForPlatform 取该平台下第一个 API Key 账号的 key，供测试使用。
func (h *PlatformHandler) firstAPIKeyForPlatform(ctx context.Context, platformID string) (string, error) {
	if h.adminService == nil {
		return "", fmt.Errorf("admin service not configured")
	}
	accounts, _, err := h.adminService.ListAccounts(ctx, 1, 20, platformID, "", "", "", 0, "", "id", "asc")
	if err != nil {
		return "", err
	}
	for i := range accounts {
		key := strings.TrimSpace(accounts[i].GetCredential("api_key"))
		if key != "" {
			return key, nil
		}
	}
	return "", fmt.Errorf("no api key account")
}

// ---------------------------------------------------------------------------
// Capy 平台专用：模型清单与模型测试都走 Capy 账号凭据 + Capy transport。
// Capy 上游没有 OpenAI 兼容的 /v1/models 与 /v1/chat/completions。
// ---------------------------------------------------------------------------

// capyTestAccounts 取平台下可用于测试的 Capy 账号（active 且带完整会话凭据），
// 最多 limit 个。测试会按模型并行：一账号同一时刻只能跑一个 jam，账号越多越快。
func (h *PlatformHandler) capyTestAccounts(ctx context.Context, platformID string, limit int) ([]*service.Account, error) {
	if h.adminService == nil {
		return nil, fmt.Errorf("admin service not configured")
	}
	if limit < 1 {
		limit = 1
	}
	accounts, _, err := h.adminService.ListAccounts(ctx, 1, 50, platformID, "", "", "", 0, "", "id", "asc")
	if err != nil {
		return nil, err
	}
	out := make([]*service.Account, 0, limit)
	for i := range accounts {
		acc := accounts[i]
		if acc.Platform != platformID || !acc.IsActive() {
			continue
		}
		if strings.TrimSpace(acc.GetCredential("client_jwt")) == "" || strings.TrimSpace(acc.GetCredential("session_id")) == "" {
			continue
		}
		accCopy := acc
		out = append(out, &accCopy)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// capyNoAccountMessage 是平台下没有可用 Capy 账号时的统一报错文案。
const capyNoAccountMessage = "平台下没有可用的 Capy 账号（需要 active 且带 client_jwt / session_id），先导入账号再测试"

// capyFetchModelsFromAccounts 依次尝试账号拉取 Capy 模型清单（零价模型），
// 第一个成功的为准（个别账号可能已封，换下一个）。
func (h *PlatformHandler) capyFetchModelsFromAccounts(ctx context.Context, accounts []*service.Account) ([]string, error) {
	var lastErr error
	for _, acc := range accounts {
		models, err := service.CapyFetchModelIDs(ctx, acc, h.accountRepo)
		if err == nil && len(models) > 0 {
			return models, nil
		}
		if err != nil {
			lastErr = err
		} else if len(models) == 0 {
			lastErr = fmt.Errorf("capy: no free model returned")
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("capy: no usable account")
	}
	return nil, lastErr
}

// testCapyModels 处理平台管理「测试」（同步）：走 Capy transport 测已保存的模型。
func (h *PlatformHandler) testCapyModels(c *gin.Context, models []string) {
	ctx := c.Request.Context()
	accounts, err := h.capyTestAccounts(ctx, service.PlatformCapy, len(models))
	if err != nil || len(accounts) == 0 {
		response.ErrorFrom(c, infraerrors.BadRequest("CUSTOM_PLATFORM_NO_TEST_KEY", capyNoAccountMessage))
		return
	}
	// 单个 jam 通常 10-40s；多账号并发，整批 160s 封顶（前端 axios 超时 180s）。
	results := service.CapyTestModels(ctx, accounts, h.accountRepo, models, 160*time.Second)
	passed, timedOut := 0, 0
	for _, r := range results {
		if r.OK {
			passed++
		}
		if r.TimedOut {
			timedOut++
		}
	}
	response.Success(c, gin.H{
		"total":     len(results),
		"passed":    passed,
		"failed":    len(results) - passed,
		"timed_out": timedOut,
		"results":   results,
	})
}

// startCapyTestAllModels 处理平台管理「测试全部模型」（异步任务）：
// refresh 时用账号凭据调 /app/models 拉零价模型清单，再走 Capy transport 逐个测试。
func (h *PlatformHandler) startCapyTestAllModels(c *gin.Context, platform *service.CustomPlatform, req TestAllModelsRequest) {
	ctx := c.Request.Context()
	accounts, err := h.capyTestAccounts(ctx, service.PlatformCapy, 8)
	if err != nil || len(accounts) == 0 {
		response.ErrorFrom(c, infraerrors.BadRequest("CUSTOM_PLATFORM_NO_TEST_KEY", capyNoAccountMessage))
		return
	}

	var models []string
	if req.Refresh || platform == nil {
		fetched, fetchErr := h.capyFetchModelsFromAccounts(ctx, accounts)
		if fetchErr != nil {
			response.ErrorFrom(c, infraerrors.New(http.StatusBadGateway, "CUSTOM_PLATFORM_FETCH_MODELS_FAILED", "Capy 模型清单拉取失败: "+fetchErr.Error()))
			return
		}
		models = fetched
	} else {
		models = platform.DefaultModelIDs()
	}
	if len(models) == 0 {
		response.BadRequest(c, "upstream reported no models to test")
		return
	}

	job := h.testJobs.Start(len(models))
	go service.RunCapyModelTestJob(h.testJobs, job.ID, accounts, h.accountRepo, models)

	response.Success(c, gin.H{
		"job_id": job.ID,
		"total":  len(models),
		"models": models,
	})
}

// fetchCapyPlatformModels 处理「拉取模型」：用账号凭据调 Capy /app/models，只返回零价模型。
func (h *PlatformHandler) fetchCapyPlatformModels(c *gin.Context) {
	ctx := c.Request.Context()
	accounts, err := h.capyTestAccounts(ctx, service.PlatformCapy, 8)
	if err != nil || len(accounts) == 0 {
		response.ErrorFrom(c, infraerrors.BadRequest("CUSTOM_PLATFORM_NO_TEST_KEY", capyNoAccountMessage))
		return
	}
	models, err := h.capyFetchModelsFromAccounts(ctx, accounts)
	if err != nil {
		response.ErrorFrom(c, infraerrors.New(http.StatusBadGateway, "CUSTOM_PLATFORM_FETCH_MODELS_FAILED", "Capy 模型清单拉取失败: "+err.Error()))
		return
	}
	response.Success(c, gin.H{"models": models, "count": len(models)})
}

// FetchUpstreamModels 从平台上游拉取模型清单。
// POST /api/v1/admin/platforms/:id/fetch-models
//
// 直接请求上游 /v1/models，返回模型 ID 列表；不写入配置，由前端确认后保存。
func (h *PlatformHandler) FetchUpstreamModels(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))

	var req struct {
		APIKey  string `json:"api_key"`
		BaseURL string `json:"base_url"`
	}
	_ = c.ShouldBindJSON(&req)

	// 平台尚未保存时（新建流程）也能拉取：只要请求里带了 base_url 就直接用，
	// 不要求平台已存在。否则「新建平台 → 不知道有哪些模型 → 想拉取」这条最常见
	// 的路径会在第一步就卡在 platform not found。
	var platform *service.CustomPlatform
	if id != "" {
		if found, ok := h.registry.Lookup(id); ok {
			platform = found
		}
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" && platform != nil {
		baseURL = platform.BaseURL
	}
	if baseURL == "" {
		response.BadRequest(c, "base url is required to fetch models from an unsaved platform")
		return
	}
	// 优先用请求里显式带来的 key（新建流程的临时 key），其次才回退到该平台
	// 已有账号的 key。回退失败不直接报错：很多上游的 /v1/models 是公开的，
	// 没有 key 也能拉，先试再说。
	if platform != nil && id == service.PlatformCapy {
		h.fetchCapyPlatformModels(c)
		return
	}

	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" && platform != nil {
		if resolved, err := h.firstAPIKeyForPlatform(c.Request.Context(), id); err == nil {
			apiKey = resolved
		}
	}

	models, err := service.FetchUpstreamModelIDs(c.Request.Context(), baseURL, apiKey)
	if err != nil {
		msg := err.Error()
		// 上游要求鉴权 / 地址不对时，换成用户能据此行动的说明。
		if strings.Contains(msg, "HTTP 401") || strings.Contains(msg, "HTTP 403") {
			msg = "上游要求登录才能查询模型列表，请填写一个该平台的 Key 后重试"
		} else if strings.Contains(msg, "HTTP 404") {
			msg = "这个地址下没有模型列表，请确认 Base URL 是否正确（一般以 /v1 结尾）"
		}
		response.ErrorFrom(c, infraerrors.New(http.StatusBadGateway, "CUSTOM_PLATFORM_FETCH_MODELS_FAILED", msg))
		return
	}
	response.Success(c, gin.H{"models": models, "count": len(models)})
}
