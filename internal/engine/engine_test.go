package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/exokomodo/organon/internal/reducer"
	"github.com/exokomodo/organon/internal/store"
)

func intPtr(v int) *int       { return &v }
func int64Ptr(v int64) *int64 { return &v }

func newTestService(t *testing.T, opts Options) (*Service, *store.Store) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(st, opts), st
}

func assertErrorCode(t *testing.T, err error, wantCode string) *Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %s, got nil", wantCode)
	}
	engErr, ok := AsError(err)
	if !ok {
		t.Fatalf("expected *engine.Error (%s), got %T: %v", wantCode, err, err)
	}
	if engErr.Code != wantCode {
		t.Fatalf("error code = %s (%s), want %s", engErr.Code, engErr.Message, wantCode)
	}
	return engErr
}

func TestCycleValidationTarjanSCC(t *testing.T) {
	svc, _ := newTestService(t, Options{})
	ctx := context.Background()

	tests := []struct {
		name      string
		nodes     []NodeSpec
		edges     []EdgeSpec
		wantErr   string
		pathCheck string
	}{
		{
			name: "unbounded 1-node self loop",
			nodes: []NodeSpec{
				{ID: "a", Kind: "task", Title: "A"},
			},
			edges: []EdgeSpec{
				{ID: "e1", From: "a", To: "a", Kind: "on_fail"},
			},
			wantErr:   ErrUnboundedCycle,
			pathCheck: "a -> a",
		},
		{
			name: "unbounded 2-node cycle",
			nodes: []NodeSpec{
				{ID: "impl", Kind: "task", Title: "Impl"},
				{ID: "verify", Kind: "verification", Title: "Verify"},
			},
			edges: []EdgeSpec{
				{ID: "e1", From: "impl", To: "verify", Kind: "depends_on"},
				{ID: "e2", From: "verify", To: "impl", Kind: "on_fail"},
			},
			wantErr:   ErrUnboundedCycle,
			pathCheck: "impl -> verify -> impl",
		},
		{
			name: "nested unbounded inner cycle inside bounded outer cycle",
			nodes: []NodeSpec{
				{ID: "a", Kind: "task", Title: "A"},
				{ID: "b", Kind: "task", Title: "B"},
				{ID: "c", Kind: "verification", Title: "C"},
			},
			edges: []EdgeSpec{
				{ID: "e_ab", From: "a", To: "b", Kind: "depends_on"},
				{ID: "e_bc", From: "b", To: "c", Kind: "depends_on"},
				{ID: "e_ca", From: "c", To: "a", Kind: "on_fail", MaxTraversals: intPtr(3)},
				{ID: "e_cb", From: "c", To: "b", Kind: "on_fail"}, // missing max_traversals!
			},
			wantErr:   ErrUnboundedCycle,
			pathCheck: "b -> c -> b",
		},
		{
			name: "cycle node with max_retries=0 rejected",
			nodes: []NodeSpec{
				{ID: "impl", Kind: "task", Title: "Impl", MaxRetries: intPtr(0)},
				{ID: "verify", Kind: "verification", Title: "Verify"},
			},
			edges: []EdgeSpec{
				{ID: "e1", From: "impl", To: "verify", Kind: "depends_on"},
				{ID: "e2", From: "verify", To: "impl", Kind: "on_fail", MaxTraversals: intPtr(2)},
			},
			wantErr:   ErrUnboundedCycle,
			pathCheck: "impl",
		},
		{
			name: "invalid condition syntax rejected",
			nodes: []NodeSpec{
				{ID: "a", Kind: "task", Title: "A"},
				{ID: "b", Kind: "task", Title: "B"},
			},
			edges: []EdgeSpec{
				{ID: "e1", From: "a", To: "b", Kind: "conditional", Condition: "exec('boom')"},
			},
			wantErr: ErrInvalidCondition,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
				GraphID: "g_cycle",
				Title:   tc.name,
				Nodes:   tc.nodes,
				Edges:   tc.edges,
			})
			engErr := assertErrorCode(t, err, tc.wantErr)
			if tc.pathCheck != "" && !strings.Contains(engErr.Message, tc.pathCheck) {
				t.Fatalf("error message %q does not mention %q", engErr.Message, tc.pathCheck)
			}
		})
	}
}

func TestBoundedCycleResetAttemptHistoryAndEscalationGate(t *testing.T) {
	svc, st := newTestService(t, Options{})
	ctx := context.Background()

	sub, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID: "verify-loop",
		Title:   "Bounded Verification Loop",
		StateSchema: reducer.Schema{
			"attempts_log": {Type: "array", Reducer: reducer.ReducerAppend, Default: []any{}},
		},
		Nodes: []NodeSpec{
			{ID: "impl", Kind: "task", Title: "Implement", MaxRetries: intPtr(5)},
			{ID: "verify", Kind: "verification", Title: "Verify", MaxRetries: intPtr(5)},
			{ID: "escalate", Kind: "gate", Title: "Escalate to Human", Description: "Cycle exhausted"},
			{ID: "done", Kind: "task", Title: "Done"},
		},
		Edges: []EdgeSpec{
			{ID: "e_impl_verify", From: "impl", To: "verify", Kind: "depends_on"},
			{ID: "e_verify_fail", From: "verify", To: "impl", Kind: "on_fail", MaxTraversals: intPtr(2)},
			{ID: "e_verify_escalate", From: "verify", To: "escalate", Kind: "conditional", Condition: "edge.budget_exhausted == true"},
			{ID: "e_verify_pass", From: "verify", To: "done", Kind: "on_pass"},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}
	if len(sub.CyclesDetected) != 1 || sub.CyclesDetected[0].MaxTraversals != 2 {
		t.Fatalf("cycles_detected = %+v", sub.CyclesDetected)
	}
	if !reflect.DeepEqual(sub.ReadyNodes, []string{"impl"}) {
		t.Fatalf("ready_nodes = %v, want [impl]", sub.ReadyNodes)
	}

	// Run 2 failing iterations that re-open impl -> verify, then a 3rd failure that exhausts max_traversals=2.
	for iter := 1; iter <= 3; iter++ {
		claimImpl, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "impl", AgentID: "worker-1"})
		if err != nil {
			t.Fatalf("iter %d claim impl: %v", iter, err)
		}
		if iter > 1 {
			if claimImpl.Context.FailureContext == nil || claimImpl.Context.FailureContext["from_node"] != "verify" {
				t.Fatalf("iter %d expected _failure_context from verify, got %+v", iter, claimImpl.Context.FailureContext)
			}
		}
		if _, err := svc.NodeComplete(ctx, NodeCompleteRequest{
			RunID:        sub.RunID,
			NodeID:       "impl",
			LeaseID:      claimImpl.LeaseID,
			Summary:      "impl attempt",
			StateUpdates: map[string]any{"attempts_log": []any{iter}},
		}); err != nil {
			t.Fatalf("iter %d complete impl: %v", iter, err)
		}

		claimVerify, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "verify", AgentID: "worker-2"})
		if err != nil {
			t.Fatalf("iter %d claim verify: %v", iter, err)
		}
		failResp, err := svc.NodeFail(ctx, NodeFailRequest{
			RunID:        sub.RunID,
			NodeID:       "verify",
			LeaseID:      claimVerify.LeaseID,
			ErrorSummary: "diff mismatch",
			FailureClass: "diff_mismatch",
			Diagnostics:  map[string]any{"iter": iter},
		})
		if err != nil {
			t.Fatalf("iter %d fail verify: %v", iter, err)
		}

		if iter <= 2 {
			if failResp.BudgetExhausted {
				t.Fatalf("iter %d unexpectedly exhausted budget", iter)
			}
			if failResp.CycleTriggered == nil || failResp.CycleTriggered.TraversalCount != iter {
				t.Fatalf("iter %d cycle_triggered = %+v", iter, failResp.CycleTriggered)
			}
			if !reflect.DeepEqual(failResp.CycleTriggered.ResetNodes, []string{"impl", "verify"}) {
				t.Fatalf("iter %d reset_nodes = %v", iter, failResp.CycleTriggered.ResetNodes)
			}
		} else {
			if !failResp.BudgetExhausted {
				t.Fatalf("iter 3 expected budget_exhausted=true")
			}
			if len(failResp.NewlyOpenedGates) != 1 {
				t.Fatalf("iter 3 expected escalation gate to open, got %v", failResp.NewlyOpenedGates)
			}
			if failResp.RunStatus != "waiting_gate" {
				t.Fatalf("iter 3 run_status = %q, want waiting_gate", failResp.RunStatus)
			}
		}
	}

	// Verify immutable node_attempts preserved all 3 attempts on both impl and verify.
	if err := st.WithTx(ctx, func(tx *store.Tx) error {
		implAttempts, err := tx.ListNodeAttempts(ctx, sub.RunID, "impl")
		if err != nil {
			return err
		}
		verifyAttempts, err := tx.ListNodeAttempts(ctx, sub.RunID, "verify")
		if err != nil {
			return err
		}
		if len(implAttempts) != 3 || len(verifyAttempts) != 3 {
			t.Fatalf("expected 3 preserved attempts each, got impl=%d verify=%d", len(implAttempts), len(verifyAttempts))
		}
		return nil
	}); err != nil {
		t.Fatalf("check attempts: %v", err)
	}
}

