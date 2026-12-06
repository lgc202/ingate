package als

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"buf.build/go/protovalidate"
	"google.golang.org/protobuf/encoding/protojson"
	"sigs.k8s.io/yaml"

	"github.com/lgc202/ingate/internal/als/conf"
)

func loadConfig(path string) (*conf.Bootstrap, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ALS config: %w", err)
	}

	json, err := yaml.YAMLToJSONStrict(data)
	if err != nil {
		return nil, fmt.Errorf("decode ALS config: %w", err)
	}

	config := new(conf.Bootstrap)
	if err := protojson.Unmarshal(json, config); err != nil {
		// 解码错误可能携带 Kafka 凭据。
		return nil, errors.New("invalid ALS config fields")
	}

	if err := protovalidate.Validate(config); err != nil {
		return nil, fmt.Errorf("validate ALS config: %w", err)
	}

	if !filepath.IsAbs(config.GetSocket()) || strings.ContainsRune(config.GetSocket(), 0) {
		return nil, errors.New("ALS socket must be an absolute path without NUL")
	}

	if !filepath.IsAbs(config.GetQueuePath()) || strings.ContainsRune(config.GetQueuePath(), 0) {
		return nil, errors.New("ALS queue path must be an absolute path without NUL")
	}

	if filepath.Clean(config.GetSocket()) == filepath.Clean(config.GetQueuePath()) {
		return nil, errors.New("ALS socket and queue paths must differ")
	}

	return config, nil
}
