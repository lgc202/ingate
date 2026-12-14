package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
)

type k8sResourceClient[Obj metav1.Object] interface {
	Create(ctx context.Context, obj Obj, opts metav1.CreateOptions) (Obj, error)
	Get(ctx context.Context, name string, opts metav1.GetOptions) (Obj, error)
	Update(ctx context.Context, obj Obj, opts metav1.UpdateOptions) (Obj, error)
}

type copyableObject[Obj any] interface {
	metav1.Object
	DeepCopy() Obj
}

func newQueries(pool postgres.Pool) *dbgen.Queries {
	if pool == nil {
		return nil
	}

	return dbgen.New(pool)
}

func createResource[Obj metav1.Object, S any](
	ctx context.Context,
	client k8sResourceClient[Obj],
	item Obj,
	specOf func(Obj) S,
) (types.Resource[S], error) {
	created, err := client.Create(ctx, item, metav1.CreateOptions{})
	if err != nil {
		return types.Resource[S]{}, translateK8sError(err)
	}

	return resourceFromObject(created, specOf(created)), nil
}

func updateResource[Obj copyableObject[Obj], S any](
	ctx context.Context,
	client k8sResourceClient[Obj],
	name, version string,
	setSpec func(Obj),
	specOf func(Obj) S,
) (types.Resource[S], error) {
	current, err := client.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[S]{}, translateK8sError(err)
	}

	if current.GetResourceVersion() != version {
		return types.Resource[S]{}, errno.ErrConflict
	}

	next := current.DeepCopy()
	setSpec(next)

	updated, err := client.Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.Resource[S]{}, translateK8sError(err)
	}

	return resourceFromObject(updated, specOf(updated)), nil
}

func listProjectedPage[Row any, S any](
	ctx context.Context,
	pool postgres.Pool,
	count func(context.Context, *dbgen.Queries) (int64, error),
	list func(context.Context, *dbgen.Queries) ([]Row, error),
	convert func(Row) types.Resource[S],
) (types.Page[types.Resource[S]], error) {
	var total int64
	var rows []Row
	err := postgres.ReadOnlyTx(ctx, pool, func(q *dbgen.Queries) error {
		var err error
		total, err = count(ctx, q)
		if err != nil {
			return err
		}

		rows, err = list(ctx, q)

		return err
	})
	if err != nil {
		return types.Page[types.Resource[S]]{}, err
	}

	items := make([]types.Resource[S], len(rows))
	for i, row := range rows {
		items[i] = convert(row)
	}

	return types.Page[types.Resource[S]]{Items: items, TotalCount: total}, nil
}

func resourceFromObject[S any](obj metav1.Object, spec S) types.Resource[S] {
	return types.Resource[S]{
		Namespace:   obj.GetNamespace(),
		Name:        obj.GetName(),
		Version:     obj.GetResourceVersion(),
		CreateTime:  obj.GetCreationTimestamp().Time,
		UID:         string(obj.GetUID()),
		Terminating: !obj.GetDeletionTimestamp().IsZero(),
		Spec:        spec,
	}
}

func translateK8sError(err error) error {
	switch {
	case apierrors.IsBadRequest(err), apierrors.IsInvalid(err), apierrors.IsResourceExpired(err):
		return fmt.Errorf("%w: %w", errno.ErrInvalid, err)
	case apierrors.IsAlreadyExists(err):
		return fmt.Errorf("%w: %w", errno.ErrAlreadyExists, err)
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%w: %w", errno.ErrNotFound, err)
	case apierrors.IsConflict(err):
		return fmt.Errorf("%w: %w", errno.ErrConflict, err)
	default:
		return err
	}
}

func translateDBError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %w", errno.ErrNotFound, err)
	}

	return err
}
