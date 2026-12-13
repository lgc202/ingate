package adminapi

import (
	"fmt"
	"net"

	"github.com/lgc202/ingate/internal/adminapi/conf"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
)

func loadConfig(path string) (*conf.Bootstrap, error) {
	config := new(conf.Bootstrap)
	if err := pkgconf.LoadYAMLProto(path, config); err != nil {
		return nil, err
	}

	if err := validateListenAddresses(config.GetServer()); err != nil {
		return nil, fmt.Errorf("validate config file %q: %w", path, err)
	}

	if err := redisclient.Validate(config.GetRedis()); err != nil {
		return nil, fmt.Errorf("validate Redis config file %q: %w", path, err)
	}

	return config, nil
}

// TLS 和登录限流接入前，管理接口只允许监听本机回环地址。
func validateListenAddresses(server *conf.Server) error {
	if err := validateLoopbackAddress("HTTP", server.GetHttp().GetAddr()); err != nil {
		return err
	}

	if err := validateLoopbackAddress("gRPC", server.GetGrpc().GetAddr()); err != nil {
		return err
	}

	return nil
}

func validateLoopbackAddress(name, address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%s listen address %q: %w", name, address, err)
	}

	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%s listen address %q must use a loopback IP", name, address)
	}

	return nil
}
