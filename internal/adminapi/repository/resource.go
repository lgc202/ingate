package repository

import (
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
)

var (
	// ErrInvalid 表示资源未通过 API Server 校验。
	ErrInvalid = errors.New("invalid resource")
	// ErrAlreadyExists 表示同名资源已存在。
	ErrAlreadyExists = errors.New("resource already exists")
	// ErrNotFound 表示指定资源不存在。
	ErrNotFound = errors.New("resource not found")
	// ErrConflict 表示资源版本已发生变化。
	ErrConflict = errors.New("resource version conflict")
)

// Resource is the shared API Server resource view returned by repositories.
type Resource[S any] struct {
	Namespace   string
	Name        string
	Version     string
	CreateTime  time.Time
	UID         types.UID
	Terminating bool
	Spec        S
}

// Page is a page of repository results.
type Page[T any] struct {
	Items         []T
	TotalCount    int64
	NextPageToken string
}

// ResourceListParams 保存网关或后端列表的分页与展示名称包含匹配条件。
type ResourceListParams struct {
	Namespace   string
	PageSize    int32
	PageNum     int32
	DisplayName string
}

// WithDefaultPagination supplies the API default page when the caller omits it.
func (p ResourceListParams) WithDefaultPagination() ResourceListParams {
	if p.PageSize == 0 {
		p.PageSize = 50
	}

	if p.PageNum == 0 {
		p.PageNum = 1
	}

	return p
}

func translateResourceError(err error) error {
	switch {
	case apierrors.IsBadRequest(err), apierrors.IsInvalid(err), apierrors.IsResourceExpired(err):
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	case apierrors.IsAlreadyExists(err):
		return fmt.Errorf("%w: %w", ErrAlreadyExists, err)
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case apierrors.IsConflict(err):
		return fmt.Errorf("%w: %w", ErrConflict, err)
	default:
		return err
	}
}
