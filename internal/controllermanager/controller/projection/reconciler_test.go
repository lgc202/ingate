package projection

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/pashagolub/pgxmock/v5"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
	"github.com/lgc202/ingate/internal/pkg/db/postgres/jsonb"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// 已实现投影共享恢复契约；SQL 期望分别固定各自的字段与单表 JSONB 参数。
type projectionTestCase struct {
	name            string
	table           string
	initialSyncName string
	object          client.Object
	newReconciler   func(client.Client, *dbgen.Queries) reconcile.Reconciler
	upsertArgs      func(types.NamespacedName, string) []any
}

func TestReconcileProjectsVersionAfterStatusOnlyUpdate(t *testing.T) {
	for _, tc := range projectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			queries, mock := newProjectionTestQueries(t)
			apiClient := newProjectionTestClient(t, tc.object)
			r := tc.newReconciler(apiClient, queries)
			tc.expectUpsert(mock, client.ObjectKeyFromObject(tc.object), "8", nil)

			result, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(tc.object)})
			if err != nil {
				t.Fatalf("Reconcile(%q) error = %v, want nil", tc.object.GetName(), err)
			}

			if diff := cmp.Diff(ctrl.Result{}, result); diff != "" {
				t.Errorf("Reconcile(%q) result mismatch (-want +got):\n%s", tc.object.GetName(), diff)
			}

			current := tc.object.DeepCopyObject().(client.Object)
			if err := apiClient.Get(t.Context(), client.ObjectKeyFromObject(current), current); err != nil {
				t.Fatalf("Get(%q) error = %v, want nil", current.GetName(), err)
			}

			condition := metav1.Condition{
				Type: "Accepted", Status: metav1.ConditionTrue, Reason: "Accepted",
				ObservedGeneration: current.GetGeneration(), LastTransitionTime: metav1.Now(),
			}
			switch object := current.(type) {
			case *gatewayv1alpha1.Gateway:
				object.Status.Conditions = []metav1.Condition{condition}
			case *gatewayv1alpha1.HTTPRoute:
				object.Status.Parents = []gatewayv1alpha1.RouteParentStatus{{
					ParentRef:      gatewayv1alpha1.ParentReference{Name: "edge"},
					ControllerName: "gateway.ingate.io/test",
					Conditions:     []metav1.Condition{condition},
				}}
			case *gatewayv1alpha1.Backend:
				object.Status.Conditions = []metav1.Condition{condition}
			case *gatewayv1alpha1.AIBackend:
				object.Status.Conditions = []metav1.Condition{condition}
			case *gatewayv1alpha1.MCPBackend:
				object.Status.Conditions = []metav1.Condition{condition}
			case *gatewayv1alpha1.ModelRoute:
				object.Status.Parents = []gatewayv1alpha1.RouteParentStatus{{
					ParentRef:      gatewayv1alpha1.ParentReference{Name: "edge", SectionName: "http"},
					ControllerName: "gateway.ingate.io/test",
					Conditions:     []metav1.Condition{condition},
				}}
			case *gatewayv1alpha1.MCPRoute:
				object.Status.Parents = []gatewayv1alpha1.RouteParentStatus{{
					ParentRef:      gatewayv1alpha1.ParentReference{Name: "edge", SectionName: "http"},
					ControllerName: "gateway.ingate.io/test",
					Conditions:     []metav1.Condition{condition},
				}}
			}

			if err := apiClient.Status().Update(t.Context(), current); err != nil {
				t.Fatalf("Status.Update(%q) error = %v, want nil", current.GetName(), err)
			}

			if current.GetResourceVersion() == "8" || current.GetGeneration() != tc.object.GetGeneration() {
				t.Fatalf("Status.Update(%q) version/generation = %q/%d, want new version and generation %d",
					current.GetName(), current.GetResourceVersion(), current.GetGeneration(), tc.object.GetGeneration())
			}

			tc.expectUpsert(mock, client.ObjectKeyFromObject(current), current.GetResourceVersion(), nil)
			if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(current)}); err != nil {
				t.Errorf("Reconcile(%q, status-only update) error = %v, want nil", current.GetName(), err)
			}
		})
	}
}

func TestReconcileDeletesMissingResource(t *testing.T) {
	for _, tc := range projectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			queries, mock := newProjectionTestQueries(t)
			r := tc.newReconciler(newProjectionTestClient(t), queries)
			expectDeleteKey(mock, tc.table, types.NamespacedName{Namespace: "team-a", Name: "deleted"}, nil)

			if _, err := r.Reconcile(t.Context(), projectionRequest("deleted")); err != nil {
				t.Errorf("Reconcile(deleted) error = %v, want nil", err)
			}
		})
	}
}

