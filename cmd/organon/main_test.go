package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/exokomodo/organon/internal/engine"
	"github.com/exokomodo/organon/internal/hub"
	"github.com/exokomodo/organon/internal/paths"
	"github.com/exokomodo/organon/internal/store"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRunVersionJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"version", "--json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}

	var got versionInfo
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, stdout.String())
	}
	if got.Version == "" || got.GoVersion == "" {
		t.Fatalf("expected non-empty version fields, got %+v", got)
	}
}

func TestRunDoctorJSON(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "xdg"))
	t.Setenv("ORGANON_DB", "")

	var stdout, stderr bytes.Buffer
	code := run([]string{"doctor", "--json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}

	var got doctorReport
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, stdout.String())
	}
	if got.Status != "ok" {
		t.Fatalf("status = %q, want ok", got.Status)
	}
	if got.Paths.DBPath == "" || got.Paths.HubJSON == "" {
		t.Fatalf("expected resolved DB and HubJSON paths, got %+v", got.Paths)
	}
}

func TestRunUnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"nonexistent"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestCLIEndToEndWorkflowAndErrorEnvelope(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")

	callCLI := func(tool string, payload any, useStdin bool, extraFlags ...string) (int, []byte, string) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		args := []string{"cli", tool, "--db", dbPath}
		args = append(args, extraFlags...)
		var stdin *strings.Reader
		if useStdin {
			stdin = strings.NewReader(string(raw))
		} else {
			args = append(args, "--json", string(raw))
			stdin = strings.NewReader("")
		}
		var stdout, stderr bytes.Buffer
		code := runWithIO(args, stdin, &stdout, &stderr)
		return code, stdout.Bytes(), stderr.String()
	}

	// 1. Structured error check: unbounded cycle returns exit 1 + canonical error JSON envelope.
	code, out, _ := callCLI("graph_submit", map[string]any{
		"graph_id": "bad",
		"title":    "Bad Cycle",
		"nodes": []map[string]any{
			{"id": "a", "kind": "task", "title": "A"},
			{"id": "b", "kind": "task", "title": "B"},
		},
		"edges": []map[string]any{
			{"from": "a", "to": "b", "kind": "depends_on"},
			{"from": "b", "to": "a", "kind": "on_fail"},
		},
	}, false)
	if code != 1 {
		t.Fatalf("expected exit 1 on unbounded cycle, got %d (%s)", code, string(out))
	}
	var errEnv engine.ErrorEnvelope
	if err := json.Unmarshal(out, &errEnv); err != nil {
		t.Fatalf("unmarshal error envelope: %v\n%s", err, string(out))
	}
	if errEnv.Error.Code != engine.ErrUnboundedCycle {
		t.Fatalf("error code = %q, want %s", errEnv.Error.Code, engine.ErrUnboundedCycle)
	}

	// 2. Submit valid graph via stdin.
	code, out, stderr := callCLI("graph_submit", map[string]any{
		"graph_id": "cli-e2e",
		"title":    "CLI End-to-End",
		"state_schema": map[string]any{
			"done_count": map[string]any{"type": "integer", "reducer": "counter_add", "default": 0},
		},
		"nodes": []map[string]any{
			{
				"id":    "build",
				"kind":  "task",
				"title": "Build",
				"validators": []map[string]any{
					{"name": "echo-ok", "kind": "shell", "command": "echo cli-validator-ok"},
				},
			},
			{"id": "review", "kind": "gate", "title": "Human Review"},
			{"id": "ship", "kind": "task", "title": "Ship"},
		},
		"edges": []map[string]any{
			{"from": "build", "to": "review", "kind": "depends_on"},
			{"from": "review", "to": "ship", "kind": "depends_on"},
		},
	}, true)
	if code != 0 {
		t.Fatalf("graph_submit exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}
	var submitResp engine.GraphSubmitResponse
	if err := json.Unmarshal(out, &submitResp); err != nil {
		t.Fatalf("decode submitResp: %v", err)
	}

	// 3. graph_next_work -> node_claim -> node_progress -> node_complete (with --allow-local-validators).
	code, out, stderr = callCLI("graph_next_work", map[string]any{"run_id": submitResp.RunID}, false)
	if code != 0 {
		t.Fatalf("graph_next_work exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}
	var nwResp engine.GraphNextWorkResponse
	if err := json.Unmarshal(out, &nwResp); err != nil || len(nwResp.ReadyWork) != 1 {
		t.Fatalf("next_work = %+v (%v)", nwResp, err)
	}

	code, out, stderr = callCLI("node_claim", map[string]any{
		"run_id":   submitResp.RunID,
		"node_id":  "build",
		"agent_id": "cli-agent",
	}, false)
	if code != 0 {
		t.Fatalf("node_claim exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}
	var claimResp engine.NodeClaimResponse
	if err := json.Unmarshal(out, &claimResp); err != nil {
		t.Fatalf("decode claimResp: %v", err)
	}

	code, _, stderr = callCLI("node_progress", map[string]any{
		"run_id":   submitResp.RunID,
		"node_id":  "build",
		"lease_id": claimResp.LeaseID,
		"percent":  75,
		"summary":  "almost built",
	}, false)
	if code != 0 {
		t.Fatalf("node_progress exit=%d stderr=%s", code, stderr)
	}

	code, out, stderr = callCLI("node_complete", map[string]any{
		"run_id":        submitResp.RunID,
		"node_id":       "build",
		"lease_id":      claimResp.LeaseID,
		"state_updates": map[string]any{"done_count": 1},
	}, false, "--allow-local-validators")
	if code != 0 {
		t.Fatalf("node_complete exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}
	var compResp engine.NodeCompleteResponse
	if err := json.Unmarshal(out, &compResp); err != nil {
		t.Fatalf("decode compResp: %v", err)
	}
	if compResp.RunStatus != "waiting_gate" || len(compResp.NewlyOpenedGates) != 1 {
		t.Fatalf("expected review gate to open, got %+v", compResp)
	}
	if compResp.ValidatorsPassed == nil || !*compResp.ValidatorsPassed {
		t.Fatalf("expected local validator to pass, got %+v", compResp)
	}

	// 4. Checkpoint, resolve gate, complete ship, check events and status.
	code, out, stderr = callCLI("graph_checkpoint", map[string]any{
		"run_id": submitResp.RunID,
		"label":  "at-review-gate",
	}, false)
	if code != 0 {
		t.Fatalf("graph_checkpoint exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}
	var chkResp engine.GraphCheckpointResponse
	if err := json.Unmarshal(out, &chkResp); err != nil {
		t.Fatalf("decode chkResp: %v", err)
	}

	code, out, stderr = callCLI("gate_resolve", map[string]any{
		"run_id":      submitResp.RunID,
		"gate_id":     compResp.NewlyOpenedGates[0],
		"decision":    "approved",
		"resolved_by": "human-op",
	}, false)
	if code != 0 {
		t.Fatalf("gate_resolve exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}

	code, out, stderr = callCLI("node_claim", map[string]any{
		"run_id": submitResp.RunID, "node_id": "ship", "agent_id": "cli-agent",
	}, false)
	if code != 0 {
		t.Fatalf("claim ship exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}
	var shipClaim engine.NodeClaimResponse
	_ = json.Unmarshal(out, &shipClaim)

	code, out, stderr = callCLI("node_complete", map[string]any{
		"run_id": submitResp.RunID, "node_id": "ship", "lease_id": shipClaim.LeaseID,
		"state_updates": map[string]any{"done_count": 1},
	}, false)
	if code != 0 {
		t.Fatalf("complete ship exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}

	code, out, stderr = callCLI("graph_status", map[string]any{"run_id": submitResp.RunID}, false)
	if code != 0 {
		t.Fatalf("graph_status exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}
	var stResp engine.GraphStatusResponse
	_ = json.Unmarshal(out, &stResp)
	if stResp.Status != "completed" || stResp.State["done_count"] != float64(2) {
		t.Fatalf("unexpected final status: %+v", stResp)
	}

	// 5. graph_events returns full monotonic audit log.
	code, out, stderr = callCLI("graph_events", map[string]any{"run_id": submitResp.RunID, "limit": 100}, false)
	if code != 0 {
		t.Fatalf("graph_events exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}
	var evResp engine.GraphEventsResponse
	_ = json.Unmarshal(out, &evResp)
	if len(evResp.Events) < 6 {
		t.Fatalf("expected >= 6 audit events, got %d", len(evResp.Events))
	}

	// 6. graph_rollback (fork) from checkpoint creates a forked waiting_gate run.
	code, out, stderr = callCLI("graph_rollback", map[string]any{
		"run_id":        submitResp.RunID,
		"checkpoint_id": chkResp.CheckpointID,
		"mode":          "fork",
	}, false)
	if code != 0 {
		t.Fatalf("graph_rollback exit=%d stdout=%s stderr=%s", code, string(out), stderr)
	}
	var rbResp engine.GraphRollbackResponse
	_ = json.Unmarshal(out, &rbResp)
	if rbResp.RestoredRunID == "" || rbResp.RestoredRunID == submitResp.RunID {
		t.Fatalf("unexpected fork rollback response: %+v", rbResp)
	}
}

func TestRunMCPStdioSubcommand(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	var stderr bytes.Buffer

	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runWithContext(ctx, []string{"mcp", "--db", dbPath}, c2sR, s2cW, &stderr)
	}()

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "cli-mcp-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &sdkmcp.IOTransport{Reader: s2cR, Writer: c2sW}, nil)
	if err != nil {
		t.Fatalf("connect organon mcp: %v (stderr=%s)", err, stderr.String())
	}

	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != len(engine.ToolNames()) {
		t.Fatalf("ListTools = %d (%v), want %d", len(tools.Tools), err, len(engine.ToolNames()))
	}

	res, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "graph_submit",
		Arguments: map[string]any{
			"graph_id": "cmd-mcp",
			"title":    "Cmd MCP Test",
			"nodes":    []map[string]any{{"id": "a", "kind": "task", "title": "A"}},
			"edges":    []map[string]any{},
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("graph_submit over organon mcp failed: err=%v res=%+v", err, res)
	}

	_ = session.Close()
	_ = c2sW.Close()
	_ = s2cR.Close()
	cancel()

	if code := <-codeCh; code != 0 {
		t.Fatalf("organon mcp exit code = %d, stderr = %s", code, stderr.String())
	}
}

func TestDoctorAndCLIWithLiveHub(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	resolved, err := paths.ResolveDB(dbPath, "")
	if err != nil {
		t.Fatalf("ResolveDB: %v", err)
	}

	st, err := store.Open(resolved.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	svc := engine.New(st, engine.Options{})
	srv, err := hub.NewServer(svc, hub.ServerOptions{
		Paths:   resolved,
		Version: version,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := srv.Start(ctx); err != nil {
		cancel()
		t.Fatalf("hub Start: %v", err)
	}
	defer func() {
		cancel()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	// organon doctor --json reports live hub metadata.
	var docOut, docErr bytes.Buffer
	if code := run([]string{"doctor", "--db", dbPath, "--json"}, &docOut, &docErr); code != 0 {
		t.Fatalf("doctor exit=%d stderr=%s", code, docErr.String())
	}
	var report doctorReport
	if err := json.Unmarshal(docOut.Bytes(), &report); err != nil {
		t.Fatalf("decode doctor report: %v\n%s", err, docOut.String())
	}
	if report.Hub == nil || report.Hub.Status != "ok" || report.Hub.PID != srv.Info().PID {
		t.Fatalf("expected live hub in doctor report, got %+v", report.Hub)
	}

	// organon cli graph_submit populates visualizer_url with base URL + token.
	var cliOut, cliErr bytes.Buffer
	payload := `{"graph_id":"cli-hub","title":"CLI With Hub","nodes":[{"id":"t1","kind":"task","title":"T1"}],"edges":[]}`
	if code := run([]string{"cli", "graph_submit", "--db", dbPath, "--json", payload}, &cliOut, &cliErr); code != 0 {
		t.Fatalf("cli graph_submit exit=%d stdout=%s stderr=%s", code, cliOut.String(), cliErr.String())
	}
	var sub engine.GraphSubmitResponse
	if err := json.Unmarshal(cliOut.Bytes(), &sub); err != nil {
		t.Fatalf("decode cli submit: %v", err)
	}
	if !strings.HasPrefix(sub.VisualizerURL, srv.Info().BaseURL+"/runs/") || !strings.Contains(sub.VisualizerURL, "token="+srv.Info().Token) {
		t.Fatalf("expected tokenized visualizer_url from live hub, got %q", sub.VisualizerURL)
	}
}

func TestCLIFileFlagWithLockedTopologyAndValidators(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "state.db")
	graphFile := filepath.Join(tmpDir, "workflow.json")
	markerFile := filepath.Join(tmpDir, "ok.txt")
	if err := os.WriteFile(markerFile, []byte("ok\n"), 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	rawGraph, err := json.Marshal(map[string]any{
		"graph_id":        "cli-file-locked",
		"title":           "CLI File Locked Workflow",
		"locked_topology": true,
		"nodes": []map[string]any{
			{
				"id":    "check",
				"kind":  "verification",
				"title": "Check Marker",
				"validators": []map[string]any{
					{"name": "marker_exists", "kind": "file_exists", "path": markerFile},
				},
			},
		},
		"edges": []map[string]any{},
	})
	if err != nil {
		t.Fatalf("marshal graph: %v", err)
	}
	if err := os.WriteFile(graphFile, rawGraph, 0o600); err != nil {
		t.Fatalf("write graphFile: %v", err)
	}

	// Conflicting --json and --file/-f returns exit code 2.
	var conflictOut, conflictErr bytes.Buffer
	if code := run([]string{"cli", "graph_submit", "--db", dbPath, "--json", "{}", "--file", graphFile}, &conflictOut, &conflictErr); code != 2 {
		t.Fatalf("conflict exit = %d, want 2 (stderr=%s)", code, conflictErr.String())
	}

	// Missing file returns canonical ERR_INVALID_SCHEMA JSON envelope + exit 1.
	var missOut, missErr bytes.Buffer
	if code := run([]string{"cli", "graph_submit", "--db", dbPath, "-f", filepath.Join(tmpDir, "missing.json")}, &missOut, &missErr); code != 1 {
		t.Fatalf("missing file exit = %d, want 1", code)
	}
	var missEnv engine.ErrorEnvelope
	if err := json.Unmarshal(missOut.Bytes(), &missEnv); err != nil || missEnv.Error.Code != engine.ErrInvalidSchema {
		t.Fatalf("missing file error = %s (%v)", missOut.String(), err)
	}

	// --file submits locked workflow cleanly.
	var subOut, subErr bytes.Buffer
	if code := run([]string{"cli", "graph_submit", "--db", dbPath, "--file", graphFile}, &subOut, &subErr); code != 0 {
		t.Fatalf("--file submit exit = %d stdout=%s stderr=%s", code, subOut.String(), subErr.String())
	}
	var subResp engine.GraphSubmitResponse
	if err := json.Unmarshal(subOut.Bytes(), &subResp); err != nil {
		t.Fatalf("decode submitResp: %v", err)
	}
	if !subResp.LockedTopology {
		t.Fatalf("LockedTopology = false, want true")
	}

	// Subsequent graph_patch via -f must be rejected with ERR_TOPOLOGY_LOCKED.
	patchFile := filepath.Join(tmpDir, "patch.json")
	rawPatch, _ := json.Marshal(map[string]any{
		"run_id": subResp.RunID,
		"operations": []map[string]any{
			{"op": "add_node", "payload": map[string]any{"id": "extra", "kind": "task", "title": "Extra"}},
		},
	})
	if err := os.WriteFile(patchFile, rawPatch, 0o600); err != nil {
		t.Fatalf("write patchFile: %v", err)
	}
	var patchOut, patchErr bytes.Buffer
	if code := run([]string{"cli", "-f", patchFile, "--db", dbPath, "graph_patch"}, &patchOut, &patchErr); code != 1 {
		t.Fatalf("locked graph_patch exit = %d, want 1 (stdout=%s stderr=%s)", code, patchOut.String(), patchErr.String())
	}
	var patchEnv engine.ErrorEnvelope
	if err := json.Unmarshal(patchOut.Bytes(), &patchEnv); err != nil || patchEnv.Error.Code != engine.ErrTopologyLocked {
		t.Fatalf("locked graph_patch envelope = %s (%v)", patchOut.String(), err)
	}
}
