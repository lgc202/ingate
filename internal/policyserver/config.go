package policyserver

import (
	"errors"
	"path/filepath"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	"github.com/lgc202/ingate/internal/policyserver/conf"
)

func loadConfig(path string) (*conf.Bootstrap, error) {
	config := new(conf.Bootstrap)
	if err := pkgconf.LoadYAMLProto(path, config); err != nil {
		return nil, err
	}

	socket := config.GetServer().GetSocket()
	if !filepath.IsAbs(socket) {
		return nil, errors.New("policy socket must be an absolute path")
	}

	return config, nil
}
