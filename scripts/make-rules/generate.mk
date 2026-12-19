BUF_VERSION := v1.73.0
BUF = $(GO) run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION)
GENERATE_TARGETS += generate-proto
LINT_TARGETS += proto-lint

.PHONY: generate-proto proto-lint

generate-proto: ## 重新生成内部 gRPC 与配置 protobuf Go 代码
	rm -rf internal/pkg/rpc/gen
	$(BUF) generate

proto-lint: ## 使用固定版本的 Buf 检查 protobuf 契约
	$(BUF) lint
