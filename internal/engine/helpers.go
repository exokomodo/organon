package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/exokomodo/organon/internal/reducer"
	"github.com/exokomodo/organon/internal/store"
)

const globalSubmitScope = "__global_submit__"

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s_%d_%s", prefix, time.Now().UTC().UnixNano(), hex.EncodeToString(b[:]))
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(raw string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, raw)
}

func mustMarshalJSON(v any) string {
	if v == nil {
		return "{}"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func marshalOptionalJSON(v any) (*string, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}

func decodeMap(raw string) map[string]any {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func decodeOptionalMap(raw *string) map[string]any {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(*raw), &m); err != nil {
		return nil
	}
	return m
}

func decodeStringSlice(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

func decodeOptionalStringSlice(raw *string) ([]string, bool) {
	if raw == nil {
		return nil, false
	}
	var out []string
	if err := json.Unmarshal([]byte(*raw), &out); err != nil {
		return nil, false
	}
	return out, true
}

func decodeValidators(raw string) []ValidatorSpec {
	if strings.TrimSpace(raw) == "" || raw == "[]" {
		return nil
	}
	var out []ValidatorSpec
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

func decodeSchema(raw string) reducer.Schema {
	if strings.TrimSpace(raw) == "" {
		return reducer.Schema{}
	}
	var s reducer.Schema
	if err := json.Unmarshal([]byte(raw), &s); err != nil || s == nil {
		return reducer.Schema{}
	}
	return s
}

func decodeIsolationPolicy(raw *string) *IsolationPolicy {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	var p IsolationPolicy
	if err := json.Unmarshal([]byte(*raw), &p); err != nil {
		return nil
	}
	return &p
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}

func strVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func validNodeKind(kind string) bool {
	switch kind {
	case "task", "verification", "gate", "fanout", "join", "subgraph":
		return true
	default:
		return false
	}
}

func validEdgeKind(kind string) bool {
	switch kind {
	case "depends_on", "on_pass", "on_fail", "conditional":
		return true
	default:
		return false
	}
}

func compartmentsDisjoint(policy *IsolationPolicy, a, b string) bool {
	if policy == nil || a == "" || b == "" || a == b {
		return false
	}
	for _, group := range policy.DisjointSessionCompartments {
		hasA := slices.Contains(group, a)
		hasB := slices.Contains(group, b)
		if hasA && hasB {
			return true
		}
	}
	return false
}

func compartmentInDisjointPolicy(policy *IsolationPolicy, comp string) bool {
	if policy == nil || comp == "" {
		return false
	}
	for _, group := range policy.DisjointSessionCompartments {
		if slices.Contains(group, comp) {
			return true
		}
	}
	return false
}

func projectState(state map[string]any, readsState *string) map[string]any {
	keys, restricted := decodeOptionalStringSlice(readsState)
	if !restricted {
		out := make(map[string]any, len(state))
		for k, v := range state {
			out[k] = reducer.DeepClone(v)
		}
		return out
	}
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		if v, exists := state[k]; exists {
			out[k] = reducer.DeepClone(v)
		}
	}
	return out
}

func checkWritesState(node *store.NodeRow, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}
	allowed, restricted := decodeOptionalStringSlice(node.WritesStateJSON)
	if !restricted {
		return nil
	}
	var disallowed []string
	for k := range updates {
		if !slices.Contains(allowed, k) {
			disallowed = append(disallowed, k)
		}
	}
	if len(disallowed) > 0 {
		slices.Sort(disallowed)
		return NewError(
			ErrIsolationViolation,
			fmt.Sprintf("node %q is not permitted to write state keys %v (allowed: %v)", node.ID, disallowed, allowed),
			map[string]any{
				"node_id":         node.ID,
				"disallowed_keys": disallowed,
				"allowed_keys":    allowed,
			},
		)
	}
	return nil
}

func checkSessionTaint(ctx context.Context, tx *store.Tx, runID, sessionID, compartment string, policy *IsolationPolicy) error {
	if policy == nil || len(policy.DisjointSessionCompartments) == 0 || compartment == "" {
		return nil
	}
	if !compartmentInDisjointPolicy(policy, compartment) {
		return nil
	}
	if strings.TrimSpace(sessionID) == "" {
		return NewError(
			ErrIsolationViolation,
			fmt.Sprintf("session_id is required to access compartment %q under isolation_policy", compartment),
			map[string]any{"compartment": compartment},
		)
	}
	seen, err := tx.ListSessionCompartments(ctx, runID, sessionID)
	if err != nil {
		return err
	}
	for _, prev := range seen {
		if compartmentsDisjoint(policy, prev, compartment) {
			return NewError(
				ErrCleanRoomTaintViolation,
				fmt.Sprintf("session %q previously accessed compartment %q and cannot access disjoint compartment %q", sessionID, prev, compartment),
				map[string]any{
					"session_id":           sessionID,
					"previous_compartment": prev,
					"target_compartment":   compartment,
				},
			)
		}
	}
	return nil
}

func toNodeView(n store.NodeRow) NodeView {
	reads, _ := decodeOptionalStringSlice(n.ReadsStateJSON)
	writes, _ := decodeOptionalStringSlice(n.WritesStateJSON)
	return NodeView{
		ID:                 n.ID,
		ParentNodeID:       strVal(n.ParentNodeID),
		Kind:               n.Kind,
		Title:              n.Title,
		Description:        n.Description,
		Status:             n.Status,
		Revision:           n.Revision,
		Priority:           n.Priority,
		Capabilities:       decodeStringSlice(n.CapabilitiesJSON),
		Compartment:        strVal(n.Compartment),
		ReadsState:         reads,
		WritesState:        writes,
		Inputs:             decodeMap(n.InputsJSON),
		Outputs:            decodeMap(n.OutputsJSON),
		AcceptanceCriteria: decodeStringSlice(n.AcceptanceCriteriaJSON),
		Validators:         decodeValidators(n.ValidatorsJSON),
		AssignedAgent:      strVal(n.AssignedAgent),
		AssignedSessionID:  strVal(n.AssignedSessionID),
		LeaseID:            strVal(n.LeaseID),
		LeaseExpiresAt:     strVal(n.LeaseExpiresAt),
		Attempt:            n.Attempt,
		MaxRetries:         n.MaxRetries,
		ProgressPercent:    n.ProgressPercent,
		ProgressSummary:    n.ProgressSummary,
		LastError:          decodeOptionalMap(n.LastErrorJSON),
	}
}

func toEdgeView(e store.EdgeRow) EdgeView {
	return EdgeView{
		ID:             e.ID,
		From:           e.FromNode,
		To:             e.ToNode,
		Kind:           e.Kind,
		Condition:      strVal(e.ConditionExpr),
		MaxTraversals:  e.MaxTraversals,
		TraversalCount: e.TraversalCount,
		IsBackEdge:     e.IsBackEdge,
	}
}

func toGateView(g store.GateRow) GateView {
	return GateView{
		GateID:     g.GateID,
		NodeID:     g.NodeID,
		Status:     g.Status,
		Prompt:     g.Prompt,
		Context:    decodeMap(g.ContextJSON),
		ResolvedBy: strVal(g.ResolvedBy),
		CreatedAt:  g.CreatedAt,
		ResolvedAt: strVal(g.ResolvedAt),
	}
}

func toArtifactView(a store.ArtifactRow) ArtifactView {
	return ArtifactView{
		ArtifactID: a.ArtifactID,
		NodeID:     a.NodeID,
		Attempt:    a.Attempt,
		Kind:       a.Kind,
		URIOrPath:  a.URIOrPath,
		SHA256:     strVal(a.SHA256),
		MIMEType:   strVal(a.MIMEType),
		Metadata:   decodeMap(a.MetadataJSON),
		CreatedAt:  a.CreatedAt,
	}
}

func toEventView(e store.EventRow) EventView {
	return EventView{
		Seq:           e.Seq,
		TS:            e.TS,
		ActorType:     e.ActorType,
		ActorID:       e.ActorID,
		EventType:     e.EventType,
		NodeID:        strVal(e.NodeID),
		EdgeID:        strVal(e.EdgeID),
		GraphRevision: e.GraphRevision,
		Payload:       decodeMap(e.PayloadJSON),
		StateDelta:    decodeOptionalMap(e.StateDeltaJSON),
	}
}

func toGraphNodes(rows []store.NodeRow) []graphNode {
	out := make([]graphNode, 0, len(rows))
	for _, r := range rows {
		out = append(out, graphNode{
			id:          r.ID,
			compartment: strVal(r.Compartment),
			maxRetries:  r.MaxRetries,
		})
	}
	return out
}

func toGraphEdges(rows []store.EdgeRow) []graphEdge {
	out := make([]graphEdge, 0, len(rows))
	for _, r := range rows {
		out = append(out, graphEdge{
			id:              r.ID,
			from:            r.FromNode,
			to:              r.ToNode,
			kind:            r.Kind,
			condition:       strVal(r.ConditionExpr),
			maxTraversals:   r.MaxTraversals,
			explicitBounded: r.IsBackEdge && r.MaxTraversals >= 1,
			isBackEdge:      r.IsBackEdge,
		})
	}
	return out
}

func checkIdempotency[T any](ctx context.Context, tx *store.Tx, runID, key, toolName string) (*T, bool, error) {
	if strings.TrimSpace(key) == "" {
		return nil, false, nil
	}
	row, err := tx.GetIdempotencyKey(ctx, runID, key)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if row.ToolName != toolName {
		return nil, false, NewError(
			ErrInvalidSchema,
			fmt.Sprintf("idempotency_key %q was already used for tool %q, cannot reuse for %q", key, row.ToolName, toolName),
			map[string]any{"idempotency_key": key, "existing_tool": row.ToolName, "requested_tool": toolName},
		)
	}
	var out T
	if err := json.Unmarshal([]byte(row.ResponseJSON), &out); err != nil {
		return nil, false, fmt.Errorf("decode cached idempotency response: %w", err)
	}
	return &out, true, nil
}

func saveIdempotency(ctx context.Context, tx *store.Tx, runID, key, toolName string, resp any, now time.Time) error {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	return tx.InsertIdempotencyKey(ctx, &store.IdempotencyRow{
		RunID:        runID,
		Key:          key,
		ToolName:     toolName,
		ResponseJSON: string(raw),
		CreatedAt:    formatTime(now),
	})
}

func mapStoreNotFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return NewError(ErrNotFound, err.Error(), nil)
	}
	return err
}

