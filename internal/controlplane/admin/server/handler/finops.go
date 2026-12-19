package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// ModelPricingHandler 处理模型定价表的增删改查。
type ModelPricingHandler struct {
	svc *service.CRUD[resource.ModelPricing]
}

// BudgetPolicyHandler 处理 FinOps 预算策略 CRUD 与月度支出账本查询。
type BudgetPolicyHandler struct {
	svc    *service.CRUD[resource.BudgetPolicy]
	finops *service.FinOps
}

// NewModelPricing 创建模型定价处理器。
func NewModelPricing(svc *service.CRUD[resource.ModelPricing]) *ModelPricingHandler {
	return &ModelPricingHandler{svc: svc}
}

// NewBudgetPolicy 创建 FinOps 预算策略处理器。
func NewBudgetPolicy(svc *service.CRUD[resource.BudgetPolicy], finops *service.FinOps) *BudgetPolicyHandler {
	return &BudgetPolicyHandler{svc: svc, finops: finops}
}

// RegisterRoutes 注册模型定价表 CRUD 路由（复数 /model-pricings）。
func (h *ModelPricingHandler) RegisterRoutes(rg *gin.RouterGroup) {
	group := rg.Group("/model-pricings")
	group.POST("", h.Create)
	group.GET("", h.List)
	group.GET("/:name", h.Get)
	group.PUT("/:name", h.Update)
	group.DELETE("/:name", h.Delete)
}

// Create 创建模型定价条目。
func (h *ModelPricingHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个模型定价条目。
func (h *ModelPricingHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toModelPricing(item), err)
}

// List 分页列出模型定价表。
func (h *ModelPricingHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新模型定价条目。
func (h *ModelPricingHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateModelPricingRequest) (api.ModelPricing, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.ModelPricing{
			DisplayName:                 req.DisplayName,
			Provider:                    req.Provider,
			Model:                       req.Model,
			InputPerMillionMicros:       req.InputPerMillionMicros,
			CachedInputPerMillionMicros: req.CachedInputPerMillionMicros,
			OutputPerMillionMicros:      req.OutputPerMillionMicros,
			Currency:                    req.Currency,
		})

		return toModelPricing(updated), err
	})
}

// Delete 删除模型定价条目。
func (h *ModelPricingHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

// RegisterRoutes 注册 FinOps 预算策略与月度账本路由。
func (h *BudgetPolicyHandler) RegisterRoutes(rg *gin.RouterGroup) {
	group := rg.Group("/budgets")
	group.GET("/spend", h.ListSpend)
	group.POST("", h.Create)
	group.GET("", h.List)
	group.GET("/:name", h.Get)
	group.PUT("/:name", h.Update)
	group.DELETE("/:name", h.Delete)
}

// ListSpend 查询指定自然月的费用账本汇总。
func (h *BudgetPolicyHandler) ListSpend(c *gin.Context) {
	ctx := c.Request.Context()
	period, ledgers, err := h.finops.ListBudgetLedgers(ctx, service.NamespaceFromContext(ctx), c.Query("periodYm"))
	if err != nil {
		core.WriteResponse(c, nil, err)
		return
	}

	items := make([]api.BudgetSpendItem, len(ledgers))
	for i, l := range ledgers {
		items[i] = api.BudgetSpendItem{
			Consumer:    l.ConsumerName,
			PeriodYM:    l.PeriodYM,
			SpentMicros: l.SpentMicros,
			Alerted:     l.Alerted,
			UpdatedAt:   timePtr(l.UpdatedAt),
		}
	}

	core.WriteResponse(c, &api.ListBudgetSpendResponse{PeriodYM: period, Items: items}, nil)
}

// Create 创建 FinOps 预算策略。
func (h *BudgetPolicyHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个 FinOps 预算策略。
func (h *BudgetPolicyHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toBudgetPolicy(item), err)
}

// List 分页列出 FinOps 预算策略。
func (h *BudgetPolicyHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 FinOps 预算策略。
func (h *BudgetPolicyHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateBudgetPolicyRequest) (api.BudgetPolicy, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.BudgetPolicy{
			DisplayName:        req.DisplayName,
			Consumer:           req.Consumer,
			MonthlyLimitMicros: req.MonthlyLimitMicros,
			HardLimit:          req.HardLimit,
			AlertThresholdPct:  req.AlertThresholdPct,
			Enabled:            req.Enabled,
		})

		return toBudgetPolicy(updated), err
	})
}

// Delete 删除 FinOps 预算策略。
func (h *BudgetPolicyHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

func (h *ModelPricingHandler) create(ctx context.Context, req *api.CreateModelPricingRequest) (api.ModelPricing, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), req.Name, resource.ModelPricing{
		DisplayName:                 req.DisplayName,
		Provider:                    req.Provider,
		Model:                       req.Model,
		InputPerMillionMicros:       req.InputPerMillionMicros,
		CachedInputPerMillionMicros: req.CachedInputPerMillionMicros,
		OutputPerMillionMicros:      req.OutputPerMillionMicros,
		Currency:                    req.Currency,
	})

	return toModelPricing(created), err
}

func (h *ModelPricingHandler) list(ctx context.Context, req *api.PageQuery) (*api.PageResponse[api.ModelPricing], error) {
	page, err := h.svc.List(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.ModelPricing, len(page.Items))
	for i, item := range page.Items {
		items[i] = toModelPricing(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func (h *BudgetPolicyHandler) create(ctx context.Context, req *api.CreateBudgetPolicyRequest) (api.BudgetPolicy, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), req.Name, resource.BudgetPolicy{
		DisplayName:        req.DisplayName,
		Consumer:           req.Consumer,
		MonthlyLimitMicros: req.MonthlyLimitMicros,
		HardLimit:          req.HardLimit,
		AlertThresholdPct:  req.AlertThresholdPct,
		Enabled:            req.Enabled,
	})

	return toBudgetPolicy(created), err
}

func (h *BudgetPolicyHandler) list(ctx context.Context, req *api.PageQuery) (*api.PageResponse[api.BudgetPolicy], error) {
	page, err := h.svc.List(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.BudgetPolicy, len(page.Items))
	for i, item := range page.Items {
		items[i] = toBudgetPolicy(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toModelPricing(item resource.ModelPricing) api.ModelPricing {
	return api.ModelPricing{
		Namespace:                   item.Meta.Namespace,
		Name:                        item.Meta.Name,
		DisplayName:                 item.DisplayName,
		Provider:                    item.Provider,
		Model:                       item.Model,
		InputPerMillionMicros:       item.InputPerMillionMicros,
		CachedInputPerMillionMicros: item.CachedInputPerMillionMicros,
		OutputPerMillionMicros:      item.OutputPerMillionMicros,
		Currency:                    item.Currency,
		Version:                     item.Meta.Version,
		CreatedAt:                   timePtr(item.Meta.CreatedAt),
		UpdatedAt:                   timePtr(item.Meta.UpdatedAt),
	}
}

func toBudgetPolicy(item resource.BudgetPolicy) api.BudgetPolicy {
	return api.BudgetPolicy{
		Namespace:          item.Meta.Namespace,
		Name:               item.Meta.Name,
		DisplayName:        item.DisplayName,
		Consumer:           item.Consumer,
		MonthlyLimitMicros: item.MonthlyLimitMicros,
		HardLimit:          item.HardLimit,
		AlertThresholdPct:  item.AlertThresholdPct,
		Enabled:            item.Enabled,
		Version:            item.Meta.Version,
		CreatedAt:          timePtr(item.Meta.CreatedAt),
		UpdatedAt:          timePtr(item.Meta.UpdatedAt),
	}
}
