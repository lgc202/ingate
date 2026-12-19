package configstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// CredentialReference 描述引用某个受管凭据的上游资源或网关。
type CredentialReference struct {
	Kind      resource.Kind `json:"kind"`
	Namespace string        `json:"namespace"`
	Name      string        `json:"name"`
}

// InUseError 携带阻止删除的引用方清单，供服务层构造 409 冲突详情。
type InUseError struct {
	References []CredentialReference
}

type credentialMetadata struct {
	KeyPrefix string            `json:"keyPrefix,omitempty"`
	TLSMeta   *resource.TLSMeta `json:"tlsMeta,omitempty"`
}

// Error 返回人类可读的引用冲突摘要。
func (e *InUseError) Error() string {
	return fmt.Sprintf("credential is still referenced by %d resource(s)", len(e.References))
}

// Unwrap 允许调用方通过 errors.Is(err, ErrInUse) 识别引用冲突。
func (e *InUseError) Unwrap() error {
	return ErrInUse
}

// CreateCredential 加密写入受管凭据（使用绑定 credential_type 的 AAD 执行 AES-256-GCM 加密）。
func (s *Store) CreateCredential(ctx context.Context, cred resource.Credential) (resource.Credential, error) {
	cred.Meta.Cluster = gateway.NormalizeCluster(cred.Meta.Cluster)

	var out resource.Credential
	err := s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		var txErr error
		out, txErr = s.insertCredentialTx(ctx, tx, cred)
		if txErr != nil {
			return 0, txErr
		}

		return out.Meta.Revision, nil
	})
	if err != nil {
		return resource.Credential{}, err
	}

	return out, nil
}

// GetCredential 读取并解密指定受管凭据（仅用于需要载荷的受控路径）。
func (s *Store) GetCredential(ctx context.Context, cluster, namespace, name string) (resource.Credential, error) {
	cluster = gateway.NormalizeCluster(cluster)

	var out resource.Credential
	var rawMeta, rawPayload []byte
	var credType string
	err := s.pool.QueryRow(ctx, `
		SELECT cluster, namespace, name, display_name, credential_type, metadata, payload_encrypted,
		       version, spec_revision, created_at, updated_at
		FROM credentials
		WHERE cluster = $1 AND namespace = $2 AND name = $3
	`, cluster, namespace, name).Scan(
		&out.Meta.Cluster,
		&out.Meta.Namespace,
		&out.Meta.Name,
		&out.DisplayName,
		&credType,
		&rawMeta,
		&rawPayload,
		&out.Meta.Version,
		&out.Meta.Revision,
		&out.Meta.CreatedAt,
		&out.Meta.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return resource.Credential{}, ErrNotFound
	}

	if err != nil {
		return resource.Credential{}, fmt.Errorf("get credential: %w", err)
	}

	out.Type = resource.CredentialType(credType)
	if err := applyCredentialMetaJSON(&out, rawMeta); err != nil {
		return resource.Credential{}, err
	}

	payload, err := s.decryptCredentialPayload(cluster, namespace, name, out.Type, rawPayload)
	if err != nil {
		return resource.Credential{}, err
	}

	out.Payload = payload

	return out, nil
}

// GetCredentialMeta 读取指定受管凭据的非敏感元数据（不触发解密）。
func (s *Store) GetCredentialMeta(ctx context.Context, cluster, namespace, name string) (resource.Credential, error) {
	cluster = gateway.NormalizeCluster(cluster)

	var out resource.Credential
	var rawMeta []byte
	var credType string
	err := s.pool.QueryRow(ctx, `
		SELECT cluster, namespace, name, display_name, credential_type, metadata,
		       version, spec_revision, created_at, updated_at
		FROM credentials
		WHERE cluster = $1 AND namespace = $2 AND name = $3
	`, cluster, namespace, name).Scan(
		&out.Meta.Cluster,
		&out.Meta.Namespace,
		&out.Meta.Name,
		&out.DisplayName,
		&credType,
		&rawMeta,
		&out.Meta.Version,
		&out.Meta.Revision,
		&out.Meta.CreatedAt,
		&out.Meta.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return resource.Credential{}, ErrNotFound
	}

	if err != nil {
		return resource.Credential{}, fmt.Errorf("get credential metadata: %w", err)
	}

	out.Type = resource.CredentialType(credType)
	if err := applyCredentialMetaJSON(&out, rawMeta); err != nil {
		return resource.Credential{}, err
	}

	return out, nil
}

