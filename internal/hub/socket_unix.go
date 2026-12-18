//go:build unix

package hub

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// macOS/BSD sockaddr_un.sun_path is limited to 104 bytes; stay well below the cap.
const maxUnixSocketPathLen = 95

func canUseUnixSocket(socketPath string) bool {
	return socketPath != "" && len(socketPath) <= maxUnixSocketPathLen
}

func listenUnixSocket(socketPath string) (net.Listener, error) {
	if !canUseUnixSocket(socketPath) {
		return nil, fmt.Errorf("unix socket path %q exceeds %d bytes", socketPath, maxUnixSocketPathLen)
	}
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
		return nil, fmt.Errorf("create socket dir: %w", err)
	}
	_ = os.Remove(socketPath)
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("listen unix socket %q: %w", socketPath, err)
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(socketPath)
		return nil, fmt.Errorf("chmod unix socket %q: %w", socketPath, err)
	}
	return ln, nil
}

func dialUnixHTTPClient(socketPath string, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socketPath)
			},
		},
	}
}
