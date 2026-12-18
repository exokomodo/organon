package hub_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/exokomodo/organon/internal/engine"
	"github.com/exokomodo/organon/internal/hub"
	organonmcp "github.com/exokomodo/organon/internal/mcp"
	"github.com/exokomodo/organon/internal/paths"
	"github.com/exokomodo/organon/internal/store"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	builtBinPath string
	builtBinErr  error
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "organon-hub-test-bin-*")
	if err != nil {
		builtBinErr = err
	} else {
		name := "organon"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		outPath := filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", outPath, "../../cmd/organon")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, buildErr := cmd.CombinedOutput(); buildErr != nil {
			builtBinErr = fmt.Errorf("go build organon failed: %w\n%s", buildErr, string(out))
		} else {
			builtBinPath = outPath
		}
	}

	code := m.Run()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	os.Exit(code)
}

func buildOrganonBinary(t *testing.T) string {
	t.Helper()
	if builtBinErr != nil {
		t.Fatalf("%v", builtBinErr)
	}
	return builtBinPath
}

func testResolvedPaths(t *testing.T) paths.ResolvedPaths {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	resolved, err := paths.ResolveDB(dbPath, "")
	if err != nil {
		t.Fatalf("ResolveDB: %v", err)
	}
	return resolved
}

func startTestHub(t *testing.T, p paths.ResolvedPaths, engOpts engine.Options, srvOpts hub.ServerOptions) (*hub.Server, *engine.Service) {
	t.Helper()
	st, err := store.Open(p.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := engine.New(st, engOpts)
	srvOpts.Paths = p
	if srvOpts.Version == "" {
		srvOpts.Version = "0.1.0-test"
	}
	srv, err := hub.NewServer(svc, srvOpts)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := srv.Start(ctx); err != nil {
		cancel()
		t.Fatalf("hub Start: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	})
	return srv, svc
}

func killPID(pid int) {
	if pid <= 0 {
		return
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = proc.Kill()
}

func httpJSONRequest(t *testing.T, method, endpoint, token, origin string, body any) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, endpoint, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set(hub.TokenHeader, token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("http %s %s: %v", method, endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp, data
}

func TestHubHTTPAPICSRFAndOperatorControls(t *testing.T) {
	p := testResolvedPaths(t)

	// Open store & service first so we can mount /mcp Streamable HTTP handler too.
	st, err := store.Open(p.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := engine.New(st, engine.Options{})
	mcpSrv := organonmcp.New(svc, organonmcp.Options{Version: "0.1.0-test"})
	srv, err := hub.NewServer(svc, hub.ServerOptions{
		Paths:      p,
		Version:    "0.1.0-test",
		MCPHandler: mcpSrv.StreamableHTTPHandler(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := srv.Start(ctx); err != nil {
		cancel()
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	})

	info := srv.Info()

	// 1. DiscoverHub finds running hub and /healthz reports ok.
	discInfo, health, err := hub.DiscoverHub(context.Background(), p)
	if err != nil {
		t.Fatalf("DiscoverHub: %v", err)
	}
	if discInfo.PID != info.PID || health.Status != "ok" {
		t.Fatalf("unexpected discover result: info=%+v health=%+v", discInfo, health)
	}

	// 2. Submit a graph with task -> gate -> verify (with back-edge).
	sub, err := svc.GraphSubmit(context.Background(), engine.GraphSubmitRequest{
		GraphID: "hub-api-test",
		Title:   "Hub API Test",
		Nodes: []engine.NodeSpec{
			{ID: "build", Kind: "task", Title: "Build"},
			{ID: "approval", Kind: "gate", Title: "Approval Gate"},
			{ID: "deploy", Kind: "task", Title: "Deploy"},
		},
		Edges: []engine.EdgeSpec{
			{ID: "e1", From: "build", To: "approval", Kind: "depends_on"},
			{ID: "e2", From: "approval", To: "deploy", Kind: "depends_on"},
			{ID: "e_rev", From: "deploy", To: "build", Kind: "on_fail", MaxTraversals: intPtr(1)},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}
	if !strings.Contains(sub.VisualizerURL, "token="+info.Token) {
		t.Fatalf("expected visualizer_url to include hub token, got %q", sub.VisualizerURL)
	}

	// 3. GET /, /runs/{id}, /assets/app.js, /api/runs, /api/runs/{id}, /api/runs/{id}/nodes/{nid}, /api/runs/{id}/events, /api/runs/{id}/checkpoints.
	resp, htmlBody := httpJSONRequest(t, http.MethodGet, info.BaseURL+"/", "", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(htmlBody), `id="app"`) {
		t.Fatalf("GET / status=%d body=%s", resp.StatusCode, string(htmlBody))
	}
	resp, htmlBody = httpJSONRequest(t, http.MethodGet, info.BaseURL+"/runs/"+sub.RunID, "", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(htmlBody), `/assets/app.js`) {
		t.Fatalf("GET /runs/{id} status=%d body=%s", resp.StatusCode, string(htmlBody))
	}

	resp, body := httpJSONRequest(t, http.MethodGet, info.BaseURL+"/api/runs", "", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), sub.RunID) {
		t.Fatalf("GET /api/runs status=%d body=%s", resp.StatusCode, string(body))
	}

	resp, body = httpJSONRequest(t, http.MethodGet, info.BaseURL+"/api/runs/"+sub.RunID, "", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"hub-api-test"`) {
		t.Fatalf("GET /api/runs/{id} status=%d body=%s", resp.StatusCode, string(body))
	}

	resp, body = httpJSONRequest(t, http.MethodGet, info.BaseURL+"/api/runs/"+sub.RunID+"/nodes/build", "", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"Build"`) {
		t.Fatalf("GET /api/runs/{id}/nodes/{nid} status=%d body=%s", resp.StatusCode, string(body))
	}

	resp, body = httpJSONRequest(t, http.MethodGet, info.BaseURL+"/api/runs/"+sub.RunID+"/events?after_seq=0&limit=50", "", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"run.created"`) {
		t.Fatalf("GET /api/runs/{id}/events status=%d body=%s", resp.StatusCode, string(body))
	}

	resp, body = httpJSONRequest(t, http.MethodGet, info.BaseURL+"/api/runs/"+sub.RunID+"/checkpoints", "", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/runs/{id}/checkpoints status=%d body=%s", resp.StatusCode, string(body))
	}
	var chkList struct {
		Checkpoints []engine.CheckpointView `json:"checkpoints"`
	}
	if err := json.Unmarshal(body, &chkList); err != nil || len(chkList.Checkpoints) == 0 {
		t.Fatalf("unexpected checkpoints payload: %s (%v)", string(body), err)
	}
	initialChkID := chkList.Checkpoints[0].CheckpointID

	// 4. CSRF & Origin enforcement checks on mutating endpoints.
	// Missing token -> 403.
	resp, _ = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/pause", "", "", map[string]any{"actor": "op"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for missing token, got %d", resp.StatusCode)
	}
	// Wrong token -> 403.
	resp, _ = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/pause", "wrong-token", "", map[string]any{"actor": "op"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for invalid token, got %d", resp.StatusCode)
	}
	// Cross-origin Origin header EVEN WITH valid token -> 403.
	resp, _ = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/pause", info.Token, "https://evil.example", map[string]any{"actor": "op"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin request, got %d", resp.StatusCode)
	}
	// /internal/notify without token -> 403.
	resp, _ = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/internal/notify", "", "", map[string]any{"run_id": sub.RunID, "event_seq": 1})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthenticated /internal/notify, got %d", resp.StatusCode)
	}

	// 5. Authorized pause & resume with loopback Origin.
	resp, body = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/pause", info.Token, info.BaseURL, map[string]any{
		"actor": "alice", "reason": "maintenance",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"paused"`) {
		t.Fatalf("POST /pause status=%d body=%s", resp.StatusCode, string(body))
	}

	resp, body = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/resume", info.Token, "http://localhost:7742", map[string]any{
		"actor": "alice",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"running"`) {
		t.Fatalf("POST /resume status=%d body=%s", resp.StatusCode, string(body))
	}

	// 6. Claim build -> override release_lease -> claim again -> complete -> opens approval gate -> resolve via HTTP API.
	claim1, err := svc.NodeClaim(context.Background(), engine.NodeClaimRequest{
		RunID: sub.RunID, NodeID: "build", AgentID: "worker-1",
	})
	if err != nil {
		t.Fatalf("NodeClaim: %v", err)
	}
	_ = claim1

	resp, body = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/nodes/build/override", info.Token, "", map[string]any{
		"action": "release_lease", "actor": "alice", "reason": "rebalance",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST override(release_lease) status=%d body=%s", resp.StatusCode, string(body))
	}

	// Bump cycle budget on e_rev via HTTP override.
	resp, body = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/nodes/deploy/override", info.Token, "", map[string]any{
		"action": "bump_budget", "edge_id": "e_rev", "extra_budget": 2, "actor": "alice",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"max_traversals": 3`) {
		t.Fatalf("POST override(bump_budget) status=%d body=%s", resp.StatusCode, string(body))
	}

	claim2, err := svc.NodeClaim(context.Background(), engine.NodeClaimRequest{
		RunID: sub.RunID, NodeID: "build", AgentID: "worker-2",
	})
	if err != nil {
		t.Fatalf("NodeClaim 2: %v", err)
	}
	comp, err := svc.NodeComplete(context.Background(), engine.NodeCompleteRequest{
		RunID: sub.RunID, NodeID: "build", LeaseID: claim2.LeaseID,
	})
	if err != nil || len(comp.NewlyOpenedGates) != 1 {
		t.Fatalf("NodeComplete = %+v (%v)", comp, err)
	}
	gateID := comp.NewlyOpenedGates[0]

	resp, body = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/gates/"+gateID+"/resolve", info.Token, "", map[string]any{
		"decision":    "approved",
		"resolved_by": "alice",
		"comment":     "looks good",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"approved"`) {
		t.Fatalf("POST gate resolve status=%d body=%s", resp.StatusCode, string(body))
	}

	// 7. Rollback via HTTP API (fork mode).
	resp, body = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/rollback", info.Token, "", map[string]any{
		"checkpoint_id": initialChkID,
		"mode":          "fork",
		"reason":        "try alternative branch",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"restored_run_id"`) {
		t.Fatalf("POST rollback status=%d body=%s", resp.StatusCode, string(body))
	}

	// 8. Verify optional /mcp Streamable HTTP mount works on the same hub server!
	mcpClient := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "hub-mcp-client", Version: "1.0.0"}, nil)
	mcpSession, err := mcpClient.Connect(context.Background(), &sdkmcp.StreamableClientTransport{
		Endpoint: info.BaseURL + "/mcp",
	}, nil)
	if err != nil {
		t.Fatalf("connect /mcp Streamable HTTP: %v", err)
	}
	defer func() { _ = mcpSession.Close() }()

	tools, err := mcpSession.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != len(engine.ToolNames()) {
		t.Fatalf("/mcp tools/list = %d (%v), want %d", len(tools.Tools), err, len(engine.ToolNames()))
	}
}

type sseEvent struct {
	ID    int64
	Event string
	Data  string
}

func readSSEEvents(ctx context.Context, endpoint, lastEventID string, count int) ([]sseEvent, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return nil, err
	}
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("SSE HTTP %d: %s", resp.StatusCode, string(body))
	}

	var out []sseEvent
	var cur sseEvent
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, ":") {
			continue
		}
		if line == "" {
			if cur.ID > 0 || cur.Data != "" {
				out = append(out, cur)
				cur = sseEvent{}
				if len(out) >= count {
					return out, nil
				}
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "id: "):
			idVal, _ := strconv.ParseInt(strings.TrimPrefix(line, "id: "), 10, 64)
			cur.ID = idVal
		case strings.HasPrefix(line, "event: "):
			cur.Event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			cur.Data = strings.TrimPrefix(line, "data: ")
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return out, err
	}
	return out, nil
}

func TestHubSSELastEventIDAndAfterSeqReplayAndNotify(t *testing.T) {
	p := testResolvedPaths(t)
	srv, svc := startTestHub(t, p, engine.Options{}, hub.ServerOptions{
		SSEPollInterval: 5 * time.Second, // long poll interval proves NotifyHub wakes SSE immediately!
		SSEKeepAlive:    5 * time.Second,
	})
	info := srv.Info()

	sub, err := svc.GraphSubmit(context.Background(), engine.GraphSubmitRequest{
		GraphID: "sse-test",
		Title:   "SSE Replay",
		Nodes: []engine.NodeSpec{
			{ID: "n1", Kind: "task", Title: "N1"},
			{ID: "n2", Kind: "task", Title: "N2"},
		},
		Edges: []engine.EdgeSpec{
			{From: "n1", To: "n2", Kind: "depends_on"},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}

	// 1. Initial SSE connection receives run.created (seq 1).
	ctx1, cancel1 := context.WithTimeout(context.Background(), 3*time.Second)
	ev1, err := readSSEEvents(ctx1, info.BaseURL+"/api/runs/"+sub.RunID+"/stream", "", 1)
	cancel1()
	if err != nil || len(ev1) != 1 || ev1[0].Event != "run.created" {
		t.Fatalf("initial SSE events = %+v (%v)", ev1, err)
	}
	lastSeq := ev1[0].ID

	// 2. While disconnected, perform 3 mutations directly via a separate store handle (simulating external CLI).
	extStore, err := store.Open(p.DBPath)
	if err != nil {
		t.Fatalf("open ext store: %v", err)
	}
	t.Cleanup(func() { _ = extStore.Close() })
	extSvc := engine.New(extStore, engine.Options{})

	claim, err := extSvc.NodeClaim(context.Background(), engine.NodeClaimRequest{
		RunID: sub.RunID, NodeID: "n1", AgentID: "cli-worker",
	})
	if err != nil {
		t.Fatalf("ext NodeClaim: %v", err)
	}
	if _, err := extSvc.NodeProgress(context.Background(), engine.NodeProgressRequest{
		RunID: sub.RunID, NodeID: "n1", LeaseID: claim.LeaseID, Percent: intPtr(50), Summary: "midway",
	}); err != nil {
		t.Fatalf("ext NodeProgress: %v", err)
	}
	if _, err := extSvc.NodeComplete(context.Background(), engine.NodeCompleteRequest{
		RunID: sub.RunID, NodeID: "n1", LeaseID: claim.LeaseID,
	}); err != nil {
		t.Fatalf("ext NodeComplete: %v", err)
	}

	// 3. Reconnect with Last-Event-ID -> replays all 3 missed transitions with zero drops.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	ev2, err := readSSEEvents(ctx2, info.BaseURL+"/api/runs/"+sub.RunID+"/stream", strconv.FormatInt(lastSeq, 10), 3)
	cancel2()
	if err != nil || len(ev2) != 3 {
		t.Fatalf("Last-Event-ID replay = %+v (%v)", ev2, err)
	}
	if ev2[0].Event != "node.claimed" || ev2[1].Event != "node.progress" || ev2[2].Event != "node.completed" {
		t.Fatalf("unexpected replayed event sequence: %+v", ev2)
	}
	for _, ev := range ev2 {
		if ev.ID <= lastSeq {
			t.Fatalf("replayed seq %d <= lastSeq %d", ev.ID, lastSeq)
		}
	}
	lastSeq = ev2[2].ID

	// 4. Connect with ?after_seq= and verify live wakeup via NotifyHub (well under the 5s poll interval!).
	ctx3, cancel3 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel3()
	liveCh := make(chan []sseEvent, 1)
	liveErr := make(chan error, 1)
	go func() {
		evs, rErr := readSSEEvents(ctx3, fmt.Sprintf("%s/api/runs/%s/stream?after_seq=%d", info.BaseURL, sub.RunID, lastSeq), "", 1)
		if rErr != nil {
			liveErr <- rErr
			return
		}
		liveCh <- evs
	}()

	// Wait briefly for SSE subscriber to register.
	deadline := time.Now().Add(2 * time.Second)
	for srv.Broker().ClientCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if srv.Broker().ClientCount() == 0 {
		t.Fatalf("SSE client did not register on broker")
	}

	// Mutate via external WAL handle and send NotifyHub wakeup.
	start := time.Now()
	if _, err := extSvc.NodeClaim(context.Background(), engine.NodeClaimRequest{
		RunID: sub.RunID, NodeID: "n2", AgentID: "cli-worker",
	}); err != nil {
		t.Fatalf("ext NodeClaim n2: %v", err)
	}
	if err := hub.NotifyHub(context.Background(), p, sub.RunID, lastSeq+1); err != nil {
		t.Fatalf("NotifyHub: %v", err)
	}

	select {
	case err := <-liveErr:
		t.Fatalf("live SSE read error: %v", err)
	case evs := <-liveCh:
		if len(evs) != 1 || evs[0].Event != "node.claimed" {
			t.Fatalf("unexpected live SSE event: %+v", evs)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("NotifyHub wakeup took too long (%s), expected immediate fanout", elapsed)
		}
	case <-ctx3.Done():
		t.Fatalf("timed out waiting for NotifyHub live SSE event")
	}
}

func TestHubBackgroundLeaseSweeperNotifiesSSE(t *testing.T) {
	p := testResolvedPaths(t)
	var mu sync.Mutex
	clock := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)

	srv, svc := startTestHub(t, p, engine.Options{
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return clock
		},
	}, hub.ServerOptions{
		SweepInterval:   40 * time.Millisecond,
		SSEPollInterval: 5 * time.Second,
		SSEKeepAlive:    5 * time.Second,
	})
	info := srv.Info()

	sub, err := svc.GraphSubmit(context.Background(), engine.GraphSubmitRequest{
		GraphID: "sweeper-test",
		Title:   "Sweeper Test",
		Nodes: []engine.NodeSpec{
			{ID: "work", Kind: "task", Title: "Work", MaxRetries: intPtr(3)},
		},
		Edges: []engine.EdgeSpec{},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}
	if _, err := svc.NodeClaim(context.Background(), engine.NodeClaimRequest{
		RunID: sub.RunID, NodeID: "work", AgentID: "worker-1", LeaseTTLSeconds: 15,
	}); err != nil {
		t.Fatalf("NodeClaim: %v", err)
	}

	latestSeq, err := svc.LatestEventSeq(context.Background(), sub.RunID)
	if err != nil {
		t.Fatalf("LatestEventSeq: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	evCh := make(chan []sseEvent, 1)
	errCh := make(chan error, 1)
	go func() {
		evs, rErr := readSSEEvents(ctx, fmt.Sprintf("%s/api/runs/%s/stream?after_seq=%d", info.BaseURL, sub.RunID, latestSeq), "", 1)
		if rErr != nil {
			errCh <- rErr
			return
		}
		evCh <- evs
	}()

	deadline := time.Now().Add(2 * time.Second)
	for srv.Broker().ClientCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}

	// Advance clock past lease TTL -> background sweeper expires lease and pushes SSE event.
	mu.Lock()
	clock = clock.Add(20 * time.Second)
	mu.Unlock()

	select {
	case err := <-errCh:
		t.Fatalf("SSE sweeper error: %v", err)
	case evs := <-evCh:
		if len(evs) != 1 || evs[0].Event != "lease.expired" {
			t.Fatalf("expected lease.expired SSE event, got %+v", evs)
		}
	case <-ctx.Done():
		t.Fatalf("timed out waiting for background lease sweeper SSE event")
	}

	stResp, err := svc.GraphStatus(context.Background(), engine.GraphStatusRequest{RunID: sub.RunID})
	if err != nil || stResp.Counts["ready"] != 1 {
		t.Fatalf("expected node requeued to ready after sweep, got %+v (%v)", stResp, err)
	}
}

func TestHubIdleAutoShutdown(t *testing.T) {
	p := testResolvedPaths(t)
	srv, _ := startTestHub(t, p, engine.Options{}, hub.ServerOptions{
		IdleTimeout: 150 * time.Millisecond,
	})

	select {
	case <-srv.Done():
	case <-time.After(3 * time.Second):
		t.Fatalf("expected idle hub to auto-shutdown within 3s")
	}

	if _, err := os.Stat(p.HubJSON); !os.IsNotExist(err) {
		t.Fatalf("expected hub.json removed on clean shutdown, stat err=%v", err)
	}
}

func TestHubConcurrentEnsureElectionAndCrashFailover(t *testing.T) {
	binPath := buildOrganonBinary(t)
	p := testResolvedPaths(t)

	// 1. Race 8 concurrent EnsureHub calls against one state directory -> strictly 1 hub elected.
	const callers = 8
	results := make([]*hub.EnsureResult, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	startCh := make(chan struct{})

	for i := range callers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			results[idx], errs[idx] = hub.EnsureHub(context.Background(), p, hub.EnsureOptions{
				BinaryPath:  binPath,
				IdleTimeout: 30 * time.Second,
				WaitTimeout: 5 * time.Second,
			})
		}(i)
	}
	close(startCh)
	wg.Wait()

	var electedPID, electedPort int
	spawnCount := 0
	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("EnsureHub caller %d failed: %v", i, errs[i])
		}
		res := results[i]
		if electedPID == 0 {
			electedPID = res.PID
			electedPort = res.Port
		}
		if res.PID != electedPID || res.Port != electedPort {
			t.Fatalf("split-brain hub election! caller %d got pid=%d port=%d, want pid=%d port=%d",
				i, res.PID, res.Port, electedPID, electedPort)
		}
		if !res.Reused {
			spawnCount++
		}
	}
	t.Cleanup(func() { killPID(electedPID) })

	if spawnCount != 1 {
		t.Fatalf("expected exactly 1 newly spawned hub, got %d", spawnCount)
	}

	// 2. Crash/kill the running hub process abruptly.
	killPID(electedPID)
	// Wait until DiscoverHub confirms it is dead.
	deadDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadDeadline) {
		if _, _, err := hub.DiscoverHub(context.Background(), p); err != nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	// 3. Execute direct CLI / SQLite WAL mutations while hub is dead -> must NOT block or fail!
	submitPayload, _ := json.Marshal(map[string]any{
		"graph_id": "crash-failover",
		"title":    "Crash Failover Graph",
		"nodes": []map[string]any{
			{"id": "step1", "kind": "task", "title": "Step 1"},
		},
		"edges": []map[string]any{},
	})
	cmd := exec.Command(binPath, "cli", "graph_submit", "--db", p.DBPath, "--json", string(submitPayload))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("CLI graph_submit during hub outage failed: %v\n%s", err, string(out))
	}
	var subResp engine.GraphSubmitResponse
	if err := json.Unmarshal(out, &subResp); err != nil || subResp.RunID == "" {
		t.Fatalf("decode failover submit response: %v\n%s", err, string(out))
	}

	// 4. Call EnsureHub again -> cleanly re-elects a new hub with a different PID and serves the run.
	reElected, err := hub.EnsureHub(context.Background(), p, hub.EnsureOptions{
		BinaryPath:  binPath,
		IdleTimeout: 30 * time.Second,
		WaitTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("re-election EnsureHub failed: %v", err)
	}
	t.Cleanup(func() { killPID(reElected.PID) })

	if reElected.PID == electedPID || reElected.Reused {
		t.Fatalf("expected fresh re-elected hub PID != %d (reused=false), got %+v", electedPID, reElected)
	}

	resp, body := httpJSONRequest(t, http.MethodGet, reElected.BaseURL+"/api/runs/"+subResp.RunID, "", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "crash-failover") {
		t.Fatalf("re-elected hub failed to serve direct-WAL run: status=%d body=%s", resp.StatusCode, string(body))
	}
}

func TestMultiProcessOSContentionNodeClaim(t *testing.T) {
	binPath := buildOrganonBinary(t)
	p := testResolvedPaths(t)

	// Submit a single-node graph first via CLI.
	submitPayload, _ := json.Marshal(map[string]any{
		"graph_id": "multiproc-race",
		"title":    "Multi-Process Claim Race",
		"nodes": []map[string]any{
			{"id": "hot_node", "kind": "task", "title": "Hot Contended Node"},
		},
		"edges": []map[string]any{},
	})
	initOut, err := exec.Command(binPath, "cli", "graph_submit", "--db", p.DBPath, "--json", string(submitPayload)).CombinedOutput()
	if err != nil {
		t.Fatalf("init graph_submit failed: %v\n%s", err, string(initOut))
	}
	var sub engine.GraphSubmitResponse
	if err := json.Unmarshal(initOut, &sub); err != nil || sub.RunID == "" {
		t.Fatalf("decode init submit: %v\n%s", err, string(initOut))
	}

	// Spawn 8 real OS child processes concurrently racing `organon cli node_claim` on the same node.
	const numProcs = 8
	type procResult struct {
		exitCode int
		stdout   []byte
		stderr   []byte
	}
	results := make([]procResult, numProcs)
	startCh := make(chan struct{})
	var wg sync.WaitGroup

	for i := range numProcs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload, _ := json.Marshal(map[string]any{
				"run_id":            sub.RunID,
				"node_id":           "hot_node",
				"agent_id":          fmt.Sprintf("proc-worker-%d", idx),
				"lease_ttl_seconds": 60,
			})
			cmd := exec.Command(binPath, "cli", "node_claim", "--db", p.DBPath, "--json", string(payload))
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr

			<-startCh
			runErr := cmd.Run()
			code := 0
			if runErr != nil {
				exitErr := &exec.ExitError{}
				if errors.As(runErr, &exitErr) {
					code = exitErr.ExitCode()
				} else {
					code = -1
				}
			}
			results[idx] = procResult{
				exitCode: code,
				stdout:   stdout.Bytes(),
				stderr:   stderr.Bytes(),
			}
		}(i)
	}
	close(startCh)
	wg.Wait()

	winners := 0
	cleanRejections := 0
	for i, res := range results {
		if res.exitCode == 0 {
			var claim engine.NodeClaimResponse
			if err := json.Unmarshal(res.stdout, &claim); err != nil || claim.LeaseID == "" || claim.Attempt != 1 {
				t.Fatalf("proc %d exited 0 with invalid claim output: %s (%v)", i, string(res.stdout), err)
			}
			winners++
			continue
		}
		if res.exitCode == 1 {
			var env engine.ErrorEnvelope
			if err := json.Unmarshal(res.stdout, &env); err != nil {
				t.Fatalf("proc %d exited 1 with non-envelope output: stdout=%q stderr=%q (%v)", i, string(res.stdout), string(res.stderr), err)
			}
			if env.Error.Code == engine.ErrNodeNotReady {
				cleanRejections++
				continue
			}
			t.Fatalf("proc %d got unexpected error code %q (msg=%q)", i, env.Error.Code, env.Error.Message)
		}
		t.Fatalf("proc %d unexpected exitCode=%d stdout=%q stderr=%q", i, res.exitCode, string(res.stdout), string(res.stderr))
	}

	if winners != 1 || cleanRejections != numProcs-1 {
		t.Fatalf("multi-process node_claim race: winners=%d cleanRejections=%d, want 1 and %d", winners, cleanRejections, numProcs-1)
	}
}

func intPtr(v int) *int {
	return &v
}
