package hostutil

import "strings"

// PublicHost normalizes a configured bind host into the host clients should
// use to reach a local server. Wildcard and empty binds map to loopback.
func PublicHost(host string) string {
	host = strings.Trim(host, "[]")
	switch host {
	case "", "0.0.0.0":
		return "127.0.0.1"
	case "::":
		return "::1"
	default:
		return host
	}
}

// IsLoopbackHost reports whether host names a loopback interface.
func IsLoopbackHost(host string) bool {
	host = strings.Trim(host, "[]")
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}
