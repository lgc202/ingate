package handler

import (
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

func TestAccessLogToProtoPreservesRateLimitRule(t *testing.T) {
	record := accesslog.Record{Entry: accesslog.Entry{
		StartTime: time.Unix(1800000000, 0), StatusCode: 429, ResponseDetail: "request_rate_limited", RateLimitRule: "burst-rps",
	}}

	got := accessLogToProto(record)
	if got.GetStatusCode() != 429 || got.GetResponseDetail() != "request_rate_limited" || got.GetRateLimitRule() != "burst-rps" {
		t.Errorf("accessLogToProto() = %v, want 429 with raw response detail and structured rule", got)
	}
}
