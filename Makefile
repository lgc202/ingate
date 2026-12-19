.DEFAULT_GOAL := help

include scripts/make-rules/common.mk
include scripts/make-rules/tools.mk
include scripts/make-rules/version.mk
include scripts/make-rules/golang.mk
include scripts/make-rules/generate.mk

.PHONY: generate lint verify web-verify

generate: $(GENERATE_TARGETS) ## 重新生成内部 protobuf Go 代码

lint: go-lint $(LINT_TARGETS) ## 执行 Go 与 protobuf 静态检查

verify: fmt-check vet lint test build ## 检查格式、静态分析、普通测试与构建，不更新源码

web-verify: ## 检查控制台格式、测试与构建（含类型检查）
	cd web/console && npm run format:check && npm test && npm run build