func TestMaxTotalStepsSafetyFuse(t *testing.T) {
	svc, _ := newTestService(t, Options{})
	ctx := context.Background()

	sub, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID:       "fuse-test",
		Title:         "Run Step Fuse",
		MaxTotalSteps: 2,
		Nodes: []NodeSpec{
			{ID: "n1", Kind: "task", Title: "N1"},
			{ID: "n2", Kind: "task", Title: "N2"},
			{ID: "n3", Kind: "task", Title: "N3"},
		},
		Edges: []EdgeSpec{
			{From: "n1", To: "n2", Kind: "depends_on"},
			{From: "n2", To: "n3", Kind: "depends_on"},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}

	for _, id := range []string{"n1", "n2"} {
		cl, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: id, AgentID: "w1"})
		if err != nil {
			t.Fatalf("claim %s: %v", id, err)
		}
		if _, err := svc.NodeComplete(ctx, NodeCompleteRequest{RunID: sub.RunID, NodeID: id, LeaseID: cl.LeaseID}); err != nil {
			t.Fatalf("complete %s: %v", id, err)
		}
	}

	// Step 3 must trip max_total_steps fuse.
	_, err = svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "n3", AgentID: "w1"})
	assertErrorCode(t, err, ErrCycleBudgetExhausted)
}

