package aiconfig

import (
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
)

func TestListModelsUsesEffectiveRoutesAndGrants(t *testing.T) {
	entry, protected := testResources()
	protectedRule := protected.GetModelRule()
	protectedRule.RequireConsumerAuth = true
	protectedRule.Matches = append(protectedRule.Matches, &aidataplanev1.ModelMatch{
		Condition: &aidataplanev1.ModelMatch_Exact{Exact: "internal"},
	})

	public := proto.CloneOf(protected)
	public.Name = "public-rule"
	publicRule := public.GetModelRule()
	publicRule.Origin.Name = "public-route"
	publicRule.Origin.CreationTime = timestamppb.New(time.Unix(3, 0))
	publicRule.RequireConsumerAuth = false
	for _, model := range []string{"z-public", "a-public", "broken"} {
		publicRule.Matches = append(publicRule.Matches, &aidataplanev1.ModelMatch{
			Condition: &aidataplanev1.ModelMatch_Exact{Exact: model},
		})
	}

	unavailable := proto.CloneOf(public)
	unavailable.Name = "unavailable-rule"
	unavailableRule := unavailable.GetModelRule()
	unavailableRule.Origin.Name = "unavailable-route"
	unavailableRule.Origin.CreationTime = timestamppb.New(time.Unix(2, 0))
	unavailableRule.Matches = []*aidataplanev1.ModelMatch{{
		Condition: &aidataplanev1.ModelMatch_Exact{Exact: "broken"},
	}}
	unavailableRule.Outcome = &aidataplanev1.ModelRule_Unavailable{Unavailable: &emptypb.Empty{}}

	wildcard := proto.CloneOf(public)
	wildcard.Name = "wildcard-rule"
	wildcardRule := wildcard.GetModelRule()
	wildcardRule.Origin.Name = "wildcard-route"
	wildcardRule.Origin.CreationTime = timestamppb.New(time.Unix(0, 0))
	wildcardRule.Matches = []*aidataplanev1.ModelMatch{{Condition: &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}}}}
	wildcardRule.EntryRefs = append(wildcardRule.EntryRefs, &aidataplanev1.EntryReference{Port: 8080, HostName: "wildcard"})

	now := time.Unix(1000, 0)
	loader := NewLoader(nil, "test", slog.Default())
	applyTestBatch(t, loader,
		entry, protected, public, unavailable, wildcard,
		&aidataplanev1.Resource{Name: "wildcard-entry", Payload: &aidataplanev1.Resource_Entry{
			Entry: &aidataplanev1.Entry{Port: 8080, HostName: "wildcard"},
		}},
		testConsumerKey("team-a", "allowed", "allowed-key", "client-a", now.Add(time.Hour)),
		testConsumerKey("team-a", "without-grant", "no-grant-key", "client-b", time.Time{}),
		testConsumerKey("team-b", "other", "other-key", "client-a", time.Time{}),
		testConsumerKey("team-a", "expired", "expired-key", "client-a", now),
		testModelAuthorization("team-a", "coding", "client-a", "coding"),
	)
	config, _ := loader.Capture()

	publicModels := []Model{{ID: "a-public", CreatedAt: 3}, {ID: "z-public", CreatedAt: 3}}
	for _, tt := range []struct {
		name          string
		host          string
		authorization []string
		want          []Model
		wantErr       error
	}{
		{name: "anonymous", host: "host", want: publicModels},
		{
			name: "scoped key", host: "host", authorization: []string{"Bearer allowed-key"},
			want: []Model{publicModels[0], {ID: "coding", CreatedAt: 1}, publicModels[1]},
		},
		{name: "valid key without grant", host: "host", authorization: []string{"Bearer no-grant-key"}, want: publicModels},
		{name: "only wildcard", host: "wildcard", authorization: []string{"Bearer allowed-key"}, want: []Model{}},
		{name: "expired", host: "host", authorization: []string{"Bearer expired-key"}, wantErr: ErrConsumerUnauthorized},
		{name: "other namespace", host: "host", authorization: []string{"Bearer other-key"}, wantErr: ErrConsumerUnauthorized},
		{name: "empty header", host: "host", authorization: []string{""}, wantErr: ErrConsumerUnauthorized},
		{name: "duplicate header", host: "host", authorization: []string{"Bearer allowed-key", "Bearer allowed-key"}, wantErr: ErrConsumerUnauthorized},
		{name: "unknown host", host: "missing", wantErr: ErrModelRouteNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			models, err := config.ListModels(8080, tt.host, tt.authorization, now)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ListModels() error = %v, want %v", err, tt.wantErr)
			}

			if diff := cmp.Diff(tt.want, models); diff != "" {
				t.Errorf("ListModels() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
