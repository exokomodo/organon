package engine

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestVisualizerURLWithTokenAndGate(t *testing.T) {
	svc, _ := newTestService(t, Options{
		VisualizerBaseURL: "http://127.0.0.1:7742/",
		VisualizerToken:   "secret-tok-123",
	})

	gotRun := svc.visualizerURL("run_1", "")
	if gotRun != "http://127.0.0.1:7742/runs/run_1?token=secret-tok-123" {
		t.Fatalf("visualizerURL(run) = %q", gotRun)
	}

	gotGate := svc.visualizerURL("run_1", "gate_9")
	if gotGate != "http://127.0.0.1:7742/runs/run_1?gate=gate_9&token=secret-tok-123" {
		t.Fatalf("visualizerURL(run, gate) = %q", gotGate)
	}

	svc.SetVisualizer("http://127.0.0.1:9999", "")
	if got := svc.visualizerURL("run_1", "gate_9"); got != "http://127.0.0.1:9999/runs/run_1?gate=gate_9" {
		t.Fatalf("visualizerURL without token = %q", got)
	}
}

func TestReadHelpersPauseResumeOverrideAndSweeper(t *testing.T) {
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var notifications []SweptRunEvents

	svc, _ := newTestService(t, Options{
		VisualizerBaseURL: "http://127.0.0.1:7742",
		VisualizerToken:   "tok-xyz",
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return clock
		},
		OnEvent: func(runID string, seq int64) {
			mu.Lock()
			defer mu.Unlock()
			notifications = append(notifications, SweptRunEvents{RunID: runID, EventSeq: seq})
		},
	})
	ctx := context.Background()

	sub, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID: "ops-test",
		Title:   "Operator Controls",
		Nodes: []NodeSpec{
			{ID: "impl", Kind: "task", Title: "Implement", MaxRetries: intPtr(1)},
			{ID: "verify", Kind: "verification", Title: "Verify", MaxRetries: intPtr(2)},
		},
		Edges: []EdgeSpec{
			{ID: "e_fwd", From: "impl", To: "verify", Kind: "depends_on"},
			{ID: "e_back", From: "verify", To: "impl", Kind: "on_fail", MaxTraversals: intPtr(1)},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}
	if !strings.Contains(sub.VisualizerURL, "?token=tok-xyz") {
		t.Fatalf("expected token in visualizer_url, got %q", sub.VisualizerURL)
	}

	// ListRuns, GetRunState, ListCheckpoints.
	runs, err := svc.ListRuns(ctx)
	if err != nil || len(runs) != 1 || runs[0].RunID != sub.RunID {
		t.Fatalf("ListRuns = %+v (%v)", runs, err)
	}
	stView, err := svc.GetRunState(ctx, sub.RunID)
	if err != nil || stView.RunID != sub.RunID {
		t.Fatalf("GetRunState = %+v (%v)", stView, err)
	}
	chks, err := svc.ListCheckpoints(ctx, sub.RunID)
	if err != nil || len(chks) != 1 || chks[0].Label != "initial" {
		t.Fatalf("ListCheckpoints = %+v (%v)", chks, err)
	}

	// Pause run: next_work returns empty, node_claim is rejected.
	paused, err := svc.SetRunPaused(ctx, SetRunPausedRequest{
		RunID:  sub.RunID,
		Paused: true,
		Actor:  "alice",
		Reason: "inspecting logs",
	})
	if err != nil || paused.Status != "paused" {
		t.Fatalf("SetRunPaused(true) = %+v (%v)", paused, err)
	}
	nw, err := svc.GraphNextWork(ctx, GraphNextWorkRequest{RunID: sub.RunID})
	if err != nil || nw.RunStatus != "paused" || len(nw.ReadyWork) != 0 {
		t.Fatalf("GraphNextWork while paused = %+v (%v)", nw, err)
	}
	if _, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "impl", AgentID: "w1"}); err == nil {
		t.Fatalf("expected NodeClaim to fail while run is paused")
	}

	// Resume run and claim impl.
	resumed, err := svc.SetRunPaused(ctx, SetRunPausedRequest{RunID: sub.RunID, Paused: false, Actor: "alice"})
	if err != nil || resumed.Status != "running" {
		t.Fatalf("SetRunPaused(false) = %+v (%v)", resumed, err)
	}

	claim, err := svc.NodeClaim(ctx, NodeClaimRequest{
		RunID:           sub.RunID,
		NodeID:          "impl",
		AgentID:         "w1",
		LeaseTTLSeconds: 15,
	})
	if err != nil {
		t.Fatalf("NodeClaim: %v", err)
	}

	hasActive, err := svc.HasInProgressNodes(ctx)
	if err != nil || !hasActive {
		t.Fatalf("HasInProgressNodes = %v (%v), want true", hasActive, err)
	}

	// Force-release lease via OverrideNode.
	afterRel, err := svc.OverrideNode(ctx, OverrideNodeRequest{
		RunID:  sub.RunID,
		NodeID: "impl",
		Action: "release_lease",
		Actor:  "alice",
		Reason: "worker hung",
	})
	if err != nil {
		t.Fatalf("OverrideNode(release_lease): %v", err)
	}
	if afterRel.Counts["ready"] != 1 || afterRel.Counts["in_progress"] != 0 {
		t.Fatalf("unexpected counts after release_lease: %+v", afterRel.Counts)
	}

	// Stale lease is now rejected.
	if _, err := svc.NodeProgress(ctx, NodeProgressRequest{
		RunID: sub.RunID, NodeID: "impl", LeaseID: claim.LeaseID, Summary: "stale",
	}); err == nil {
		t.Fatalf("expected stale lease progress to fail after release_lease")
	}

	// Claim again, let lease expire via clock advance, then SweepAllExpiredLeases.
	claim2, err := svc.NodeClaim(ctx, NodeClaimRequest{
		RunID:           sub.RunID,
		NodeID:          "impl",
		AgentID:         "w2",
		LeaseTTLSeconds: 15,
	})
	if err != nil {
		t.Fatalf("NodeClaim 2: %v", err)
	}
	_ = claim2

	mu.Lock()
	clock = clock.Add(20 * time.Second)
	mu.Unlock()

	swept, err := svc.SweepAllExpiredLeases(ctx)
	if err != nil || len(swept) != 1 || swept[0].RunID != sub.RunID {
		t.Fatalf("SweepAllExpiredLeases = %+v (%v)", swept, err)
	}

	// Because attempt == max_retries (2/2), impl transitioned to failed. Override retry brings it back to ready.
	detail, err := svc.GetNodeDetail(ctx, sub.RunID, "impl")
	if err != nil || detail.Node.Status != "failed" || len(detail.Attempts) != 2 {
		t.Fatalf("GetNodeDetail after expiry = %+v (%v)", detail, err)
	}

	afterRetry, err := svc.OverrideNode(ctx, OverrideNodeRequest{
		RunID:  sub.RunID,
		NodeID: "impl",
		Action: "retry",
		Actor:  "alice",
		Reason: "try again",
	})
	if err != nil || afterRetry.Counts["ready"] != 1 || afterRetry.Status != "running" {
		t.Fatalf("OverrideNode(retry) = %+v (%v)", afterRetry, err)
	}

	// Bump cycle budget on e_back.
	afterBump, err := svc.OverrideNode(ctx, OverrideNodeRequest{
		RunID:       sub.RunID,
		NodeID:      "verify",
		Action:      "bump_budget",
		EdgeID:      "e_back",
		ExtraBudget: 2,
		Actor:       "alice",
	})
	if err != nil {
		t.Fatalf("OverrideNode(bump_budget): %v", err)
	}
	if len(afterBump.ActiveCycles) != 1 || afterBump.ActiveCycles[0].MaxTraversals != 3 {
		t.Fatalf("expected e_back max_traversals=3, got %+v", afterBump.ActiveCycles)
	}

	mu.Lock()
	notifCount := len(notifications)
	mu.Unlock()
	if notifCount == 0 {
		t.Fatalf("expected OnEvent notifications to fire")
	}
}
