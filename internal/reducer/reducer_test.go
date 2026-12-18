package reducer

import (
	"errors"
	"math/rand"
	"reflect"
	"testing"
)

func TestAllReducersAndStrictState(t *testing.T) {
	schema := Schema{
		"modules":        {Type: "array", Reducer: ReducerAppend, Default: []any{}},
		"module_reports": {Type: "object", Reducer: ReducerMergeMap, Conflict: ConflictError, Default: map[string]any{}},
		"lww_map":        {Type: "object", Reducer: ReducerMergeMap, Conflict: ConflictLWW, Default: map[string]any{}},
		"verified_ids":   {Type: "array", Reducer: ReducerSetUnion, Default: []any{}},
		"total_diffs":    {Type: "integer", Reducer: ReducerCounterAdd, Default: int64(0)},
		"max_latency":    {Type: "number", Reducer: ReducerMax},
		"min_latency":    {Type: "number", Reducer: ReducerMin},
		"current_phase":  {Type: "string", Reducer: ReducerLastWriteVersioned, Default: "init"},
		"spec_hash":      {Type: "string", Reducer: ReducerReplace},
	}

	state, err := InitState(schema, map[string]any{"current_phase": "discover"}, true)
	if err != nil {
		t.Fatalf("InitState error: %v", err)
	}

	// Reject undeclared key when strict_state=true.
	if _, _, err := Apply(schema, state, map[string]any{"typo_key": 1}, ApplyOptions{StrictState: true}); !errors.Is(err, ErrInvalidSchema) {
		t.Fatalf("expected ErrInvalidSchema for undeclared key, got %v", err)
	}

	// Allow undeclared key when strict_state=false.
	relaxed, _, err := Apply(schema, state, map[string]any{"extra": "ok"}, ApplyOptions{StrictState: false, Version: WriteVersion{EventSeq: 1, NodeID: "n1"}})
	if err != nil || relaxed["extra"] != "ok" {
		t.Fatalf("expected strict_state=false to allow extra key, got %v (%v)", relaxed, err)
	}

	// First batch of updates.
	state, vers, err := Apply(schema, state, map[string]any{
		"modules":        []any{"inflate"},
		"module_reports": map[string]any{"inflate": "pass"},
		"lww_map":        map[string]any{"k": "v1"},
		"verified_ids":   []any{"mod_b", "mod_a"},
		"total_diffs":    int64(4),
		"max_latency":    12.5,
		"min_latency":    12.5,
		"current_phase":  "implement",
		"spec_hash":      "sha256:aaa",
	}, ApplyOptions{StrictState: true, Version: WriteVersion{EventSeq: 10, NodeID: "n1"}})
	if err != nil {
		t.Fatalf("first Apply error: %v", err)
	}

	// Second batch: test append, merge_map LWW, set_union dedup+sort, counter_add, max, min, and out-of-order LWW version.
	state, vers, err = Apply(schema, state, map[string]any{
		"modules":       "deflate",
		"lww_map":       map[string]any{"k": "v2"},
		"verified_ids":  []any{"mod_a", "mod_c"},
		"total_diffs":   int64(-1),
		"max_latency":   9.0,
		"min_latency":   4.2,
		"current_phase": "stale_phase", // lower EventSeq should NOT overwrite!
	}, ApplyOptions{StrictState: true, Version: WriteVersion{EventSeq: 5, NodeID: "n0"}, LastVersions: vers})
	if err != nil {
		t.Fatalf("second Apply error: %v", err)
	}

	if !reflect.DeepEqual(state["modules"], []any{"inflate", "deflate"}) {
		t.Fatalf("modules = %#v", state["modules"])
	}
	if !reflect.DeepEqual(state["verified_ids"], []any{"mod_a", "mod_b", "mod_c"}) {
		t.Fatalf("verified_ids = %#v", state["verified_ids"])
	}
	if state["total_diffs"] != int64(3) {
		t.Fatalf("total_diffs = %#v, want 3", state["total_diffs"])
	}
	if state["max_latency"] != 12.5 || state["min_latency"] != 4.2 {
		t.Fatalf("max=%v min=%v, want 12.5 and 4.2", state["max_latency"], state["min_latency"])
	}
	if state["current_phase"] != "implement" {
		t.Fatalf("current_phase = %v, want implement (stale version must be ignored)", state["current_phase"])
	}
	if state["lww_map"].(map[string]any)["k"] != "v2" {
		t.Fatalf("lww_map = %#v", state["lww_map"])
	}

	// merge_map conflict="error" rejects colliding key.
	if _, _, err := Apply(schema, state, map[string]any{
		"module_reports": map[string]any{"inflate": "overwrite"},
	}, ApplyOptions{StrictState: true, Version: WriteVersion{EventSeq: 12, NodeID: "n2"}, LastVersions: vers}); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("expected ErrStateConflict on merge_map collision, got %v", err)
	}

	// replace conflict rejects unserialized concurrent write.
	if _, _, err := Apply(schema, state, map[string]any{
		"spec_hash": "sha256:bbb",
	}, ApplyOptions{
		StrictState:     true,
		Version:         WriteVersion{EventSeq: 13, NodeID: "n3"},
		LastVersions:    vers,
		ReplaceConflict: map[string]bool{"spec_hash": true},
	}); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("expected ErrStateConflict on concurrent replace, got %v", err)
	}
}

func TestCommutativeReducersOrderIndependence(t *testing.T) {
	schema := Schema{
		"verified_ids":   {Type: "array", Reducer: ReducerSetUnion},
		"total_diffs":    {Type: "integer", Reducer: ReducerCounterAdd},
		"module_reports": {Type: "object", Reducer: ReducerMergeMap, Conflict: ConflictError},
		"peak_mem":       {Type: "integer", Reducer: ReducerMax},
		"low_mem":        {Type: "integer", Reducer: ReducerMin},
	}

	deltas := []map[string]any{
		{"verified_ids": []any{"m3", "m1"}, "total_diffs": int64(5), "module_reports": map[string]any{"m1": "ok"}, "peak_mem": int64(100), "low_mem": int64(40)},
		{"verified_ids": []any{"m2", "m1"}, "total_diffs": int64(7), "module_reports": map[string]any{"m2": "ok"}, "peak_mem": int64(250), "low_mem": int64(80)},
		{"verified_ids": []any{"m4", "m3"}, "total_diffs": int64(-2), "module_reports": map[string]any{"m3": "ok"}, "peak_mem": int64(180), "low_mem": int64(15)},
		{"verified_ids": []any{"m5"}, "total_diffs": int64(10), "module_reports": map[string]any{"m4": "ok"}, "peak_mem": int64(90), "low_mem": int64(55)},
	}

	runOrder := func(order []int) map[string]any {
		st, err := InitState(schema, nil, true)
		if err != nil {
			t.Fatalf("InitState: %v", err)
		}
		var vers map[string]WriteVersion
		for i, idx := range order {
			st, vers, err = Apply(schema, st, deltas[idx], ApplyOptions{
				StrictState:  true,
				Version:      WriteVersion{EventSeq: int64(i + 1), NodeID: "w"},
				LastVersions: vers,
			})
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
		}
		return st
	}

	baseline := runOrder([]int{0, 1, 2, 3})
	rng := rand.New(rand.NewSource(42))
	for trial := range 20 {
		perm := rng.Perm(len(deltas))
		got := runOrder(perm)
		if !reflect.DeepEqual(got, baseline) {
			t.Fatalf("trial %d (perm %v): got %#v, want %#v", trial, perm, got, baseline)
		}
	}
}
