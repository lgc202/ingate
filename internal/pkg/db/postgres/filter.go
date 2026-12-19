package postgres

import (
	"encoding/json"
	"fmt"
	"strings"
)

// PageBounds 将 1-based 页码与页大小转换为 SQL LIMIT / OFFSET。
func PageBounds(page, pageSize int) (limit, offset int) {
	if page < 1 {
		page = 1
	}

	if pageSize <= 0 {
		pageSize = 20
	}

	if pageSize > 200 {
		pageSize = 200
	}

	return pageSize, (page - 1) * pageSize
}

// LikePattern 构造配合 ESCAPE '!' 使用的字面包含匹配模式；空字符串返回 nil。
func LikePattern(keyword string) *string {
	if keyword == "" {
		return nil
	}

	escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(keyword)
	pattern := "%" + escaped + "%"

	return &pattern
}

// GatewayRefFilter 构造匹配 gatewayRefs JSONB 数组中指定网关名的 @> 条件；空字符串返回 nil。
func GatewayRefFilter(gatewayName string) ([]byte, error) {
	if gatewayName == "" {
		return nil, nil
	}

	raw, err := json.Marshal([]struct {
		Gateway string `json:"gateway"`
	}{{Gateway: gatewayName}})
	if err != nil {
		return nil, fmt.Errorf("marshal gateway ref filter: %w", err)
	}

	return raw, nil
}

// RuleTargetBackendFilter 构造匹配 rules[].targets[] 中指定后端名的 @> 条件；空字符串返回 nil。
func RuleTargetBackendFilter(backendName string) ([]byte, error) {
	if backendName == "" {
		return nil, nil
	}

	raw, err := json.Marshal([]struct {
		Targets []struct {
			Backend string `json:"backend"`
		} `json:"targets"`
	}{{
		Targets: []struct {
			Backend string `json:"backend"`
		}{{Backend: backendName}},
	}})
	if err != nil {
		return nil, fmt.Errorf("marshal rule target backend filter: %w", err)
	}

	return raw, nil
}

// TargetBackendFilter 构造匹配 targets[] 中指定后端名的 @> 条件；空字符串返回 nil。
func TargetBackendFilter(backendName string) ([]byte, error) {
	if backendName == "" {
		return nil, nil
	}

	raw, err := json.Marshal([]struct {
		Backend string `json:"backend"`
	}{{Backend: backendName}})
	if err != nil {
		return nil, fmt.Errorf("marshal target backend filter: %w", err)
	}

	return raw, nil
}
