package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
)

const rollbackTimeout = 5 * time.Second

// Pool 描述数据库访问与事务所需的最小 pgx 连接池边界，*pgxpool.Pool 直接满足该接口。
type Pool interface {
	dbgen.DBTX
	BeginTx(ctx context.Context, txOptions pgx.TxOptions) (pgx.Tx, error)
}

// InTx 在默认读写事务内执行操作，自动提交或回滚。
func InTx(ctx context.Context, pool Pool, fn func(*dbgen.Queries) error) error {
	return runTx(ctx, pool, pgx.TxOptions{}, fn)
}

// ReadOnlyTx 在可重复读只读事务快照内执行关联查询（如 COUNT + LIST）。
func ReadOnlyTx(ctx context.Context, pool Pool, fn func(*dbgen.Queries) error) error {
	return runTx(ctx, pool, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	}, fn)
}

func runTx(ctx context.Context, pool Pool, opts pgx.TxOptions, fn func(*dbgen.Queries) error) (txErr error) {
	tx, err := pool.BeginTx(ctx, opts)
	if err != nil {
		return err
	}

	committed := false
	defer func() {
		if committed {
			return
		}

		// 原 ctx 可能已取消或超时，必须使用独立短超时完成回滚以归还健康连接。
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()

		if rollbackErr := tx.Rollback(rollbackCtx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			txErr = errors.Join(txErr, rollbackErr)
		}
	}()

	if err := fn(dbgen.New(tx)); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}

	committed = true

	return nil
}