// ListCredentials 按类型与关键词分页列出受管凭据的非敏感元数据（零解密）。
func (s *Store) ListCredentials(ctx context.Context, namespace string, params ListParams) ([]resource.Credential, int64, error) {
	cluster, search, page, pageSize := normalizeListParams(params)
	limit, offset := postgres.PageBounds(page, pageSize)
	like := postgres.LikePattern(search)
	credType := strings.TrimSpace(params.Type)

	var total int64
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM credentials
		WHERE cluster = $1 AND namespace = $2
		  AND ($3 = '' OR credential_type = $3)
		  AND ($4::text IS NULL OR name ILIKE $4 ESCAPE '!' OR display_name ILIKE $4 ESCAPE '!')
	`, cluster, namespace, credType, like).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count credentials: %w", err)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT cluster, namespace, name, display_name, credential_type, metadata,
		       version, spec_revision, created_at, updated_at
		FROM credentials
		WHERE cluster = $1 AND namespace = $2
		  AND ($3 = '' OR credential_type = $3)
		  AND ($4::text IS NULL OR name ILIKE $4 ESCAPE '!' OR display_name ILIKE $4 ESCAPE '!')
		ORDER BY created_at DESC, name ASC
		LIMIT $5 OFFSET $6
	`, cluster, namespace, credType, like, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list credentials: %w", err)
	}

	defer rows.Close()

	var items []resource.Credential
	for rows.Next() {
		var item resource.Credential
		var rawMeta []byte
		var rowType string
		if err := rows.Scan(
			&item.Meta.Cluster,
			&item.Meta.Namespace,
			&item.Meta.Name,
			&item.DisplayName,
			&rowType,
			&rawMeta,
			&item.Meta.Version,
			&item.Meta.Revision,
			&item.Meta.CreatedAt,
			&item.Meta.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan credential metadata: %w", err)
		}

		item.Type = resource.CredentialType(rowType)
		if err := applyCredentialMetaJSON(&item, rawMeta); err != nil {
			return nil, 0, err
		}

		items = append(items, item)
	}

	return items, total, rows.Err()
}

