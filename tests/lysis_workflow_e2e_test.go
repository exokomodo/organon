package tests_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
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

type sseFrame struct {
	ID    int64
	Event string
	Data  engine.EventView
}

type sseCollector struct {
	mu      sync.Mutex
	frames  []sseFrame
	doneCh  chan struct{}
	err     error
	stopped bool
}

func startSSECollector(t *testing.T, streamURL string) (*sseCollector, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURL, http.NoBody)
	if err != nil {
		cancel()
		t.Fatalf("new SSE request: %v", err)
	}
	req.Header.Set("Accept", "text/event-stream")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("connect SSE stream %s: %v", streamURL, err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("SSE stream status=%d, want 200: %s", resp.StatusCode, string(body))
	}

	col := &sseCollector{doneCh: make(chan struct{})}
	go func() {
		defer close(col.doneCh)
		defer func() { _ = resp.Body.Close() }()

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

		var (
			curID    string
			curEvent string
			curData  strings.Builder
		)
		flush := func() {
			if curID == "" && curEvent == "" && curData.Len() == 0 {
				return
			}
			idVal, parseErr := strconv.ParseInt(strings.TrimSpace(curID), 10, 64)
			var ev engine.EventView
			decErr := json.Unmarshal([]byte(curData.String()), &ev)
			col.mu.Lock()
			switch {
			case parseErr != nil && col.err == nil:
				col.err = fmt.Errorf("parse SSE id %q: %w", curID, parseErr)
			case decErr != nil && col.err == nil:
				col.err = fmt.Errorf("decode SSE data %q: %w", curData.String(), decErr)
			default:
				col.frames = append(col.frames, sseFrame{
					ID:    idVal,
					Event: curEvent,
					Data:  ev,
				})
			}
			col.mu.Unlock()
			curID = ""
			curEvent = ""
			curData.Reset()
		}

		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case line == "":
				flush()
			case strings.HasPrefix(line, ":"):
				// SSE comment / keepalive.
			case strings.HasPrefix(line, "id:"):
				curID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
			case strings.HasPrefix(line, "event:"):
				curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				if curData.Len() > 0 {
					curData.WriteByte('\n')
				}
				curData.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		flush()

		col.mu.Lock()
		col.stopped = true
		col.mu.Unlock()
	}()

	return col, cancel
}

func (c *sseCollector) waitForEvent(t *testing.T, eventType string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		for _, f := range c.frames {
			if f.Event == eventType {
				c.mu.Unlock()
				return
			}
		}
		err := c.err
		stopped := c.stopped
		c.mu.Unlock()

		if err != nil {
			t.Fatalf("SSE stream error while waiting for %q: %v", eventType, err)
		}
		if stopped {
			t.Fatalf("SSE stream closed before receiving %q", eventType)
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for SSE event %q", eventType)
}

func (c *sseCollector) snapshot() ([]sseFrame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]sseFrame, len(c.frames))
	copy(out, c.frames)
	return out, c.err
}

func connectMCPHTTP(t *testing.T, endpoint string) *sdkmcp.ClientSession {
	t.Helper()
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "lysis-e2e-agent", Version: "0.1.0"}, nil)
	session, err := client.Connect(context.Background(), &sdkmcp.StreamableClientTransport{
		Endpoint: endpoint,
	}, nil)
	if err != nil {
		t.Fatalf("connect MCP Streamable HTTP %s: %v", endpoint, err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func mcpCallJSON[T any](t *testing.T, session *sdkmcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("MCP CallTool(%s) transport error: %v", name, err)
	}
	raw := mcpText(t, res)
	if res.IsError {
		t.Fatalf("MCP CallTool(%s) returned error: %s", name, raw)
	}
	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("MCP CallTool(%s) decode %q: %v", name, raw, err)
	}
	return out
}

func mcpCallExpectErr(t *testing.T, session *sdkmcp.ClientSession, name string, args map[string]any, wantCode string) engine.ErrorEnvelope {
	t.Helper()
	res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("MCP CallTool(%s) transport error (want tool error %s): %v", name, wantCode, err)
	}
	raw := mcpText(t, res)
	if !res.IsError {
		t.Fatalf("MCP CallTool(%s) succeeded unexpectedly (want error %s): %s", name, wantCode, raw)
	}
	var env engine.ErrorEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("MCP CallTool(%s) invalid error envelope %q: %v", name, raw, err)
	}
	if env.Error.Code != wantCode {
		t.Fatalf("MCP CallTool(%s) error code = %q, want %q (msg=%q)", name, env.Error.Code, wantCode, env.Error.Message)
	}
	return env
}

func mcpText(t *testing.T, res *sdkmcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatalf("empty MCP tool result content")
	}
	tc, ok := res.Content[0].(*sdkmcp.TextContent)
	if !ok {
		t.Fatalf("expected *sdkmcp.TextContent, got %T", res.Content[0])
	}
	return tc.Text
}

func doHTTPRequest(t *testing.T, method, urlStr, token, origin string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal HTTP body: %v", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, urlStr, rdr)
	if err != nil {
		t.Fatalf("new HTTP request %s %s: %v", method, urlStr, err)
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
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("HTTP %s %s: %v", method, urlStr, err)
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read HTTP body: %v", err)
	}
	return resp, payload
}

