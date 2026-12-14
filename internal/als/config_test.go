package als

import "testing"

func TestExampleConfigs(t *testing.T) {
	for _, path := range []string{"../../configs/als.yaml", "../../deploy/dev/als.yaml"} {
		t.Run(path, func(t *testing.T) {
			config, err := loadConfig(path)
			if err != nil {
				t.Fatalf("loadConfig(%s) error = %v, want nil", path, err)
			}

			if config.GetServer().GetSocket() != "/run/ingate/als.sock" {
				t.Errorf("loadConfig(%s) socket = %q, want /run/ingate/als.sock", path, config.GetServer().GetSocket())
			}
		})
	}
}
