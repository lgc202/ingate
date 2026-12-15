package service

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

const (
	keyTokenPrefix  = "sk-ig-"
	keyRandomBytes  = 32
	keyPrefixLength = 12
)

// ConsumerKeyCreateParams 保存创建调用密钥的可配置字段；实际密钥由服务端随机生成。
type ConsumerKeyCreateParams struct {
	Namespace    string
	DisplayName  string
	Disabled     bool
	ConsumerName string
	ExpiresAt    *time.Time
}

// ConsumerKeyCreateResult 仅在创建成功时返回一次明文密钥及持久化后的元数据。
type ConsumerKeyCreateResult struct {
	ConsumerKey  types.ConsumerKey
	PlaintextKey string
}

// ConsumerKeyUpdateParams 保存完整替换调用密钥可编辑字段的参数。
type ConsumerKeyUpdateParams struct {
	Namespace   string
	Name        string
	Version     string
	DisplayName string
	Disabled    bool
	ExpiresAt   *time.Time
}

// ConsumerKey 实现下游调用方虚拟 API Key 的生成、更新与吊销。
type ConsumerKey struct {
	keys      *store.ConsumerKey
	consumers *store.Consumer
}

type virtualKey struct {
	plaintext string
	prefix    string
	hash      string
}

// NewConsumerKey 创建 ConsumerKey 服务。
func NewConsumerKey(keys *store.ConsumerKey, consumers *store.Consumer) *ConsumerKey {
	return &ConsumerKey{keys: keys, consumers: consumers}
}

// Create 生成 256-bit 随机虚拟 API Key，仅将不可逆 SHA-256 哈希和前缀写入 API Server。
func (s *ConsumerKey) Create(ctx context.Context, params ConsumerKeyCreateParams) (ConsumerKeyCreateResult, error) {
	consumer, err := s.consumers.Get(ctx, params.Namespace, params.ConsumerName)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ConsumerKeyCreateResult{}, mapStoreError(err, ResourceConsumer)
		}

		return ConsumerKeyCreateResult{}, mapStoreError(err, ResourceConsumerKey)
	}

	if consumer.Terminating {
		return ConsumerKeyCreateResult{}, errorsx.ErrNotFound.WithMessage("%s not found", ResourceConsumer).WithMetadata(metadataKeyResource, string(ResourceConsumer))
	}

	generated, err := generateVirtualKey()
	if err != nil {
		return ConsumerKeyCreateResult{}, errorsx.FromError(err)
	}

	created, err := s.keys.Create(ctx, store.ConsumerKeyCreate{
		Namespace:    params.Namespace,
		Name:         string(ResourceConsumerKey) + "-" + strings.ToLower(rand.Text()),
		DisplayName:  params.DisplayName,
		KeyPrefix:    generated.prefix,
		KeyHash:      generated.hash,
		Disabled:     params.Disabled,
		ConsumerName: params.ConsumerName,
		ConsumerUID:  consumer.UID,
		ExpiresAt:    params.ExpiresAt,
	})
	if err != nil {
		return ConsumerKeyCreateResult{}, mapStoreError(err, ResourceConsumerKey)
	}

	return ConsumerKeyCreateResult{ConsumerKey: created, PlaintextKey: generated.plaintext}, nil
}

// Get 返回指定调用密钥的元数据。
func (s *ConsumerKey) Get(ctx context.Context, namespace, name string) (types.ConsumerKey, error) {
	item, err := s.keys.Get(ctx, namespace, name)

	return item, mapStoreError(err, ResourceConsumerKey)
}

// List 返回当前游标页及下一页游标。
func (s *ConsumerKey) List(ctx context.Context, params types.ConsumerKeyListParams) (types.Page[types.ConsumerKey], error) {
	params.PageSize = cmp.Or(params.PageSize, defaultCursorPageSize)
	query := store.ConsumerKeyListParams{ConsumerKeyListParams: params}
	if params.ConsumerName != "" {
		consumer, err := s.consumers.Get(ctx, params.Namespace, params.ConsumerName)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return types.Page[types.ConsumerKey]{}, mapStoreError(err, ResourceConsumer)
			}

			return types.Page[types.ConsumerKey]{}, mapStoreError(err, ResourceConsumerKey)
		}

		query.ConsumerUID = consumer.UID
	}

	page, err := s.keys.List(ctx, query)

	return page, mapStoreError(err, ResourceConsumerKey)
}

// Update 替换展示名、启停状态与过期时间，保留密钥归属和哈希。
func (s *ConsumerKey) Update(ctx context.Context, params ConsumerKeyUpdateParams) (types.ConsumerKey, error) {
	item, err := s.keys.Update(ctx, store.ConsumerKeyUpdate{
		Namespace:   params.Namespace,
		Name:        params.Name,
		Version:     params.Version,
		DisplayName: params.DisplayName,
		Disabled:    params.Disabled,
		ExpiresAt:   params.ExpiresAt,
	})

	return item, mapStoreError(err, ResourceConsumerKey)
}

// Delete 删除指定调用密钥。
func (s *ConsumerKey) Delete(ctx context.Context, namespace, name string) error {
	return mapStoreError(s.keys.Delete(ctx, namespace, name), ResourceConsumerKey)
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
		hash:      "sha256:" + hex.EncodeToString(sum[:]),
	}, nil
}
