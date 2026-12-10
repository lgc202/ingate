// Package proxyhttp contains HTTP message handling shared by the AI proxies.
package proxyhttp

import (
	"net/http"
	"strings"
)

// EndToEndHeaders copies headers excluding the standard hop-by-hop headers and
// any fields named by Connection.
func EndToEndHeaders(source http.Header) http.Header {
	headers := source.Clone()
	for _, connection := range source.Values("Connection") {
		for name := range strings.SplitSeq(connection, ",") {
			headers.Del(strings.TrimSpace(name))
		}
	}

	for _, name := range [...]string{
		"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
	} {
		headers.Del(name)
	}

	return headers
}
