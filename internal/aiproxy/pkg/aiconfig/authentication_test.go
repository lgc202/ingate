package aiconfig

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
)

func TestAuthenticationUpdatesOnlyDependentViews(t *testing.T) {
	loader := NewLoader(nil, "test", slog.Default())
	entry, rule := testResources()
	rule.GetModelRule().GetTarget().AuthenticationRef = "authentication/team-a/key"
	rule.GetModelRule().GetTarget().AuthenticationHeader = "Authorization"
	rule.GetModelRule().GetTarget().AuthenticationPrefix = "Bearer "
	otherEntry, otherRule := testResources()
	otherEntry.Name, otherEntry.GetEntry().HostName = "other-entry", "other-host"
	otherRule.Name, otherRule.GetModelRule().EntryRefs[0].HostName = "other-rule", "other-host"
	fallback := proto.CloneOf(rule)
	fallback.Name = "fallback"
	fallback.GetModelRule().Origin.Name = "fallback"
	fallback.GetModelRule().Matches = []*aidataplanev1.ModelMatch{{Condition: &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}}}}
	fallback.GetModelRule().GetTarget().AuthenticationRef = ""
	fallback.GetModelRule().GetTarget().AuthenticationHeader = ""
	fallback.GetModelRule().GetTarget().AuthenticationPrefix = ""
	mcpEntry, _ := testResources()
	mcpEntry.Name, mcpEntry.GetEntry().HostName = "mcp-entry", "mcp-host"
	mcp := testAuthenticatedMCPRoute(rule)
	mcp.GetMcpRoute().EntryRefs[0].HostName = "mcp-host"
	mcpFallback := proto.CloneOf(mcp)
	mcpFallback.Name = "mcp-fallback"
	mcpFallback.GetMcpRoute().Origin.Name = "z-fallback"
	mcpFallback.GetMcpRoute().GetTargets()[0].GetEndpoint().AuthenticationRef = ""
	mcpFallback.GetMcpRoute().GetTargets()[0].GetEndpoint().AuthenticationHeader = ""
	mcpFallback.GetMcpRoute().GetTargets()[0].GetEndpoint().AuthenticationPrefix = ""
	applyTestBatch(t, loader, entry, rule, fallback, otherEntry, otherRule, mcpEntry, mcp, mcpFallback)
	missing, _ := loader.Capture()

	if _, err := missing.ResolveModel(8080, "host", "coding"); !errors.Is(err, ErrModelBackendUnavailable) {
		t.Errorf("missing authentication error = %v, want unavailable without fallback", err)
	}

	authentication := testAuthentication("sk-first")
	applyTestBatch(t, loader, authentication)
	first, _ := loader.Capture()
	assertModelAuthorization(t, first, "Bearer sk-first")
	assertMCPAuthentication(t, first, "Token sk-first")

	authentication.GetAuthentication().ApiKey = "sk-rotated"
	applyTestBatch(t, loader, authentication)
	rotated, _ := loader.Capture()
	assertModelAuthorization(t, rotated, "Bearer sk-rotated")
	assertMCPAuthentication(t, rotated, "Token sk-rotated")
	assertMCPAuthentication(t, first, "Token sk-first")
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

	route, err := removed.ResolveMCP(8080, "mcp-host", "/mcp", nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	if target, ok := route.TargetForPrefix("target-0"); !ok || !target.Unavailable {
		t.Errorf("TargetForPrefix after credential removal = (%+v, %t), want unavailable", target, ok)
	}

	assertModelAuthorization(t, rotated, "Bearer sk-rotated")
	applyTestBatch(t, loader, authentication)
	restored, _ := loader.Capture()
	assertModelAuthorization(t, restored, "Bearer sk-rotated")
	assertMCPAuthentication(t, restored, "Token sk-rotated")
}

