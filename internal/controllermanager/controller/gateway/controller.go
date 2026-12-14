// Package gateway 按资源作用域解析引用，编译共享 HTTP 与 AI 数据面配置。
//
// 协调与编译流程：
//
//	Informer 事件 (source.go)
//	  ├─ Backend 仅端点变更   ──► PublishBackend (增量更新 Envoy CDS/EDS)
//	  ├─ Consumer/Key 变更    ──► PublishConsumerKeys (增量更新 AI Proxy 密钥)
//	  └─ 拓扑资源/Secret 变更 ──► compilePublication (publication.go)
//	                                ├─ resolve HTTP (gateway.go / httproute.go) ──► dataplane.Config
//	                                └─ resolve AI   (ai_compile.go / modelroute.go / mcproute.go)
//	                                     └─ aiResources (ai_resources.go) ──► PublishTopology ──► 状态回写
package gateway

import (
	"context"
	"errors"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const (
	// sharedRequestName 是所有资源事件共用的队列键，不对应真实 API 对象。
	sharedRequestName = "shared-data-plane"
	// controllerName 标识本控制器拥有的父引用状态。
	controllerName      = "gateway.ingate.io/gateway-controller"
	consumerRequestName = "consumer-keys"
)

// Publisher 分别替换 HTTP 与 AI 期望配置，在适配器内维护两类发现缓存。
// 构建失败保留该路最近有效的结果；通知失败可能已更新缓存，必须重试而非假定回滚。
// 成功不代表 Envoy 或 AI Proxy 已接收或 ACK。
type Publisher interface {
	PublishTopology(context.Context, dataplane.Config, *aidataplane.Config, map[string]dataplane.AIResource) (error, error)
	PublishBackend(context.Context, dataplane.Backend) error
	PublishConsumerKeys(context.Context, map[string]dataplane.AIResource) error
	SupportsHTTPS() bool
}

// Reconciler 协调网关领域资源与 Secret，分别发布共享 HTTP 与 AI 配置并回写资源状态。
type Reconciler struct {
	client    client.Client
	publisher Publisher
	sources   *compilationSource
}

// New 创建 Reconciler；Controller 的运行生命周期由 Manager 管理。
// SetupWithManager 注册事件来源，框架在初始同步完成后才调用 Reconcile。
func New(
	apiClient client.Client,
	publisher Publisher,
) *Reconciler {
	return &Reconciler{
		client:    apiClient,
		publisher: publisher,
	}
}

// SetupWithManager 注册拓扑与调用方密钥的独立队列键。
// 所有源完成初始同步后才启动 Worker；空资源集合也主动协调一次。
func (r *Reconciler) SetupWithManager(manager ctrl.Manager) error {
	r.sources = newCompilationSource(manager.GetCache())

	return ctrl.NewControllerManagedBy(manager).
		Named("gateway").
		WatchesRawSource(r.sources).
		WatchesRawSource(source.Func(enqueueInitialReconcile)).
		WithOptions(controller.Options{MaxConcurrentReconciles: 1}).
		Complete(r)
}

// Reconcile 按事件影响范围发布配置，并为最近的证书边界安排一次重查。
func (r *Reconciler) Reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
	switch {
	case request.Namespace != "":
		backend := r.sources.backend(request.NamespacedName)
		if backend == nil || backend.deleting {
			return ctrl.Result{}, nil
		}

		return ctrl.Result{}, r.publisher.PublishBackend(ctx, backend.httpBackend())
	case request.Name == consumerRequestName:
		keys := r.sources.activeConsumerKeys()
		limits := r.sources.activeConsumerRateLimits()
		resources := make(map[string]dataplane.AIResource, len(keys)+len(limits))
		for _, key := range keys {
			resources["consumer-key/"+key.ResourceName()] = aiResourceSource{consumerKey: key}
		}

		for _, limit := range limits {
			resources["consumer-rate-limit/"+limit.ResourceName()] = aiResourceSource{consumerRateLimit: limit}
		}

		return ctrl.Result{}, r.publisher.PublishConsumerKeys(ctx, resources)
	}

	snapshot := compilePublication(r.sources.snapshot(), time.Now(), r.publisher.SupportsHTTPS())
	resources, compileErr := snapshot.aiResources()
	var ai *aidataplane.Config
	if compileErr == nil {
		ai = &snapshot.ai
	}

	httpErr, aiErr := r.publisher.PublishTopology(ctx, snapshot.httpConfig(), ai, resources)
	if httpErr == nil {
		httpErr = r.updateHTTPStatuses(ctx, snapshot)
	}

	if compileErr != nil {
		aiErr = fmt.Errorf("compile AI Proxy data plane resources: %w", compileErr)
	}

	statusErr := r.reconcileBackendStatuses(ctx, snapshot)
	if aiErr == nil {
		statusErr = errors.Join(statusErr, r.updateMCPRouteStatuses(ctx, snapshot.mcpRoutes, snapshot.mcpStatuses, snapshot.mcpConflicts))
	}

	if err := errors.Join(httpErr, aiErr, statusErr); err != nil {
		return ctrl.Result{}, err
	}

	var result ctrl.Result
	if !snapshot.nextCertificateCheck.IsZero() {
		result.RequeueAfter = max(time.Nanosecond, time.Until(snapshot.nextCertificateCheck))
	}

	return result, nil
}

func (r *Reconciler) updateHTTPStatuses(ctx context.Context, snapshot publication) error {
	gatewayErr := r.updateGatewayStatuses(
		ctx, snapshot.gateways, snapshot.http.gatewayConflicts, snapshot.certificates, r.publisher.SupportsHTTPS(),
	)
	routeErr := r.updateHTTPRouteStatuses(ctx, snapshot.statuses)

	return errors.Join(gatewayErr, routeErr)
}

// enqueueInitialReconcile 保证空资源集合或 Controller 重启后也会发布一次。
func enqueueInitialReconcile(
	_ context.Context,
	queue workqueue.TypedRateLimitingInterface[reconcile.Request],
) error {
	queue.Add(sharedRequest())
	queue.Add(consumerKeysRequest())

	return nil
}

func sharedRequest() reconcile.Request {
	return reconcile.Request{NamespacedName: types.NamespacedName{Name: sharedRequestName}}
}

func consumerKeysRequest() reconcile.Request {
	return reconcile.Request{NamespacedName: types.NamespacedName{Name: consumerRequestName}}
}

func acceptedCondition(generation int64) metav1.Condition {
	return metav1.Condition{
		Type:               gatewayv1alpha1.ConditionAccepted,
		Status:             metav1.ConditionTrue,
		ObservedGeneration: generation,
		Reason:             "Accepted",
		Message:            "accepted into the shared data plane configuration",
	}
}
