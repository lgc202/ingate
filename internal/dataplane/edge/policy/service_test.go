package policy

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	rlmem "github.com/lgc202/ingate/internal/pkg/ratelimit/memory"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

func TestCheckLimitsTwoPhaseReserveAndReconcile(t *testing.T) {
	t.Parallel()

	svc, err := NewService(rlmem.New())
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	ctx := context.Background()
	target := &policyv1.LimitTarget{
		Scope:     policyv1.LimitScope_LIMIT_SCOPE_CONSUMER,
		Namespace: "default",
		SubjectId: "uid-alice",
		Rules: []*policyv1.LimitRule{
			{Name: "rpm", Metric: policyv1.LimitMetric_LIMIT_METRIC_REQUESTS, Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE, Limit: 5, Hits: 1},
			{Name: "tpm", Metric: policyv1.LimitMetric_LIMIT_METRIC_TOKENS, Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE, Limit: 100},
		},
	}

	// 首次预扣 80 tokens，剩余 20。
	reply, err := svc.CheckLimits(ctx, &policyv1.CheckLimitsRequest{
		Targets:      []*policyv1.LimitTarget{target},
		TokenReserve: 80,
		LeaseId:      "evt-1",
		LeaseTtl:     durationpb.New(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("CheckLimits(1) error = %v", err)
	}

	if !reply.GetAllowed() || reply.GetReservedTokens() != 80 {
		t.Fatalf("CheckLimits(1) = allowed:%v reserved:%d, want true and 80", reply.GetAllowed(), reply.GetReservedTokens())
	}

	// 并发二次预扣 50 tokens 超过剩余额度 20，必须被拒绝。
	reply2, err := svc.CheckLimits(ctx, &policyv1.CheckLimitsRequest{
		Targets:      []*policyv1.LimitTarget{target},
		TokenReserve: 50,
		LeaseId:      "evt-2",
		LeaseTtl:     durationpb.New(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("CheckLimits(2) error = %v", err)
	}

	if reply2.GetAllowed() || reply2.GetDeniedRule() != "tpm" {
		t.Fatalf("CheckLimits(2) = allowed:%v rule:%q, want false and tpm", reply2.GetAllowed(), reply2.GetDeniedRule())
	}

	// 首次流结束实际仅消耗 20 tokens，退还 60 tokens。
	_, err = svc.RecordTokens(ctx, &policyv1.RecordTokensRequest{
		EventId:        "evt-1",
		AdmittedAt:     reply.GetAdmittedAt(),
		Tokens:         20,
		ReservedTokens: 80,
		Targets: []*policyv1.TokenTarget{{
			Scope:     policyv1.LimitScope_LIMIT_SCOPE_CONSUMER,
			Namespace: "default",
			SubjectId: "uid-alice",
			Rules:     []*policyv1.TokenRule{{Name: "tpm", Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE}},
		}},
	})
	if err != nil {
		t.Fatalf("RecordTokens() error = %v", err)
	}

	// 退还后再次申请 50 tokens 必须放行。
	reply3, err := svc.CheckLimits(ctx, &policyv1.CheckLimitsRequest{
		Targets:      []*policyv1.LimitTarget{target},
		TokenReserve: 50,
		LeaseId:      "evt-3",
		LeaseTtl:     durationpb.New(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("CheckLimits(3) error = %v", err)
	}

	if !reply3.GetAllowed() {
		t.Fatalf("CheckLimits(3) after refund was denied (%q), want allowed", reply3.GetDeniedRule())
	}
}
