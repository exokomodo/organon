package hub_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/exokomodo/organon/internal/engine"
	"github.com/exokomodo/organon/internal/hub"
	"github.com/exokomodo/organon/internal/reducer"
)

func TestHubEmbeddedWebSPAAndPhase3Routes(t *testing.T) {
	p := testResolvedPaths(t)
	srv, svc := startTestHub(t, p, engine.Options{}, hub.ServerOptions{})
	info := srv.Info()

	sub, err := svc.GraphSubmit(context.Background(), engine.GraphSubmitRequest{
		GraphID: "phase3-web-test",
		Title:   "Phase 3 Web Visualizer Test",
		StateSchema: reducer.Schema{
			"modules": {Type: "array", Reducer: reducer.ReducerAppend, Default: []any{}},
			"score":   {Type: "integer", Reducer: reducer.ReducerCounterAdd, Default: 0},
		},
		InitialState: map[string]any{
			"modules": []any{"core"},
			"score":   1,
		},
		Nodes: []engine.NodeSpec{
			{ID: "impl", Kind: "task", Title: "Implement"},
			{ID: "verify", Kind: "verification", Title: "Verify"},
		},
		Edges: []engine.EdgeSpec{
			{ID: "e_fwd", From: "impl", To: "verify", Kind: "depends_on"},
			{ID: "e_back", From: "verify", To: "impl", Kind: "on_fail", MaxTraversals: intPtr(3)},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}

	// 1. Embedded SPA shell on "/" and "/runs/{run_id}".
	for _, route := range []string{"/", "/runs/" + sub.RunID} {
		resp, body := httpJSONRequest(t, http.MethodGet, info.BaseURL+route, "", "", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status=%d, want 200", route, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Fatalf("GET %s: Content-Type=%q, want text/html; charset=utf-8", route, ct)
		}
		if !strings.Contains(string(body), `/assets/app.js`) || !strings.Contains(string(body), `/assets/styles.css`) {
			t.Fatalf("GET %s: HTML missing asset links: %s", route, string(body))
		}
	}

	// 2. Embedded JS and CSS static assets with exact Content-Types.
	resp, jsBody := httpJSONRequest(t, http.MethodGet, info.BaseURL+"/assets/app.js", "", "", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/javascript; charset=utf-8" || len(jsBody) == 0 {
		t.Fatalf("GET /assets/app.js: status=%d ct=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Type"), len(jsBody))
	}

	resp, cssBody := httpJSONRequest(t, http.MethodGet, info.BaseURL+"/assets/styles.css", "", "", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/css; charset=utf-8" || len(cssBody) == 0 {
		t.Fatalf("GET /assets/styles.css: status=%d ct=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Type"), len(cssBody))
	}

	// 3. Unknown /api/* and missing assets return 404 (not SPA fallback).
	for _, missing := range []string{"/api/does-not-exist", "/assets/missing.js", "/missing.css"} {
		resp, _ = httpJSONRequest(t, http.MethodGet, info.BaseURL+missing, "", "", nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s: status=%d, want 404", missing, resp.StatusCode)
		}
	}

	// 4. GET /api/runs/{run_id}/state returns state_schema reducer metadata + materialized state.
	resp, stateBody := httpJSONRequest(t, http.MethodGet, info.BaseURL+"/api/runs/"+sub.RunID+"/state", "", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /state: status=%d body=%s", resp.StatusCode, string(stateBody))
	}
	var stateView engine.RunStateView
	if err := json.Unmarshal(stateBody, &stateView); err != nil {
		t.Fatalf("unmarshal RunStateView: %v", err)
	}
	if stateView.StateSchema["modules"].Reducer != reducer.ReducerAppend || stateView.StateSchema["score"].Reducer != reducer.ReducerCounterAdd {
		t.Fatalf("unexpected state_schema: %+v", stateView.StateSchema)
	}

	// 5. POST /api/runs/{run_id}/checkpoints enforces CSRF & Origin checks.
	resp, _ = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/checkpoints", "", "", map[string]any{"label": "unauth"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /checkpoints without token: status=%d, want 403", resp.StatusCode)
	}
	resp, _ = httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/checkpoints", info.Token, "https://attacker.example", map[string]any{"label": "evil-origin"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /checkpoints cross-origin: status=%d, want 403", resp.StatusCode)
	}

	// Authorized checkpoint creation succeeds.
	resp, chkBody := httpJSONRequest(t, http.MethodPost, info.BaseURL+"/api/runs/"+sub.RunID+"/checkpoints", info.Token, info.BaseURL, map[string]any{"label": "manual-ui-snap"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /checkpoints authorized: status=%d body=%s", resp.StatusCode, string(chkBody))
	}
	var createdChk engine.GraphCheckpointResponse
	if err := json.Unmarshal(chkBody, &createdChk); err != nil || createdChk.CheckpointID == "" || createdChk.Label != "manual-ui-snap" {
		t.Fatalf("unexpected create checkpoint response: %s (%v)", string(chkBody), err)
	}

	// 6. GET /api/runs/{run_id}/checkpoints/{checkpoint_id} returns full decoded snapshot.
	resp, detailBody := httpJSONRequest(t, http.MethodGet, info.BaseURL+"/api/runs/"+sub.RunID+"/checkpoints/"+createdChk.CheckpointID, "", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /checkpoints/{id}: status=%d body=%s", resp.StatusCode, string(detailBody))
	}
	var detail engine.CheckpointDetailView
	if err := json.Unmarshal(detailBody, &detail); err != nil {
		t.Fatalf("unmarshal CheckpointDetailView: %v", err)
	}
	if detail.Checkpoint.CheckpointID != createdChk.CheckpointID || len(detail.Snapshot.Nodes) != 2 || len(detail.Snapshot.Edges) != 2 {
		t.Fatalf("unexpected checkpoint detail: %+v", detail)
	}
}