func TestAuthenticationRejectsInvalidBatchAndPreservesState(t *testing.T) {
	loader := NewLoader(nil, "test", slog.Default())
	entry, rule := testResources()
	rule.GetModelRule().GetTarget().AuthenticationRef = "authentication/team-a/key"
	rule.GetModelRule().GetTarget().AuthenticationHeader = "Authorization"
	rule.GetModelRule().GetTarget().AuthenticationPrefix = "Bearer "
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
	rule.GetModelRule().GetTarget().AuthenticationHeader = "Authorization"
	rule.GetModelRule().GetTarget().AuthenticationPrefix = "Bearer "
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
	rule.GetModelRule().GetTarget().AuthenticationHeader = "Authorization"
	rule.GetModelRule().GetTarget().AuthenticationPrefix = "Bearer "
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

func TestReservedAuthenticationHeadersAreNACKed(t *testing.T) {
	for _, header := range []string{"Connection", "mCp-Method", "X-Ingate-Target", "X-Envoy-Timeout", "invalid header"} {
		t.Run(header, func(t *testing.T) {
			entry, rule := testResources()
			target := rule.GetModelRule().GetTarget()
			target.AuthenticationRef = "authentication/team-a/key"
			target.AuthenticationHeader = "Authorization"
			target.AuthenticationPrefix = "Bearer "
			mcp := testAuthenticatedMCPRoute(rule)
			authentication := testAuthentication("private-credential")
			initial := testBatch(t, entry, rule, mcp, authentication)

			changedModel := proto.CloneOf(rule)
			changedModel.GetModelRule().GetTarget().AuthenticationHeader = header
			changedMCP := proto.CloneOf(mcp)
			changedMCP.GetMcpRoute().GetTargets()[0].GetEndpoint().AuthenticationHeader = header
			for _, changed := range []*aidataplanev1.Resource{changedModel, changedMCP} {
				stream := &feedbackStream{responses: []*discoveryv3.DeltaDiscoveryResponse{initial, testBatch(t, authentication, changed)}}
				loader := NewLoader(&feedbackClient{stream: stream}, "test", slog.Default())

				accepted, err := loader.runStream(t.Context())

				if !accepted || err == nil || len(stream.feedback) != 3 {
					t.Fatalf("reserved authentication header %q on %s did not produce a NACK", header, changed.Name)
				}

				nack := stream.feedback[2].GetErrorDetail().GetMessage()
				if nack != "AI configuration batch rejected" || strings.Contains(err.Error(), "private-credential") {
					t.Errorf("rejection of %s did not preserve credential redaction", changed.Name)
				}

				current, _ := loader.Capture()
				assertModelAuthorization(t, current, "Bearer private-credential")
			}
		})
	}
}

func TestAuthenticationTargetRejectsNonPrintablePrefix(t *testing.T) {
	for _, prefix := range []string{"Tab\t", "CR\r", "NonASCIIé", "NUL\x00"} {
		_, rule := testResources()
		target := rule.GetModelRule().GetTarget()
		target.AuthenticationRef = "authentication/team-a/key"
		target.AuthenticationHeader = "Authorization"
		target.AuthenticationPrefix = prefix
		mcp := testAuthenticatedMCPRoute(rule)
		mcp.GetMcpRoute().GetTargets()[0].GetEndpoint().AuthenticationPrefix = prefix

		for _, resource := range []*aidataplanev1.Resource{rule, mcp} {
			if err := validateResource(resource); err == nil {
				t.Errorf("validateResource(%s with prefix %q) error = nil, want rejection", resource.Name, prefix)
			}
		}
	}
}

func testAuthenticatedMCPRoute(rule *aidataplanev1.Resource) *aidataplanev1.Resource {
	model := proto.CloneOf(rule.GetModelRule())

	return &aidataplanev1.Resource{Name: "mcp", Payload: &aidataplanev1.Resource_McpRoute{McpRoute: &aidataplanev1.MCPRoute{
		EntryRefs: model.EntryRefs, Origin: model.Origin, Path: "/mcp",
		Targets: []*aidataplanev1.MCPTarget{{ToolPrefix: "target-0", Resolution: &aidataplanev1.MCPTarget_Endpoint{Endpoint: &aidataplanev1.MCPTargetEndpoint{
			NetworkBackendName: "network", BackendPath: "/stream", TargetName: "target",
			AuthenticationRef: "authentication/team-a/key", AuthenticationHeader: "X-API-Key", AuthenticationPrefix: "Token ",
		}}}},
	}}}
}

func assertMCPAuthentication(t *testing.T, config *Config, want string) {
	t.Helper()
	backend, err := config.ResolveMCP(8080, "mcp-host", "/mcp", nil, time.Now())
	if err != nil {
		t.Fatalf("ResolveMCP(authenticated) error = %v, want nil", err)
	}

	header := http.Header{"X-Api-Key": {"forged"}}
	backend.Targets[0].ApplyAuthentication(header)
	if got := header.Values("X-API-Key"); len(got) != 1 || got[0] != want {
		t.Error("outbound MCP request does not carry exactly one captured credential")
	}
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

func TestAggregatedMCPAuthenticationUpdatesTargetsIndependently(t *testing.T) {
	loader := NewLoader(nil, "test", slog.New(slog.DiscardHandler))
	entry, rule := testResources()
	otherEntry, _ := testResources()
	otherEntry.Name, otherEntry.GetEntry().HostName = "other-entry", "other-host"
	resource := testAuthenticatedMCPRoute(rule)
	route := resource.GetMcpRoute()
	first := route.Targets[0]
	first.ToolPrefix = "github"
	second := proto.CloneOf(first)
	second.ToolPrefix = "jira"
	second.GetEndpoint().AuthenticationRef = "authentication/team-a/jira"
	shared := proto.CloneOf(first)
	shared.ToolPrefix = "shared"
	route.Targets = append(route.Targets, second, shared)
	key := testAuthentication("github-key")
	jira := testAuthentication("jira-key")
	jira.Name = second.GetEndpoint().AuthenticationRef
	applyTestBatch(t, loader, entry, otherEntry, resource, key, jira)
	initial, _ := loader.Capture()

	if refs := resourceAuthenticationRefs(resource); len(refs) != 2 {
		t.Fatalf("resourceAuthenticationRefs() = %v, want two unique references", refs)
	}

	check := func(view *Config, prefix, value string, unavailable bool) {
		t.Helper()
		resolved, err := view.ResolveMCP(8080, "host", "/mcp", nil, time.Now())
		if err != nil || len(resolved.Targets) != 3 {
			t.Fatalf("ResolveMCP(aggregate) = route %q, error %v, want three targets", resolved.RouteName, err)
		}

		target, ok := resolved.TargetForPrefix(prefix)
		header := make(http.Header)
		target.ApplyAuthentication(header)
		if !ok || target.Unavailable != unavailable || header.Get("X-API-Key") != value {
			t.Errorf("target %s found/unavailable/matching credential = %t/%t/%t, want true/%t/true", prefix, ok, target.Unavailable, header.Get("X-API-Key") == value, unavailable)
		}
	}

	check(initial, "github", "Token github-key", false)
	check(initial, "jira", "Token jira-key", false)
	jira.GetAuthentication().ApiKey = "jira-rotated"
	applyTestBatch(t, loader, jira)
	rotated, _ := loader.Capture()
	check(rotated, "github", "Token github-key", false)
	check(rotated, "jira", "Token jira-rotated", false)
	check(initial, "jira", "Token jira-key", false)

	removal := testBatch(t)
	removal.RemovedResources = []string{key.Name}
	if err := loader.apply(removal); err != nil {
		t.Fatalf("apply remove github authentication: %v", err)
	}

	removed, _ := loader.Capture()
	check(removed, "github", "", true)
	check(removed, "shared", "", true)
	check(removed, "jira", "Token jira-rotated", false)
	unrelated := hostKey{port: 8080, name: "other-host"}
	if initial.entries[unrelated] != removed.entries[unrelated] {
		t.Error("unrelated entry was rebuilt after authentication changes")
	}

	changed := proto.CloneOf(resource)
	changed.GetMcpRoute().Targets = changed.GetMcpRoute().Targets[1:2]
	applyTestBatch(t, loader, changed)
	if users := loader.state.byAuthentication[key.Name]; len(users) != 0 {
		t.Errorf("removed reference still indexes MCP route: %v", users)
	}
}
