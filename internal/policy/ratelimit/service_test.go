//go:build unix

package ratelimit

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	descriptorpb "github.com/envoyproxy/go-control-plane/envoy/extensions/common/ratelimit/v3"
	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/lgc202/ingate/internal/pkg/unixsocket"
)

type synchronizedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *synchronizedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buffer.Write(p)
}

func (b *synchronizedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buffer.String()
}

func TestShouldRateLimitReturnsStatusesAndGroupsDescriptors(t *testing.T) {
	client, _, mini := newTestServiceClient(t, slog.DiscardHandler, 1)

	req := request(
		testDescriptor("api", "burst", "second", "1000000000000"),
		testDescriptor("jobs", "burst", "second", "10"),
		testDescriptor("api", "steady", "minute", "60"),
	)
	req.HitsAddend = 2

	groups, err := parseRequest(req)
	if err != nil {
		t.Fatalf("parseRequest() error = %v", err)
	}

	if len(groups) != 2 || groups[0].subject.id != "api" || len(groups[0].rules) != 2 ||
		groups[0].rules[0].hits != 2 || groups[0].rules[0].limit != maxLimit ||
		groups[0].rules[1].name != "steady" || groups[1].subject.id != "jobs" || len(groups[1].rules) != 1 {
		t.Errorf("parseRequest() groups = %+v, want grouped api and jobs in descriptor order", groups)
	}

	response, err := client.ShouldRateLimit(testContext(t), req)
	if err != nil || response.GetOverallCode() != envoyrls.RateLimitResponse_OK || len(response.GetStatuses()) != 3 {
		t.Fatalf("ShouldRateLimit() = %v, %v, want three allowed statuses", response, err)
	}

	for _, key := range []string{
		"rate:" + counterKey(groups[0].subject.hashTag(), "steady"),
		"rate:" + counterKey(groups[1].subject.hashTag(), "burst"),
	} {
		if !mini.Exists(key) {
			t.Errorf("Redis keys = %v, want counter key %q", mini.Keys(), key)
		}
	}

	wantRemaining := []uint32{math.MaxUint32, 8, 58}
	wantLimits := []uint32{math.MaxUint32, 10, 60}
	for i, entry := range response.GetStatuses() {
		if entry.GetCode() != envoyrls.RateLimitResponse_OK || entry.GetLimitRemaining() != wantRemaining[i] ||
			entry.GetCurrentLimit().GetRequestsPerUnit() != wantLimits[i] {
			t.Errorf("descriptor status %d = %v, want limit %d and remaining %d", i, entry, wantLimits[i], wantRemaining[i])
		}
	}

	lastLimit := response.GetStatuses()[2].GetCurrentLimit()
	if lastLimit.GetName() != "steady" || lastLimit.GetUnit() != envoyrls.RateLimitResponse_RateLimit_MINUTE {
		t.Errorf("steady limit = %v, want steady per-minute limit", lastLimit)
	}
}

func TestShouldRateLimitReturnsOverLimitResponse(t *testing.T) {
	client, _, _ := newTestServiceClient(t, slog.DiscardHandler, 1)
	req := request(testDescriptor("api", "burst", "second", "1"), testDescriptor("api", "steady", "minute", "1"))

	first, err := client.ShouldRateLimit(testContext(t), req)
	if err != nil || first.GetOverallCode() != envoyrls.RateLimitResponse_OK {
		t.Fatalf("first ShouldRateLimit() = %v, %v, want OK", first, err)
	}

	response, err := client.ShouldRateLimit(testContext(t), req)
	if err != nil || response.GetOverallCode() != envoyrls.RateLimitResponse_OVER_LIMIT {
		t.Fatalf("second ShouldRateLimit() = %v, %v, want OVER_LIMIT", response, err)
	}

	if got := string(response.GetRawBody()); got != overLimitBody {
		t.Errorf("RawBody = %q, want rate limit JSON body", got)
	}

	headers := make(map[string]string)
	for _, header := range response.GetResponseHeadersToAdd() {
		headers[header.GetKey()] = header.GetValue()
	}

	if len(headers) != 2 || headers["retry-after"] != "60" || headers["content-type"] != "application/json" {
		t.Errorf("headers = %v, want retry-after=60 and JSON content type", headers)
	}

	metadata := response.GetDynamicMetadata().GetFields()
	if len(metadata) != 3 || metadata["decision"].GetStringValue() != "over_limit" ||
		metadata["rule"].GetStringValue() != "burst" || metadata["route"].GetStringValue() != "team-a/api" {
		t.Errorf("DynamicMetadata = %v, want over-limit decision with route and first rule", metadata)
	}

	entries := response.GetStatuses()
	if len(entries) != 2 || entries[0].GetCode() != envoyrls.RateLimitResponse_OVER_LIMIT ||
		entries[1].GetCode() != envoyrls.RateLimitResponse_OVER_LIMIT || entries[1].GetLimitRemaining() != 0 {
		t.Errorf("statuses = %v, want both descriptors over limit", entries)
	}
}

