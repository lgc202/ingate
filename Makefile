.DEFAULT_GOAL := help

include scripts/make-rules/common.mk
include scripts/make-rules/tools.mk
include scripts/make-rules/version.mk
include scripts/make-rules/golang.mk
include scripts/make-rules/generate.mk
include scripts/make-rules/dev.mk

.PHONY: generate lint verify web-verify dev-script-test

generate: $(GENERATE_TARGETS) ## 重新生成 protobuf、sqlc 与 Kubernetes API 代码

lint: go-lint $(LINT_TARGETS) ## 执行 Go 与 protobuf 静态检查

verify: fmt-check vet lint test build ## 检查格式、静态分析、普通测试与构建，不更新源码

web-verify: ## 检查控制台格式、测试与构建（含类型检查）
	cd web/console && npm run format:check && npm test && npm run build

dev-script-test: ## 检查开发证书初始化和托管进程启停
	bash scripts/dev/discovery_test.sh
	bash scripts/dev/processes_test.sh
