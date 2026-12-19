package snapshot

import (
	"net/http"
	"strconv"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// Entry 表示受保护 Unix 入口上由 Envoy 写入的可信监听器端口与编译 Host 标识。
type Entry struct {
	Port     int32
	HostName string
}

// ParseEntry 从受保护 Unix 入口的 Header 中解析可信入口坐标。
func ParseEntry(header http.Header) (Entry, bool) {
	hostName := header.Get(gateway.HostNameHeader)
	port, err := strconv.ParseUint(header.Get(gateway.ListenerPortHeader), 10, 16)
	if err != nil || port == 0 || hostName == "" {
		return Entry{}, false
	}

	return Entry{Port: int32(port), HostName: hostName}, true
}