func TestNativeIsolationPolicyCutSetsTaintAndStateSlices(t *testing.T) {
	svc, _ := newTestService(t, Options{})
	ctx := context.Background()

	policy := &IsolationPolicy{
		DisjointSessionCompartments: [][]string{{"room_a", "room_b"}},
		RequiredCutSets: []CutSetRule{
			{From: "room_a", To: "room_b", Via: StringOrSlice{"firewall"}},
		},
	}

	// 1. Cut-set bypass rejected at graph_submit.
	_, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID:         "bypass",
		Title:           "Bypass Test",
		IsolationPolicy: policy,
		Nodes: []NodeSpec{
			{ID: "a1", Kind: "task", Title: "Room A", Compartment: "room_a"},
			{ID: "b1", Kind: "task", Title: "Room B", Compartment: "room_b"},
		},
		Edges: []EdgeSpec{
			{From: "a1", To: "b1", Kind: "depends_on"},
		},
	})
	assertErrorCode(t, err, ErrIsolationViolation)

	// 2. Valid graph with firewall barrier accepted.
	sub, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID:         "clean-room",
		Title:           "Clean Room Pipeline",
		IsolationPolicy: policy,
		StateSchema: reducer.Schema{
			"room_a_raw":   {Type: "string", Reducer: reducer.ReducerLastWriteVersioned, Default: "secret_asm"},
			"room_b_clean": {Type: "string", Reducer: reducer.ReducerLastWriteVersioned, Default: "public_spec"},
		},
		Nodes: []NodeSpec{
			{
				ID:          "analyze",
				Kind:        "task",
				Title:       "Analyze Binary",
				Compartment: "room_a",
				ReadsState:  []string{"room_a_raw"},
				WritesState: []string{"room_a_raw"},
			},
			{
				ID:          "sanitize",
				Kind:        "task",
				Title:       "Firewall Sanitize",
				Compartment: "firewall",
				ReadsState:  []string{"room_a_raw", "room_b_clean"},
				WritesState: []string{"room_b_clean"},
			},
			{
				ID:          "implement",
				Kind:        "task",
				Title:       "Clean-Room Implement",
				Compartment: "room_b",
				ReadsState:  []string{"room_b_clean"},
				WritesState: []string{"room_b_clean"},
			},
		},
		Edges: []EdgeSpec{
			{ID: "e1", From: "analyze", To: "sanitize", Kind: "depends_on"},
			{ID: "e2", From: "sanitize", To: "implement", Kind: "depends_on"},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit clean-room: %v", err)
	}

	// 3. Cut-set bypass rejected at graph_patch and graph_expand as well.
	_, err = svc.GraphPatch(ctx, GraphPatchRequest{
		RunID: sub.RunID,
		Operations: []PatchOperation{
			{Op: "add_edge", Payload: json.RawMessage(`{"id":"e_bypass","from":"analyze","to":"implement","kind":"depends_on"}`)},
		},
	})
	assertErrorCode(t, err, ErrIsolationViolation)

	_, err = svc.GraphExpand(ctx, GraphExpandRequest{
		RunID:        sub.RunID,
		ParentNodeID: "analyze",
		Nodes:        []NodeSpec{{ID: "leak", Kind: "task", Title: "Leak", Compartment: "room_b"}},
		Edges:        []EdgeSpec{{From: "analyze", To: "leak", Kind: "depends_on"}},
	})
	assertErrorCode(t, err, ErrIsolationViolation)

	// 4. Claiming room_a node without session_id is rejected.
	_, err = svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "analyze", AgentID: "agent-a"})
	assertErrorCode(t, err, ErrIsolationViolation)

	// 5. Claim analyze with sess-a, verify reads_state redaction, verify writes_state enforcement.
	claimA, err := svc.NodeClaim(ctx, NodeClaimRequest{
		RunID:     sub.RunID,
		NodeID:    "analyze",
		AgentID:   "agent-a",
		SessionID: "sess-a",
	})
	if err != nil {
		t.Fatalf("claim analyze: %v", err)
	}
	if _, leaked := claimA.Context.StateSlice["room_b_clean"]; leaked {
		t.Fatalf("reads_state leaked room_b_clean to analyze: %+v", claimA.Context.StateSlice)
	}
	if claimA.Context.StateSlice["room_a_raw"] != "secret_asm" {
		t.Fatalf("expected room_a_raw in analyze state_slice, got %+v", claimA.Context.StateSlice)
	}

	// Attempt to write disallowed key room_b_clean from analyze -> ERR_ISOLATION_VIOLATION.
	_, err = svc.NodeComplete(ctx, NodeCompleteRequest{
		RunID:        sub.RunID,
		NodeID:       "analyze",
		LeaseID:      claimA.LeaseID,
		StateUpdates: map[string]any{"room_b_clean": "tainted!"},
	})
	assertErrorCode(t, err, ErrIsolationViolation)

	// Allowed write succeeds.
	if _, err := svc.NodeComplete(ctx, NodeCompleteRequest{
		RunID:        sub.RunID,
		NodeID:       "analyze",
		LeaseID:      claimA.LeaseID,
		StateUpdates: map[string]any{"room_a_raw": "analyzed_ir"},
	}); err != nil {
		t.Fatalf("complete analyze: %v", err)
	}

	// Complete firewall node.
	claimFW, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "sanitize", AgentID: "agent-fw", SessionID: "sess-fw"})
	if err != nil {
		t.Fatalf("claim sanitize: %v", err)
	}
	if _, err := svc.NodeComplete(ctx, NodeCompleteRequest{
		RunID:        sub.RunID,
		NodeID:       "sanitize",
		LeaseID:      claimFW.LeaseID,
		StateUpdates: map[string]any{"room_b_clean": "sanitized_spec_v1"},
	}); err != nil {
		t.Fatalf("complete sanitize: %v", err)
	}

	// 6. Tainted sess-a tries to access room_b via graph_next_work or node_claim -> ERR_CLEAN_ROOM_TAINT_VIOLATION.
	_, err = svc.GraphNextWork(ctx, GraphNextWorkRequest{RunID: sub.RunID, SessionID: "sess-a", Compartment: "room_b"})
	assertErrorCode(t, err, ErrCleanRoomTaintViolation)

	_, err = svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "implement", AgentID: "agent-a", SessionID: "sess-a"})
	assertErrorCode(t, err, ErrCleanRoomTaintViolation)

	// Unfiltered graph_next_work for sess-a hides room_b work automatically.
	nwTainted, err := svc.GraphNextWork(ctx, GraphNextWorkRequest{RunID: sub.RunID, SessionID: "sess-a"})
	if err != nil {
		t.Fatalf("GraphNextWork(sess-a): %v", err)
	}
	if len(nwTainted.ReadyWork) != 0 {
		t.Fatalf("expected tainted session to see 0 ready work in room_b, got %+v", nwTainted.ReadyWork)
	}

	// 7. Fresh sess-b claims implement and sees ONLY room_b_clean (room_a_raw redacted).
	claimB, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "implement", AgentID: "agent-b", SessionID: "sess-b"})
	if err != nil {
		t.Fatalf("claim implement with clean sess-b: %v", err)
	}
	if _, leaked := claimB.Context.StateSlice["room_a_raw"]; leaked {
		t.Fatalf("room_a_raw leaked to room_b: %+v", claimB.Context.StateSlice)
	}
	if claimB.Context.StateSlice["room_b_clean"] != "sanitized_spec_v1" {
		t.Fatalf("expected sanitized_spec_v1, got %+v", claimB.Context.StateSlice)
	}
}

