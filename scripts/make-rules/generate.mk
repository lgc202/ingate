BUF_VERSION := v1.73.0
BUF = $(GO) run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION)
SQLC_VERSION := v1.31.1
SQLC = $(GO) run github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
GENERATE_TARGETS += generate-proto generate-sqlc generate-kubernetes
LINT_TARGETS += proto-lint

.PHONY: generate-proto generate-sqlc generate-kubernetes generate-console-proto proto-lint

generate-proto: generate-console-proto ## 重新生成 protobuf Go 和控制台类型
	$(BUF) generate

generate-sqlc: ## 重新生成 PostgreSQL sqlc 访问代码
	rm -rf internal/pkg/db/postgres/gen
	$(SQLC) generate

generate-console-proto: ## 重新生成控制台 ProtoJSON 类型
	$(BUF) generate --template buf.gen.console.yaml
	cd web/console && ./node_modules/.bin/prettier --write src/api/generated

generate-kubernetes: ## 按现有脚本重新生成 Kubernetes API 与客户端代码
	bash scripts/generate-api.sh

proto-lint: ## 使用固定版本的 Buf 检查 protobuf 契约
	$(BUF) lint
