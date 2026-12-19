package configstore

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// CreateAccountRule 创建账号识别与登录态绑定规则。
func (s *Store) CreateAccountRule(ctx context.Context, r resource.AccountRule) (resource.AccountRule, error) {
	meta, err := createSpecRow(ctx, s, tableAccountRules, r.Meta, r.DisplayName, r)
	if err != nil {
		return resource.AccountRule{}, err
	}

	r.Meta = meta

	return r, nil
}

// GetAccountRule 读取单个账号识别规则。
func (s *Store) GetAccountRule(ctx context.Context, cluster, namespace, name string) (resource.AccountRule, error) {
	meta, item, err := getSpecRow[resource.AccountRule](ctx, s, tableAccountRules, cluster, namespace, name)
	if err != nil {
		return resource.AccountRule{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListAccountRules 分页列出命名空间下的账号识别规则。
func (s *Store) ListAccountRules(ctx context.Context, namespace string, params ListParams) ([]resource.AccountRule, int64, error) {
	rows, total, err := listSpecRows[resource.AccountRule](ctx, s, tableAccountRules, namespace, params, nil, nil, "")
	if err != nil {
		return nil, 0, err
	}

	items := make([]resource.AccountRule, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		items[i] = r.body
	}

	return items, total, nil
}

// UpdateAccountRule 按乐观锁版本更新账号识别规则。
func (s *Store) UpdateAccountRule(ctx context.Context, r resource.AccountRule) (resource.AccountRule, error) {
	meta, err := updateSpecRow(ctx, s, tableAccountRules, r.Meta, r.DisplayName, r)
	if err != nil {
		return resource.AccountRule{}, err
	}

	r.Meta = meta

	return r, nil
}

// DeleteAccountRule 删除账号识别规则。
func (s *Store) DeleteAccountRule(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableAccountRules, cluster, namespace, name)
}

// BlockAccount 写入或更新业务账号封禁记录并触发 configstore 变更通知，使 Edge 数据面立即 403 拦截。
func (s *Store) BlockAccount(ctx context.Context, b resource.BlockedAccount) (resource.BlockedAccount, error) {
	b.Cluster = gateway.NormalizeCluster(b.Cluster)

	var out resource.BlockedAccount
	err := s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		err := tx.QueryRow(ctx, `
			INSERT INTO blocked_accounts (cluster, namespace, principal, reason, expires_at)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (cluster, namespace, principal) DO UPDATE SET
				reason = EXCLUDED.reason,
				expires_at = EXCLUDED.expires_at,
				spec_revision = nextval('ingate_spec_revision_seq')
			RETURNING cluster, namespace, principal, reason, expires_at, spec_revision, created_at
		`, b.Cluster, b.Namespace, b.Principal, b.Reason, b.ExpiresAt).Scan(
			&out.Cluster,
			&out.Namespace,
			&out.Principal,
			&out.Reason,
			&out.ExpiresAt,
			&out.Revision,
			&out.CreatedAt,
		)
		if err != nil {
			return 0, fmt.Errorf("block account: %w", err)
		}

		return out.Revision, nil
	})
	if err != nil {
		return resource.BlockedAccount{}, err
	}

	return out, nil
}

// UnblockAccount 解除指定业务账号封禁并触发 configstore 变更通知（幂等：不存在亦返回 nil）。
func (s *Store) UnblockAccount(ctx context.Context, cluster, namespace, principal string) error {
	cluster = gateway.NormalizeCluster(cluster)

	return s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(ctx, `
			DELETE FROM blocked_accounts
			WHERE cluster = $1 AND namespace = $2 AND principal = $3
		`, cluster, namespace, principal)
		if err != nil {
			return 0, fmt.Errorf("unblock account: %w", err)
		}

		if tag.RowsAffected() == 0 {
			return 0, nil
		}

		return nextRevisionTx(ctx, tx)
	})
}

// ListBlockedAccounts 列出指定命名空间下当前未过期的封禁账号集合。
func (s *Store) ListBlockedAccounts(ctx context.Context, cluster, namespace string) ([]resource.BlockedAccount, error) {
	cluster = gateway.NormalizeCluster(cluster)

	rows, err := s.pool.Query(ctx, `
		SELECT cluster, namespace, principal, reason, expires_at, spec_revision, created_at
		FROM blocked_accounts
		WHERE cluster = $1 AND namespace = $2 AND (expires_at IS NULL OR expires_at > now())
		ORDER BY created_at DESC, principal ASC
	`, cluster, namespace)
	if err != nil {
		return nil, fmt.Errorf("list blocked accounts: %w", err)
	}

	defer rows.Close()

	var items []resource.BlockedAccount
	for rows.Next() {
		var b resource.BlockedAccount
		if err := rows.Scan(
			&b.Cluster, &b.Namespace, &b.Principal, &b.Reason, &b.ExpiresAt, &b.Revision, &b.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan blocked account: %w", err)
		}

		items = append(items, b)
	}

	return items, rows.Err()
}

func listAllAccountRulesTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.AccountRule, error) {
	rows, err := listAllSpecTx[resource.AccountRule](ctx, tx, tableAccountRules, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.AccountRule, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}

func listAllBlockedAccountsTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.BlockedAccount, error) {
	rows, err := tx.Query(ctx, `
		SELECT cluster, namespace, principal, reason, expires_at, spec_revision, created_at
		FROM blocked_accounts
		WHERE cluster = $1 AND (expires_at IS NULL OR expires_at > now())
		ORDER BY namespace ASC, principal ASC
	`, cluster)
	if err != nil {
		return nil, fmt.Errorf("load snapshot blocked accounts: %w", err)
	}

	defer rows.Close()

	var out []resource.BlockedAccount
	for rows.Next() {
		var b resource.BlockedAccount
		if err := rows.Scan(
			&b.Cluster, &b.Namespace, &b.Principal, &b.Reason, &b.ExpiresAt, &b.Revision, &b.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan snapshot blocked account: %w", err)
		}

		out = append(out, b)
	}

	return out, rows.Err()
}
