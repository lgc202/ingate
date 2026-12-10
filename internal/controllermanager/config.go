package controllermanager

import (
	"github.com/lgc202/ingate/internal/controllermanager/conf"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane/xds"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

func loadConfig(path string) (*conf.Bootstrap, error) {
	config := new(conf.Bootstrap)
	if err := pkgconf.LoadYAMLProto(path, config); err != nil {
		return nil, err
	}

	return config, nil
}

func discoverySecurity(config *conf.DiscoverySecurity) (*xds.Security, error) {
	if config == nil {
		return nil, nil
	}

	return xds.LoadSecurity(xds.SecurityConfig{
		CertificateFile: config.GetCertificateFile(),
		PrivateKeyFile:  config.GetPrivateKeyFile(),
		ClientCAFile:    config.GetClientCaFile(),
		Clients:         config.GetClients(),
	})
}
