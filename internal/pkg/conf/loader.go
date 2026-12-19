// Package conf 提供组件启动配置文件的严格 YAML 读取与解码工具。
package conf

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/goccy/go-yaml"
)

// LoadYAMLFile 读取并严格解码单个 YAML 配置文件，拒绝重复键、未知字段和尾部多余内容。
func LoadYAMLFile(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config file %q: %w", path, err)
	}

	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}

	jsonData, err := yaml.YAMLToJSON(data)
	if err != nil {
		return fmt.Errorf("decode YAML config %q: %w", path, err)
	}

	decoder := json.NewDecoder(bytes.NewReader(jsonData))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return fmt.Errorf("unmarshal config %q: %w", path, err)
	}

	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("unmarshal config %q: trailing document content is not allowed", path)
	}

	return nil
}