func TestExpandPatchCheckpointsRollbackAndReplayEquivalence(t *testing.T) {
	svc, _ := newTestService(t, Options{})
	ctx := context.Background()

	sub, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID: "expand-rollback",
		Title:   "Expand and Rollback",
		StateSchema: reducer.Schema{
			"steps":   {Type: "array", Reducer: reducer.ReducerAppend},
			"counter": {Type: "integer", Reducer: reducer.ReducerCounterAdd},
		},
		Nodes: []NodeSpec{
			{ID: "discover", Kind: "subgraph", Title: "Discover"},
			{ID: "join_all", Kind: "join", Title: "Join"},
		},
		Edges: []EdgeSpec{
			{ID: "e_disc_join", From: "discover", To: "join_all", Kind: "depends_on"},
		},
		IdempotencyKey: "submit-idem-1",
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}

	// Idempotent replay of graph_submit returns identical run_id.
	subReplay, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID:        "expand-rollback",
		Title:          "Expand and Rollback",
		Nodes:          []NodeSpec{{ID: "discover", Kind: "subgraph", Title: "Discover"}},
		IdempotencyKey: "submit-idem-1",
	})
	if err != nil || subReplay.RunID != sub.RunID {
		t.Fatalf("submit idempotency replay mismatch: got %+v (%v)", subReplay, err)
	}

	// Expand discover into child_1 -> child_2 wired to join_all.
	exp, err := svc.GraphExpand(ctx, GraphExpandRequest{
		RunID:            sub.RunID,
		ParentNodeID:     "discover",
		ExpectedRevision: intPtr(sub.Revision),
		Nodes: []NodeSpec{
			{ID: "child_1", Kind: "task", Title: "Child 1"},
			{ID: "child_2", Kind: "task", Title: "Child 2"},
		},
		Edges: []EdgeSpec{
			{ID: "e_c1_c2", From: "child_1", To: "child_2", Kind: "depends_on"},
		},
		WireExitTo: []EdgeSpec{
			{ID: "e_c2_join", From: "child_2", To: "join_all", Kind: "depends_on"},
		},
		StateSchemaAdditions: reducer.Schema{
			"tags": {Type: "array", Reducer: reducer.ReducerSetUnion},
		},
	})
	if err != nil {
		t.Fatalf("GraphExpand: %v", err)
	}
	if !reflect.DeepEqual(exp.AddedNodes, []string{"child_1", "child_2"}) {
		t.Fatalf("added_nodes = %v", exp.AddedNodes)
	}

	// Stale expected_revision must fail with ERR_REVISION_CONFLICT.
	_, err = svc.GraphPatch(ctx, GraphPatchRequest{
		RunID:            sub.RunID,
		ExpectedRevision: intPtr(1),
		Operations:       []PatchOperation{{Op: "update_node", Payload: json.RawMessage(`{"id":"child_2","priority":10}`)}},
	})
	assertErrorCode(t, err, ErrRevisionConflict)

	// Take manual checkpoint before executing child_1.
	chkBefore, err := svc.GraphCheckpoint(ctx, GraphCheckpointRequest{RunID: sub.RunID, Label: "before-c1"})
	if err != nil {
		t.Fatalf("GraphCheckpoint: %v", err)
	}

	// Execute child_1 with idempotency_key and verify replay does NOT double-apply counter_add/append!
	cl1, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "child_1", AgentID: "w1", IdempotencyKey: "claim-c1"})
	if err != nil {
		t.Fatalf("claim child_1: %v", err)
	}
	cl1Replay, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "child_1", AgentID: "w1", IdempotencyKey: "claim-c1"})
	if err != nil || cl1Replay.LeaseID != cl1.LeaseID {
		t.Fatalf("claim idempotency mismatch: %+v (%v)", cl1Replay, err)
	}

	comp1, err := svc.NodeComplete(ctx, NodeCompleteRequest{
		RunID:          sub.RunID,
		NodeID:         "child_1",
		LeaseID:        cl1.LeaseID,
		StateUpdates:   map[string]any{"steps": []any{"c1"}, "counter": 5, "tags": []any{"b", "a"}},
		IdempotencyKey: "comp-c1",
	})
	if err != nil {
		t.Fatalf("complete child_1: %v", err)
	}
	comp1Replay, err := svc.NodeComplete(ctx, NodeCompleteRequest{
		RunID:          sub.RunID,
		NodeID:         "child_1",
		LeaseID:        cl1.LeaseID,
		StateUpdates:   map[string]any{"steps": []any{"c1"}, "counter": 5, "tags": []any{"b", "a"}},
		IdempotencyKey: "comp-c1",
	})
	if err != nil || comp1Replay.EventSeq != comp1.EventSeq {
		t.Fatalf("complete idempotency mismatch: %+v (%v)", comp1Replay, err)
	}

	// Capture live state right after child_1 completed (for event-seq replay equivalence check).
	liveAfterC1, err := svc.GraphStatus(ctx, GraphStatusRequest{RunID: sub.RunID})
	if err != nil {
		t.Fatalf("GraphStatus after c1: %v", err)
	}
	if liveAfterC1.State["counter"] != float64(5) {
		t.Fatalf("counter = %#v, want 5 (idempotency must not double-apply)", liveAfterC1.State["counter"])
	}

	// Claim and complete child_2 so state diverges further, and leave join_all claimed to test lease revocation.
	cl2, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "child_2", AgentID: "w1"})
	if err != nil {
		t.Fatalf("claim child_2: %v", err)
	}
	if _, err := svc.NodeComplete(ctx, NodeCompleteRequest{
		RunID:        sub.RunID,
		NodeID:       "child_2",
		LeaseID:      cl2.LeaseID,
		StateUpdates: map[string]any{"steps": []any{"c2"}, "counter": 10},
	}); err != nil {
		t.Fatalf("complete child_2: %v", err)
	}

	// subgraph discover should have auto-completed, unlocking join_all.
	clJoin, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "join_all", AgentID: "w1"})
	if err != nil {
		t.Fatalf("claim join_all: %v", err)
	}

	// 1. Fork rollback via target_event_seq = comp1.EventSeq -> assert replay equivalence with liveAfterC1!
	forkResp, err := svc.GraphRollback(ctx, GraphRollbackRequest{
		RunID:          sub.RunID,
		TargetEventSeq: int64Ptr(comp1.EventSeq),
		Mode:           "fork",
		Reason:         "explore alternative c2",
	})
	if err != nil {
		t.Fatalf("GraphRollback(fork): %v", err)
	}
	if forkResp.RestoredRunID == sub.RunID {
		t.Fatalf("fork should create a new run_id")
	}
	forkStatus, err := svc.GraphStatus(ctx, GraphStatusRequest{RunID: forkResp.RestoredRunID})
	if err != nil {
		t.Fatalf("GraphStatus(fork): %v", err)
	}
	if !reflect.DeepEqual(forkStatus.State, liveAfterC1.State) {
		t.Fatalf("replay equivalence mismatch: fork state = %#v, live after c1 = %#v", forkStatus.State, liveAfterC1.State)
	}

	// 2. In-place rollback to chkBefore -> revokes clJoin lease and restores pre-c1 state while preserving events!
	eventsBefore, err := svc.GraphEvents(ctx, GraphEventsRequest{RunID: sub.RunID, Limit: 500})
	if err != nil {
		t.Fatalf("GraphEvents: %v", err)
	}

	rbResp, err := svc.GraphRollback(ctx, GraphRollbackRequest{
		RunID:        sub.RunID,
		CheckpointID: chkBefore.CheckpointID,
		Mode:         "in_place",
		Reason:       "rewind to before-c1",
	})
	if err != nil {
		t.Fatalf("GraphRollback(in_place): %v", err)
	}
	if !reflect.DeepEqual(rbResp.RevokedLeases, []string{clJoin.LeaseID}) {
		t.Fatalf("revoked_leases = %v, want [%s]", rbResp.RevokedLeases, clJoin.LeaseID)
	}

	afterStatus, err := svc.GraphStatus(ctx, GraphStatusRequest{RunID: sub.RunID})
	if err != nil {
		t.Fatalf("GraphStatus after in_place rollback: %v", err)
	}
	if afterStatus.State["counter"] != float64(0) {
		t.Fatalf("counter after rollback = %#v, want 0", afterStatus.State["counter"])
	}

	eventsAfter, err := svc.GraphEvents(ctx, GraphEventsRequest{RunID: sub.RunID, Limit: 500})
	if err != nil {
		t.Fatalf("GraphEvents after rollback: %v", err)
	}
	if len(eventsAfter.Events) != len(eventsBefore.Events)+1 {
		t.Fatalf("events must be append-only: before=%d after=%d", len(eventsBefore.Events), len(eventsAfter.Events))
	}
}