func TestInitialSyncFillsCurrentResourcesBeforeDeletingStaleRows(t *testing.T) {
	for _, tc := range projectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			queries, mock := newProjectionTestQueries(t)
			r := tc.newReconciler(newProjectionTestClient(t, tc.object), queries)
			tc.expectUpsert(mock, client.ObjectKeyFromObject(tc.object), "8", nil)
			expectProjectedKeys(
				mock, tc.table,
				client.ObjectKeyFromObject(tc.object),
				types.NamespacedName{Namespace: "team-a", Name: "stale"},
			)
			expectDeleteKey(mock, tc.table, types.NamespacedName{Namespace: "team-a", Name: "stale"}, nil)

			if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: tc.initialSyncName}}); err != nil {
				t.Errorf("Reconcile(%q) error = %v, want nil", tc.initialSyncName, err)
			}
		})
	}
}

func TestInitialSyncClearsStaleRowsWhenSourceIsEmpty(t *testing.T) {
	for _, tc := range projectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			queries, mock := newProjectionTestQueries(t)
			r := tc.newReconciler(newProjectionTestClient(t), queries)
			expectProjectedKeys(
				mock, tc.table,
				types.NamespacedName{Namespace: "team-a", Name: "stale-a"},
				types.NamespacedName{Namespace: "team-a", Name: "stale-b"},
			)
			expectDeleteKey(mock, tc.table, types.NamespacedName{Namespace: "team-a", Name: "stale-a"}, nil)
			expectDeleteKey(mock, tc.table, types.NamespacedName{Namespace: "team-a", Name: "stale-b"}, nil)

			if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: tc.initialSyncName}}); err != nil {
				t.Errorf("Reconcile(%q, empty source) error = %v, want nil", tc.initialSyncName, err)
			}
		})
	}
}

func TestReconcileReadFailureDoesNotDeleteProjection(t *testing.T) {
	for _, tc := range projectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			queries, _ := newProjectionTestQueries(t)
			readErr := errors.New("API read unavailable")
			apiClient := newProjectionTestClient(t)
			failingClient := interceptor.NewClient(apiClient, interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return readErr
				},
			})
			r := tc.newReconciler(failingClient, queries)

			_, err := r.Reconcile(t.Context(), projectionRequest("current"))
			if !errors.Is(err, readErr) {
				t.Errorf("Reconcile(current) error = %v, want API read failure", err)
			}
		})
	}
}

func TestInitialSyncListFailureDoesNotModifyProjection(t *testing.T) {
	for _, tc := range projectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			queries, _ := newProjectionTestQueries(t)
			listErr := errors.New("API list unavailable")
			apiClient := newProjectionTestClient(t)
			failingClient := interceptor.NewClient(apiClient, interceptor.Funcs{
				List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
					return listErr
				},
			})
			r := tc.newReconciler(failingClient, queries)

			_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: tc.initialSyncName}})
			if !errors.Is(err, listErr) {
				t.Errorf("Reconcile(%q) error = %v, want API list failure", tc.initialSyncName, err)
			}
		})
	}
}

func TestInitialSyncUpsertFailureStopsCleanupAndCanRetry(t *testing.T) {
	for _, tc := range projectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			queries, mock := newProjectionTestQueries(t)
			r := tc.newReconciler(newProjectionTestClient(t, tc.object), queries)
			writeErr := errors.New("PostgreSQL write unavailable")
			tc.expectUpsert(mock, client.ObjectKeyFromObject(tc.object), "8", writeErr)

			_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: tc.initialSyncName}})
			if !errors.Is(err, writeErr) {
				t.Fatalf("Reconcile(%q) error = %v, want PostgreSQL failure", tc.initialSyncName, err)
			}

			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("failed initial sync SQL expectations error = %v, want nil", err)
			}

			tc.expectUpsert(mock, client.ObjectKeyFromObject(tc.object), "8", nil)
			expectProjectedKeys(
				mock, tc.table,
				client.ObjectKeyFromObject(tc.object),
				types.NamespacedName{Namespace: "team-a", Name: "stale"},
			)
			expectDeleteKey(mock, tc.table, types.NamespacedName{Namespace: "team-a", Name: "stale"}, nil)
			if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: tc.initialSyncName}}); err != nil {
				t.Errorf("Reconcile(%q, retry) error = %v, want nil", tc.initialSyncName, err)
			}
		})
	}
}

