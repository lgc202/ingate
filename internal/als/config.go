package als

import (
	"errors"
	"path/filepath"

	"github.com/lgc202/ingate/internal/als/conf"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

func loadConfig(path string) (*conf.Bootstrap, error) {
	config := new(conf.Bootstrap)
	if err := pkgconf.LoadYAMLProto(path, config); err != nil {
		return nil, err
	}

	socket := config.GetServer().GetSocket()
	if !filepath.IsAbs(socket) {
		return nil, errors.New("ALS socket must be an absolute path")
	}

	if !filepath.IsAbs(config.GetQueuePath()) {
		return nil, errors.New("ALS queue path must be an absolute path")
	}

	if filepath.Clean(socket) == filepath.Clean(config.GetQueuePath()) {
		return nil, errors.New("ALS socket and queue paths must differ")
	}

	return config, nil
}