func TestLeaseExpirationFencingAndConcurrentClaimRace(t *testing.T) {
	nowMu := sync.Mutex{}
	curTime := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	svc, _ := newTestService(t, Options{
		Now: func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return curTime
		},
	})
	ctx := context.Background()

	sub, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID: "lease-race",
		Title:   "Lease and Concurrency Test",
		Nodes: []NodeSpec{
			{ID: "work", Kind: "task", Title: "Parallel Claim Target", MaxRetries: intPtr(3)},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}

	// 16 concurrent goroutines race NodeClaim on the same ready node: strictly 1 winner!
	const workers = 16
	var winners atomic.Int32
	var notReady atomic.Int32
	var winningLease string
	var winMu sync.Mutex
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			res, claimErr := svc.NodeClaim(ctx, NodeClaimRequest{
				RunID:           sub.RunID,
				NodeID:          "work",
				AgentID:         "worker",
				LeaseTTLSeconds: 30,
			})
			if claimErr == nil {
				winners.Add(1)
				winMu.Lock()
				winningLease = res.LeaseID
				winMu.Unlock()
				return
			}
			if engErr, ok := AsError(claimErr); ok && engErr.Code == ErrNodeNotReady {
				notReady.Add(1)
				return
			}
			t.Errorf("goroutine %d unexpected error: %v", idx, claimErr)
		}(i)
	}
	wg.Wait()

	if winners.Load() != 1 || notReady.Load() != workers-1 {
		t.Fatalf("winners=%d notReady=%d, want 1 and %d", winners.Load(), notReady.Load(), workers-1)
	}

	// Heartbeat and progress succeed with active lease.
	if _, err := svc.NodeHeartbeat(ctx, NodeHeartbeatRequest{
		RunID: sub.RunID, NodeID: "work", LeaseID: winningLease, ExtendSeconds: 30,
	}); err != nil {
		t.Fatalf("NodeHeartbeat: %v", err)
	}
	if _, err := svc.NodeProgress(ctx, NodeProgressRequest{
		RunID: sub.RunID, NodeID: "work", LeaseID: winningLease, Percent: intPtr(50), Summary: "halfway",
		LogEntry: &LogEntry{Level: "info", Message: "making progress"},
	}); err != nil {
		t.Fatalf("NodeProgress: %v", err)
	}

	// Wrong lease fails with ERR_LEASE_MISMATCH.
	_, err = svc.NodeHeartbeat(ctx, NodeHeartbeatRequest{RunID: sub.RunID, NodeID: "work", LeaseID: "lease_fake"})
	assertErrorCode(t, err, ErrLeaseMismatch)

	// Advance clock past lease expiry (defaultLeaseTTL = 120s refreshed by NodeProgress).
	nowMu.Lock()
	curTime = curTime.Add(5 * time.Minute)
	nowMu.Unlock()

	// Stale lease mutation fails with ERR_LEASE_EXPIRED and requeues node to ready.
	_, err = svc.NodeComplete(ctx, NodeCompleteRequest{RunID: sub.RunID, NodeID: "work", LeaseID: winningLease})
	assertErrorCode(t, err, ErrLeaseExpired)

	// New worker can now claim attempt 2.
	cl2, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "work", AgentID: "worker-2"})
	if err != nil {
		t.Fatalf("second claim after lease expiry: %v", err)
	}
	if cl2.Attempt != 2 {
		t.Fatalf("attempt = %d, want 2", cl2.Attempt)
	}
}

func TestReplaceReducerConcurrentConflict(t *testing.T) {
	svc, _ := newTestService(t, Options{})
	ctx := context.Background()

	sub, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID: "replace-conflict",
		Title:   "Replace Conflict Check",
		StateSchema: reducer.Schema{
			"owner": {Type: "string", Reducer: reducer.ReducerReplace},
		},
		Nodes: []NodeSpec{
			{ID: "p1", Kind: "task", Title: "Parallel 1"},
			{ID: "p2", Kind: "task", Title: "Parallel 2"},
			{ID: "seq", Kind: "task", Title: "Sequential After P1"},
		},
		Edges: []EdgeSpec{
			{From: "p1", To: "seq", Kind: "depends_on"},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}

	c1, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "p1", AgentID: "w1"})
	if err != nil {
		t.Fatalf("claim p1: %v", err)
	}
	c2, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "p2", AgentID: "w2"})
	if err != nil {
		t.Fatalf("claim p2: %v", err)
	}
	if _, err := svc.NodeComplete(ctx, NodeCompleteRequest{
		RunID: sub.RunID, NodeID: "p1", LeaseID: c1.LeaseID,
		StateUpdates: map[string]any{"owner": "p1"},
	}); err != nil {
		t.Fatalf("complete p1: %v", err)
	}

	// Parallel node p2 writing same replace key without expected_revision -> ERR_STATE_CONFLICT.
	_, err = svc.NodeComplete(ctx, NodeCompleteRequest{
		RunID: sub.RunID, NodeID: "p2", LeaseID: c2.LeaseID,
		StateUpdates: map[string]any{"owner": "p2"},
	})
	assertErrorCode(t, err, ErrStateConflict)

	// Sequential descendant seq (p1 -> seq) writing replace key succeeds without expected_revision.
	cSeq, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "seq", AgentID: "w1"})
	if err != nil {
		t.Fatalf("claim seq: %v", err)
	}
	if _, err := svc.NodeComplete(ctx, NodeCompleteRequest{
		RunID: sub.RunID, NodeID: "seq", LeaseID: cSeq.LeaseID,
		StateUpdates: map[string]any{"owner": "seq"},
	}); err != nil {
		t.Fatalf("complete seq should succeed via ancestry: %v", err)
	}
}