// UpdateCredential 按乐观锁版本更新凭据展示名与可选新载荷；cred.Payload 为 nil 时保留既有密文与元数据。
func (s *Store) UpdateCredential(ctx context.Context, cred resource.Credential) (resource.Credential, error) {
	cred.Meta.Cluster = gateway.NormalizeCluster(cred.Meta.Cluster)

	var out resource.Credential
	err := s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		var row pgx.Row
		if cred.Payload != nil {
			encodedPayload, err := s.encryptCredentialPayload(
				cred.Meta.Cluster, cred.Meta.Namespace, cred.Meta.Name, cred.Type, cred.Payload,
			)
			if err != nil {
				return 0, err
			}

			metaJSON, err := marshalCredentialMetaJSON(cred)
			if err != nil {
				return 0, err
			}

			if cred.Meta.Version > 0 {
				row = tx.QueryRow(ctx, `
					UPDATE credentials
					SET display_name = $4, metadata = $5, payload_encrypted = $6,
					    version = version + 1, spec_revision = nextval('ingate_spec_revision_seq'), updated_at = now()
					WHERE cluster = $1 AND namespace = $2 AND name = $3 AND credential_type = $7 AND version = $8
					RETURNING cluster, namespace, name, display_name, credential_type, metadata,
					          version, spec_revision, created_at, updated_at
				`, cred.Meta.Cluster, cred.Meta.Namespace, cred.Meta.Name, cred.DisplayName, metaJSON, encodedPayload, string(cred.Type), cred.Meta.Version)
			} else {
				row = tx.QueryRow(ctx, `
					UPDATE credentials
					SET display_name = $4, metadata = $5, payload_encrypted = $6,
					    version = version + 1, spec_revision = nextval('ingate_spec_revision_seq'), updated_at = now()
					WHERE cluster = $1 AND namespace = $2 AND name = $3 AND credential_type = $7
					RETURNING cluster, namespace, name, display_name, credential_type, metadata,
					          version, spec_revision, created_at, updated_at
				`, cred.Meta.Cluster, cred.Meta.Namespace, cred.Meta.Name, cred.DisplayName, metaJSON, encodedPayload, string(cred.Type))
			}
		} else {
			if cred.Meta.Version > 0 {
				row = tx.QueryRow(ctx, `
					UPDATE credentials
					SET display_name = $4, version = version + 1,
					    spec_revision = nextval('ingate_spec_revision_seq'), updated_at = now()
					WHERE cluster = $1 AND namespace = $2 AND name = $3 AND version = $5
					RETURNING cluster, namespace, name, display_name, credential_type, metadata,
					          version, spec_revision, created_at, updated_at
				`, cred.Meta.Cluster, cred.Meta.Namespace, cred.Meta.Name, cred.DisplayName, cred.Meta.Version)
			} else {
				row = tx.QueryRow(ctx, `
					UPDATE credentials
					SET display_name = $4, version = version + 1,
					    spec_revision = nextval('ingate_spec_revision_seq'), updated_at = now()
					WHERE cluster = $1 AND namespace = $2 AND name = $3
					RETURNING cluster, namespace, name, display_name, credential_type, metadata,
					          version, spec_revision, created_at, updated_at
				`, cred.Meta.Cluster, cred.Meta.Namespace, cred.Meta.Name, cred.DisplayName)
			}
		}

		var rawMeta []byte
		var rowType string
		err := row.Scan(
			&out.Meta.Cluster,
			&out.Meta.Namespace,
			&out.Meta.Name,
			&out.DisplayName,
			&rowType,
			&rawMeta,
			&out.Meta.Version,
			&out.Meta.Revision,
			&out.Meta.CreatedAt,
			&out.Meta.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			if checkErr := tx.QueryRow(ctx, `
				SELECT EXISTS(SELECT 1 FROM credentials WHERE cluster = $1 AND namespace = $2 AND name = $3)
			`, cred.Meta.Cluster, cred.Meta.Namespace, cred.Meta.Name).Scan(&exists); checkErr == nil && exists {
				return 0, ErrConflict
			}

			return 0, ErrNotFound
		}

		if err != nil {
			return 0, mapPGError(err, "update credential")
		}

		out.Type = resource.CredentialType(rowType)
		if err := applyCredentialMetaJSON(&out, rawMeta); err != nil {
			return 0, err
		}

		return out.Meta.Revision, nil
	})
	if err != nil {
		return resource.Credential{}, err
	}

	return out, nil
}

// FindCredentialReferences 查询同命名空间下引用指定凭据的全部网关与上游后端。
func (s *Store) FindCredentialReferences(ctx context.Context, cluster, namespace, name string) ([]CredentialReference, error) {
	cluster = gateway.NormalizeCluster(cluster)
	var refs []CredentialReference
	err := postgres.ReadOnlyTx(ctx, s.pool, func(tx pgx.Tx) error {
		var txErr error
		refs, txErr = findCredentialReferencesTx(ctx, tx, cluster, namespace, name)

		return txErr
	})
	if err != nil {
		return nil, err
	}

	return refs, nil
}

