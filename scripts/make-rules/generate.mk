BUF_VERSION := v1.73.0
BUF = $(GO) run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION)
SQLC_VERSION := v1.31.1
SQLC = $(GO) run github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
GENERATE_TARGETS += generate-proto generate-sqlc generate-kubernetes
LINT_TARGETS += proto-lint

.PHONY: generate-proto generate-sqlc generate-kubernetes proto-lint

generate-proto: ## 重新生成内部 gRPC 与配置 protobuf Go 代码
	rm -rf internal/pkg/rpc/gen
	$(BUF) generate

generate-sqlc: ## 重新生成 PostgreSQL sqlc 访问代码
	rm -rf internal/pkg/db/postgres/gen
	$(SQLC) generate

generate-kubernetes: ## 按现有脚本重新生成 Kubernetes API 与客户端代码
	bash scripts/generate-api.sh

proto-lint: ## 使用固定版本的 Buf 检查 protobuf 契约
	$(BUF) lint
