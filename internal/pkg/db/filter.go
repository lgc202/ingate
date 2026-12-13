package db

import (
	"encoding/json"
	"fmt"
	"strings"
)

// PageBounds 将 1-based 页码转换为 SQL LIMIT / OFFSET。
func PageBounds(size, number int32) (limit, offset int64) {
	if number < 1 {
		number = 1
	}

	return int64(size), int64(number-1) * int64(size)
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

// GatewayFilter 构造匹配 parents JSONB 数组中指定网关名的 @> 查询条件；空字符串返回 nil。
func GatewayFilter(gatewayName string) ([]byte, error) {
	if gatewayName == "" {
		return nil, nil
	}

	raw, err := json.Marshal([]struct {
		Name string `json:"name"`
	}{{Name: gatewayName}})
	if err != nil {
		return nil, fmt.Errorf("marshal gateway filter: %w", err)
	}

	return raw, nil
}

// RuleBackendFilter 构造匹配 rules[].backendRefs[] 中指定后端名的 @> 查询条件；空字符串返回 nil。
func RuleBackendFilter(backendName string) ([]byte, error) {
	if backendName == "" {
		return nil, nil
	}

	raw, err := json.Marshal([]struct {
		BackendRefs []struct {
			Name string `json:"name"`
		} `json:"backendRefs"`
	}{{
		BackendRefs: []struct {
			Name string `json:"name"`
		}{{Name: backendName}},
	}})
	if err != nil {
		return nil, fmt.Errorf("marshal rule backend filter: %w", err)
	}

	return raw, nil
}

// BackendRefFilter 构造匹配 backend_refs[] 中指定后端名的 @> 查询条件；空字符串返回 nil。
func BackendRefFilter(backendName string) ([]byte, error) {
	if backendName == "" {
		return nil, nil
	}

	raw, err := json.Marshal([]struct {
		Name string `json:"name"`
	}{{Name: backendName}})
	if err != nil {
		return nil, fmt.Errorf("marshal backend ref filter: %w", err)
	}

	return raw, nil
}