func TestAllowLocalValidatorsOptIn(t *testing.T) {
	tmp := t.TempDir()
	markerFile := filepath.Join(tmp, "ok.txt")
	if err := os.WriteFile(markerFile, []byte("organon-verified"), 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	ctx := context.Background()

	// 1. Default mode (AllowLocalValidators=false): agent-attested, failing shell validator NOT executed.
	svcDefault, _ := newTestService(t, Options{AllowLocalValidators: false})
	sub1, err := svcDefault.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID: "default-attested",
		Title:   "Agent Attested Default",
		Nodes: []NodeSpec{
			{
				ID:    "v1",
				Kind:  "verification",
				Title: "Verify",
				Validators: []ValidatorSpec{
					{Name: "would-fail", Kind: "shell", Command: "echo nope >&2; exit 7"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}
	cl1, err := svcDefault.NodeClaim(ctx, NodeClaimRequest{RunID: sub1.RunID, NodeID: "v1", AgentID: "w1"})
	if err != nil {
		t.Fatalf("claim v1: %v", err)
	}
	comp1, err := svcDefault.NodeComplete(ctx, NodeCompleteRequest{RunID: sub1.RunID, NodeID: "v1", LeaseID: cl1.LeaseID})
	if err != nil {
		t.Fatalf("complete v1: %v", err)
	}
	if comp1.Status != "passed" || len(comp1.ValidatorResults) != 0 {
		t.Fatalf("expected agent-attested pass without running validators, got %+v", comp1)
	}

	// 2. Opt-in mode (AllowLocalValidators=true): executes passing and failing shell/file validators.
	svcOptIn, _ := newTestService(t, Options{AllowLocalValidators: true})
	sub2, err := svcOptIn.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID: "local-validators",
		Title:   "Local Validators Enabled",
		Nodes: []NodeSpec{
			{
				ID:    "impl",
				Kind:  "task",
				Title: "Impl",
				Validators: []ValidatorSpec{
					{Name: "echo-ok", Kind: "shell", Command: "echo hello-validator"},
					{Name: "marker-exists", Kind: "file_exists", Path: markerFile},
					{Name: "marker-content", Kind: "file_contains", Path: markerFile, Contains: "organon-verified"},
				},
			},
			{
				ID:    "verify",
				Kind:  "verification",
				Title: "Verify Failing",
				Validators: []ValidatorSpec{
					{Name: "failing-cmd", Kind: "shell", Command: "echo failure-detail >&2; exit 3", TimeoutSeconds: 5},
				},
			},
		},
		Edges: []EdgeSpec{
			{From: "impl", To: "verify", Kind: "depends_on"},
			{From: "verify", To: "impl", Kind: "on_fail", MaxTraversals: intPtr(2)},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit opt-in: %v", err)
	}

	clImpl, err := svcOptIn.NodeClaim(ctx, NodeClaimRequest{RunID: sub2.RunID, NodeID: "impl", AgentID: "w1"})
	if err != nil {
		t.Fatalf("claim impl: %v", err)
	}
	compImpl, err := svcOptIn.NodeComplete(ctx, NodeCompleteRequest{RunID: sub2.RunID, NodeID: "impl", LeaseID: clImpl.LeaseID})
	if err != nil {
		t.Fatalf("complete impl: %v", err)
	}
	if compImpl.Status != "passed" || compImpl.ValidatorsPassed == nil || !*compImpl.ValidatorsPassed || len(compImpl.ValidatorResults) != 3 {
		t.Fatalf("expected 3 passing validators, got %+v", compImpl)
	}
	if !strings.Contains(compImpl.ValidatorResults[0].Stdout, "hello-validator") {
		t.Fatalf("expected captured stdout, got %q", compImpl.ValidatorResults[0].Stdout)
	}

	clVer, err := svcOptIn.NodeClaim(ctx, NodeClaimRequest{RunID: sub2.RunID, NodeID: "verify", AgentID: "w1"})
	if err != nil {
		t.Fatalf("claim verify: %v", err)
	}
	compVer, err := svcOptIn.NodeComplete(ctx, NodeCompleteRequest{RunID: sub2.RunID, NodeID: "verify", LeaseID: clVer.LeaseID})
	if err != nil {
		t.Fatalf("complete verify: %v", err)
	}
	if compVer.ValidatorsPassed == nil || *compVer.ValidatorsPassed {
		t.Fatalf("expected validators_passed=false, got %+v", compVer)
	}
	if compVer.ValidatorResults[0].ExitCode != 3 || !strings.Contains(compVer.ValidatorResults[0].Stderr, "failure-detail") {
		t.Fatalf("expected exit_code=3 and captured stderr, got %+v", compVer.ValidatorResults[0])
	}
	if compVer.CycleTriggered == nil || compVer.CycleTriggered.TargetNode != "impl" {
		t.Fatalf("expected failing validator to trigger on_fail back-edge to impl, got %+v", compVer)
	}
}

func TestConditionalBranchPruningJoinGateRevisionPatchAndEventsPagination(t *testing.T) {
	svc, _ := newTestService(t, Options{})
	ctx := context.Background()

	sub, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID: "cond-gate-patch",
		Title:   "Conditional Branching, Gates, Patch, and Events",
		StateSchema: reducer.Schema{
			"route": {Type: "string", Reducer: reducer.ReducerLastWriteVersioned, Default: "fast"},
		},
		Nodes: []NodeSpec{
			{ID: "decide", Kind: "task", Title: "Decide"},
			{ID: "fast_path", Kind: "task", Title: "Fast Path"},
			{ID: "slow_path", Kind: "task", Title: "Slow Path"},
			{ID: "merge", Kind: "join", Title: "Merge", Inputs: map[string]any{"auto_complete": true}},
			{ID: "review", Kind: "gate", Title: "Review"},
		},
		Edges: []EdgeSpec{
			{ID: "e_fast", From: "decide", To: "fast_path", Kind: "conditional", Condition: `state.route == "fast"`},
			{ID: "e_slow", From: "decide", To: "slow_path", Kind: "conditional", Condition: `state.route == "slow"`},
			{ID: "e_f_m", From: "fast_path", To: "merge", Kind: "depends_on"},
			{ID: "e_s_m", From: "slow_path", To: "merge", Kind: "depends_on"},
			{ID: "e_m_r", From: "merge", To: "review", Kind: "depends_on"},
			{ID: "e_rev_loop", From: "review", To: "fast_path", Kind: "on_fail", MaxTraversals: intPtr(1)},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}

	// Patch: add_node, update_node, add_edge, remove_edge, update_edge_budget.
	if _, err := svc.GraphPatch(ctx, GraphPatchRequest{
		RunID:            sub.RunID,
		ExpectedRevision: intPtr(sub.Revision),
		Operations: []PatchOperation{
			{Op: "add_node", Payload: json.RawMessage(`{"id":"extra","kind":"task","title":"Extra"}`)},
			{Op: "update_node", Payload: json.RawMessage(`{"id":"extra","priority":5}`)},
			{Op: "add_edge", Payload: json.RawMessage(`{"id":"e_r_extra","from":"review","to":"extra","kind":"depends_on"}`)},
			{Op: "update_edge_budget", Payload: json.RawMessage(`{"id":"e_rev_loop","max_traversals":2}`)},
		},
	}); err != nil {
		t.Fatalf("GraphPatch: %v", err)
	}

	// Complete decide -> takes fast_path, skips slow_path!
	clDec, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "decide", AgentID: "w1"})
	if err != nil {
		t.Fatalf("claim decide: %v", err)
	}
	if _, err := svc.NodeComplete(ctx, NodeCompleteRequest{
		RunID: sub.RunID, NodeID: "decide", LeaseID: clDec.LeaseID,
		StateUpdates: map[string]any{"route": "fast"},
	}); err != nil {
		t.Fatalf("complete decide: %v", err)
	}

	// Explicit gate_request on fast_path while in_progress, then approve -> reopens fast_path as ready!
	clFast1, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "fast_path", AgentID: "w1"})
	if err != nil {
		t.Fatalf("claim fast_path: %v", err)
	}
	gr, err := svc.GateRequest(ctx, GateRequestInput{
		RunID:   sub.RunID,
		NodeID:  "fast_path",
		LeaseID: clFast1.LeaseID,
		Prompt:  "Confirm fast path parameters?",
	})
	if err != nil {
		t.Fatalf("GateRequest: %v", err)
	}
	// Duplicate open gate on same node fails with ERR_GATE_OPEN.
	_, err = svc.GateRequest(ctx, GateRequestInput{RunID: sub.RunID, NodeID: "fast_path", Prompt: "dup"})
	assertErrorCode(t, err, ErrGateOpen)

	if _, err := svc.GateResolve(ctx, GateResolveRequest{
		RunID: sub.RunID, GateID: gr.GateID, Decision: "approved", ResolvedBy: "human",
	}); err != nil {
		t.Fatalf("GateResolve(approved): %v", err)
	}

	// Re-claim and complete fast_path -> auto-completes merge (with slow_path skipped) -> opens review gate!
	clFast2, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "fast_path", AgentID: "w1"})
	if err != nil {
		t.Fatalf("re-claim fast_path: %v", err)
	}
	compFast, err := svc.NodeComplete(ctx, NodeCompleteRequest{RunID: sub.RunID, NodeID: "fast_path", LeaseID: clFast2.LeaseID})
	if err != nil {
		t.Fatalf("complete fast_path: %v", err)
	}
	if len(compFast.NewlyOpenedGates) != 1 || compFast.RunStatus != "waiting_gate" {
		t.Fatalf("expected review gate to open automatically, got %+v", compFast)
	}

	// Resolve review gate with revision_requested + extra_cycle_budget -> traverses e_rev_loop back to fast_path!
	revRes, err := svc.GateResolve(ctx, GateResolveRequest{
		RunID:            sub.RunID,
		GateID:           compFast.NewlyOpenedGates[0],
		Decision:         "revision_requested",
		ResolvedBy:       "human",
		Comment:          "please tighten check",
		ExtraCycleBudget: 1,
	})
	if err != nil {
		t.Fatalf("GateResolve(revision_requested): %v", err)
	}
	if revRes.CycleTriggered == nil || revRes.CycleTriggered.TargetNode != "fast_path" {
		t.Fatalf("expected revision_requested to trigger back-edge to fast_path, got %+v", revRes)
	}

	// Paginate and filter graph_events.
	page1, err := svc.GraphEvents(ctx, GraphEventsRequest{RunID: sub.RunID, Limit: 3})
	if err != nil {
		t.Fatalf("GraphEvents page1: %v", err)
	}
	if !page1.HasMore || len(page1.Events) != 3 {
		t.Fatalf("page1 = len(%d) hasMore=%v", len(page1.Events), page1.HasMore)
	}
	page2, err := svc.GraphEvents(ctx, GraphEventsRequest{
		RunID:      sub.RunID,
		AfterSeq:   page1.NextAfterSeq,
		Limit:      100,
		EventTypes: []string{"gate.opened", "gate.resolved"},
	})
	if err != nil {
		t.Fatalf("GraphEvents page2: %v", err)
	}
	if len(page2.Events) == 0 {
		t.Fatalf("expected filtered gate events on page2")
	}
	for _, ev := range page2.Events {
		if ev.EventType != "gate.opened" && ev.EventType != "gate.resolved" {
			t.Fatalf("unexpected filtered event_type %q", ev.EventType)
		}
	}
}