func TestInitialSyncCleanupFailureCanRetryAfterPartialProgress(t *testing.T) {
	for _, tc := range projectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			queries, mock := newProjectionTestQueries(t)
			r := tc.newReconciler(newProjectionTestClient(t, tc.object), queries)
			deleteErr := errors.New("PostgreSQL delete unavailable")
			tc.expectUpsert(mock, client.ObjectKeyFromObject(tc.object), "8", nil)
			expectProjectedKeys(
				mock, tc.table,
				client.ObjectKeyFromObject(tc.object),
				types.NamespacedName{Namespace: "team-a", Name: "stale-a"},
				types.NamespacedName{Namespace: "team-a", Name: "stale-b"},
			)
			expectDeleteKey(mock, tc.table, types.NamespacedName{Namespace: "team-a", Name: "stale-a"}, nil)
			expectDeleteKey(mock, tc.table, types.NamespacedName{Namespace: "team-a", Name: "stale-b"}, deleteErr)

			_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: tc.initialSyncName}})
			if !errors.Is(err, deleteErr) {
				t.Fatalf("Reconcile(%q) error = %v, want cleanup failure", tc.initialSyncName, err)
			}

			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("partially completed initial sync SQL expectations error = %v, want nil", err)
			}

			tc.expectUpsert(mock, client.ObjectKeyFromObject(tc.object), "8", nil)
			expectProjectedKeys(
				mock, tc.table,
				client.ObjectKeyFromObject(tc.object),
				types.NamespacedName{Namespace: "team-a", Name: "stale-b"},
			)
			expectDeleteKey(mock, tc.table, types.NamespacedName{Namespace: "team-a", Name: "stale-b"}, nil)
			if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: tc.initialSyncName}}); err != nil {
				t.Errorf("Reconcile(%q, retry after partial cleanup) error = %v, want nil", tc.initialSyncName, err)
			}
		})
	}
}

func TestReconcileDoesNotReadSameNameFromOtherNamespace(t *testing.T) {
	for _, tc := range projectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			queries, mock := newProjectionTestQueries(t)
			other := tc.object.DeepCopyObject().(client.Object)
			other.SetNamespace("team-b")
			apiClient := newProjectionTestClient(t, other)
			r := tc.newReconciler(apiClient, queries)
			key := types.NamespacedName{Namespace: "team-a", Name: other.GetName()}
			expectDeleteKey(mock, tc.table, key, nil)

			if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key}); err != nil {
				t.Errorf("Reconcile(%s, only team-b exists) error = %v, want nil", key, err)
			}
		})
	}
}

func TestInitialSyncSeparatesSameNameKeys(t *testing.T) {
	for _, tc := range projectionTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			queries, mock := newProjectionTestQueries(t)
			other := tc.object.DeepCopyObject().(client.Object)
			other.SetNamespace("team-b")
			r := tc.newReconciler(newProjectionTestClient(t, other), queries)
			current := client.ObjectKeyFromObject(other)
			stale := types.NamespacedName{Namespace: "team-a", Name: other.GetName()}
			tc.expectUpsert(mock, current, "8", nil)
			expectProjectedKeys(mock, tc.table, stale, current)
			expectDeleteKey(mock, tc.table, stale, nil)

			request := ctrl.Request{NamespacedName: types.NamespacedName{Name: tc.initialSyncName}}
			if _, err := r.Reconcile(t.Context(), request); err != nil {
				t.Errorf("Reconcile(%s, stale=%s/current=%s) error = %v, want nil", tc.initialSyncName, stale, current, err)
			}
		})
	}
}

