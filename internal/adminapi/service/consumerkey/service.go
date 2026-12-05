// Package consumerkey 管理下游调用方虚拟 API Key 的生成、更新与吊销。
package consumerkey

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const (
	keyTokenPrefix  = "sk-ig-"
	keyRandomBytes  = 32
	keyPrefixLength = 12
)

var (
	// ErrInvalidArgument 表示调用密钥参数不合法。
	ErrInvalidArgument = errors.New("invalid consumer key argument")
	// ErrAlreadyExists 表示生成的技术标识已存在。
	ErrAlreadyExists = errors.New("consumer key already exists")
	// ErrNotFound 表示指定调用密钥不存在。
	ErrNotFound = errors.New("consumer key not found")
	// ErrConsumerNotFound 表示签发目标调用方不存在。
	ErrConsumerNotFound = errors.New("consumer not found")
	// ErrConflict 表示调用密钥版本已发生变化。
	ErrConflict = errors.New("consumer key version conflict")
)

// CreateParams 保存创建调用密钥的可配置字段；实际密钥由服务端随机生成。
type CreateParams struct {
	Namespace    string
	DisplayName  string
	Disabled     bool
	ConsumerName string
	ExpiresAt    *time.Time
}

// CreateResult 仅在创建成功时返回一次明文密钥及持久化后的元数据。
type CreateResult struct {
	ConsumerKey  repository.ConsumerKeyInfo
	PlaintextKey string
}

// UpdateParams 保存完整替换调用密钥可编辑字段的参数。
type UpdateParams struct {
	Namespace   string
	Name        string
	Version     string
	DisplayName string
	Disabled    bool
	ExpiresAt   *time.Time
}

// ListParams 保存协议边界补齐默认值的原生游标分页参数。
type ListParams struct {
	Namespace    string
	PageSize     int32
	PageToken    string
	ConsumerName string
}

// Service 实现 ConsumerKey 管理用例。
type Service struct {
	keys      *repository.ConsumerKey
	consumers *repository.Consumer
}

// New 创建 ConsumerKey Service。
func New(keys *repository.ConsumerKey, consumers *repository.Consumer) *Service {
	return &Service{keys: keys, consumers: consumers}
}

// Create 生成 256-bit 随机虚拟 API Key，仅将不可逆 SHA-256 哈希和前缀写入 API Server。
func (s *Service) Create(ctx context.Context, params CreateParams) (CreateResult, error) {
	consumer, err := s.consumers.Get(ctx, params.Namespace, params.ConsumerName)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return CreateResult{}, fmt.Errorf("%w: %w", ErrConsumerNotFound, err)
		}

		return CreateResult{}, err
	}

	if consumer.Terminating {
		return CreateResult{}, ErrConsumerNotFound
	}

	plaintext, prefix, hash, err := generateVirtualKey()
	if err != nil {
		return CreateResult{}, err
	}

	key := &gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: params.Namespace,
			Name:      "consumerkey-" + strings.ToLower(rand.Text()),
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: gatewayv1alpha1.SchemeGroupVersion.String(),
				Kind:       "Consumer",
				Name:       consumer.Name,
				UID:        consumer.UID,
			}},
		},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			DisplayName:  params.DisplayName,
			KeyPrefix:    prefix,
			KeyHash:      hash,
			Enabled:      !params.Disabled,
			ConsumerName: params.ConsumerName,
		},
	}
	if params.ExpiresAt != nil {
		expiresAt := metav1.NewTime(params.ExpiresAt.UTC())
		key.Spec.ExpiresAt = &expiresAt
	}

	created, err := s.keys.Create(ctx, key)
	if err != nil {
		return CreateResult{}, translateRepositoryError(err)
	}

	return CreateResult{ConsumerKey: created, PlaintextKey: plaintext}, nil
}

// Get 返回指定调用密钥的元数据。
func (s *Service) Get(ctx context.Context, namespace, name string) (repository.ConsumerKeyInfo, error) {
	key, err := s.keys.Get(ctx, namespace, name)
	if err != nil {
		return repository.ConsumerKeyInfo{}, translateRepositoryError(err)
	}

	return key, nil
}

// List 返回当前游标页及下一页游标。
func (s *Service) List(ctx context.Context, params ListParams) (repository.ConsumerKeyPage, error) {
	query := repository.ConsumerKeyListParams{
		Namespace:    params.Namespace,
		PageSize:     params.PageSize,
		PageToken:    params.PageToken,
		ConsumerName: params.ConsumerName,
	}
	if params.ConsumerName != "" {
		consumer, err := s.consumers.Get(ctx, params.Namespace, params.ConsumerName)
		if err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				return repository.ConsumerKeyPage{}, fmt.Errorf("%w: %w", ErrConsumerNotFound, err)
			}

			return repository.ConsumerKeyPage{}, err
		}

		query.ConsumerUID = consumer.UID
	}

	page, err := s.keys.List(ctx, query)
	if err != nil {
		return repository.ConsumerKeyPage{}, translateRepositoryError(err)
	}

	return page, nil
}

// Update 替换展示名、启停状态与过期时间，保留密钥归属和哈希。
func (s *Service) Update(ctx context.Context, params UpdateParams) (repository.ConsumerKeyInfo, error) {
	key := &gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       params.Namespace,
			Name:            params.Name,
			ResourceVersion: params.Version,
		},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			DisplayName: params.DisplayName,
			Enabled:     !params.Disabled,
		},
	}
	if params.ExpiresAt != nil {
		expiresAt := metav1.NewTime(params.ExpiresAt.UTC())
		key.Spec.ExpiresAt = &expiresAt
	}

	updated, err := s.keys.Update(ctx, key)
	if err != nil {
		return repository.ConsumerKeyInfo{}, translateRepositoryError(err)
	}

	return updated, nil
}

// Delete 删除指定调用密钥，数据面撤销沿 Delta ADS 传播。
func (s *Service) Delete(ctx context.Context, namespace, name string) error {
	return translateRepositoryError(s.keys.Delete(ctx, namespace, name))
}

func generateVirtualKey() (plaintext, prefix, hash string, err error) {
	raw := make([]byte, keyRandomBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", "", fmt.Errorf("generate consumer key bytes: %w", err)
	}

	plaintext = keyTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	prefix = plaintext[:keyPrefixLength]
	sum := sha256.Sum256([]byte(plaintext))
	hash = "sha256:" + hex.EncodeToString(sum[:])

	return plaintext, prefix, hash, nil
}

func translateRepositoryError(err error) error {
	switch {
	case errors.Is(err, repository.ErrInvalid):
		return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	case errors.Is(err, repository.ErrAlreadyExists):
		return fmt.Errorf("%w: %w", ErrAlreadyExists, err)
	case errors.Is(err, repository.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case errors.Is(err, repository.ErrConflict):
		return fmt.Errorf("%w: %w", ErrConflict, err)
	default:
		return err
	}
}
