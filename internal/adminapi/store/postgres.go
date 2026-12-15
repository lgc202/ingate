package store

import (
	"context"

	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
)

type pageQuery struct {
	Namespace   string
	DisplayName *string
	Limit       int64
	Offset      int64
}

type routePageQuery struct {
	pageQuery
	GatewayFilter []byte
	BackendFilter []byte
}

func newQueries(pool postgres.Pool) *dbgen.Queries {
	if pool == nil {
		return nil
	}

	return dbgen.New(pool)
}

func listPage[Row any, S any](
	ctx context.Context,
	pool postgres.Pool,
	params types.ListParams,
	count func(context.Context, *dbgen.Queries, pageQuery) (int64, error),
	list func(context.Context, *dbgen.Queries, pageQuery) ([]Row, error),
	convert func(Row) types.Resource[S],
) (types.Page[types.Resource[S]], error) {
	limit, offset := postgres.PageBounds(params.PageSize, params.PageNum)
	query := pageQuery{
		Namespace:   params.Namespace,
		DisplayName: postgres.LikePattern(params.DisplayName),
		Limit:       limit,
		Offset:      offset,
	}

	return listProjectedPage(
		ctx,
		pool,
		func(ctx context.Context, q *dbgen.Queries) (int64, error) { return count(ctx, q, query) },
		func(ctx context.Context, q *dbgen.Queries) ([]Row, error) { return list(ctx, q, query) },
		convert,
	)
}

func listRoutePage[Row any, S any](
	ctx context.Context,
	pool postgres.Pool,
	params types.RouteListParams,
	buildBackendFilter func(string) ([]byte, error),
	count func(context.Context, *dbgen.Queries, routePageQuery) (int64, error),
	list func(context.Context, *dbgen.Queries, routePageQuery) ([]Row, error),
	convert func(Row) types.Resource[S],
) (types.Page[types.Resource[S]], error) {
	gatewayFilter, err := postgres.GatewayFilter(params.GatewayName)
	if err != nil {
		return types.Page[types.Resource[S]]{}, err
	}

	backendFilter, err := buildBackendFilter(params.BackendName)
	if err != nil {
		return types.Page[types.Resource[S]]{}, err
	}

	limit, offset := postgres.PageBounds(params.PageSize, params.PageNum)
	query := routePageQuery{
		pageQuery: pageQuery{
			Namespace:   params.Namespace,
			DisplayName: postgres.LikePattern(params.DisplayName),
			Limit:       limit,
			Offset:      offset,
		},
		GatewayFilter: gatewayFilter,
		BackendFilter: backendFilter,
	}

	return listProjectedPage(
		ctx,
		pool,
		func(ctx context.Context, q *dbgen.Queries) (int64, error) { return count(ctx, q, query) },
		func(ctx context.Context, q *dbgen.Queries) ([]Row, error) { return list(ctx, q, query) },
		convert,
	)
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
