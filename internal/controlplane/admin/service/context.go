// Package service 实现控制面 Admin API 的业务用例、有状态校验与 Dry-Run 预演编排。
package service

import "context"

type (
	sessionContextKey   struct{}
	namespaceContextKey struct{}
)

// WithSession 将已验证的会话身份写入请求 Context。
func WithSession(ctx context.Context, session AuthenticatedSession) context.Context {
	return context.WithValue(ctx, sessionContextKey{}, session)
}

// SessionFromContext 从请求 Context 读取已验证的会话身份。
func SessionFromContext(ctx context.Context) (AuthenticatedSession, bool) {
	session, ok := ctx.Value(sessionContextKey{}).(AuthenticatedSession)

	return session, ok
}

// WithNamespace 将已校验的命名空间名称写入请求 Context。
func WithNamespace(ctx context.Context, namespace string) context.Context {
	return context.WithValue(ctx, namespaceContextKey{}, namespace)
}

// NamespaceFromContext 从请求 Context 读取命名空间名称。
func NamespaceFromContext(ctx context.Context) string {
	ns, _ := ctx.Value(namespaceContextKey{}).(string)

	return ns
}
