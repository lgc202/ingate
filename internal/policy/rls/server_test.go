//go:build unix

package rls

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

	descriptorpb "github.com/envoyproxy/go-control-plane/envoy/extensions/common/ratelimit/v3"
	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/lgc202/ingate/internal/pkg/ratelimit"
	"github.com/lgc202/ingate/internal/pkg/unixsocket"
)

type engineFunc func(context.Context, ratelimit.Subject, []ratelimit.Rule) (ratelimit.Decision, error)

type synchronizedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (f engineFunc) AllowRequests(ctx context.Context, subject ratelimit.Subject, rules []ratelimit.Rule) (ratelimit.Decision, error) {
	return f(ctx, subject, rules)
}

func TestShouldRateLimitReturnsStatusesAndGroupsDescriptors(t *testing.T) {
	type admission struct {
		subject ratelimit.Subject
		rules   []ratelimit.Rule
	}
	calls := make(chan admission, 3)
	engine := engineFunc(func(_ context.Context, subject ratelimit.Subject, rules []ratelimit.Rule) (ratelimit.Decision, error) {
		calls <- admission{subject: subject, rules: rules}
		results := make([]ratelimit.RuleResult, len(rules))
		for i, rule := range rules {
			results[i] = ratelimit.RuleResult{Allowed: true, Remaining: rule.Limit - rule.Hits, ResetAfter: 500 * time.Millisecond}
		}

		return ratelimit.Decision{Allowed: true, Results: results}, nil
	})
	client := newTestClient(t, engine, slog.DiscardHandler, 1)

	req := request(
		testDescriptor("api", "burst", "second", "1000000000000"),
		testDescriptor("jobs", "burst", "second", "10"),
		testDescriptor("api", "steady", "minute", "60"),
	)
	req.HitsAddend = 2
	response, err := client.ShouldRateLimit(testContext(t), req)
	if err != nil || response.GetOverallCode() != envoyrls.RateLimitResponse_OK || len(response.GetStatuses()) != 3 {
		t.Fatalf("ShouldRateLimit() = %v, %v, want three allowed statuses", response, err)
	}

	if len(calls) != 2 {
		t.Fatalf("engine call count = %d, want 2", len(calls))
	}

	first, second := <-calls, <-calls
	if first.subject.ID != "api" || first.subject.Namespace != "team-a" || first.subject.Scope != ratelimit.ScopeHTTPRoute ||
		len(first.rules) != 2 || first.rules[0].Hits != 2 || first.rules[0].Limit != ratelimit.MaxLimit ||
		first.rules[1].Name != "steady" || second.subject.ID != "jobs" || len(second.rules) != 1 {
		t.Errorf("engine calls = %+v and %+v, want grouped api and jobs calls in descriptor order", first, second)
	}

	wantRemaining := []uint32{math.MaxUint32, 8, 58}
	wantLimits := []uint32{math.MaxUint32, 10, 60}
	for i, entry := range response.GetStatuses() {
		if entry.GetCode() != envoyrls.RateLimitResponse_OK || entry.GetLimitRemaining() != wantRemaining[i] ||
			entry.GetCurrentLimit().GetRequestsPerUnit() != wantLimits[i] || entry.GetDurationUntilReset().AsDuration() != 500*time.Millisecond {
			t.Errorf("descriptor status %d = %v, want correct limit, remainder and reset", i, entry)
		}
	}

	lastLimit := response.GetStatuses()[2].GetCurrentLimit()
	if lastLimit.GetName() != "steady" || lastLimit.GetUnit() != envoyrls.RateLimitResponse_RateLimit_MINUTE {
		t.Errorf("steady limit = %v, want steady per-minute limit", lastLimit)
	}
}