func projectionTestCases() []projectionTestCase {
	createdAt := time.Date(2026, 9, 26, 1, 2, 3, 0, time.UTC)
	metadata := metav1.ObjectMeta{
		Namespace:         "team-a",
		Name:              "current",
		ResourceVersion:   "8",
		Generation:        1,
		CreationTimestamp: metav1.NewTime(createdAt),
	}
	parents := []jsonb.RouteParent{{Name: "edge", SectionName: "http"}}

	return []projectionTestCase{
		{
			name: "ModelRoute", table: "modelroutes", initialSyncName: initialSyncName,
			object: &gatewayv1alpha1.ModelRoute{
				ObjectMeta: metadata,
				Spec: gatewayv1alpha1.ModelRouteSpec{
					DisplayName:    "模型路由",
					Authentication: &gatewayv1alpha1.ModelRouteAuthentication{Mode: gatewayv1alpha1.ClientAuthModeRequired, Grants: []gatewayv1alpha1.ModelRouteGrant{{ConsumerName: "client-a", Models: []string{"model"}}}},
					ParentRefs:     []gatewayv1alpha1.ParentReference{{Name: "edge", SectionName: "http"}},
					Rules: []gatewayv1alpha1.ModelRouteRule{{
						Matches: []gatewayv1alpha1.ModelRouteMatch{{
							Headers: []gatewayv1alpha1.HTTPHeaderMatch{{
								Name:  "x-ai-eg-model",
								Type:  gatewayv1alpha1.HeaderMatchExact,
								Value: "model",
							}},
						}},
						BackendRefs: []gatewayv1alpha1.AIBackendReference{{Name: "models", ModelNameOverride: "provider-model"}},
					}},
					RateLimit: &gatewayv1alpha1.RateLimitConfig{
						Rules: []gatewayv1alpha1.RateLimitRule{
							{Name: "rpm", Metric: gatewayv1alpha1.RateLimitMetricRequests, Window: gatewayv1alpha1.RateLimitWindowMinute, Limit: 120},
						},
					},
				},
			},
			newReconciler: func(c client.Client, q *dbgen.Queries) reconcile.Reconciler { return newModelRoute(c, q) },
			upsertArgs: func(key types.NamespacedName, version string) []any {
				return []any{
					key.Namespace, key.Name, "模型路由", parents,
					[]jsonb.ModelRouteRule{{
						Matches:     []jsonb.ModelRouteMatch{{Headers: []jsonb.ModelRouteHeaderMatch{{Name: "x-ai-eg-model", Type: "Exact", Value: "model"}}}},
						BackendRefs: []jsonb.ModelRouteBackendRef{{Name: "models", ModelNameOverride: "provider-model"}},
					}},
					&jsonb.ModelRouteAuthentication{Mode: "Required", Grants: []jsonb.ModelRouteGrant{{ConsumerName: "client-a", Models: []string{"model"}}}},
					&jsonb.RateLimit{
						FailureMode: "FailOpen",
						Rules:       []jsonb.RateLimitRule{{Name: "rpm", Metric: "Requests", Window: "Minute", Limit: 120}},
					},
					version, createdAt,
				}
			},
		},
		{
			name: "AIBackend", table: "aibackends", initialSyncName: initialSyncName,
			object: &gatewayv1alpha1.AIBackend{
				ObjectMeta: metadata,
				Spec: gatewayv1alpha1.AIBackendSpec{
					DisplayName: "模型服务",
					BackendRef:  gatewayv1alpha1.BackendReference{Name: "network"},
					Schema:      gatewayv1alpha1.APISchema{Name: gatewayv1alpha1.APISchemaOpenAI, Prefix: "/v1"},
				},
			},
			newReconciler: func(c client.Client, q *dbgen.Queries) reconcile.Reconciler { return newAIBackend(c, q) },
			upsertArgs: func(key types.NamespacedName, version string) []any {
				return []any{key.Namespace, key.Name, "模型服务", "network", "OpenAI", "/v1", (*jsonb.UpstreamSecurityPolicy)(nil), version, createdAt}
			},
		},
		{
			name: "MCPBackend", table: "mcpbackends", initialSyncName: initialSyncName,
			object: &gatewayv1alpha1.MCPBackend{
				ObjectMeta: metadata,
				Spec: gatewayv1alpha1.MCPBackendSpec{
					DisplayName: "MCP 服务",
					BackendRef:  gatewayv1alpha1.BackendReference{Name: "network"},
					Path:        ptr.To("/upstream/mcp/"),
					SecurityPolicy: &gatewayv1alpha1.UpstreamSecurityPolicy{
						Type:   gatewayv1alpha1.UpstreamSecurityPolicyTypeAPIKey,
						APIKey: &gatewayv1alpha1.UpstreamAPIKeyAuth{SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "mcp-key"}},
					},
				},
			},
			newReconciler: func(c client.Client, q *dbgen.Queries) reconcile.Reconciler { return newMCPBackend(c, q) },
			upsertArgs: func(key types.NamespacedName, version string) []any {
				return []any{
					key.Namespace, key.Name, "MCP 服务", "network", "/upstream/mcp/",
					&jsonb.UpstreamSecurityPolicy{Type: "APIKey", APIKey: &jsonb.UpstreamAPIKeyAuth{SecretName: "mcp-key"}},
					version, createdAt,
				}
			},
		},
		{
			name: "MCPRoute", table: "mcproutes", initialSyncName: initialSyncName,
			object: &gatewayv1alpha1.MCPRoute{
				ObjectMeta: metadata,
				Spec: gatewayv1alpha1.MCPRouteSpec{
					DisplayName: "工具路由",
					ParentRefs:  []gatewayv1alpha1.ParentReference{{Name: "edge", SectionName: "http"}},
					Path:        ptr.To("/tools/mcp/"),
					BackendRefs: []gatewayv1alpha1.MCPBackendReference{{Name: "mcp-docs", ToolPrefix: "mcp-docs"}},
					Authentication: &gatewayv1alpha1.MCPRouteAuthentication{
						Mode:   gatewayv1alpha1.ClientAuthModeRequired,
						Grants: []gatewayv1alpha1.MCPRouteGrant{{ConsumerName: "caller"}},
					},
					RateLimit: &gatewayv1alpha1.RateLimitConfig{
						FailureMode: gatewayv1alpha1.RateLimitFailureModeFailClosed,
						Rules: []gatewayv1alpha1.RateLimitRule{
							{Name: "rps", Metric: gatewayv1alpha1.RateLimitMetricRequests, Window: gatewayv1alpha1.RateLimitWindowSecond, Limit: 10},
						},
					},
				},
			},
			newReconciler: func(c client.Client, q *dbgen.Queries) reconcile.Reconciler { return newMCPRoute(c, q) },
			upsertArgs: func(key types.NamespacedName, version string) []any {
				return []any{
					key.Namespace, key.Name, "工具路由", parents, "/tools/mcp/",
					[]jsonb.MCPRouteBackendRef{{Name: "mcp-docs", ToolPrefix: "mcp-docs"}},
					&jsonb.MCPRouteAuthentication{Mode: "Required", Grants: []jsonb.MCPRouteGrant{{ConsumerName: "caller"}}},
					&jsonb.RateLimit{
						FailureMode: "FailClosed",
						Rules:       []jsonb.RateLimitRule{{Name: "rps", Metric: "Requests", Window: "Second", Limit: 10}},
					},
					version, createdAt,
				}
			},
		},
		{
			name: "Gateway", table: "gateways", initialSyncName: initialSyncName,
			object: &gatewayv1alpha1.Gateway{
				ObjectMeta: metadata,
				Spec: gatewayv1alpha1.GatewaySpec{
					DisplayName: "Edge",
					Listeners: []gatewayv1alpha1.Listener{
						{Name: "http", Protocol: gatewayv1alpha1.ProtocolHTTP, Port: 8080, Hostname: "example.com"},
					},
				},
			},
			newReconciler: func(c client.Client, q *dbgen.Queries) reconcile.Reconciler { return newGateway(c, q) },
			upsertArgs: func(key types.NamespacedName, version string) []any {
				return []any{
					key.Namespace, key.Name, "Edge",
					[]jsonb.GatewayListener{{Name: "http", Protocol: "HTTP", Port: 8080, Hostname: "example.com"}},
					version, createdAt,
				}
			},
		},
		{
			name: "HTTPRoute", table: "httproutes", initialSyncName: initialSyncName,
			object: &gatewayv1alpha1.HTTPRoute{
				ObjectMeta: metadata,
				Spec: gatewayv1alpha1.HTTPRouteSpec{
					DisplayName: "订单路由",
					RateLimit: &gatewayv1alpha1.RateLimitConfig{
						Rules: []gatewayv1alpha1.RateLimitRule{
							{Name: "minute", Metric: gatewayv1alpha1.RateLimitMetricRequests, Window: gatewayv1alpha1.RateLimitWindowMinute, Limit: 600},
							{Name: "second", Metric: gatewayv1alpha1.RateLimitMetricRequests, Window: gatewayv1alpha1.RateLimitWindowSecond, Limit: 20},
						},
					},
					ParentRefs: []gatewayv1alpha1.ParentReference{{Name: "edge", SectionName: "http"}},
					Rules: []gatewayv1alpha1.HTTPRouteRule{{
						Matches: []gatewayv1alpha1.HTTPRouteMatch{{
							Path: &gatewayv1alpha1.PathMatch{Type: gatewayv1alpha1.PathMatchPrefix, Value: "/api"},
						}},
						BackendRefs: []gatewayv1alpha1.BackendReference{{Name: "backend"}},
					}},
				},
			},
			newReconciler: func(c client.Client, q *dbgen.Queries) reconcile.Reconciler { return newHTTPRoute(c, q) },
			upsertArgs: func(key types.NamespacedName, version string) []any {
				return []any{
					key.Namespace, key.Name, "订单路由", parents,
					[]jsonb.HTTPRouteRule{{
						Matches:     []jsonb.HTTPRouteMatch{{PathType: "PathPrefix", PathValue: "/api"}},
						BackendRefs: []jsonb.HTTPRouteBackendRef{{Name: "backend"}},
					}},
					&jsonb.RateLimit{
						FailureMode: "FailOpen",
						Rules: []jsonb.RateLimitRule{
							{Name: "minute", Metric: "Requests", Window: "Minute", Limit: 600},
							{Name: "second", Metric: "Requests", Window: "Second", Limit: 20},
						},
					},
					version, createdAt,
				}
			},
		},
		{
			name: "Backend", table: "backends", initialSyncName: initialSyncName,
			object: &gatewayv1alpha1.Backend{
				ObjectMeta: metadata,
				Spec: gatewayv1alpha1.BackendSpec{
					DisplayName: "订单后端",
					Endpoints: []gatewayv1alpha1.Endpoint{
						{Address: "127.0.0.1", Port: 9090, Weight: 3},
					},
					// 使用非空 TLS，避免转换遗漏该字段时仍以 NULL 通过断言。
					TLS: &gatewayv1alpha1.BackendTLSSettings{
						SNI:                     "service.example.com",
						WellKnownCACertificates: "System",
					},
				},
			},
			newReconciler: func(c client.Client, q *dbgen.Queries) reconcile.Reconciler { return newBackend(c, q) },
			upsertArgs: func(key types.NamespacedName, version string) []any {
				return []any{
					key.Namespace, key.Name, "订单后端",
					[]jsonb.BackendEndpoint{{Address: "127.0.0.1", Port: 9090, Weight: 3}},
					&jsonb.BackendTLSSettings{SNI: "service.example.com", WellKnownCACertificates: "System"},
					version, createdAt,
				}
			},
		},
	}
}

