//go:build windows

package hub

import (
	"errors"
	"net"
	"net/http"
	"time"
)

func canUseUnixSocket(_ string) bool {
	return false
}

func listenUnixSocket(_ string) (net.Listener, error) {
	return nil, errors.New("unix sockets are disabled on windows")
}

func dialUnixHTTPClient(_ string, timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}