func TestRetryAfterSecondsRoundsUp(t *testing.T) {
	tests := []struct {
		retry  time.Duration
		want   string
		wantOK bool
	}{
		{-time.Second, "", false},
		{0, "", false},
		{time.Nanosecond, "1", true},
		{250 * time.Millisecond, "1", true},
		{time.Second, "1", true},
		{time.Second + time.Nanosecond, "2", true},
	}

	for _, tt := range tests {
		t.Run(tt.retry.String(), func(t *testing.T) {
			got, ok := retryAfterSeconds(tt.retry)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("retryAfterSeconds(%v) = (%q, %t), want (%q, %t)", tt.retry, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestShouldRateLimitRejectsInvalidDescriptorsBeforeRedis(t *testing.T) {
	client, _, mini := newTestServiceClient(t, slog.DiscardHandler, 1)

	tests := []struct {
		name string
		req  *envoyrls.RateLimitRequest
	}{
		{"wrong domain", &envoyrls.RateLimitRequest{Domain: "other", Descriptors: request(testDescriptor("api", "burst", "second", "1")).Descriptors}},
		{"missing descriptors", request()},
		{"too many descriptors", request(make([]*descriptorpb.RateLimitDescriptor, 9)...)},
		{"nil descriptor", request(nil)},
		{"unknown version", request(replaceEntry(0, "v", "2"))},
		{"unknown scope", request(replaceEntry(1, "scope", "model_route"))},
		{"empty namespace", request(replaceEntry(2, "ns", ""))},
		{"invalid namespace", request(replaceEntry(2, "ns", "team:example"))},
		{"invalid route", request(testDescriptor("api{slot}", "burst", "second", "1"))},
		{"invalid rule", request(testDescriptor("api", "burst rule", "second", "1"))},
		{"oversized rule", request(testDescriptor("api", strings.Repeat("a", 33), "second", "1"))},
		{"unsupported unit", request(testDescriptor("api", "burst", "day", "1"))},
		{"oversized limit", request(testDescriptor("api", "burst", "second", "1000000000001"))},
		{"fractional limit", request(testDescriptor("api", "burst", "second", "1.5"))},
		{"nonpositive limit", request(testDescriptor("api", "burst", "second", "0"))},
		{"unknown key", request(replaceEntry(6, "extra", "1"))},
		{"repeated key", request(replaceEntry(6, "v", "1"))},
		{"legacy revision", request(replaceEntry(7, "rev", "17"))},
		{"repeated rule", request(testDescriptor("api", "burst", "second", "1"), testDescriptor("api", "burst", "minute", "5"))},
		{"repeated window", request(testDescriptor("api", "burst", "second", "1"), testDescriptor("api", "other", "second", "5"))},
		{"late invalid subject", request(testDescriptor("jobs", "burst", "second", "1"), testDescriptor("api", "burst", "hour", "1"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := client.ShouldRateLimit(testContext(t), tt.req); status.Code(err) != codes.InvalidArgument {
				t.Errorf("ShouldRateLimit() error = %v, want InvalidArgument", err)
			}

			if len(mini.Keys()) != 0 {
				t.Errorf("invalid descriptor wrote Redis keys %v, want none", mini.Keys())
			}
		})
	}
}

func TestShouldRateLimitRejectsSaturationAndReleasesSlot(t *testing.T) {
	client, service, _ := newTestServiceClient(t, slog.DiscardHandler, 0)
	if cap(service.active) != 1 {
		t.Fatalf("NewService(maxConcurrent=0) capacity = %d, want clamped to 1", cap(service.active))
	}

	ctx := testContext(t)
	req := request(testDescriptor("api", "burst", "second", "5"))

	service.active <- struct{}{}
	if _, err := client.ShouldRateLimit(ctx, req); status.Code(err) != codes.ResourceExhausted {
		t.Errorf("ShouldRateLimit(saturated) error = %v, want ResourceExhausted", err)
	}

	<-service.active
	if _, err := client.ShouldRateLimit(ctx, req); err != nil {
		t.Errorf("subsequent ShouldRateLimit() error = %v, want released slot", err)
	}
}

func TestShouldRateLimitLogsRedisFailure(t *testing.T) {
	const message = "READONLY replica rejected write"
	var logs synchronizedBuffer
	client, _, mini := newTestServiceClient(t, slog.NewJSONHandler(&logs, nil), 1)
	mini.SetError(message)

	_, err := client.ShouldRateLimit(testContext(t), request(testDescriptor("api", "burst", "second", "1")))
	if status.Code(err) != codes.Unavailable || status.Convert(err).Message() != "rate limit backend unavailable" {
		t.Errorf("ShouldRateLimit() error = %v, want redacted Unavailable", err)
	}

	if output := logs.String(); !strings.Contains(output, `"route":"api"`) ||
		!strings.Contains(output, message) {
		t.Errorf("logs = %q, want the Redis error and route", output)
	}
}

func newTestServiceClient(
	t *testing.T,
	handler slog.Handler,
	slots uint32,
) (envoyrls.RateLimitServiceClient, *Service, *miniredis.Miniredis) {
	t.Helper()
	mini := miniredis.RunT(t)
	mini.SetTime(time.Unix(1800000000, 0))
	redisClient := newTestRedisClient(t, mini)
	service := NewService(redisClient, slog.New(handler), slots)

	dir, err := os.MkdirTemp("/tmp", "ingate-rls-")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})

	path := filepath.Join(dir, "rls.sock")
	listener, err := unixsocket.Listen(path)
	if err != nil {
		t.Fatal(err)
	}

	server := grpc.NewServer()
	envoyrls.RegisterRateLimitServiceServer(server, service)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		if err := <-done; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Error(err)
		}
	})

	conn, err := grpc.NewClient("passthrough:///policy-test",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		}),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})

	return envoyrls.NewRateLimitServiceClient(conn), service, mini
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	t.Cleanup(cancel)

	return ctx
}

func request(descriptors ...*descriptorpb.RateLimitDescriptor) *envoyrls.RateLimitRequest {
	return &envoyrls.RateLimitRequest{Domain: "ingate", Descriptors: descriptors}
}

func testDescriptor(route, name, unit, limit string) *descriptorpb.RateLimitDescriptor {
	return &descriptorpb.RateLimitDescriptor{Entries: []*descriptorpb.RateLimitDescriptor_Entry{
		{Key: "v", Value: "1"},
		{Key: "scope", Value: "http_route"},
		{Key: "ns", Value: "team-a"},
		{Key: "route", Value: route},
		{Key: "rule", Value: name},
		{Key: "unit", Value: unit},
		{Key: "limit", Value: limit},
	}}
}

func replaceEntry(index int, key, value string) *descriptorpb.RateLimitDescriptor {
	desc := testDescriptor("api", "burst", "second", "1")
	entry := &descriptorpb.RateLimitDescriptor_Entry{Key: key, Value: value}
	if index == len(desc.Entries) {
		desc.Entries = append(desc.Entries, entry)
	} else {
		desc.Entries[index] = entry
	}

	return desc
}