func (tc projectionTestCase) expectUpsert(mock pgxmock.PgxPoolIface, key types.NamespacedName, version string, failure error) {
	write := mock.ExpectExec("INSERT INTO " + tc.table).WithArgs(tc.upsertArgs(key, version)...)
	if failure != nil {
		write.WillReturnError(failure)

		return
	}

	write.WillReturnResult(pgxmock.NewResult("INSERT", 1))
}

func newProjectionTestQueries(t *testing.T) (*dbgen.Queries, pgxmock.PgxPoolIface) {
	t.Helper()

	mock, err := pgxmock.NewPool()
	if err != nil {
		t.Fatalf("pgxmock.NewPool() error = %v, want nil", err)
	}

	t.Cleanup(func() {
		mock.Close()
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("projection SQL expectations error = %v, want nil", err)
		}
	})

	return dbgen.New(mock), mock
}

func newProjectionTestClient(t *testing.T, objects ...client.Object) client.WithWatch {
	t.Helper()

	scheme := runtime.NewScheme()
	if err := gatewayv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() error = %v, want nil", err)
	}

	return fake.NewClientBuilder().WithScheme(scheme).
		WithStatusSubresource(&gatewayv1alpha1.Gateway{}, &gatewayv1alpha1.HTTPRoute{}, &gatewayv1alpha1.Backend{}, &gatewayv1alpha1.AIBackend{}, &gatewayv1alpha1.MCPBackend{}, &gatewayv1alpha1.ModelRoute{}, &gatewayv1alpha1.MCPRoute{}).
		WithObjects(objects...).Build()
}

func projectionRequest(name string) ctrl.Request {
	return ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "team-a", Name: name}}
}

func expectDeleteKey(mock pgxmock.PgxPoolIface, table string, key types.NamespacedName, failure error) {
	exec := mock.ExpectExec("DELETE FROM "+table).WithArgs(key.Namespace, key.Name)
	if failure != nil {
		exec.WillReturnError(failure)

		return
	}

	exec.WillReturnResult(pgxmock.NewResult("DELETE", 1))
}

func expectProjectedKeys(mock pgxmock.PgxPoolIface, table string, keys ...types.NamespacedName) {
	rows := pgxmock.NewRows([]string{"namespace", "name"})
	for _, key := range keys {
		rows.AddRow(key.Namespace, key.Name)
	}

	mock.ExpectQuery("SELECT namespace, name FROM " + table).WillReturnRows(rows)
}
