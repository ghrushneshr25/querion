package ssm

import (
	"fmt"
	"net"
)

// AllocateLocalPort binds to 127.0.0.1:0 and returns the chosen port.
// NOTE: there is an inherent TOCTOU window before the caller starts the real
// listener. Callers should prefer explicit fixed ports on trusted hosts and
// must verify the expected process owns the tunnel.
func AllocateLocalPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("allocate local port: %w", err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	port := addr.Port
	_ = ln.Close()
	return port, nil
}

// PortAvailable reports whether 127.0.0.1:port can be bound.
func PortAvailable(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}
