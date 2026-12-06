package sinkworker

import (
	"errors"
	"fmt"
	"os"
	"time"

	"buf.build/go/protovalidate"
	"google.golang.org/protobuf/encoding/protojson"
	"sigs.k8s.io/yaml"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
	"github.com/lgc202/ingate/internal/sinkworker/conf"
)

func loadConfig(path string) (*conf.Bootstrap, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read sink worker config: %w", err)
	}

	json, err := yaml.YAMLToJSONStrict(data)
	if err != nil {
		return nil, fmt.Errorf("decode sink worker config: %w", err)
	}

	config := new(conf.Bootstrap)
	if err := protojson.Unmarshal(json, config); err != nil {
		return nil, errors.New("invalid sink worker config fields")
	}

	if err := protovalidate.Validate(config); err != nil {
		return nil, fmt.Errorf("validate sink worker config: %w", err)
	}

	minimumTTL := accesslog.DetailRetentionDays*24*time.Hour + maxClockSkew
	if config.GetDedupTtl().AsDuration() < minimumTTL {
		return nil, fmt.Errorf("dedup_ttl must cover the replay window of %s", minimumTTL)
	}

	return config, nil
}

func redisConfig(config *conf.Redis) redisclient.Config {
	return redisclient.Config{
		Addrs:            config.GetAddresses(),
		Username:         config.GetUsername(),
		Password:         config.GetPassword(),
		MasterName:       config.GetMasterName(),
		IsClusterMode:    config.GetClusterMode(),
		TLS:              config.GetTls(),
		TLSServerName:    config.GetTlsServerName(),
		SentinelUsername: config.GetSentinelUsername(),
		SentinelPassword: config.GetSentinelPassword(),
		DialTimeout:      3 * time.Second,
		ReadTimeout:      3 * time.Second,
		WriteTimeout:     3 * time.Second,
	}
}
