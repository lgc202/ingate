package sinkworker

import (
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	"github.com/lgc202/ingate/internal/sinkworker/conf"
)

func loadConfig(path string) (*conf.Bootstrap, error) {
	config := new(conf.Bootstrap)
	if err := pkgconf.LoadYAMLProto(path, config); err != nil {
		return nil, err
	}

	return config, nil
}
