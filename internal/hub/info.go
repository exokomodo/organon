// Package hub implements Organon's auto-electing local HTTP/SSE hub daemon,
// CSRF-protected operator REST API, live event broker, and background lease sweeper.
package hub

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DefaultPort is the preferred loopback port for the local Organon hub.
	DefaultPort = 7742
	// TokenHeader is the HTTP header carrying the per-hub 256-bit CSRF bearer token.
	TokenHeader = "X-Organon-Token"
)

// ErrHubNotRunning indicates that no healthy local hub is currently active for the target DB.
var ErrHubNotRunning = errors.New("organon hub is not running")

// Info is persisted atomically in hub.json inside the resolved state directory.
type Info struct {
	PID        int    `json:"pid"`
	Port       int    `json:"port"`
	BaseURL    string `json:"base_url"`
	SocketPath string `json:"socket_path,omitempty"`
	Token      string `json:"token"`
	DBPath     string `json:"db_path"`
	Version    string `json:"version"`
	StartedAt  string `json:"started_at"`
}

// VisualizerURL returns the tokenized root visualizer URL for this hub.
func (i Info) VisualizerURL() string {
	base := strings.TrimRight(i.BaseURL, "/")
	if base == "" {
		return ""
	}
	if i.Token == "" {
		return base + "/"
	}
	return fmt.Sprintf("%s/?token=%s", base, url.QueryEscape(i.Token))
}

// EnsureResult is returned by EnsureHub and `organon hub ensure --json`.
type EnsureResult struct {
	PID           int    `json:"pid"`
	Port          int    `json:"port"`
	BaseURL       string `json:"base_url"`
	VisualizerURL string `json:"visualizer_url"`
	SocketPath    string `json:"socket_path,omitempty"`
	Token         string `json:"token"`
	DBPath        string `json:"db_path"`
	Version       string `json:"version"`
	StartedAt     string `json:"started_at"`
	Reused        bool   `json:"reused"`
}

// HealthResponse is returned by GET /healthz.
type HealthResponse struct {
	Status           string `json:"status"`
	PID              int    `json:"pid"`
	Port             int    `json:"port"`
	DBPath           string `json:"db_path"`
	Version          string `json:"version"`
	StartedAt        string `json:"started_at"`
	ActiveSSEClients int    `json:"active_sse_clients"`
}

// DoctorStatus summarizes live hub diagnostics for `organon doctor`.
type DoctorStatus struct {
	Status           string `json:"status"`
	PID              int    `json:"pid"`
	Port             int    `json:"port"`
	BaseURL          string `json:"base_url"`
	VisualizerURL    string `json:"visualizer_url"`
	SocketPath       string `json:"socket_path,omitempty"`
	Version          string `json:"version"`
	StartedAt        string `json:"started_at"`
	ActiveSSEClients int    `json:"active_sse_clients"`
}

// GenerateToken returns a cryptographically random 256-bit hex-encoded bearer token.
func GenerateToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate hub token: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// WriteInfoAtomic persists info to path with 0600 permissions using a temp file and atomic rename.
func WriteInfoAtomic(path string, info Info) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create hub state dir %q: %w", dir, err)
	}

	raw, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal hub info: %w", err)
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(dir, ".hub.json.*")
	if err != nil {
		return fmt.Errorf("create temp hub.json: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp hub.json: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp hub.json: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp hub.json: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp hub.json: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		return fmt.Errorf("chmod hub.json: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename hub.json: %w", err)
	}
	cleanup = false
	return nil
}

// ReadInfo loads and parses hub.json from path.
func ReadInfo(path string) (*Info, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var info Info
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, fmt.Errorf("decode hub.json: %w", err)
	}
	return &info, nil
}
