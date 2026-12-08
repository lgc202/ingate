package modelproxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/configtest"
)

func TestModelOperationsApplyConfiguredAuthentication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		config := fixtureConfig(t)
		service, source := runTestService(t, config)
		resources := configtest.Resources(t, *config)
		for _, resource := range resources {
			if target := resource.GetModelRule().GetTarget(); target != nil {
				target.AuthenticationRef = "authentication/team-a/key"
				target.AuthenticationHeader = "Authorization"
				target.AuthenticationPrefix = "Bearer "
			}
		}

		authentication := &aidataplanev1.Resource{
			Name: "authentication/team-a/key",
			Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{
				ApiKey: "sk-example",
			}},
		}
		source.PublishResources(t, append(resources, authentication))
		synctest.Wait()
		calls := 0
		service.client.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			if request.Header.Get("Authorization") != "Bearer sk-example" {
				t.Error("model operation did not inject the configured credential")
			}

			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})

		for _, call := range []func(context.Context, RequestParams) (*http.Response, ResolvedRoute, error){service.ChatCompletion, service.CreateResponse} {
			response, _, err := call(t.Context(), modelParams([]byte(`{"model":"coding"}`)))
			if err != nil {
				t.Fatalf("authenticated model operation: %v", err)
			}

			readResponse(t, response)
		}

		if calls != 2 {
			t.Errorf("authenticated outbound calls = %d, want 2", calls)
		}

		source.PublishResources(t, resources)
		synctest.Wait()
		service.client.Transport = rejectUnexpectedRequest(t)

		_, _, err := service.ChatCompletion(t.Context(), modelParams([]byte(`{"model":"coding"}`)))
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("operation after credential removal error = %v, want unavailable", err)
		}
	})
}
