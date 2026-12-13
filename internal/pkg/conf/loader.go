// Package conf 定义组件共享的启动配置与 YAML/Proto 加载工具。
package conf

import (
	"fmt"
	"os"

	"buf.build/go/protovalidate"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"sigs.k8s.io/yaml"
)

// LoadYAMLProto 严格读取、解码并校验 YAML 启动配置。
func LoadYAMLProto(path string, dst proto.Message) error {
	if err := DecodeYAMLProto(path, dst); err != nil {
		return err
	}

	if err := protovalidate.Validate(dst); err != nil {
		return fmt.Errorf("validate config file %q: %w", path, err)
	}

	return nil
}

// DecodeYAMLProto 严格读取和解码 YAML，调用方负责校验所用字段。
func DecodeYAMLProto(path string, dst proto.Message) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config file %q: %w", path, err)
	}

	jsonData, err := yaml.YAMLToJSONStrict(data)
	if err != nil {
		return fmt.Errorf("decode YAML config %q: %w", path, err)
	}

	if err := protojson.Unmarshal(jsonData, dst); err != nil {
		return fmt.Errorf("unmarshal config %q: %w", path, err)
	}

	return nil
}