func buildNodeRow(runID string, spec NodeSpec, nowStr string) (store.NodeRow, error) {
	if strings.TrimSpace(spec.ID) == "" {
		return store.NodeRow{}, NewError(ErrInvalidSchema, "node id is required", nil)
	}
	if !validNodeKind(spec.Kind) {
		return store.NodeRow{}, NewError(ErrInvalidSchema, fmt.Sprintf("invalid node kind %q on node %q", spec.Kind, spec.ID), map[string]any{"node_id": spec.ID, "kind": spec.Kind})
	}
	if strings.TrimSpace(spec.Title) == "" {
		return store.NodeRow{}, NewError(ErrInvalidSchema, fmt.Sprintf("node %q requires non-empty title", spec.ID), map[string]any{"node_id": spec.ID})
	}

	maxRetries := 3
	if spec.MaxRetries != nil {
		maxRetries = *spec.MaxRetries
	}

	caps := spec.Capabilities
	if caps == nil {
		caps = []string{}
	}
	criteria := spec.AcceptanceCriteria
	if criteria == nil {
		criteria = []string{}
	}
	validators := spec.Validators
	if validators == nil {
		validators = []ValidatorSpec{}
	}
	inputs := spec.Inputs
	if inputs == nil {
		inputs = map[string]any{}
	}
	outputs := spec.Outputs
	if outputs == nil {
		outputs = map[string]any{}
	}

	var readsJSON *string
	if spec.ReadsState != nil {
		s := mustMarshalJSON(spec.ReadsState)
		readsJSON = &s
	}
	var writesJSON *string
	if spec.WritesState != nil {
		s := mustMarshalJSON(spec.WritesState)
		writesJSON = &s
	}

	return store.NodeRow{
		RunID:                  runID,
		ID:                     spec.ID,
		ParentNodeID:           strPtr(spec.ParentNodeID),
		Kind:                   spec.Kind,
		Title:                  spec.Title,
		Description:            spec.Description,
		Status:                 "pending",
		Revision:               1,
		Priority:               spec.Priority,
		CapabilitiesJSON:       mustMarshalJSON(caps),
		Compartment:            strPtr(spec.Compartment),
		ReadsStateJSON:         readsJSON,
		WritesStateJSON:        writesJSON,
		InputsJSON:             mustMarshalJSON(inputs),
		OutputsJSON:            mustMarshalJSON(outputs),
		AcceptanceCriteriaJSON: mustMarshalJSON(criteria),
		ValidatorsJSON:         mustMarshalJSON(validators),
		Attempt:                0,
		MaxRetries:             maxRetries,
		ProgressPercent:        0,
		ProgressSummary:        "",
		CreatedAt:              nowStr,
		UpdatedAt:              nowStr,
	}, nil
}