func TestShouldRateLimitReturnsOverLimitResponse(t *testing.T) {
	engine := engineFunc(func(_ context.Context, _ ratelimit.Subject, rules []ratelimit.Rule) (ratelimit.Decision, error) {
		return ratelimit.Decision{
			FirstDeniedRule: rules[0].Name,
			RetryAfter:      13 * time.Second,
			Results: []ratelimit.RuleResult{
				{ResetAfter: 100 * time.Millisecond},
				{ResetAfter: 12*time.Second + 100*time.Millisecond},
			},
		}, nil
	})
	client := newTestClient(t, engine, slog.DiscardHandler, 1)
	req := request(testDescriptor("api", "burst", "second", "1"), testDescriptor("api", "steady", "minute", "5"))

	response, err := client.ShouldRateLimit(testContext(t), req)
	if err != nil || response.GetOverallCode() != envoyrls.RateLimitResponse_OVER_LIMIT {
		t.Fatalf("ShouldRateLimit() = %v, %v, want OVER_LIMIT", response, err)
	}

	if got := string(response.GetRawBody()); got != `{"code":"RATE_LIMIT_EXCEEDED","message":"too many requests"}` {
		t.Errorf("RawBody = %q, want rate limit JSON body", got)
	}

	headers := make(map[string]string)
	for _, header := range response.GetResponseHeadersToAdd() {
		headers[header.GetKey()] = header.GetValue()
	}

	if len(headers) != 2 || headers["retry-after"] != "13" || headers["content-type"] != "application/json" {
		t.Errorf("headers = %v, want retry-after and JSON content type", headers)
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

func TestShouldRateLimitRoundsRetryAfterUp(t *testing.T) {
	tests := []struct {
		retry time.Duration
		want  string
	}{
		{0, ""},
		{time.Nanosecond, "1"},
		{250 * time.Millisecond, "1"},
		{time.Second, "1"},
		{time.Second + time.Nanosecond, "2"},
	}
	req := request(testDescriptor("api", "burst", "second", "1"))
	for _, tt := range tests {
		t.Run(tt.retry.String(), func(t *testing.T) {
			engine := engineFunc(func(context.Context, ratelimit.Subject, []ratelimit.Rule) (ratelimit.Decision, error) {
				return ratelimit.Decision{RetryAfter: tt.retry, Results: []ratelimit.RuleResult{{}}}, nil
			})
			server := New(engine, slog.New(slog.DiscardHandler), 1)

			response, err := server.ShouldRateLimit(t.Context(), req)
			if err != nil || response.GetOverallCode() != envoyrls.RateLimitResponse_OVER_LIMIT {
				t.Fatalf("ShouldRateLimit() = %v, %v, want OVER_LIMIT", response, err)
			}

			var got []string
			for _, header := range response.GetResponseHeadersToAdd() {
				if header.GetKey() == "retry-after" {
					got = append(got, header.GetValue())
				}
			}

			if tt.want == "" && len(got) != 0 || tt.want != "" && (len(got) != 1 || got[0] != tt.want) {
				t.Errorf("retry-after = %v, want %q", got, tt.want)
			}
		})
	}
}

func TestShouldRateLimitRejectsInvalidDescriptorsBeforeEngine(t *testing.T) {
	unexpected := errors.New("unexpected engine call for invalid descriptors")
	engine := engineFunc(func(context.Context, ratelimit.Subject, []ratelimit.Rule) (ratelimit.Decision, error) {
		t.Error(unexpected)
		return ratelimit.Decision{}, unexpected
	})
	client := newTestClient(t, engine, slog.DiscardHandler, 1)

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
		})
	}
}

func TestShouldRateLimitRejectsSaturationAndReleasesSlot(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	engine := engineFunc(func(ctx context.Context, _ ratelimit.Subject, _ []ratelimit.Rule) (ratelimit.Decision, error) {
		entered <- struct{}{}
		select {
		case <-release:
			return ratelimit.Decision{Allowed: true, Results: []ratelimit.RuleResult{{Allowed: true}}}, nil
		case <-ctx.Done():
			return ratelimit.Decision{}, ctx.Err()
		}
	})
	client := newTestClient(t, engine, slog.DiscardHandler, 1)
	ctx := testContext(t)
	req := request(testDescriptor("api", "burst", "second", "1"))
	done := make(chan error, 1)
	go func() {
		_, err := client.ShouldRateLimit(ctx, req)
		done <- err
	}()

	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("first RPC did not reach engine")
	}

	if _, err := client.ShouldRateLimit(ctx, req); status.Code(err) != codes.ResourceExhausted {
		t.Errorf("ShouldRateLimit() error = %v, want ResourceExhausted", err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first ShouldRateLimit() error = %v, want success", err)
	}

	if _, err := client.ShouldRateLimit(ctx, req); err != nil {
		t.Errorf("subsequent ShouldRateLimit() error = %v, want released slot", err)
	}
}

func TestShouldRateLimitLogsRedisFailure(t *testing.T) {
	const message = "READONLY replica rejected write"
	engine := engineFunc(func(context.Context, ratelimit.Subject, []ratelimit.Rule) (ratelimit.Decision, error) {
		return ratelimit.Decision{}, errors.New(message)
	})
	var logs synchronizedBuffer
	client := newTestClient(t, engine, slog.NewJSONHandler(&logs, nil), 1)

	_, err := client.ShouldRateLimit(testContext(t), request(testDescriptor("api", "burst", "second", "1")))
	if status.Code(err) != codes.Unavailable || status.Convert(err).Message() != "rate limit backend unavailable" {
		t.Errorf("ShouldRateLimit() error = %v, want redacted Unavailable", err)
	}

	if output := logs.String(); !strings.Contains(output, `"route":"api"`) ||
		!strings.Contains(output, `"err":"`+message+`"`) {
		t.Errorf("logs = %q, want the Redis error and route", output)
	}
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

func newTestClient(t *testing.T, engine Engine, handler slog.Handler, slots uint32) envoyrls.RateLimitServiceClient {
	t.Helper()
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
	envoyrls.RegisterRateLimitServiceServer(server, New(engine, slog.New(handler), slots))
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

	return envoyrls.NewRateLimitServiceClient(conn)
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
