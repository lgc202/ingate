package aiconfig

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
)

func TestAuthenticationUpdatesOnlyDependentViews(t *testing.T) {
	loader := NewLoader(nil, "test", slog.Default())
	entry, rule := testResources()
	rule.GetModelRule().GetTarget().AuthenticationRef = "authentication/team-a/key"
	otherEntry, otherRule := testResources()
	otherEntry.Name, otherEntry.GetEntry().HostName = "other-entry", "other-host"
	otherRule.Name, otherRule.GetModelRule().EntryRefs[0].HostName = "other-rule", "other-host"
	fallback := proto.CloneOf(rule)
	fallback.Name = "fallback"
	fallback.GetModelRule().Origin.Name = "fallback"
	fallback.GetModelRule().Matches = []*aidataplanev1.ModelMatch{{Condition: &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}}}}
	fallback.GetModelRule().GetTarget().AuthenticationRef = ""
	applyTestBatch(t, loader, entry, rule, fallback, otherEntry, otherRule)
	missing, _ := loader.Capture()

	if _, err := missing.ResolveModel(8080, "host", "coding"); !errors.Is(err, ErrModelBackendUnavailable) {
		t.Errorf("missing authentication error = %v, want unavailable without fallback", err)
	}

	authentication := testAuthentication("sk-first")
	applyTestBatch(t, loader, authentication)
	first, _ := loader.Capture()
	assertModelAuthorization(t, first, "Bearer sk-first")

	authentication.GetAuthentication().ApiKey = "sk-rotated"
	applyTestBatch(t, loader, authentication)
	rotated, _ := loader.Capture()
	assertModelAuthorization(t, rotated, "Bearer sk-rotated")
	assertModelAuthorization(t, first, "Bearer sk-first")
	if first.entries[hostKey{port: 8080, name: "other-host"}] != rotated.entries[hostKey{port: 8080, name: "other-host"}] {
		t.Error("credential rotation rebuilt an unrelated entry")
	}

	unchanged := testBatch(t, authentication)
	unchanged.Resources[0].Version = "same-content-new-version"
	if err := loader.apply(unchanged); err != nil {
		t.Fatalf("apply identical credential: %v", err)
	}

	if current, _ := loader.Capture(); current != rotated {
		t.Error("identical credential replaced the accepted view")
	}

	removal := testBatch(t)
	removal.RemovedResources = []string{authentication.Name}
	if err := loader.apply(removal); err != nil {
		t.Fatalf("remove authentication: %v", err)
	}

	removed, _ := loader.Capture()
	if _, err := removed.ResolveModel(8080, "host", "coding"); !errors.Is(err, ErrModelBackendUnavailable) {
		t.Errorf("removed authentication error = %v, want unavailable without fallback", err)
	}

	assertModelAuthorization(t, rotated, "Bearer sk-rotated")
	applyTestBatch(t, loader, authentication)
	restored, _ := loader.Capture()
	assertModelAuthorization(t, restored, "Bearer sk-rotated")
}

func TestAuthenticationRejectsInvalidBatchAndPreservesState(t *testing.T) {
	loader := NewLoader(nil, "test", slog.Default())
	entry, rule := testResources()
	rule.GetModelRule().GetTarget().AuthenticationRef = "authentication/team-a/key"
	applyTestBatch(t, loader, entry, rule, testAuthentication("sk-first"))
	previous, _ := loader.Capture()
	invalid := testAuthentication("invalid\r\nheader")

	if err := loader.apply(testBatch(t, invalid)); err == nil {
		t.Fatal("invalid authentication was accepted")
	}

	current, _ := loader.Capture()
	if current != previous {
		t.Error("rejected credential changed the current view")
	}

	assertModelAuthorization(t, current, "Bearer sk-first")
}

func TestAuthenticationIndexSurvivesRuleReplacement(t *testing.T) {
	loader := NewLoader(nil, "test", slog.Default())
	entry, rule := testResources()
	rule.GetModelRule().GetTarget().AuthenticationRef = "authentication/team-a/key"
	applyTestBatch(t, loader, entry, rule, testAuthentication("sk-first"))
	replacement := proto.CloneOf(rule)
	replacement.Name = "replacement-rule"
	batch := testBatch(t, replacement)
	batch.RemovedResources = []string{rule.Name}

	if err := loader.apply(batch); err != nil {
		t.Fatalf("replace rule with the same authentication: %v", err)
	}

	applyTestBatch(t, loader, testAuthentication("sk-rotated"))
	current, _ := loader.Capture()
	assertModelAuthorization(t, current, "Bearer sk-rotated")
	refs := loader.state.byAuthentication["authentication/team-a/key"]
	if len(refs) != 1 || !refs[replacement.Name] {
		t.Errorf("authentication references = %v, want replacement rule only", refs)
	}
}

func TestAuthenticationNACKDoesNotExposeCredential(t *testing.T) {
	entry, rule := testResources()
	rule.GetModelRule().GetTarget().AuthenticationRef = "authentication/team-a/key"
	initial := testBatch(t, entry, rule, testAuthentication("sk-first"))
	bad := testBatch(t, testAuthentication("private-credential\ninjected"))
	stream := &feedbackStream{responses: []*discoveryv3.DeltaDiscoveryResponse{initial, bad}}
	loader := NewLoader(&feedbackClient{stream: stream}, "test", slog.Default())

	accepted, err := loader.runStream(t.Context())

	if !accepted || err == nil || len(stream.feedback) != 3 {
		t.Fatal("invalid credential did not produce a NACK after the initial ACK")
	}

	nack := stream.feedback[2]
	if strings.Contains(err.Error(), "private-credential") || nack.GetErrorDetail().GetMessage() != "AI configuration batch rejected" {
		t.Error("credential rejection exposed sensitive validation details")
	}

	current, _ := loader.Capture()
	assertModelAuthorization(t, current, "Bearer sk-first")
}

func assertModelAuthorization(t *testing.T, config *Config, want string) {
	t.Helper()
	backend, err := config.ResolveModel(8080, "host", "coding")
	if err != nil {
		t.Fatalf("resolve authenticated model: %v", err)
	}

	header := make(http.Header)
	backend.ApplyAuthentication(header)
	if header.Get("Authorization") != want {
		t.Error("outbound Authorization does not match the captured credential")
	}
}

func testAuthentication(key string) *aidataplanev1.Resource {
	return &aidataplanev1.Resource{
		Name: "authentication/team-a/key",
		Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{
			ApiKey: key,
		}},
	}
}
