package service

import (
	"context"
	"strings"
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/controlplane/store/opsstore"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// Security 提供 API 资产发现清单、业务账号画像查询与基于 configstore.blocked_accounts 的权威封禁/解封操作。
type Security struct {
	config   *configstore.Store
	ops      *opsstore.Store
	cluster  string
	readOnly bool
}

// NewSecurity 构造 API 与账号安全洞察服务。
func NewSecurity(config *configstore.Store, ops *opsstore.Store, cluster string, readOnly bool) *Security {
	return &Security{
		config:   config,
		ops:      ops,
		cluster:  gateway.NormalizeCluster(cluster),
		readOnly: readOnly,
	}
}

// ListAPIAssets 分页列出指定命名空间下由 analyzer 发现的 API 资产清单。
func (s *Security) ListAPIAssets(ctx context.Context, params ListParams) (Page[APIAsset], error) {
	params = params.WithDefaultPagination()
	if s.ops == nil {
		return Page[APIAsset]{Page: params.Page, PageSize: params.PageSize}, nil
	}

	rows, total, err := s.ops.ListAPIAssets(ctx, params.Namespace, opsstore.ListParams{
		Cluster:  s.cluster,
		Query:    params.Query,
		Page:     params.Page,
		PageSize: params.PageSize,
	})
	if err != nil {
		return Page[APIAsset]{}, mapStoreError(err, ResourceAPIAsset)
	}

	items := make([]APIAsset, len(rows))
	for i, row := range rows {
		items[i] = toServiceAPIAsset(row)
	}

	return Page[APIAsset]{
		Items:    items,
		Total:    total,
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}

// ListAccountProfiles 分页列出业务账号访问画像，并实时关联 configstore.blocked_accounts 的权威封禁态。
func (s *Security) ListAccountProfiles(ctx context.Context, params ListParams) (Page[AccountProfile], error) {
	params = params.WithDefaultPagination()
	if s.ops == nil {
		return Page[AccountProfile]{Page: params.Page, PageSize: params.PageSize}, nil
	}

	rows, total, err := s.ops.ListAccountProfiles(ctx, params.Namespace, opsstore.ListParams{
		Cluster:  s.cluster,
		Query:    params.Query,
		Page:     params.Page,
		PageSize: params.PageSize,
	})
	if err != nil {
		return Page[AccountProfile]{}, mapStoreError(err, ResourceAccountProfile)
	}

	items := make([]AccountProfile, len(rows))
	for i, row := range rows {
		items[i] = toServiceAccountProfile(row, false)
	}

	if s.config != nil && len(items) > 0 {
		blockedList, err := s.config.ListBlockedAccounts(ctx, s.cluster, params.Namespace)
		if err != nil {
			return Page[AccountProfile]{}, mapStoreError(err, ResourceAccountProfile)
		}

		blockedSet := make(map[string]struct{}, len(blockedList))
		for _, b := range blockedList {
			blockedSet[b.Principal] = struct{}{}
		}

		for i := range items {
			_, items[i].Blocked = blockedSet[items[i].Principal]
		}
	}

	return Page[AccountProfile]{
		Items:    items,
		Total:    total,
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}

// BlockAccount 在 configstore.blocked_accounts 写入封禁记录并触发 Delta ADS 实时下发至 Edge 数据面。
func (s *Security) BlockAccount(ctx context.Context, namespace, principal, reason string, expiresAt *time.Time) (AccountProfile, error) {
	if s.readOnly {
		return AccountProfile{}, mapStoreError(errReadOnly, ResourceAccountProfile)
	}

	principal = strings.TrimSpace(principal)
	if principal == "" {
		return AccountProfile{}, errorsx.ErrInvalidArgument.WithMessage("principal is required")
	}

	if s.config == nil {
		return AccountProfile{}, errorsx.ErrInternal.WithMessage("config store is not configured")
	}

	if _, err := s.config.BlockAccount(ctx, resource.BlockedAccount{
		Cluster:   s.cluster,
		Namespace: namespace,
		Principal: principal,
		Reason:    strings.TrimSpace(reason),
		ExpiresAt: expiresAt,
	}); err != nil {
		return AccountProfile{}, mapStoreError(err, ResourceAccountProfile)
	}

	return s.readProfileWithBlockedState(ctx, namespace, principal, true)
}

// UnblockAccount 从 configstore.blocked_accounts 移除封禁记录并触发 Delta ADS 实时解封。
func (s *Security) UnblockAccount(ctx context.Context, namespace, principal string) (AccountProfile, error) {
	if s.readOnly {
		return AccountProfile{}, mapStoreError(errReadOnly, ResourceAccountProfile)
	}

	principal = strings.TrimSpace(principal)
	if principal == "" {
		return AccountProfile{}, errorsx.ErrInvalidArgument.WithMessage("principal is required")
	}

	if s.config == nil {
		return AccountProfile{}, errorsx.ErrInternal.WithMessage("config store is not configured")
	}

	if err := s.config.UnblockAccount(ctx, s.cluster, namespace, principal); err != nil {
		return AccountProfile{}, mapStoreError(err, ResourceAccountProfile)
	}

	return s.readProfileWithBlockedState(ctx, namespace, principal, false)
}

func (s *Security) readProfileWithBlockedState(ctx context.Context, namespace, principal string, blocked bool) (AccountProfile, error) {
	if s.ops == nil {
		return AccountProfile{
			Cluster:   s.cluster,
			Namespace: namespace,
			Principal: principal,
			Blocked:   blocked,
		}, nil
	}

	profile, err := s.ops.GetAccountProfile(ctx, s.cluster, namespace, principal)
	if err != nil {
		return AccountProfile{}, mapStoreError(err, ResourceAccountProfile)
	}

	return toServiceAccountProfile(profile, blocked), nil
}

func toServiceAPIAsset(a opsstore.APIAsset) APIAsset {
	return APIAsset{
		Cluster:        a.Cluster,
		Namespace:      a.Namespace,
		Host:           a.Host,
		Method:         a.Method,
		PathTemplate:   a.PathTemplate,
		SampleCount:    a.SampleCount,
		ErrorCount:     a.ErrorCount,
		SuspectedLogin: a.SuspectedLogin,
		SuggestedRule:  a.SuggestedRule,
		FirstSeenAt:    a.FirstSeenAt,
		LastSeenAt:     a.LastSeenAt,
	}
}

func toServiceAccountProfile(p opsstore.AccountProfile, blocked bool) AccountProfile {
	return AccountProfile{
		Cluster:       p.Cluster,
		Namespace:     p.Namespace,
		Principal:     p.Principal,
		TotalRequests: p.TotalRequests,
		ErrorRequests: p.ErrorRequests,
		Blocked:       blocked,
		LastPath:      p.LastPath,
		LastSeenAt:    p.LastSeenAt,
	}
}
