package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

const (
	keyTokenPrefix  = "sk-ig-"
	keyRandomBytes  = 32
	keyPrefixLength = 12
)

// ConsumerKeyCreateParams 保存创建调用密钥的可配置字段；实际密钥由服务端随机生成。
type ConsumerKeyCreateParams struct {
	Namespace   string
	Name        string
	DisplayName string
	Consumer    string
	Enabled     bool
	ExpiresAt   *time.Time
}

// ConsumerKeyCreateResult 仅在创建成功时返回一次明文密钥及持久化后的元数据。
type ConsumerKeyCreateResult struct {
	ConsumerKey  resource.ConsumerKey
	PlaintextKey string
}

// ConsumerKeyUpdateParams 保存完整替换调用密钥可编辑字段的参数。
type ConsumerKeyUpdateParams struct {
	Namespace   string
	Name        string
	Version     int64
	DisplayName string
	Enabled     bool
	ExpiresAt   *time.Time
}

// ConsumerKey 实现下游调用方虚拟 API Key 的生成、更新与吊销。
type ConsumerKey struct {
	config   *configstore.Store
	cluster  string
	readOnly bool
}

type virtualKey struct {
	plaintext string
	prefix    string
	hash      string
}

// NewConsumerKey 创建 ConsumerKey 服务。
func NewConsumerKey(config *configstore.Store, cluster string, readOnly bool) *ConsumerKey {
	return &ConsumerKey{
		config:   config,
		cluster:  gateway.NormalizeCluster(cluster),
		readOnly: readOnly,
	}
}

// Create 生成 256-bit 随机虚拟 API Key，仅将不可逆 SHA-256 哈希和前缀写入 configstore。
func (s *ConsumerKey) Create(ctx context.Context, params ConsumerKeyCreateParams) (ConsumerKeyCreateResult, error) {
	if s.readOnly {
		return ConsumerKeyCreateResult{}, mapStoreError(errReadOnly, ResourceConsumerKey)
	}

	name, err := resolveResourceName(params.Name, ResourceConsumerKey)
	if err != nil {
		return ConsumerKeyCreateResult{}, mapStoreError(err, ResourceConsumerKey)
	}

	if _, err := s.config.GetConsumer(ctx, s.cluster, params.Namespace, params.Consumer); err != nil {
		if errors.Is(err, configstore.ErrNotFound) {
			return ConsumerKeyCreateResult{}, mapStoreError(err, ResourceConsumer)
		}

		return ConsumerKeyCreateResult{}, mapStoreError(err, ResourceConsumerKey)
	}

	generated, err := generateVirtualKey()
	if err != nil {
		return ConsumerKeyCreateResult{}, errorsx.FromError(err)
	}

	obj := resource.ConsumerKey{
		Meta: resource.ResourceMeta{
			Cluster:   s.cluster,
			Namespace: params.Namespace,
			Name:      name,
		},
		DisplayName: params.DisplayName,
		Consumer:    params.Consumer,
		KeyPrefix:   generated.prefix,
		KeyHash:     generated.hash,
		Enabled:     params.Enabled,
		ExpiresAt:   params.ExpiresAt,
	}
	if err := resource.ValidateConsumerKey(&obj); err != nil {
		return ConsumerKeyCreateResult{}, mapStoreError(fmt.Errorf("%w: %w", errInvalidSpec, err), ResourceConsumerKey)
	}

	created, err := s.config.CreateConsumerKey(ctx, obj)
	if err != nil {
		return ConsumerKeyCreateResult{}, mapStoreError(err, ResourceConsumerKey)
	}

	return ConsumerKeyCreateResult{
		ConsumerKey:  created,
		PlaintextKey: generated.plaintext,
	}, nil
}

// Get 返回指定调用密钥的元数据。
func (s *ConsumerKey) Get(ctx context.Context, namespace, name string) (resource.ConsumerKey, error) {
	item, err := s.config.GetConsumerKey(ctx, s.cluster, namespace, name)
	if err != nil {
		return resource.ConsumerKey{}, mapStoreError(err, ResourceConsumerKey)
	}

	return item, nil
}

// List 按调用方与关键词在 SQL 层真实分页列出调用密钥元数据。
func (s *ConsumerKey) List(ctx context.Context, params ListParams) (Page[resource.ConsumerKey], error) {
	params = params.WithDefaultPagination()
	rows, total, err := s.config.ListConsumerKeys(ctx, params.Namespace, configstore.ListParams{
		Cluster:  s.cluster,
		Query:    params.Query,
		Page:     params.Page,
		PageSize: params.PageSize,
		Consumer: params.Consumer,
	})
	if err != nil {
		return Page[resource.ConsumerKey]{}, mapStoreError(err, ResourceConsumerKey)
	}

	return Page[resource.ConsumerKey]{
		Items:    rows,
		Total:    total,
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}

// Update 按乐观锁版本替换展示名、启停状态与过期时间，保留密钥归属和哈希。
func (s *ConsumerKey) Update(ctx context.Context, params ConsumerKeyUpdateParams) (resource.ConsumerKey, error) {
	if s.readOnly {
		return resource.ConsumerKey{}, mapStoreError(errReadOnly, ResourceConsumerKey)
	}

	if params.Version <= 0 {
		return resource.ConsumerKey{}, mapStoreError(fmt.Errorf("%w: version must be positive", errInvalidSpec), ResourceConsumerKey)
	}

	existing, err := s.config.GetConsumerKey(ctx, s.cluster, params.Namespace, params.Name)
	if err != nil {
		return resource.ConsumerKey{}, mapStoreError(err, ResourceConsumerKey)
	}

	existing.Meta.Version = params.Version
	existing.DisplayName = params.DisplayName
	existing.Enabled = params.Enabled
	existing.ExpiresAt = params.ExpiresAt

	updated, err := s.config.UpdateConsumerKey(ctx, existing)
	if err != nil {
		return resource.ConsumerKey{}, mapStoreError(err, ResourceConsumerKey)
	}

	return updated, nil
}

// Delete 删除指定调用密钥。
func (s *ConsumerKey) Delete(ctx context.Context, namespace, name string) error {
	if s.readOnly {
		return mapStoreError(errReadOnly, ResourceConsumerKey)
	}

	return mapStoreError(s.config.DeleteConsumerKey(ctx, s.cluster, namespace, name), ResourceConsumerKey)
}

func generateVirtualKey() (virtualKey, error) {
	raw := make([]byte, keyRandomBytes)
	if _, err := rand.Read(raw); err != nil {
		return virtualKey{}, fmt.Errorf("generate consumer key bytes: %w", err)
	}

	plaintext := keyTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(plaintext))

	return virtualKey{
		plaintext: plaintext,
		prefix:    plaintext[:keyPrefixLength],
		hash:      hex.EncodeToString(sum[:]),
	}, nil
}