func TestLockedTopologyPreventsMutationsAndPreservesAcrossRollback(t *testing.T) {
	svc, _ := newTestService(t, Options{AllowLocalValidators: true})
	ctx := context.Background()

	workDir := t.TempDir()
	sentinelPath := filepath.Join(workDir, "artifact.txt")

	sub, err := svc.GraphSubmit(ctx, GraphSubmitRequest{
		GraphID:        "locked-upfront",
		Title:          "Locked Upfront Workflow",
		LockedTopology: true,
		Nodes: []NodeSpec{
			{ID: "sg", Kind: "subgraph", Title: "Parser Subgraph", MaxRetries: intPtr(2)},
			{ID: "impl", ParentNodeID: "sg", Kind: "task", Title: "Implement", MaxRetries: intPtr(4)},
			{
				ID:           "verify",
				ParentNodeID: "sg",
				Kind:         "verification",
				Title:        "Verify Code Checks",
				MaxRetries:   intPtr(4),
				Validators: []ValidatorSpec{
					{Name: "sentinel_exists", Kind: "file_exists", Path: sentinelPath},
					{Name: "sentinel_token", Kind: "file_contains", Path: sentinelPath, Contains: "OK"},
					{Name: "shell_smoke", Kind: "shell", Command: "echo validator-smoke-ok"},
				},
			},
			{ID: "escalate", Kind: "gate", Title: "Escalation Gate", MaxRetries: intPtr(2)},
			{ID: "release", Kind: "gate", Title: "Release Sign-Off", MaxRetries: intPtr(2)},
			{ID: "done", Kind: "task", Title: "Publish", MaxRetries: intPtr(2)},
		},
		Edges: []EdgeSpec{
			{ID: "e_impl_verify", From: "impl", To: "verify", Kind: "depends_on"},
			{ID: "e_verify_retry", From: "verify", To: "impl", Kind: "on_fail", MaxTraversals: intPtr(2)},
			{ID: "e_verify_escalate", From: "verify", To: "escalate", Kind: "on_fail", Condition: "edge.budget_exhausted == true"},
			{ID: "e_verify_release", From: "verify", To: "release", Kind: "on_pass"},
			{ID: "e_release_done", From: "release", To: "done", Kind: "on_pass"},
		},
	})
	if err != nil {
		t.Fatalf("GraphSubmit: %v", err)
	}
	if !sub.LockedTopology {
		t.Fatalf("GraphSubmitResponse.LockedTopology = false, want true")
	}

	status, err := svc.GraphStatus(ctx, GraphStatusRequest{RunID: sub.RunID})
	if err != nil {
		t.Fatalf("GraphStatus: %v", err)
	}
	if !status.LockedTopology {
		t.Fatalf("GraphStatusResponse.LockedTopology = false, want true")
	}
	runs, err := svc.ListRuns(ctx)
	if err != nil || len(runs) != 1 || !runs[0].LockedTopology {
		t.Fatalf("ListRuns LockedTopology = %+v (%v)", runs, err)
	}

	// GraphExpand and GraphPatch MUST be rejected with ERR_TOPOLOGY_LOCKED without advancing revision.
	_, expandErr := svc.GraphExpand(ctx, GraphExpandRequest{
		RunID:        sub.RunID,
		ParentNodeID: "sg",
		Nodes:        []NodeSpec{{ID: "sg.extra", Kind: "task", Title: "Extra"}},
		Edges:        []EdgeSpec{{From: "sg.extra", To: "release", Kind: "depends_on"}},
	})
	assertErrorCode(t, expandErr, ErrTopologyLocked)

	for _, op := range []PatchOperation{
		{Op: "add_node", Payload: json.RawMessage(`{"id":"rogue","kind":"task","title":"Rogue"}`)},
		{Op: "update_node", Payload: json.RawMessage(`{"id":"verify","validators":[]}`)},
		{Op: "remove_edge", Payload: json.RawMessage(`{"edge_id":"e_verify_retry"}`)},
	} {
		_, patchErr := svc.GraphPatch(ctx, GraphPatchRequest{
			RunID:      sub.RunID,
			Operations: []PatchOperation{op},
		})
		assertErrorCode(t, patchErr, ErrTopologyLocked)
	}

	statusAfterDenied, err := svc.GraphStatus(ctx, GraphStatusRequest{RunID: sub.RunID})
	if err != nil {
		t.Fatalf("GraphStatus after denied mutations: %v", err)
	}
	if statusAfterDenied.Revision != status.Revision {
		t.Fatalf("revision mutated after locked denial: got %d, want %d", statusAfterDenied.Revision, status.Revision)
	}

	// Execute impl -> verify: missing artifact triggers validator_failed -> on_fail back-edge!
	cImpl1, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "impl", AgentID: "w1"})
	if err != nil {
		t.Fatalf("NodeClaim(impl attempt 1): %v", err)
	}
	if _, err := svc.NodeComplete(ctx, NodeCompleteRequest{RunID: sub.RunID, NodeID: "impl", LeaseID: cImpl1.LeaseID}); err != nil {
		t.Fatalf("NodeComplete(impl attempt 1): %v", err)
	}

	cVerify1, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "verify", AgentID: "w1"})
	if err != nil {
		t.Fatalf("NodeClaim(verify attempt 1): %v", err)
	}
	compV1, err := svc.NodeComplete(ctx, NodeCompleteRequest{RunID: sub.RunID, NodeID: "verify", LeaseID: cVerify1.LeaseID})
	if err != nil {
		t.Fatalf("NodeComplete(verify attempt 1): %v", err)
	}
	if compV1.Status != "pending" || compV1.ValidatorsPassed == nil || *compV1.ValidatorsPassed {
		t.Fatalf("expected failed validators resetting verify to pending on attempt 1, got %+v", compV1)
	}
	if compV1.CycleTriggered == nil || compV1.CycleTriggered.TargetNode != "impl" {
		t.Fatalf("expected on_fail back-edge to reopen impl, got %+v", compV1)
	}

	// Save a manual checkpoint before attempt 2.
	chk, err := svc.GraphCheckpoint(ctx, GraphCheckpointRequest{RunID: sub.RunID, Label: "before-fix"})
	if err != nil {
		t.Fatalf("GraphCheckpoint: %v", err)
	}

	// Create valid sentinel file and complete attempt 2 -> verify passes -> opens release gate.
	if err := os.WriteFile(sentinelPath, []byte("status=OK\n"), 0o600); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}
	cImpl2, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "impl", AgentID: "w1"})
	if err != nil {
		t.Fatalf("NodeClaim(impl attempt 2): %v", err)
	}
	if _, err := svc.NodeComplete(ctx, NodeCompleteRequest{RunID: sub.RunID, NodeID: "impl", LeaseID: cImpl2.LeaseID}); err != nil {
		t.Fatalf("NodeComplete(impl attempt 2): %v", err)
	}
	cVerify2, err := svc.NodeClaim(ctx, NodeClaimRequest{RunID: sub.RunID, NodeID: "verify", AgentID: "w1"})
	if err != nil {
		t.Fatalf("NodeClaim(verify attempt 2): %v", err)
	}
	compV2, err := svc.NodeComplete(ctx, NodeCompleteRequest{RunID: sub.RunID, NodeID: "verify", LeaseID: cVerify2.LeaseID})
	if err != nil {
		t.Fatalf("NodeComplete(verify attempt 2): %v", err)
	}
	if compV2.Status != "passed" || compV2.ValidatorsPassed == nil || !*compV2.ValidatorsPassed {
		t.Fatalf("expected verify validators to pass on attempt 2, got %+v", compV2)
	}
	if compV2.RunStatus != "waiting_gate" || len(compV2.NewlyOpenedGates) != 1 {
		t.Fatalf("expected release gate to open, got %+v", compV2)
	}

	// Operator controls (pause/resume/gate_resolve/override) still operate on locked runs.
	pausedSt, err := svc.SetRunPaused(ctx, SetRunPausedRequest{RunID: sub.RunID, Paused: true, Actor: "human"})
	if err != nil || pausedSt.Status != "paused" || !pausedSt.LockedTopology {
		t.Fatalf("SetRunPaused(true) = %+v (%v)", pausedSt, err)
	}
	resumedSt, err := svc.SetRunPaused(ctx, SetRunPausedRequest{RunID: sub.RunID, Paused: false, Actor: "human"})
	if err != nil || resumedSt.Status != "waiting_gate" || !resumedSt.LockedTopology {
		t.Fatalf("SetRunPaused(false) = %+v (%v)", resumedSt, err)
	}
	if _, err := svc.OverrideNode(ctx, OverrideNodeRequest{RunID: sub.RunID, NodeID: "verify", Action: "bump_budget", ExtraBudget: 1}); err != nil {
		t.Fatalf("OverrideNode(bump_budget): %v", err)
	}
	if _, err := svc.GateResolve(ctx, GateResolveRequest{
		RunID:      sub.RunID,
		GateID:     compV2.NewlyOpenedGates[0],
		Decision:   "approved",
		ResolvedBy: "human",
	}); err != nil {
		t.Fatalf("GateResolve(approved): %v", err)
	}

	// Rollback in_place and fork MUST preserve LockedTopology=true (cannot escape lock via fork).
	if _, err := svc.GraphRollback(ctx, GraphRollbackRequest{RunID: sub.RunID, CheckpointID: chk.CheckpointID, Mode: "in_place"}); err != nil {
		t.Fatalf("GraphRollback(in_place): %v", err)
	}
	inPlaceSt, err := svc.GraphStatus(ctx, GraphStatusRequest{RunID: sub.RunID})
	if err != nil || !inPlaceSt.LockedTopology {
		t.Fatalf("GraphStatus after in_place rollback = %+v (%v)", inPlaceSt, err)
	}

	forkRB, err := svc.GraphRollback(ctx, GraphRollbackRequest{RunID: sub.RunID, CheckpointID: chk.CheckpointID, Mode: "fork"})
	if err != nil {
		t.Fatalf("GraphRollback(fork): %v", err)
	}
	forkSt, err := svc.GraphStatus(ctx, GraphStatusRequest{RunID: forkRB.RestoredRunID})
	if err != nil || !forkSt.LockedTopology {
		t.Fatalf("GraphStatus on forked run = %+v (%v)", forkSt, err)
	}
	_, forkPatchErr := svc.GraphPatch(ctx, GraphPatchRequest{
		RunID:      forkRB.RestoredRunID,
		Operations: []PatchOperation{{Op: "add_node", Payload: json.RawMessage(`{"id":"escape","kind":"task","title":"Escape"}`)}},
	})
	assertErrorCode(t, forkPatchErr, ErrTopologyLocked)
}
