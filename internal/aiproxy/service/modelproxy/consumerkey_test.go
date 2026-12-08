package modelproxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/configtest"
)

func TestModelOperationsEnforceConsumerKeyAndIsolateHeaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		config := fixtureConfig(t)
		service, source := runTestService(t, config)
		service.now = func() time.Time { return time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC) }

		resources := configtest.Resources(t, *config)
		authorizations := make(map[string]*aidataplanev1.Resource)
		for _, resource := range resources {
			if rule := resource.GetModelRule(); rule != nil {
				rule.RequireConsumerAuth = true
				origin := rule.Origin
				name := "model-authorization/" + origin.Namespace + "/" + origin.Name
				authorizations[name] = &aidataplanev1.Resource{
					Name: name,
					Payload: &aidataplanev1.Resource_ModelRouteAuthorization{
						ModelRouteAuthorization: &aidataplanev1.ModelRouteAuthorization{
							Namespace: origin.Namespace, RouteName: origin.Name,
							Grants: []*aidataplanev1.ModelRouteGrant{{ConsumerName: "client-a", Models: []string{"coding"}}},
						},
					},
				}
				if target := rule.GetTarget(); target != nil {
					target.AuthenticationRef = "authentication/team-a/key"
					target.AuthenticationHeader = "Authorization"
					target.AuthenticationPrefix = "Bearer "
				}
			}
		}

		for _, authorization := range authorizations {
			resources = append(resources, authorization)
		}

		upstreamAuth := &aidataplanev1.Resource{
			Name: "authentication/team-a/key",
			Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{
				ApiKey: "sk-upstream-provider",
			}},
		}
		clientKey := "sk-ig-consumer-virtual-key"
		sum := sha256.Sum256([]byte(clientKey))
		consumerKey := &aidataplanev1.Resource{
			Name: "consumer-key/team-a/client-a",
			Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: &aidataplanev1.ConsumerKey{
				Namespace:    "team-a",
				Name:         "client-a",
				KeyHash:      hex.EncodeToString(sum[:]),
				ConsumerName: "client-a",
			}},
		}
		source.PublishResources(t, append(resources, upstreamAuth, consumerKey))
		synctest.Wait()

		// 缺少调用密钥时直接拒绝，不触发上游调用。
		service.client.Transport = rejectUnexpectedRequest(t)
		if _, _, err := service.ChatCompletion(t.Context(), modelParams([]byte(`{"model":"coding"}`))); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("missing consumer key error = %v, want ErrUnauthorized", err)
		}

		// 模型不在白名单中时拒绝 403，不触发上游调用。
		restrictedKey := "sk-ig-restricted-virtual-key"
		restrictedSum := sha256.Sum256([]byte(restrictedKey))
		restrictedConsumerKey := &aidataplanev1.Resource{
			Name: "consumer-key/team-a/client-restricted",
			Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: &aidataplanev1.ConsumerKey{
				Namespace:    "team-a",
				Name:         "client-restricted",
				KeyHash:      hex.EncodeToString(restrictedSum[:]),
				ConsumerName: "client-restricted",
			}},
		}
		source.PublishResources(t, append(resources, upstreamAuth, consumerKey, restrictedConsumerKey))
		synctest.Wait()

		disallowed := modelParams([]byte(`{"model":"coding"}`))
		disallowed.Authorization = []string{"Bearer " + restrictedKey}
		if _, _, err := service.ChatCompletion(t.Context(), disallowed); !errors.Is(err, ErrForbidden) {
			t.Fatalf("disallowed model error = %v, want ErrForbidden", err)
		}

		// 合法密钥放行：出站请求只带上游凭据，绝不泄露下游虚拟密钥，且按 modelNameOverride 改写请求体。
		calls := 0
		service.client.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			if got := request.Header.Get("Authorization"); got != "Bearer sk-upstream-provider" {
				t.Errorf("outbound Authorization = %q, want Bearer sk-upstream-provider", got)
			}

			bodyBytes, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read outbound body: %v", err)
			}

			if !strings.Contains(string(bodyBytes), `"model":"code-v2"`) {
				t.Errorf("outbound body = %s, want overridden model code-v2", bodyBytes)
			}

			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})

		for _, call := range []func(context.Context, RequestParams) (*http.Response, ResolvedRoute, error){service.ChatCompletion, service.CreateResponse} {
			params := modelParams([]byte(`{"model":"coding"}`))
			params.Authorization = []string{"Bearer " + clientKey}
			response, route, err := call(t.Context(), params)
			if err != nil {
				t.Fatalf("authorized model operation error = %v, want nil", err)
			}

			readResponse(t, response)
			if route.ConsumerName != "client-a" || route.RouteName != "team-a/coding/rule/0/match/0" {
				t.Errorf("authorized response consumer/route = %q/%q, want client-a and the coding rule", route.ConsumerName, route.RouteName)
			}
		}

		if calls != 2 {
			t.Errorf("authorized outbound calls = %d, want 2", calls)
		}

		// 从数据面移除 ConsumerKey 后立即吊销。
		source.PublishResources(t, append(resources, upstreamAuth))
		synctest.Wait()
		service.client.Transport = rejectUnexpectedRequest(t)
		revoked := modelParams([]byte(`{"model":"coding"}`))
		revoked.Authorization = []string{"Bearer " + clientKey}
		if _, _, err := service.ChatCompletion(t.Context(), revoked); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("revoked consumer key error = %v, want ErrUnauthorized", err)
		}
	})
}