// TestLysisCleanRoomWorkflowE2E validates a full 5-stage Lysis-style clean-room workflow
// end-to-end across SQLite WAL, engine.Service, Streamable HTTP MCP (/mcp), CSRF-protected
// HTTP gate resolution, SSE live event streaming, embedded web visualizer HTML, parallel
// Room A/Room B workers, deterministic reducers, bounded on_fail cycles, native isolation
// enforcement, dynamic graph_expand, and checkpoint + fork rollback.
func TestLysisCleanRoomWorkflowE2E(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lysis-e2e.db")
	resolved, err := paths.ResolveDB(dbPath, "")
	if err != nil {
		t.Fatalf("ResolveDB: %v", err)
	}

	st, err := store.Open(resolved.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := engine.New(st, engine.Options{})
	mcpSrv := organonmcp.New(svc, organonmcp.Options{Version: "0.1.0-e2e"})

	hubSrv, err := hub.NewServer(svc, hub.ServerOptions{
		Paths:           resolved,
		Version:         "0.1.0-e2e",
		SSEPollInterval: 50 * time.Millisecond,
		MCPHandler:      mcpSrv.StreamableHTTPHandler(),
	})
	if err != nil {
		t.Fatalf("hub.NewServer: %v", err)
	}

	hubCtx, hubCancel := context.WithCancel(context.Background())
	if err := hubSrv.Start(hubCtx); err != nil {
		hubCancel()
		t.Fatalf("hubSrv.Start: %v", err)
	}
	t.Cleanup(func() {
		hubCancel()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutCancel()
		_ = hubSrv.Shutdown(shutCtx)
	})

	info := hubSrv.Info()
	mcpURL := info.BaseURL + "/mcp"
	orchestrator := connectMCPHTTP(t, mcpURL)

	roomAReadsWrites := []string{"room_a_artifacts", "room_a_findings", "room_a_symbols", "room_a_checks"}
	roomBReads := []string{"clean_spec_digest", "room_b_issues_done", "room_b_reports", "room_b_log", "room_b_verify_runs"}
	roomBWrites := []string{"room_b_issues_done", "room_b_reports", "room_b_log", "room_b_verify_runs"}

	// -------------------------------------------------------------------------
	// 1. Submit clean-room graph with isolation_policy, typed reducers & cycles
	// -------------------------------------------------------------------------
	sub := mcpCallJSON[engine.GraphSubmitResponse](t, orchestrator, "graph_submit", map[string]any{
		"graph_id": "lysis-clean-room-e2e",
		"title":    "Lysis Clean-Room Re-Implementation Workflow",
		"state_schema": map[string]any{
			"room_a_artifacts":   map[string]any{"type": "array", "reducer": "append", "default": []any{}},
			"room_a_findings":    map[string]any{"type": "object", "reducer": "merge_map", "conflict": "error", "default": map[string]any{}},
			"room_a_symbols":     map[string]any{"type": "array", "reducer": "set_union", "default": []any{}},
			"room_a_checks":      map[string]any{"type": "integer", "reducer": "counter_add", "default": 0},
			"clean_spec_digest":  map[string]any{"type": "string", "reducer": "replace", "default": ""},
			"room_b_issues_done": map[string]any{"type": "array", "reducer": "set_union", "default": []any{}},
			"room_b_reports":     map[string]any{"type": "object", "reducer": "merge_map", "conflict": "error", "default": map[string]any{}},
			"room_b_log":         map[string]any{"type": "array", "reducer": "append", "default": []any{}},
			"room_b_verify_runs": map[string]any{"type": "integer", "reducer": "counter_add", "default": 0},
		},
		"isolation_policy": map[string]any{
			"disjoint_session_compartments": [][]string{{"room_a", "room_b"}},
			"required_cut_sets": []map[string]any{
				{"from": "room_a", "to": "room_b", "via": []string{"firewall"}},
			},
		},
		"nodes": []map[string]any{
			{
				"id":           "room_a_fanout",
				"kind":         "fanout",
				"title":        "Scatter Room A Discovery Branches",
				"compartment":  "room_a",
				"reads_state":  []string{"room_a_artifacts"},
				"writes_state": []string{"room_a_artifacts"},
			},
			{
				"id":           "static_discovery",
				"kind":         "task",
				"title":        "Static Binary & Symbol Discovery",
				"compartment":  "room_a",
				"reads_state":  roomAReadsWrites,
				"writes_state": roomAReadsWrites,
			},
			{
				"id":           "dynamic_trace",
				"kind":         "task",
				"title":        "Dynamic I/O & Syscall Trace",
				"compartment":  "room_a",
				"reads_state":  roomAReadsWrites,
				"writes_state": roomAReadsWrites,
			},
			{
				"id":           "protocol_analysis",
				"kind":         "task",
				"title":        "Wire Format & Invariant Analysis",
				"compartment":  "room_a",
				"reads_state":  roomAReadsWrites,
				"writes_state": roomAReadsWrites,
			},
			{
				"id":          "analysis_join",
				"kind":        "join",
				"title":       "Deterministic Room A Analysis Join",
				"compartment": "room_a",
				"inputs":      map[string]any{"auto_complete": true},
			},
			{
				"id":           "firewall_sanitize",
				"kind":         "task",
				"title":        "Sanitize Behavioral Specification",
				"compartment":  "firewall",
				"max_retries":  3,
				"reads_state":  []string{"room_a_artifacts", "room_a_findings", "room_a_symbols", "room_a_checks", "clean_spec_digest"},
				"writes_state": []string{"clean_spec_digest"},
			},
			{
				"id":           "firewall_audit",
				"kind":         "verification",
				"title":        "Audit Specification for Room A Leakage",
				"compartment":  "firewall",
				"max_retries":  3,
				"reads_state":  []string{"clean_spec_digest"},
				"writes_state": []string{"clean_spec_digest"},
			},
			{
				"id":          "firewall_signoff",
				"kind":        "gate",
				"title":       "HITL Firewall Clean-Room Sign-Off",
				"description": "Confirm zero proprietary implementation leakage before unlocking Room B.",
				"compartment": "firewall",
			},
			{
				"id":           "issue_plan_expand",
				"kind":         "subgraph",
				"title":        "Room B Issue Plan & Implementation Subgraphs",
				"compartment":  "room_b",
				"reads_state":  roomBReads,
				"writes_state": roomBWrites,
			},
		},
		"edges": []map[string]any{
			{"id": "e_fan_static", "from": "room_a_fanout", "to": "static_discovery", "kind": "depends_on"},
			{"id": "e_fan_dynamic", "from": "room_a_fanout", "to": "dynamic_trace", "kind": "depends_on"},
			{"id": "e_fan_proto", "from": "room_a_fanout", "to": "protocol_analysis", "kind": "depends_on"},
			{"id": "e_static_join", "from": "static_discovery", "to": "analysis_join", "kind": "depends_on"},
			{"id": "e_dynamic_join", "from": "dynamic_trace", "to": "analysis_join", "kind": "depends_on"},
			{"id": "e_proto_join", "from": "protocol_analysis", "to": "analysis_join", "kind": "depends_on"},
			{"id": "e_join_fw", "from": "analysis_join", "to": "firewall_sanitize", "kind": "depends_on"},
			{"id": "e_fw_audit", "from": "firewall_sanitize", "to": "firewall_audit", "kind": "depends_on"},
			{"id": "e_fw_retry", "from": "firewall_audit", "to": "firewall_sanitize", "kind": "on_fail", "max_traversals": 3},
			{"id": "e_fw_pass", "from": "firewall_audit", "to": "firewall_signoff", "kind": "on_pass"},
			{"id": "e_fw_roomb", "from": "firewall_signoff", "to": "issue_plan_expand", "kind": "depends_on"},
		},
	})
	if sub.RunID == "" || sub.Status != "running" {
		t.Fatalf("unexpected graph_submit response: %+v", sub)
	}
	if !slices.Equal(sub.ReadyNodes, []string{"room_a_fanout"}) {
		t.Fatalf("ready_nodes = %v, want [room_a_fanout]", sub.ReadyNodes)
	}
	if len(sub.CyclesDetected) != 1 || sub.CyclesDetected[0].MaxTraversals != 3 {
		t.Fatalf("cycles_detected = %+v, want 1 bounded firewall cycle", sub.CyclesDetected)
	}

	// Start live SSE collector from seq 0 so it captures run.created through run.completed.
	sseCol, sseCancel := startSSECollector(t, info.BaseURL+"/api/runs/"+sub.RunID+"/stream")
	t.Cleanup(sseCancel)

	// Verify embedded web UI HTML route /runs/{run_id} serves cleanly.
	uiResp, uiBody := doHTTPRequest(t, http.MethodGet, info.BaseURL+"/runs/"+sub.RunID, "", "", nil)
	if uiResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /runs/%s status=%d, want 200", sub.RunID, uiResp.StatusCode)
	}
	if ct := uiResp.Header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("GET /runs/%s Content-Type=%q, want text/html; charset=utf-8", sub.RunID, ct)
	}
	if !strings.Contains(string(uiBody), "/assets/app.js") || !strings.Contains(string(uiBody), "/assets/styles.css") {
		t.Fatalf("GET /runs/%s HTML missing embedded web assets", sub.RunID)
	}

	// -------------------------------------------------------------------------
	// 2. Parallel Room A workers claiming & completing concurrent branches
	// -------------------------------------------------------------------------
	fanClaim := mcpCallJSON[engine.NodeClaimResponse](t, orchestrator, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "room_a_fanout",
		"agent_id":   "room-a-lead",
		"session_id": "sess-room-a-lead",
	})
	fanDone := mcpCallJSON[engine.NodeCompleteResponse](t, orchestrator, "node_complete", map[string]any{
		"run_id":        sub.RunID,
		"node_id":       "room_a_fanout",
		"lease_id":      fanClaim.LeaseID,
		"summary":       "Dispatched 3 parallel Room A discovery branches",
		"state_updates": map[string]any{"room_a_artifacts": []string{"manifest:v1"}},
	})
	wantBranches := []string{"dynamic_trace", "protocol_analysis", "static_discovery"}
	if !slices.Equal(fanDone.NewlyReadyNodes, wantBranches) {
		t.Fatalf("newly_ready_nodes after fanout = %v, want %v", fanDone.NewlyReadyNodes, wantBranches)
	}

	type roomABranch struct {
		nodeID    string
		agentID   string
		sessionID string
		artifact  string
		findingK  string
		findingV  string
		symbols   []string
		checks    int
	}
	branches := []roomABranch{
		{
			nodeID: "static_discovery", agentID: "worker-a1", sessionID: "sess-room-a-1",
			artifact: "static:elf_sections", findingK: "static", findingV: "3 sections mapped",
			symbols: []string{"crc32", "inflate"}, checks: 3,
		},
		{
			nodeID: "dynamic_trace", agentID: "worker-a2", sessionID: "sess-room-a-2",
			artifact: "dynamic:io_vectors", findingK: "dynamic", findingV: "42 vectors recorded",
			symbols: []string{"inflate", "huffman"}, checks: 4,
		},
		{
			nodeID: "protocol_analysis", agentID: "worker-a3", sessionID: "sess-room-a-3",
			artifact: "proto:frame_invariants", findingK: "protocol", findingV: "header/trailer invariants",
			symbols: []string{"adler32", "crc32"}, checks: 5,
		},
	}

	var wgA sync.WaitGroup
	errChA := make(chan error, len(branches))
	for _, br := range branches {
		wgA.Add(1)
		go func(b roomABranch) {
			defer wgA.Done()
			sess := connectMCPHTTP(t, mcpURL)
			claim := mcpCallJSON[engine.NodeClaimResponse](t, sess, "node_claim", map[string]any{
				"run_id":     sub.RunID,
				"node_id":    b.nodeID,
				"agent_id":   b.agentID,
				"session_id": b.sessionID,
			})
			if _, leaked := claim.Context.StateSlice["clean_spec_digest"]; leaked {
				errChA <- fmt.Errorf("room_a node %s unexpectedly saw clean_spec_digest", b.nodeID)
				return
			}
			_ = mcpCallJSON[engine.NodeProgressResponse](t, sess, "node_progress", map[string]any{
				"run_id":   sub.RunID,
				"node_id":  b.nodeID,
				"lease_id": claim.LeaseID,
				"percent":  50,
				"summary":  "analyzing " + b.nodeID,
			})
			_ = mcpCallJSON[engine.NodeCompleteResponse](t, sess, "node_complete", map[string]any{
				"run_id":   sub.RunID,
				"node_id":  b.nodeID,
				"lease_id": claim.LeaseID,
				"summary":  "completed " + b.nodeID,
				"state_updates": map[string]any{
					"room_a_artifacts": []string{b.artifact},
					"room_a_findings":  map[string]any{b.findingK: b.findingV},
					"room_a_symbols":   b.symbols,
					"room_a_checks":    b.checks,
				},
				"artifacts": []map[string]any{
					{"kind": "analysis", "uri_or_path": "room_a/" + b.nodeID + ".json"},
				},
			})
		}(br)
	}
	wgA.Wait()
	close(errChA)
	for workerErr := range errChA {
		t.Fatal(workerErr)
	}

	stAfterA := mcpCallJSON[engine.GraphStatusResponse](t, orchestrator, "graph_status", map[string]any{
		"run_id": sub.RunID,
	})
	if nodeStatus(t, stAfterA.Nodes, "analysis_join") != "passed" {
		t.Fatalf("expected analysis_join auto-completed, got %q", nodeStatus(t, stAfterA.Nodes, "analysis_join"))
	}
	if nodeStatus(t, stAfterA.Nodes, "firewall_sanitize") != "ready" {
		t.Fatalf("expected firewall_sanitize ready, got %q", nodeStatus(t, stAfterA.Nodes, "firewall_sanitize"))
	}
	if got := toStringSlice(t, stAfterA.State["room_a_symbols"]); !slices.Equal(got, []string{"adler32", "crc32", "huffman", "inflate"}) {
		t.Fatalf("room_a_symbols (set_union) = %v, want [adler32 crc32 huffman inflate]", got)
	}
	if got := stAfterA.State["room_a_checks"]; got != float64(12) {
		t.Fatalf("room_a_checks (counter_add) = %v, want 12", got)
	}
	if gotArts := toStringSlice(t, stAfterA.State["room_a_artifacts"]); len(gotArts) != 4 {
		t.Fatalf("room_a_artifacts (append) = %v, want 4 entries", gotArts)
	}
	findingsMap, ok := stAfterA.State["room_a_findings"].(map[string]any)
	if !ok || len(findingsMap) != 3 {
		t.Fatalf("room_a_findings (merge_map) = %#v, want 3 keys", stAfterA.State["room_a_findings"])
	}

	// -------------------------------------------------------------------------
	// 3. Firewall cycle (attempt 1 fail -> on_fail reopen -> attempt 2 pass) +
	//    HITL gate resolved via CSRF-protected HTTP endpoint
	// -------------------------------------------------------------------------
	fwSan1 := mcpCallJSON[engine.NodeClaimResponse](t, orchestrator, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "firewall_sanitize",
		"agent_id":   "fw-sanitizer",
		"session_id": "sess-fw-1",
	})
	_ = mcpCallJSON[engine.NodeCompleteResponse](t, orchestrator, "node_complete", map[string]any{
		"run_id":        sub.RunID,
		"node_id":       "firewall_sanitize",
		"lease_id":      fwSan1.LeaseID,
		"summary":       "Draft sanitized behavioral spec v1",
		"state_updates": map[string]any{"clean_spec_digest": "sha256:draft-v1"},
	})

	fwAud1 := mcpCallJSON[engine.NodeClaimResponse](t, orchestrator, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "firewall_audit",
		"agent_id":   "fw-auditor",
		"session_id": "sess-fw-2",
	})
	fwFail := mcpCallJSON[engine.NodeFailResponse](t, orchestrator, "node_fail", map[string]any{
		"run_id":        sub.RunID,
		"node_id":       "firewall_audit",
		"lease_id":      fwAud1.LeaseID,
		"error_summary": "Residual Room A symbol address leaked in spec section 2.3",
		"failure_class": "taint_leak",
		"diagnostics":   map[string]any{"section": "2.3", "leaked_token": "0x4012a0"},
	})
	if fwFail.CycleTriggered == nil {
		t.Fatalf("expected firewall on_fail cycle to trigger, got %+v", fwFail)
	}
	if fwFail.CycleTriggered.EdgeID != "e_fw_retry" ||
		fwFail.CycleTriggered.TargetNode != "firewall_sanitize" ||
		fwFail.CycleTriggered.TraversalCount != 1 {
		t.Fatalf("unexpected firewall cycle trigger: %+v", fwFail.CycleTriggered)
	}

	// Attempt 2 of firewall_sanitize receives failure_context from firewall_audit.
	fwSan2 := mcpCallJSON[engine.NodeClaimResponse](t, orchestrator, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "firewall_sanitize",
		"agent_id":   "fw-sanitizer",
		"session_id": "sess-fw-1",
	})
	if fwSan2.Attempt != 2 || fwSan2.Context.FailureContext == nil {
		t.Fatalf("expected firewall_sanitize attempt 2 with failure_context, got attempt=%d fc=%+v", fwSan2.Attempt, fwSan2.Context.FailureContext)
	}
	_ = mcpCallJSON[engine.NodeCompleteResponse](t, orchestrator, "node_complete", map[string]any{
		"run_id":        sub.RunID,
		"node_id":       "firewall_sanitize",
		"lease_id":      fwSan2.LeaseID,
		"summary":       "Scrubbed all raw addresses; clean behavioral spec v2",
		"state_updates": map[string]any{"clean_spec_digest": "sha256:clean-v2"},
		"artifacts": []map[string]any{
			{"kind": "spec", "uri_or_path": "firewall/clean_spec_v2.md", "sha256": "clean-v2"},
		},
	})

	fwAud2 := mcpCallJSON[engine.NodeClaimResponse](t, orchestrator, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "firewall_audit",
		"agent_id":   "fw-auditor",
		"session_id": "sess-fw-2",
	})
	fwAud2Done := mcpCallJSON[engine.NodeCompleteResponse](t, orchestrator, "node_complete", map[string]any{
		"run_id":   sub.RunID,
		"node_id":  "firewall_audit",
		"lease_id": fwAud2.LeaseID,
		"summary":  "Zero taint findings; clean behavioral spec verified",
	})
	if fwAud2Done.RunStatus != "waiting_gate" || len(fwAud2Done.NewlyOpenedGates) != 1 {
		t.Fatalf("expected firewall_signoff gate opened, got status=%s gates=%v", fwAud2Done.RunStatus, fwAud2Done.NewlyOpenedGates)
	}
	fwGateID := fwAud2Done.NewlyOpenedGates[0]

	// CSRF rejection check without X-Organon-Token, followed by authorized resolution.
	gateURL := info.BaseURL + "/api/runs/" + sub.RunID + "/gates/" + fwGateID + "/resolve"
	unauthResp, _ := doHTTPRequest(t, http.MethodPost, gateURL, "", info.BaseURL, map[string]any{
		"decision":    "approved",
		"resolved_by": "attacker",
	})
	if unauthResp.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthorized gate resolve status=%d, want 403", unauthResp.StatusCode)
	}

	authResp, authBody := doHTTPRequest(t, http.MethodPost, gateURL, info.Token, info.BaseURL, map[string]any{
		"decision":    "approved",
		"resolved_by": "clean-room-officer",
		"comment":     "Clean-room specification approved for Room B.",
	})
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("authorized gate resolve status=%d body=%s", authResp.StatusCode, string(authBody))
	}
	var fwGateRes engine.GateResolveResponse
	if err := json.Unmarshal(authBody, &fwGateRes); err != nil {
		t.Fatalf("decode firewall gate resolve response: %v", err)
	}
	if fwGateRes.Status != "approved" || !slices.Contains(fwGateRes.NewlyReadyNodes, "issue_plan_expand") {
		t.Fatalf("unexpected firewall gate resolve result: %+v", fwGateRes)
	}

	// -------------------------------------------------------------------------
	// 4. Native isolation checks (taint violation, cut-set bypass, state slice)
	// -------------------------------------------------------------------------
	// 4a. Tainted Room A session attempting to claim Room B node -> ERR_CLEAN_ROOM_TAINT_VIOLATION.
	mcpCallExpectErr(t, orchestrator, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "issue_plan_expand",
		"agent_id":   "worker-a1",
		"session_id": "sess-room-a-1",
	}, engine.ErrCleanRoomTaintViolation)

	// 4b. graph_patch adding edge bypassing firewall (room_a -> room_b) -> ERR_ISOLATION_VIOLATION.
	mcpCallExpectErr(t, orchestrator, "graph_patch", map[string]any{
		"run_id": sub.RunID,
		"operations": []map[string]any{
			{
				"op": "add_edge",
				"payload": map[string]any{
					"id":   "e_illegal_bypass",
					"from": "static_discovery",
					"to":   "issue_plan_expand",
					"kind": "depends_on",
				},
			},
		},
	}, engine.ErrIsolationViolation)

	// 4c. Fresh Room B worker receives strictly reads_state clean keys (zero room_a keys).
	nextRoomB := mcpCallJSON[engine.GraphNextWorkResponse](t, orchestrator, "graph_next_work", map[string]any{
		"run_id":      sub.RunID,
		"agent_id":    "room-b-planner",
		"session_id":  "sess-room-b-planner",
		"compartment": "room_b",
	})
	if len(nextRoomB.ReadyWork) != 1 || nextRoomB.ReadyWork[0].NodeID != "issue_plan_expand" {
		t.Fatalf("expected issue_plan_expand in Room B ready_work, got %+v", nextRoomB.ReadyWork)
	}
	assertNoRoomAKeys(t, "graph_next_work(room_b)", nextRoomB.ReadyWork[0].StateSlice)

	planClaim := mcpCallJSON[engine.NodeClaimResponse](t, orchestrator, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "issue_plan_expand",
		"agent_id":   "room-b-planner",
		"session_id": "sess-room-b-planner",
	})
	assertNoRoomAKeys(t, "node_claim(issue_plan_expand)", planClaim.Context.StateSlice)
	if planClaim.Context.StateSlice["clean_spec_digest"] != "sha256:clean-v2" {
		t.Fatalf("expected clean_spec_digest=sha256:clean-v2 in Room B state_slice, got %+v", planClaim.Context.StateSlice)
	}
	// Verify Room B cannot write a Room A key.
	mcpCallExpectErr(t, orchestrator, "node_complete", map[string]any{
		"run_id":        sub.RunID,
		"node_id":       "issue_plan_expand",
		"lease_id":      planClaim.LeaseID,
		"state_updates": map[string]any{"room_a_checks": 1},
	}, engine.ErrIsolationViolation)

	// -------------------------------------------------------------------------
	// 5. Stage 4 graph_expand: 3 per-issue subgraphs (diamond 0001+0002 -> 0003)
	//    + Stage 5 tail (integration_join, full_conformance_verify, release_gate)
	// -------------------------------------------------------------------------
	expResp := mcpCallJSON[engine.GraphMutationResponse](t, orchestrator, "graph_expand", map[string]any{
		"run_id":         sub.RunID,
		"parent_node_id": "issue_plan_expand",
		"nodes": []map[string]any{
			// Issue 0001 subgraph
			{
				"id": "sg_iss_0001", "kind": "subgraph", "title": "Issue 0001: Bitstream Reader",
				"compartment": "room_b", "reads_state": roomBReads, "writes_state": roomBWrites,
			},
			{
				"id": "sg_iss_0001.impl", "parent_node_id": "sg_iss_0001", "kind": "task", "title": "Implement Bitstream Reader",
				"compartment": "room_b", "max_retries": 3, "reads_state": roomBReads, "writes_state": roomBWrites,
			},
			{
				"id": "sg_iss_0001.behavioral_verify", "parent_node_id": "sg_iss_0001", "kind": "verification", "title": "Behavioral Verify Issue 0001",
				"compartment": "room_b", "max_retries": 3, "reads_state": roomBReads, "writes_state": roomBWrites,
			},
			// Issue 0002 subgraph
			{
				"id": "sg_iss_0002", "kind": "subgraph", "title": "Issue 0002: Checksum Engine",
				"compartment": "room_b", "reads_state": roomBReads, "writes_state": roomBWrites,
			},
			{
				"id": "sg_iss_0002.impl", "parent_node_id": "sg_iss_0002", "kind": "task", "title": "Implement Checksum Engine",
				"compartment": "room_b", "max_retries": 3, "reads_state": roomBReads, "writes_state": roomBWrites,
			},
			{
				"id": "sg_iss_0002.behavioral_verify", "parent_node_id": "sg_iss_0002", "kind": "verification", "title": "Behavioral Verify Issue 0002",
				"compartment": "room_b", "max_retries": 3, "reads_state": roomBReads, "writes_state": roomBWrites,
			},
			// Issue 0003 subgraph (diamond dependent on 0001 + 0002)
			{
				"id": "sg_iss_0003", "kind": "subgraph", "title": "Issue 0003: Decoder Pipeline",
				"compartment": "room_b", "reads_state": roomBReads, "writes_state": roomBWrites,
			},
			{
				"id": "sg_iss_0003.impl", "parent_node_id": "sg_iss_0003", "kind": "task", "title": "Implement Decoder Pipeline",
				"compartment": "room_b", "max_retries": 3, "reads_state": roomBReads, "writes_state": roomBWrites,
			},
			{
				"id": "sg_iss_0003.behavioral_verify", "parent_node_id": "sg_iss_0003", "kind": "verification", "title": "Behavioral Verify Issue 0003",
				"compartment": "room_b", "max_retries": 3, "reads_state": roomBReads, "writes_state": roomBWrites,
			},
			// Stage 5 tail
			{
				"id": "integration_join", "kind": "join", "title": "Stage 5 Integration Join",
				"compartment": "room_b", "inputs": map[string]any{"auto_complete": true},
			},
			{
				"id": "full_conformance_verify", "kind": "verification", "title": "Full Clean-Room Conformance Suite",
				"compartment": "room_b", "max_retries": 2, "reads_state": roomBReads, "writes_state": roomBWrites,
			},
			{
				"id": "release_gate", "kind": "gate", "title": "Final Release Sign-Off Gate",
				"description": "Approve verified clean-room release.",
				"compartment": "room_b",
			},
		},
		"edges": []map[string]any{
			{"id": "e_0001_iv", "from": "sg_iss_0001.impl", "to": "sg_iss_0001.behavioral_verify", "kind": "depends_on"},
			{"id": "e_0001_retry", "from": "sg_iss_0001.behavioral_verify", "to": "sg_iss_0001.impl", "kind": "on_fail", "max_traversals": 3},
			{"id": "e_0002_iv", "from": "sg_iss_0002.impl", "to": "sg_iss_0002.behavioral_verify", "kind": "depends_on"},
			{"id": "e_0002_retry", "from": "sg_iss_0002.behavioral_verify", "to": "sg_iss_0002.impl", "kind": "on_fail", "max_traversals": 3},
			// Diamond dependency: sg_iss_0001 + sg_iss_0002 -> sg_iss_0003 & sg_iss_0003.impl
			{"id": "e_0001_to_0003_sg", "from": "sg_iss_0001", "to": "sg_iss_0003", "kind": "depends_on"},
			{"id": "e_0002_to_0003_sg", "from": "sg_iss_0002", "to": "sg_iss_0003", "kind": "depends_on"},
			{"id": "e_0001_to_0003_impl", "from": "sg_iss_0001", "to": "sg_iss_0003.impl", "kind": "depends_on"},
			{"id": "e_0002_to_0003_impl", "from": "sg_iss_0002", "to": "sg_iss_0003.impl", "kind": "depends_on"},
			{"id": "e_0003_iv", "from": "sg_iss_0003.impl", "to": "sg_iss_0003.behavioral_verify", "kind": "depends_on"},
			{"id": "e_0003_retry", "from": "sg_iss_0003.behavioral_verify", "to": "sg_iss_0003.impl", "kind": "on_fail", "max_traversals": 3},
			// Stage 5 wiring
			{"id": "e_0001_join", "from": "sg_iss_0001", "to": "integration_join", "kind": "depends_on"},
			{"id": "e_0002_join", "from": "sg_iss_0002", "to": "integration_join", "kind": "depends_on"},
			{"id": "e_0003_join", "from": "sg_iss_0003", "to": "integration_join", "kind": "depends_on"},
			{"id": "e_join_conf", "from": "integration_join", "to": "full_conformance_verify", "kind": "depends_on"},
			{"id": "e_conf_rel", "from": "full_conformance_verify", "to": "release_gate", "kind": "on_pass"},
		},
	})
	if expResp.CheckpointID == "" || len(expResp.AddedNodes) != 12 {
		t.Fatalf("unexpected graph_expand response: %+v", expResp)
	}
	if !slices.Contains(expResp.ReadyNodes, "sg_iss_0001.impl") || !slices.Contains(expResp.ReadyNodes, "sg_iss_0002.impl") {
		t.Fatalf("expected sg_iss_0001.impl and sg_iss_0002.impl ready after expand, got %v", expResp.ReadyNodes)
	}
	if slices.Contains(expResp.ReadyNodes, "sg_iss_0003.impl") {
		t.Fatalf("sg_iss_0003.impl must stay pending until diamond predecessors pass: %v", expResp.ReadyNodes)
	}

	// -------------------------------------------------------------------------
	// 6. Parallel Room B workers (sg_iss_0001 w/ on_fail loop & sg_iss_0002),
	//    diamond unlock -> sg_iss_0003, checkpoint + fork rollback smoke test,
	//    full_conformance_verify -> release_gate -> run.completed
	// -------------------------------------------------------------------------
	var wgB sync.WaitGroup
	errChB := make(chan error, 2)

	// Worker B1: sg_iss_0001 with deliberate behavioral_verify failure -> on_fail loop -> fix -> pass.
	wgB.Add(1)
	go func() {
		defer wgB.Done()
		sess := connectMCPHTTP(t, mcpURL)

		cImpl1 := mcpCallJSON[engine.NodeClaimResponse](t, sess, "node_claim", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0001.impl", "agent_id": "worker-b1", "session_id": "sess-room-b-w1",
		})
		assertNoRoomAKeys(t, "sg_iss_0001.impl", cImpl1.Context.StateSlice)
		_ = mcpCallJSON[engine.NodeCompleteResponse](t, sess, "node_complete", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0001.impl", "lease_id": cImpl1.LeaseID,
			"summary":       "Initial bitstream reader implementation",
			"state_updates": map[string]any{"room_b_log": []string{"iss_0001:impl:v1"}},
		})

		cVer1 := mcpCallJSON[engine.NodeClaimResponse](t, sess, "node_claim", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0001.behavioral_verify", "agent_id": "worker-b1", "session_id": "sess-room-b-w1",
		})
		fail1 := mcpCallJSON[engine.NodeFailResponse](t, sess, "node_fail", map[string]any{
			"run_id":        sub.RunID,
			"node_id":       "sg_iss_0001.behavioral_verify",
			"lease_id":      cVer1.LeaseID,
			"error_summary": "EOF boundary off-by-one on vector #17",
			"failure_class": "behavioral_mismatch",
			"diagnostics":   map[string]any{"vector": 17, "expected_bits": 11, "actual_bits": 10},
			"state_updates": map[string]any{"room_b_verify_runs": 1},
		})
		if fail1.CycleTriggered == nil || fail1.CycleTriggered.TargetNode != "sg_iss_0001.impl" || fail1.CycleTriggered.TraversalCount != 1 {
			errChB <- fmt.Errorf("expected sg_iss_0001 on_fail cycle to reopen impl, got %+v", fail1)
			return
		}

		cImpl2 := mcpCallJSON[engine.NodeClaimResponse](t, sess, "node_claim", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0001.impl", "agent_id": "worker-b1", "session_id": "sess-room-b-w1",
		})
		if cImpl2.Attempt != 2 || cImpl2.Context.FailureContext == nil {
			errChB <- fmt.Errorf("expected sg_iss_0001.impl attempt 2 with failure_context, got %+v", cImpl2)
			return
		}
		_ = mcpCallJSON[engine.NodeCompleteResponse](t, sess, "node_complete", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0001.impl", "lease_id": cImpl2.LeaseID,
			"summary":       "Fixed EOF boundary padding",
			"state_updates": map[string]any{"room_b_log": []string{"iss_0001:impl:v2"}},
		})

		cVer2 := mcpCallJSON[engine.NodeClaimResponse](t, sess, "node_claim", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0001.behavioral_verify", "agent_id": "worker-b1", "session_id": "sess-room-b-w1",
		})
		_ = mcpCallJSON[engine.NodeCompleteResponse](t, sess, "node_complete", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0001.behavioral_verify", "lease_id": cVer2.LeaseID,
			"summary": "All behavioral vectors passed for iss_0001",
			"state_updates": map[string]any{
				"room_b_issues_done": []string{"iss_0001"},
				"room_b_reports":     map[string]any{"iss_0001": "pass(attempt=2)"},
				"room_b_verify_runs": 1,
			},
		})
	}()

	// Worker B2: sg_iss_0002 executing concurrently in a separate fresh Room B session.
	wgB.Add(1)
	go func() {
		defer wgB.Done()
		sess := connectMCPHTTP(t, mcpURL)

		cImpl := mcpCallJSON[engine.NodeClaimResponse](t, sess, "node_claim", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0002.impl", "agent_id": "worker-b2", "session_id": "sess-room-b-w2",
		})
		assertNoRoomAKeys(t, "sg_iss_0002.impl", cImpl.Context.StateSlice)
		_ = mcpCallJSON[engine.NodeCompleteResponse](t, sess, "node_complete", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0002.impl", "lease_id": cImpl.LeaseID,
			"summary":       "Implemented CRC32 & Adler32 engine",
			"state_updates": map[string]any{"room_b_log": []string{"iss_0002:impl:v1"}},
		})

		cVer := mcpCallJSON[engine.NodeClaimResponse](t, sess, "node_claim", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0002.behavioral_verify", "agent_id": "worker-b2", "session_id": "sess-room-b-w2",
		})
		_ = mcpCallJSON[engine.NodeCompleteResponse](t, sess, "node_complete", map[string]any{
			"run_id": sub.RunID, "node_id": "sg_iss_0002.behavioral_verify", "lease_id": cVer.LeaseID,
			"summary": "All checksum vectors passed for iss_0002",
			"state_updates": map[string]any{
				"room_b_issues_done": []string{"iss_0002"},
				"room_b_reports":     map[string]any{"iss_0002": "pass(attempt=1)"},
				"room_b_verify_runs": 1,
			},
		})
	}()

	wgB.Wait()
	close(errChB)
	for workerErr := range errChB {
		t.Fatal(workerErr)
	}

	// Verify diamond join unlocked sg_iss_0003.impl after both sg_iss_0001 and sg_iss_0002 completed.
	stBefore3 := mcpCallJSON[engine.GraphStatusResponse](t, orchestrator, "graph_status", map[string]any{
		"run_id": sub.RunID,
	})
	if nodeStatus(t, stBefore3.Nodes, "sg_iss_0001") != "passed" || nodeStatus(t, stBefore3.Nodes, "sg_iss_0002") != "passed" {
		t.Fatalf("expected sg_iss_0001 & sg_iss_0002 auto-completed, got 0001=%s 0002=%s",
			nodeStatus(t, stBefore3.Nodes, "sg_iss_0001"), nodeStatus(t, stBefore3.Nodes, "sg_iss_0002"))
	}
	if nodeStatus(t, stBefore3.Nodes, "sg_iss_0003.impl") != "ready" {
		t.Fatalf("expected sg_iss_0003.impl ready after diamond deps passed, got %s", nodeStatus(t, stBefore3.Nodes, "sg_iss_0003.impl"))
	}

	// Execute sg_iss_0003 with a fresh Room B session.
	c3Impl := mcpCallJSON[engine.NodeClaimResponse](t, orchestrator, "node_claim", map[string]any{
		"run_id": sub.RunID, "node_id": "sg_iss_0003.impl", "agent_id": "worker-b3", "session_id": "sess-room-b-w3",
	})
	assertNoRoomAKeys(t, "sg_iss_0003.impl", c3Impl.Context.StateSlice)
	_ = mcpCallJSON[engine.NodeCompleteResponse](t, orchestrator, "node_complete", map[string]any{
		"run_id": sub.RunID, "node_id": "sg_iss_0003.impl", "lease_id": c3Impl.LeaseID,
		"summary":       "Integrated decoder pipeline",
		"state_updates": map[string]any{"room_b_log": []string{"iss_0003:impl:v1"}},
	})

	c3Ver := mcpCallJSON[engine.NodeClaimResponse](t, orchestrator, "node_claim", map[string]any{
		"run_id": sub.RunID, "node_id": "sg_iss_0003.behavioral_verify", "agent_id": "worker-b3", "session_id": "sess-room-b-w3",
	})
	c3Done := mcpCallJSON[engine.NodeCompleteResponse](t, orchestrator, "node_complete", map[string]any{
		"run_id": sub.RunID, "node_id": "sg_iss_0003.behavioral_verify", "lease_id": c3Ver.LeaseID,
		"summary": "All pipeline behavioral tests passed for iss_0003",
		"state_updates": map[string]any{
			"room_b_issues_done": []string{"iss_0003"},
			"room_b_reports":     map[string]any{"iss_0003": "pass(attempt=1)"},
			"room_b_verify_runs": 1,
		},
	})
	if !slices.Contains(c3Done.NewlyReadyNodes, "full_conformance_verify") {
		t.Fatalf("expected full_conformance_verify ready after integration_join, got %+v", c3Done)
	}

	// Checkpoint + fork rollback smoke test before Stage 5 verification.
	chkResp := mcpCallJSON[engine.GraphCheckpointResponse](t, orchestrator, "graph_checkpoint", map[string]any{
		"run_id": sub.RunID,
		"label":  "pre-stage5-conformance",
	})
	if chkResp.CheckpointID == "" || chkResp.EventSeq <= 0 {
		t.Fatalf("unexpected graph_checkpoint response: %+v", chkResp)
	}

	forkResp := mcpCallJSON[engine.GraphRollbackResponse](t, orchestrator, "graph_rollback", map[string]any{
		"run_id":        sub.RunID,
		"checkpoint_id": chkResp.CheckpointID,
		"mode":          "fork",
		"reason":        "Explore alternative conformance profile without mutating main run",
	})
	if forkResp.RestoredRunID == "" || forkResp.RestoredRunID == sub.RunID {
		t.Fatalf("expected distinct forked run_id, got %+v", forkResp)
	}
	forkStatus := mcpCallJSON[engine.GraphStatusResponse](t, orchestrator, "graph_status", map[string]any{
		"run_id": forkResp.RestoredRunID,
	})
	if forkStatus.Status != "running" || nodeStatus(t, forkStatus.Nodes, "full_conformance_verify") != "ready" {
		t.Fatalf("unexpected forked run status: %+v", forkStatus)
	}

	// Execute full_conformance_verify -> opens release_gate -> resolve via HTTP CSRF endpoint.
	cConf := mcpCallJSON[engine.NodeClaimResponse](t, orchestrator, "node_claim", map[string]any{
		"run_id": sub.RunID, "node_id": "full_conformance_verify", "agent_id": "worker-b-conformance", "session_id": "sess-room-b-conf",
	})
	assertNoRoomAKeys(t, "full_conformance_verify", cConf.Context.StateSlice)
	confDone := mcpCallJSON[engine.NodeCompleteResponse](t, orchestrator, "node_complete", map[string]any{
		"run_id": sub.RunID, "node_id": "full_conformance_verify", "lease_id": cConf.LeaseID,
		"summary":       "100% behavioral conformance suite passed",
		"state_updates": map[string]any{"room_b_verify_runs": 1},
		"artifacts": []map[string]any{
			{"kind": "test_report", "uri_or_path": "reports/full_conformance.json"},
		},
	})
	if confDone.RunStatus != "waiting_gate" || len(confDone.NewlyOpenedGates) != 1 {
		t.Fatalf("expected release_gate opened, got status=%s gates=%v", confDone.RunStatus, confDone.NewlyOpenedGates)
	}
	relGateID := confDone.NewlyOpenedGates[0]

	relGateURL := info.BaseURL + "/api/runs/" + sub.RunID + "/gates/" + relGateID + "/resolve"
	relResp, relBody := doHTTPRequest(t, http.MethodPost, relGateURL, info.Token, info.BaseURL, map[string]any{
		"decision":    "approved",
		"resolved_by": "release-maintainer",
		"comment":     "All clean-room invariants and conformance checks verified.",
	})
	if relResp.StatusCode != http.StatusOK {
		t.Fatalf("release_gate resolve status=%d body=%s", relResp.StatusCode, string(relBody))
	}
	var relGateRes engine.GateResolveResponse
	if err := json.Unmarshal(relBody, &relGateRes); err != nil {
		t.Fatalf("decode release_gate resolve response: %v", err)
	}
	if relGateRes.Status != "approved" || relGateRes.RunStatus != "completed" {
		t.Fatalf("expected release_gate resolution to complete run, got %+v", relGateRes)
	}

	// Verify final main run status and deterministic reduced state.
	finalStatus := mcpCallJSON[engine.GraphStatusResponse](t, orchestrator, "graph_status", map[string]any{
		"run_id": sub.RunID,
	})
	if finalStatus.Status != "completed" {
		t.Fatalf("final main run status = %q, want completed (counts=%+v)", finalStatus.Status, finalStatus.Counts)
	}
	if finalStatus.Counts["pending"] != 0 || finalStatus.Counts["ready"] != 0 ||
		finalStatus.Counts["in_progress"] != 0 || finalStatus.Counts["blocked"] != 0 ||
		finalStatus.Counts["failed"] != 0 {
		t.Fatalf("expected all nodes passed in completed run, counts=%+v", finalStatus.Counts)
	}
	if got := toStringSlice(t, finalStatus.State["room_b_issues_done"]); !slices.Equal(got, []string{"iss_0001", "iss_0002", "iss_0003"}) {
		t.Fatalf("room_b_issues_done = %v, want [iss_0001 iss_0002 iss_0003]", got)
	}
	if got := finalStatus.State["room_b_verify_runs"]; got != float64(5) {
		t.Fatalf("room_b_verify_runs = %v, want 5", got)
	}
	wantReports := map[string]any{
		"iss_0001": "pass(attempt=2)",
		"iss_0002": "pass(attempt=1)",
		"iss_0003": "pass(attempt=1)",
	}
	if !reflect.DeepEqual(finalStatus.State["room_b_reports"], wantReports) {
		t.Fatalf("room_b_reports = %#v, want %#v", finalStatus.State["room_b_reports"], wantReports)
	}

	// -------------------------------------------------------------------------
	// 7. Verify SSE stream monotonic id:<seq> and full lifecycle event coverage
	// -------------------------------------------------------------------------
	sseCol.waitForEvent(t, "run.completed", 5*time.Second)
	sseCancel()
	<-sseCol.doneCh

	frames, streamErr := sseCol.snapshot()
	if streamErr != nil {
		t.Fatalf("SSE stream decode error: %v", streamErr)
	}
	if len(frames) == 0 {
		t.Fatalf("expected non-empty SSE event stream")
	}

	seenTypes := make(map[string]int)
	var prevID int64
	for i, f := range frames {
		if f.ID <= prevID {
			t.Fatalf("SSE event[%d] id=%d is not strictly monotonic after prev=%d (event=%s)", i, f.ID, prevID, f.Event)
		}
		if f.Data.Seq != f.ID {
			t.Fatalf("SSE event[%d] id=%d != data.seq=%d", i, f.ID, f.Data.Seq)
		}
		prevID = f.ID
		seenTypes[f.Event]++
	}

	requiredEvents := []string{
		"run.created",
		"cycle.reopened",
		"gate.opened",
		"gate.resolved",
		"graph.expanded",
		"run.completed",
	}
	for _, wantEv := range requiredEvents {
		if seenTypes[wantEv] == 0 {
			t.Fatalf("SSE stream missing required event %q (observed types: %+v)", wantEv, seenTypes)
		}
	}
	if seenTypes["cycle.reopened"] < 2 {
		t.Fatalf("expected >= 2 cycle.reopened events (firewall + iss_0001), got %d", seenTypes["cycle.reopened"])
	}
	if seenTypes["gate.opened"] != 2 || seenTypes["gate.resolved"] != 2 {
		t.Fatalf("expected 2 gate.opened and 2 gate.resolved events, got opened=%d resolved=%d", seenTypes["gate.opened"], seenTypes["gate.resolved"])
	}
}

func assertNoRoomAKeys(t *testing.T, label string, slice map[string]any) {
	t.Helper()
	for k := range slice {
		if strings.HasPrefix(k, "room_a_") {
			t.Fatalf("%s leaked Room A state key %q in state_slice: %+v", label, k, slice)
		}
	}
}

func nodeStatus(t *testing.T, nodes []engine.NodeView, id string) string {
	t.Helper()
	for _, n := range nodes {
		if n.ID == id {
			return n.Status
		}
	}
	t.Fatalf("node %q not found in status snapshot", id)
	return ""
}

func toStringSlice(t *testing.T, v any) []string {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("expected []any, got %T (%#v)", v, v)
	}
	out := make([]string, len(raw))
	for i, item := range raw {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("element %d expected string, got %T (%#v)", i, item, item)
		}
		out[i] = s
	}
	return out
}