// DeleteCredential 校验引用完整性后删除指定受管凭据；仍被引用时返回 *InUseError。
func (s *Store) DeleteCredential(ctx context.Context, cluster, namespace, name string) error {
	cluster = gateway.NormalizeCluster(cluster)

	return s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		refs, err := findCredentialReferencesTx(ctx, tx, cluster, namespace, name)
		if err != nil {
			return 0, err
		}

		if len(refs) > 0 {
			return 0, &InUseError{References: refs}
		}

		tag, err := tx.Exec(ctx, `
			DELETE FROM credentials WHERE cluster = $1 AND namespace = $2 AND name = $3
		`, cluster, namespace, name)
		if err != nil {
			return 0, fmt.Errorf("delete credential: %w", err)
		}

		if tag.RowsAffected() == 0 {
			return 0, ErrNotFound
		}

		return nextRevisionTx(ctx, tx)
	})
}

func (s *Store) insertCredentialTx(ctx context.Context, tx pgx.Tx, cred resource.Credential) (resource.Credential, error) {
	encodedPayload, err := s.encryptCredentialPayload(
		cred.Meta.Cluster, cred.Meta.Namespace, cred.Meta.Name, cred.Type, cred.Payload,
	)
	if err != nil {
		return resource.Credential{}, err
	}

	metaJSON, err := marshalCredentialMetaJSON(cred)
	if err != nil {
		return resource.Credential{}, err
	}

	var out resource.Credential
	var rawMeta []byte
	var rowType string
	err = tx.QueryRow(ctx, `
		INSERT INTO credentials (cluster, namespace, name, display_name, credential_type, metadata, payload_encrypted)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING cluster, namespace, name, display_name, credential_type, metadata,
		          version, spec_revision, created_at, updated_at
	`, cred.Meta.Cluster, cred.Meta.Namespace, cred.Meta.Name, cred.DisplayName, string(cred.Type), metaJSON, encodedPayload).Scan(
		&out.Meta.Cluster,
		&out.Meta.Namespace,
		&out.Meta.Name,
		&out.DisplayName,
		&rowType,
		&rawMeta,
		&out.Meta.Version,
		&out.Meta.Revision,
		&out.Meta.CreatedAt,
		&out.Meta.UpdatedAt,
	)
	if err != nil {
		return resource.Credential{}, mapPGError(err, "create credential")
	}

	out.Type = resource.CredentialType(rowType)
	if err := applyCredentialMetaJSON(&out, rawMeta); err != nil {
		return resource.Credential{}, err
	}

	return out, nil
}

func (s *Store) listAllCredentialsTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.Credential, error) {
	rows, err := tx.Query(ctx, `
		SELECT cluster, namespace, name, display_name, credential_type, metadata, payload_encrypted,
		       version, spec_revision, created_at, updated_at
		FROM credentials WHERE cluster = $1 ORDER BY namespace ASC, name ASC
	`, cluster)
	if err != nil {
		return nil, fmt.Errorf("load snapshot credentials: %w", err)
	}

	defer rows.Close()

	var items []resource.Credential
	for rows.Next() {
		var item resource.Credential
		var rawMeta, rawPayload []byte
		var credType string
		if err := rows.Scan(
			&item.Meta.Cluster, &item.Meta.Namespace, &item.Meta.Name, &item.DisplayName,
			&credType, &rawMeta, &rawPayload, &item.Meta.Version, &item.Meta.Revision,
			&item.Meta.CreatedAt, &item.Meta.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan snapshot credential: %w", err)
		}

		item.Type = resource.CredentialType(credType)
		if err := applyCredentialMetaJSON(&item, rawMeta); err != nil {
			return nil, err
		}

		payload, err := s.decryptCredentialPayload(item.Meta.Cluster, item.Meta.Namespace, item.Meta.Name, item.Type, rawPayload)
		if err != nil {
			return nil, err
		}

		item.Payload = payload
		items = append(items, item)
	}

	return items, rows.Err()
}

