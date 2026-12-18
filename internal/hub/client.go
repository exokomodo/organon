package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/exokomodo/organon/internal/paths"
)

const (
	defaultEnsureWaitTimeout = 5 * time.Second
	defaultHealthTimeout     = 750 * time.Millisecond
	defaultNotifyTimeout     = 500 * time.Millisecond
)

// EnsureOptions configures EnsureHub daemon spawning behavior.
type EnsureOptions struct {
	Port                 int
	IdleTimeout          time.Duration
	AllowLocalValidators bool
	BinaryPath           string
	WaitTimeout          time.Duration
	Version              string
}

// DiscoverHub checks hub.json and probes /healthz to confirm a live hub serving p.DBPath.
func DiscoverHub(ctx context.Context, p paths.ResolvedPaths) (*Info, *HealthResponse, error) {
	info, err := ReadInfo(p.HubJSON)
	if err != nil {
		return nil, nil, ErrHubNotRunning
	}
	if info.PID <= 0 || strings.TrimSpace(info.BaseURL) == "" {
		return nil, nil, ErrHubNotRunning
	}

	health, err := probeHealth(ctx, info)
	if err != nil {
		return nil, nil, ErrHubNotRunning
	}
	if health.Status != "ok" || health.PID != info.PID {
		return nil, nil, ErrHubNotRunning
	}
	if filepath.Clean(health.DBPath) != filepath.Clean(p.DBPath) {
		return nil, nil, ErrHubNotRunning
	}
	return info, health, nil
}

// EnsureHub discovers an existing healthy hub or atomically elects and spawns a new detached hub daemon.
func EnsureHub(ctx context.Context, p paths.ResolvedPaths, opts EnsureOptions) (*EnsureResult, error) {
	if info, _, err := DiscoverHub(ctx, p); err == nil {
		return ensureResultFromInfo(info, true), nil
	}

	unlock, err := acquireFileLock(p.HubLock)
	if err != nil {
		return nil, fmt.Errorf("acquire hub election lock: %w", err)
	}
	defer unlock()

	// Re-check under the lock in case a concurrent caller already elected a hub.
	if info, _, err := DiscoverHub(ctx, p); err == nil {
		return ensureResultFromInfo(info, true), nil
	}

	// Clean up stale metadata from any dead previous hub.
	_ = os.Remove(p.HubJSON)
	if p.HubSocket != "" {
		_ = os.Remove(p.HubSocket)
	}

	binPath := strings.TrimSpace(opts.BinaryPath)
	if binPath == "" {
		exe, exeErr := os.Executable()
		if exeErr != nil {
			return nil, fmt.Errorf("resolve organon executable: %w", exeErr)
		}
		binPath = exe
	}

	args := []string{"hub", "--db", p.DBPath}
	if opts.Port > 0 {
		args = append(args, "--port", strconv.Itoa(opts.Port))
	}
	if opts.IdleTimeout > 0 {
		args = append(args, "--idle-timeout", opts.IdleTimeout.String())
	}
	if opts.AllowLocalValidators {
		args = append(args, "--allow-local-validators")
	}

	cmd := exec.Command(binPath, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	detachCmd(cmd)

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("spawn detached hub daemon: %w", err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Release()
		}
	}()

	waitTimeout := opts.WaitTimeout
	if waitTimeout <= 0 {
		waitTimeout = defaultEnsureWaitTimeout
	}
	deadline := time.Now().Add(waitTimeout)
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	for {
		if info, _, err := DiscoverHub(ctx, p); err == nil {
			return ensureResultFromInfo(info, false), nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting %s for hub daemon /healthz", waitTimeout)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// NotifyHub sends a best-effort non-blocking wakeup notification to a running hub over Unix socket or loopback HTTP.
func NotifyHub(ctx context.Context, p paths.ResolvedPaths, runID string, seq int64) error {
	if strings.TrimSpace(runID) == "" {
		return nil
	}
	info, err := ReadInfo(p.HubJSON)
	if err != nil {
		return nil
	}

	body, err := json.Marshal(map[string]any{
		"run_id":    runID,
		"event_seq": seq,
	})
	if err != nil {
		return err
	}

	notifyCtx, cancel := context.WithTimeout(ctx, defaultNotifyTimeout)
	defer cancel()

	if info.SocketPath != "" && canUseUnixSocket(info.SocketPath) {
		if err := postNotify(notifyCtx, dialUnixHTTPClient(info.SocketPath, defaultNotifyTimeout), "http://unix/internal/notify", info.Token, body); err == nil {
			return nil
		}
	}

	if base := strings.TrimRight(info.BaseURL, "/"); base != "" {
		client := &http.Client{Timeout: defaultNotifyTimeout}
		return postNotify(notifyCtx, client, base+"/internal/notify", info.Token, body)
	}
	return nil
}

// NewDoctorStatus constructs a DoctorStatus from discovered hub Info and HealthResponse.
func NewDoctorStatus(info *Info, health *HealthResponse) *DoctorStatus {
	if info == nil || health == nil {
		return nil
	}
	return &DoctorStatus{
		Status:           health.Status,
		PID:              health.PID,
		Port:             info.Port,
		BaseURL:          info.BaseURL,
		VisualizerURL:    info.VisualizerURL(),
		SocketPath:       info.SocketPath,
		Version:          health.Version,
		StartedAt:        health.StartedAt,
		ActiveSSEClients: health.ActiveSSEClients,
	}
}

func ensureResultFromInfo(info *Info, reused bool) *EnsureResult {
	return &EnsureResult{
		PID:           info.PID,
		Port:          info.Port,
		BaseURL:       info.BaseURL,
		VisualizerURL: info.VisualizerURL(),
		SocketPath:    info.SocketPath,
		Token:         info.Token,
		DBPath:        info.DBPath,
		Version:       info.Version,
		StartedAt:     info.StartedAt,
		Reused:        reused,
	}
}

func probeHealth(ctx context.Context, info *Info) (*HealthResponse, error) {
	probeCtx, cancel := context.WithTimeout(ctx, defaultHealthTimeout)
	defer cancel()

	if info.SocketPath != "" && canUseUnixSocket(info.SocketPath) {
		if h, err := fetchHealth(probeCtx, dialUnixHTTPClient(info.SocketPath, defaultHealthTimeout), "http://unix/healthz"); err == nil {
			return h, nil
		}
	}

	base := strings.TrimRight(info.BaseURL, "/")
	if base == "" {
		return nil, ErrHubNotRunning
	}
	return fetchHealth(probeCtx, &http.Client{Timeout: defaultHealthTimeout}, base+"/healthz")
}

func fetchHealth(ctx context.Context, client *http.Client, endpoint string) (*HealthResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected health status %d", resp.StatusCode)
	}
	var health HealthResponse
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		return nil, err
	}
	return &health, nil
}

func postNotify(ctx context.Context, client *http.Client, endpoint, token string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("notify returned HTTP %d", resp.StatusCode)
	}
	return nil
}