func buildEdgeRow(runID string, spec EdgeSpec, idx int) (store.EdgeRow, graphEdge, error) {
	if !validEdgeKind(spec.Kind) {
		return store.EdgeRow{}, graphEdge{}, NewError(ErrInvalidSchema, fmt.Sprintf("invalid edge kind %q", spec.Kind), map[string]any{"kind": spec.Kind})
	}
	if strings.TrimSpace(spec.From) == "" || strings.TrimSpace(spec.To) == "" {
		return store.EdgeRow{}, graphEdge{}, NewError(ErrInvalidSchema, "edge requires non-empty from and to node ids", nil)
	}
	id := strings.TrimSpace(spec.ID)
	if id == "" {
		id = fmt.Sprintf("edge_%s_%s_%s_%d", spec.From, spec.To, spec.Kind, idx)
	}

	maxTrav := 1
	explicitBounded := false
	if spec.MaxTraversals != nil {
		if *spec.MaxTraversals < 1 {
			return store.EdgeRow{}, graphEdge{}, NewError(
				ErrUnboundedCycle,
				fmt.Sprintf("edge %q has invalid max_traversals %d (must be >= 1)", id, *spec.MaxTraversals),
				map[string]any{"edge_id": id, "max_traversals": *spec.MaxTraversals},
			)
		}
		maxTrav = *spec.MaxTraversals
		explicitBounded = true
	}

	var condPtr *string
	if strings.TrimSpace(spec.Condition) != "" {
		c := strings.TrimSpace(spec.Condition)
		condPtr = &c
	}

	row := store.EdgeRow{
		RunID:          runID,
		ID:             id,
		FromNode:       spec.From,
		ToNode:         spec.To,
		Kind:           spec.Kind,
		ConditionExpr:  condPtr,
		MaxTraversals:  maxTrav,
		TraversalCount: 0,
		IsBackEdge:     false,
	}
	ge := graphEdge{
		id:              id,
		from:            spec.From,
		to:              spec.To,
		kind:            spec.Kind,
		condition:       strVal(condPtr),
		maxTraversals:   maxTrav,
		explicitBounded: explicitBounded,
	}
	return row, ge, nil
}