func (s *Store) encryptCredentialPayload(cluster, namespace, name string, credType resource.CredentialType, payload *resource.CredentialPayload) ([]byte, error) {
	if payload == nil {
		return nil, errors.New("credential payload is required")
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal credential payload: %w", err)
	}

	ks := s.currentKeySet()
	if ks == nil {
		return raw, nil
	}

	sealed, err := ks.Encrypt(raw, credentialAAD(cluster, namespace, name, credType))
	if err != nil {
		return nil, fmt.Errorf("encrypt credential payload: %w", err)
	}

	return sealed, nil
}

func (s *Store) decryptCredentialPayload(cluster, namespace, name string, credType resource.CredentialType, stored []byte) (*resource.CredentialPayload, error) {
	raw := stored
	if ks := s.currentKeySet(); ks != nil {
		plain, err := ks.Decrypt(stored, credentialAAD(cluster, namespace, name, credType))
		if err != nil {
			return nil, fmt.Errorf("decrypt credential payload: %w", err)
		}

		raw = plain
	}

	var payload resource.CredentialPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("unmarshal credential payload: %w", err)
	}

	return &payload, nil
}

func findCredentialReferencesTx(ctx context.Context, tx pgx.Tx, cluster, namespace, name string) ([]CredentialReference, error) {
	rows, err := tx.Query(ctx, `
		SELECT 'Gateway' AS kind, namespace, name
		FROM gateways
		WHERE cluster = $1 AND namespace = $2
		  AND EXISTS (
			SELECT 1 FROM jsonb_array_elements(COALESCE(spec->'listeners', '[]'::jsonb)) l
			WHERE l->'tls'->>'credential' = $3
		  )
		UNION ALL
		SELECT 'Backend' AS kind, namespace, name
		FROM backends
		WHERE cluster = $1 AND namespace = $2
		  AND spec->'tls'->>'caCredential' = $3
		UNION ALL
		SELECT 'AIBackend' AS kind, namespace, name
		FROM ai_backends
		WHERE cluster = $1 AND namespace = $2
		  AND (spec->'auth'->>'credential' = $3 OR spec->'tls'->>'caCredential' = $3)
		UNION ALL
		SELECT 'MCPBackend' AS kind, namespace, name
		FROM mcp_backends
		WHERE cluster = $1 AND namespace = $2
		  AND (spec->'auth'->>'credential' = $3 OR spec->'tls'->>'caCredential' = $3)
		ORDER BY kind ASC, name ASC
	`, cluster, namespace, name)
	if err != nil {
		return nil, fmt.Errorf("find credential references: %w", err)
	}

	defer rows.Close()

	var refs []CredentialReference
	for rows.Next() {
		var kindStr string
		var ref CredentialReference
		if err := rows.Scan(&kindStr, &ref.Namespace, &ref.Name); err != nil {
			return nil, fmt.Errorf("scan credential reference: %w", err)
		}

		ref.Kind = resource.Kind(kindStr)
		refs = append(refs, ref)
	}

	return refs, rows.Err()
}

func credentialAAD(cluster, namespace, name string, credType resource.CredentialType) []byte {
	return []byte("credential:" + cluster + "/" + namespace + "/" + name + ":" + string(credType))
}

func marshalCredentialMetaJSON(cred resource.Credential) ([]byte, error) {
	meta := credentialMetadata{
		KeyPrefix: cred.KeyPrefix,
		TLSMeta:   cred.TLSMeta,
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return nil, fmt.Errorf("marshal credential metadata: %w", err)
	}

	return raw, nil
}

func applyCredentialMetaJSON(cred *resource.Credential, raw []byte) error {
	if len(raw) == 0 {
		return nil
	}

	var meta credentialMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return fmt.Errorf("unmarshal credential metadata: %w", err)
	}

	cred.KeyPrefix = meta.KeyPrefix
	cred.TLSMeta = meta.TLSMeta

	return nil
}
