package aiproxy

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lgc202/ingate/internal/aiproxy/conf"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

// loadConfig 只读取、解码和校验启动配置，不创建客户端、监听 socket 或订阅动态配置。
func loadConfig(configFile string) (*conf.Bootstrap, error) {
	config := new(conf.Bootstrap)
	if err := pkgconf.LoadYAMLProto(configFile, config); err != nil {
		return nil, err
	}

	if err := validateStartupConfig(config); err != nil {
		return nil, fmt.Errorf("validate config file %q: %w", configFile, err)
	}

	return config, nil
}

// validateStartupConfig 校验发现地址与路径语义；不重复 proto 的必填及数值规则。
// 路径存在性、Unix 长度限制及目录权限交给后续实际监听阶段，不在这里产生文件副作用。
func validateStartupConfig(config *conf.Bootstrap) error {
	host, port, err := net.SplitHostPort(config.GetDiscovery().GetAddress())
	if err != nil {
		return fmt.Errorf("parse AI discovery address: %w", err)
	}

	if host == "" || port == "" {
		return errors.New("AI discovery address requires a host and port")
	}

	if value, err := strconv.ParseUint(port, 10, 16); err != nil || value == 0 {
		return errors.New("AI discovery port must be between 1 and 65535")
	}

	ingress := config.GetServer().GetSocket()
	egress := config.GetEnvoy().GetEgressSocket()
	if !filepath.IsAbs(ingress) {
		return errors.New("AI ingress socket must be an absolute path")
	}

	if !filepath.IsAbs(egress) || strings.ContainsRune(egress, 0) {
		return errors.New("AI egress socket must be an absolute path without NUL")
	}

	if filepath.Clean(ingress) == filepath.Clean(egress) {
		return errors.New("AI ingress and egress sockets must differ")
	}

	if socket := config.GetAls().GetSocket(); socket != "" {
		if !filepath.IsAbs(socket) || strings.ContainsRune(socket, 0) {
			return errors.New("access log socket must be an absolute path without NUL")
		}

		if filepath.Clean(socket) == filepath.Clean(ingress) || filepath.Clean(socket) == filepath.Clean(egress) {
			return errors.New("access log socket must differ from both AI sockets")
		}
	}

	if socket := config.GetPolicy().GetSocket(); socket != "" {
		if !filepath.IsAbs(socket) || strings.ContainsRune(socket, 0) {
			return errors.New("policy socket must be an absolute path without NUL")
		}

		cleanPolicy := filepath.Clean(socket)
		if cleanPolicy == filepath.Clean(ingress) || cleanPolicy == filepath.Clean(egress) {
			return errors.New("policy socket must differ from both AI sockets")
		}

		if alsSocket := config.GetAls().GetSocket(); alsSocket != "" && cleanPolicy == filepath.Clean(alsSocket) {
			return errors.New("policy socket must differ from access log socket")
		}
	}

	return nil
}
