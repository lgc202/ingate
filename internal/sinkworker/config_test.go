package sinkworker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExampleRedisConfig(t *testing.T) {
	config, err := loadConfig("../../configs/sink-worker.yaml")
	if err != nil {
		t.Fatal(err)
	}

	redis := config.GetRedis()
	if len(redis.GetAddrs()) != 1 || redis.GetAddrs()[0] != "127.0.0.1:6379" ||
		redis.GetIsClusterMode() || redis.GetPingTimeout().AsDuration() != 3*time.Second {
		t.Fatal("sink worker example must use a single Redis address and a 3s startup probe")
	}
}

func TestLoadConfigRejectsLegacyRedisKeysAndMissingProbe(t *testing.T) {
	example, err := os.ReadFile("../../configs/sink-worker.yaml")
	if err != nil {
		t.Fatal(err)
	}

	for _, change := range []struct {
		old string
		new string
	}{
		{old: "  addrs:", new: "  addresses:"},
		{old: "  is_cluster_mode:", new: "  cluster_mode:"},
		{old: "  ping_timeout: 3s\n"},
	} {
		t.Run(change.old, func(t *testing.T) {
			input := strings.Replace(string(example), change.old, change.new, 1)
			path := filepath.Join(t.TempDir(), "sink-worker.yaml")
			if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
				t.Fatal(err)
			}

			if _, err := loadConfig(path); err == nil {
				t.Error("loadConfig accepted invalid Redis startup configuration")
			}
		})
	}
}

func TestLoadConfigDedupWindow(t *testing.T) {
	example, err := os.ReadFile("../../configs/sink-worker.yaml")
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		ttl  string
		want time.Duration
	}{
		{ttl: "900s", want: 15 * time.Minute},
		{ttl: "60s", want: time.Minute},
		{ttl: "59s"},
	} {
		t.Run(test.ttl, func(t *testing.T) {
			input := strings.Replace(string(example), "dedup_ttl: 900s", "dedup_ttl: "+test.ttl, 1)
			path := filepath.Join(t.TempDir(), "sink-worker.yaml")
			if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
				t.Fatal(err)
			}

			config, err := loadConfig(path)
			if test.want == 0 {
				if err == nil || !strings.Contains(err.Error(), "dedup_ttl") {
					t.Errorf("loadConfig returned %v, want dedup_ttl validation error", err)
				}

				return
			}

			if err != nil || config.GetDedupTtl().AsDuration() != test.want {
				t.Errorf("loadConfig returned TTL %v, error %v, want %v", config.GetDedupTtl().AsDuration(), err, test.want)
			}
		})
	}
}
