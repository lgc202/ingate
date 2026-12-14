package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
)

type stubTxPool struct {
	tx      *stubTx
	gotOpts pgx.TxOptions
}

func (p *stubTxPool) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (p *stubTxPool) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, nil
}

func (p *stubTxPool) QueryRow(context.Context, string, ...any) pgx.Row {
	return nil
}

func (p *stubTxPool) BeginTx(_ context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	p.gotOpts = opts

	return p.tx, nil
}

type stubTx struct {
	pgx.Tx
	rollbackCtxErr   error
	rollbackDeadline bool
	rolledBack       bool
	committed        bool
}

func (t *stubTx) Commit(context.Context) error {
	t.committed = true

	return nil
}

func (t *stubTx) Rollback(ctx context.Context) error {
	t.rolledBack = true
	t.rollbackCtxErr = ctx.Err()
	_, t.rollbackDeadline = ctx.Deadline()

	return ctx.Err()
}

func TestInTxRollsBackWithUncanceledContext(t *testing.T) {
	tx := &stubTx{}
	pool := &stubTxPool{tx: tx}
	ctx, cancel := context.WithCancel(t.Context())
	err := InTx(ctx, pool, func(*dbgen.Queries) error {
		cancel()

		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("InTx(canceled) error = %v, want context.Canceled", err)
	}

	if !tx.rolledBack {
		t.Fatal("InTx(canceled) did not call Rollback")
	}

	if tx.rollbackCtxErr != nil {
		t.Errorf("Rollback received canceled context: %v", tx.rollbackCtxErr)
	}

	if !tx.rollbackDeadline {
		t.Error("Rollback context has no deadline, want bounded rollback timeout")
	}
}

func TestReadOnlyTxSetsRepeatableReadAndCommits(t *testing.T) {
	tx := &stubTx{}
	pool := &stubTxPool{tx: tx}
	if err := ReadOnlyTx(t.Context(), pool, func(*dbgen.Queries) error { return nil }); err != nil {
		t.Fatalf("ReadOnlyTx() error = %v, want nil", err)
	}

	if pool.gotOpts.IsoLevel != pgx.RepeatableRead || pool.gotOpts.AccessMode != pgx.ReadOnly {
		t.Errorf("ReadOnlyTx() opts = %+v, want RepeatableRead + ReadOnly", pool.gotOpts)
	}

	if !tx.committed || tx.rolledBack {
		t.Errorf("ReadOnlyTx() committed/rolledBack = %t/%t, want true/false", tx.committed, tx.rolledBack)
	}
}
