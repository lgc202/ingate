package projection

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	"github.com/lgc202/ingate/internal/adminapi/repository/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const mcpBackendInitialSyncName = "_mcpbackend-initial-sync"

// MCPBackendReconciler 将 MCPBackend 同步到 MySQL 查询模型。
type MCPBackendReconciler struct {
	client client.Client
	store  *mysql.Store
}

// NewMCPBackend 创建 MCPBackend 查询模型 Reconciler。
func NewMCPBackend(apiClient client.Client, store *mysql.Store) *MCPBackendReconciler {
	return &MCPBackendReconciler{client: apiClient, store: store}
}

// SetupWithManager 注册逐 MCPBackend 协调和启动全量对账。
func (r *MCPBackendReconciler) SetupWithManager(manager ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(manager).
		Named("mcpbackend-projection").
		For(&gatewayv1alpha1.MCPBackend{}).
		WatchesRawSource(source.Func(enqueueMCPBackendInitialSync)).
		WithOptions(controller.Options{MaxConcurrentReconciles: 1}).
		Complete(r)
}

// Reconcile 按命名空间和名称同步一个 MCPBackend，或执行启动全量对账。
func (r *MCPBackendReconciler) Reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
	if request.Namespace == "" && request.Name == mcpBackendInitialSyncName {
		return ctrl.Result{}, r.syncAll(ctx)
	}

	return ctrl.Result{}, r.syncMCPBackend(ctx, request.NamespacedName)
}

func (r *MCPBackendReconciler) syncMCPBackend(ctx context.Context, key types.NamespacedName) error {
	var backend gatewayv1alpha1.MCPBackend
	if err := r.client.Get(ctx, key, &backend); err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get MCPBackend %q: %w", key.String(), err)
		}

		if err := r.store.DeleteMCPBackend(ctx, key.Namespace, key.Name); err != nil {
			return fmt.Errorf("delete MCPBackend %q from MySQL: %w", key.String(), err)
		}

		return nil
	}

	if err := r.store.UpsertMCPBackend(ctx, mcpBackendToMySQL(&backend)); err != nil {
		return fmt.Errorf("sync MCPBackend %q to MySQL: %w", key.String(), err)
	}

	return nil
}

func (r *MCPBackendReconciler) syncAll(ctx context.Context) error {
	var backends gatewayv1alpha1.MCPBackendList
	if err := r.client.List(ctx, &backends); err != nil {
		return fmt.Errorf("list MCPBackends for initial sync: %w", err)
	}

	current := make(map[types.NamespacedName]struct{}, len(backends.Items))
	for i := range backends.Items {
		backend := &backends.Items[i]
		if err := r.store.UpsertMCPBackend(ctx, mcpBackendToMySQL(backend)); err != nil {
			return fmt.Errorf("sync MCPBackend %q to MySQL: %w", client.ObjectKeyFromObject(backend).String(), err)
		}

		current[client.ObjectKeyFromObject(backend)] = struct{}{}
	}

	storedKeys, err := r.store.ListMCPBackendKeys(ctx)
	if err != nil {
		return err
	}

	for _, key := range storedKeys {
		if _, exists := current[key]; exists {
			continue
		}

		if err := r.store.DeleteMCPBackend(ctx, key.Namespace, key.Name); err != nil {
			return fmt.Errorf("delete stale MCPBackend %q from MySQL: %w", key.String(), err)
		}
	}

	return nil
}

func mcpBackendToMySQL(backend *gatewayv1alpha1.MCPBackend) mysql.MCPBackend {
	return mysql.MCPBackend{
		Namespace:      backend.Namespace,
		Name:           backend.Name,
		DisplayName:    backend.Spec.DisplayName,
		BackendName:    backend.Spec.BackendRef.Name,
		Path:           ptr.Deref(backend.Spec.Path, "/mcp"),
		SecurityPolicy: upstreamSecurityPolicyToMySQL(backend.Spec.SecurityPolicy),
		Version:        backend.ResourceVersion,
		CreatedAt:      backend.CreationTimestamp.UTC(),
	}
}

func enqueueMCPBackendInitialSync(
	_ context.Context,
	queue workqueue.TypedRateLimitingInterface[reconcile.Request],
) error {
	queue.Add(reconcile.Request{NamespacedName: types.NamespacedName{Name: mcpBackendInitialSyncName}})
	return nil
}
