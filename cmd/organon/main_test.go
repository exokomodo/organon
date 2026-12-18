package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exokomodo/organon/internal/engine"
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
