package ratelimit_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lgc202/ingate/internal/pkg/ratelimit"
	rlmem "github.com/lgc202/ingate/internal/pkg/ratelimit/memory"
)

type failingLimiter struct {
	err error
}

func (f failingLimiter) Allow(context.Context, ratelimit.CheckRequest) (ratelimit.Decision, error) {
	return ratelimit.Decision{}, f.err
}

func (f failingLimiter) Reconcile(context.Context, ratelimit.ReconcileRequest) error {
	return f.err
}

func TestFallbackBoundedLocalScalesByNodeCount(t *testing.T) {
	local := rlmem.New()
	nodes := 4
	fb := ratelimit.NewFallback(
		failingLimiter{err: errors.New("redis unreachable")},
		local,
		ratelimit.FallbackBoundedLocal,
		func() int { return nodes },
		2,
		nil,
	)

	// 全局 limit=10，在线 4 节点，单机降级阈值 = 10/4 = 2。
	req := ratelimit.CheckRequest{
		Subject: "ns:route:scaled",
		Rules:   []ratelimit.Rule{{Name: "rpm", Window: ratelimit.WindowMinute, Limit: 10}},
		Hits:    1,
	}

	for i := range 2 {
		dec, err := fb.Allow(t.Context(), req)
		if err != nil || !dec.Allowed || !dec.Degraded {
			t.Fatalf("attempt %d Allow() = (%+v, %v), want allowed+degraded", i+1, dec, err)
		}
	}

	denied, err := fb.Allow(t.Context(), req)
	if err != nil || denied.Allowed || !denied.Degraded {
		t.Fatalf("3rd Allow() = (%+v, %v), want denied+degraded at limit/N", denied, err)
	}

	// peerCount 返回 0 时仍守住 minNodes=2 下限（全局 limit=6 -> 单机阈值 6/2=3，不会放大到 6）。
	nodes = 0
	minNodesReq := ratelimit.CheckRequest{
		Subject: "ns:route:min-nodes",
		Rules:   []ratelimit.Rule{{Name: "rpm", Window: ratelimit.WindowMinute, Limit: 6}},
		Hits:    1,
	}
	for i := range 3 {
		dec, err := fb.Allow(t.Context(), minNodesReq)
		if err != nil || !dec.Allowed || !dec.Degraded {
			t.Fatalf("minNodes attempt %d Allow() = (%+v, %v), want allowed+degraded", i+1, dec, err)
		}
	}

	deniedMin, err := fb.Allow(t.Context(), minNodesReq)
	if err != nil || deniedMin.Allowed || !deniedMin.Degraded {
		t.Fatalf("minNodes 4th Allow() = (%+v, %v), want denied at limit/minNodes", deniedMin, err)
	}
}

func TestFallbackFailOpenAndFailClosed(t *testing.T) {
	req := ratelimit.CheckRequest{
		Subject: "ns:route:failmode",
		Rules:   []ratelimit.Rule{{Name: "rps", Window: ratelimit.WindowSecond, Limit: 1}},
	}

	openFB := ratelimit.NewFallback(failingLimiter{err: errors.New("down")}, nil, ratelimit.FallbackFailOpen, nil, 1, nil)
	decOpen, err := openFB.Allow(t.Context(), req)
	if err != nil || !decOpen.Allowed || !decOpen.Degraded {
		t.Errorf("FailOpen Allow() = (%+v, %v), want allowed+degraded", decOpen, err)
	}

	closedFB := ratelimit.NewFallback(failingLimiter{err: errors.New("down")}, nil, ratelimit.FallbackFailClosed, nil, 1, nil)
	decClosed, err := closedFB.Allow(t.Context(), req)
	if err != nil || decClosed.Allowed || !decClosed.Degraded {
		t.Errorf("FailClosed Allow() = (%+v, %v), want denied+degraded", decClosed, err)
	}

	nilLocalFB := ratelimit.NewFallback(failingLimiter{err: errors.New("down")}, nil, ratelimit.FallbackBoundedLocal, nil, 1, nil)
	decNilLocal, err := nilLocalFB.Allow(t.Context(), req)
	if err != nil || decNilLocal.Allowed || !decNilLocal.Degraded {
		t.Errorf("BoundedLocal with nil local Allow() = (%+v, %v), want fail-closed+degraded", decNilLocal, err)
	}
}
