package repository

import (
	"time"

	"k8s.io/apimachinery/pkg/types"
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
