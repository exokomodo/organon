package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/exokomodo/organon/internal/expr"
	"github.com/exokomodo/organon/internal/reducer"
	"github.com/exokomodo/organon/internal/store"
)

const (
	defaultCycleBudget = 3
	defaultMaxSteps    = 500
	defaultLeaseTTL    = 120
	minLeaseTTL        = 15
	maxLeaseTTL        = 3600
)

// Service implements Organon's 15-tool work-graph engine over a SQLite WAL store.
type Service struct {
	store *store.Store
	opts  Options
	mu    sync.RWMutex
}

// New constructs a new engine Service backed by st.
func New(st *store.Store, opts Options) *Service {
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	return &Service{store: st, opts: opts}
}

// SetVisualizer updates the visualizer base URL and CSRF token used to format visualizer_url fields.
func (s *Service) SetVisualizer(baseURL, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opts.VisualizerBaseURL = baseURL
	s.opts.VisualizerToken = token
}

// SetOnEvent installs an optional post-commit callback notified whenever a run appends new events.
func (s *Service) SetOnEvent(fn func(runID string, seq int64)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opts.OnEvent = fn
}

func (s *Service) notifyEvent(runID string, seq int64) {
	if runID == "" || seq <= 0 {
		return
	}
	s.mu.RLock()
	fn := s.opts.OnEvent
	s.mu.RUnlock()
	if fn != nil {
		fn(runID, seq)
	}
}

func (s *Service) now() time.Time {
	return s.opts.Now().UTC()
}

func (s *Service) visualizerURL(runID, gateID string) string {
	s.mu.RLock()
	base := strings.TrimRight(s.opts.VisualizerBaseURL, "/")
	token := strings.TrimSpace(s.opts.VisualizerToken)
	s.mu.RUnlock()
	if base == "" {
		return ""
	}
	u := fmt.Sprintf("%s/runs/%s", base, url.PathEscape(runID))
	var params []string
	if gateID != "" {
		params = append(params, "gate="+url.QueryEscape(gateID))
	}
	if token != "" {
		params = append(params, "token="+url.QueryEscape(token))
	}
	if len(params) > 0 {
		return u + "?" + strings.Join(params, "&")
	}
	return u
}

// GraphSubmit creates a validated work-graph run, activates initial root nodes, and saves an initial checkpoint.
func (s *Service) GraphSubmit(ctx context.Context, req GraphSubmitRequest) (*GraphSubmitResponse, error) {
	if strings.TrimSpace(req.GraphID) == "" {
		return nil, NewError(ErrInvalidSchema, "graph_id is required", nil)
	}
	if strings.TrimSpace(req.Title) == "" {
		return nil, NewError(ErrInvalidSchema, "title is required", nil)
	}
	if len(req.Nodes) == 0 {
		return nil, NewError(ErrInvalidSchema, "nodes must not be empty", nil)
	}

	strictState := true
	if req.StrictState != nil {
		strictState = *req.StrictState
	}

	cycleBudget := req.DefaultCycleBudget
	if cycleBudget == 0 {
		cycleBudget = defaultCycleBudget
	}
	if cycleBudget < 1 {
		return nil, NewError(ErrInvalidSchema, "default_cycle_budget must be >= 1", nil)
	}

	maxSteps := req.MaxTotalSteps
	if maxSteps == 0 {
		maxSteps = defaultMaxSteps
	}
	if maxSteps < 1 {
		return nil, NewError(ErrInvalidSchema, "max_total_steps must be >= 1", nil)
	}

	schema := req.StateSchema
	if schema == nil {
		schema = reducer.Schema{}
	}
	initState, err := reducer.InitState(schema, req.InitialState, strictState)
	if err != nil {
		return nil, NewError(ErrInvalidSchema, err.Error(), nil)
	}

	now := s.now()
	nowStr := formatTime(now)
	runID := newID("run")

	nodeRows := make([]store.NodeRow, 0, len(req.Nodes))
	gNodes := make([]graphNode, 0, len(req.Nodes))
	nodeIDSet := make(map[string]bool, len(req.Nodes))
	for _, ns := range req.Nodes {
		nr, buildErr := buildNodeRow(runID, ns, nowStr)
		if buildErr != nil {
			return nil, buildErr
		}
		nodeRows = append(nodeRows, nr)
		nodeIDSet[nr.ID] = true
		gNodes = append(gNodes, graphNode{
			id:          nr.ID,
			compartment: strVal(nr.Compartment),
			maxRetries:  nr.MaxRetries,
		})
	}

	for _, nr := range nodeRows {
		if nr.ParentNodeID != nil && !nodeIDSet[*nr.ParentNodeID] {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("node %q references unknown parent_node_id %q", nr.ID, *nr.ParentNodeID), nil)
		}
	}

	edgeRows := make([]store.EdgeRow, 0, len(req.Edges))
	gEdges := make([]graphEdge, 0, len(req.Edges))
	for i, es := range req.Edges {
		er, ge, buildErr := buildEdgeRow(runID, es, i)
		if buildErr != nil {
			return nil, buildErr
		}
		edgeRows = append(edgeRows, er)
		gEdges = append(gEdges, ge)
	}

	valRes, err := validateGraph(gNodes, gEdges, req.IsolationPolicy)
	if err != nil {
		return nil, err
	}

	// Non-cycle nodes still require max_retries >= 1.
	for _, nr := range nodeRows {
		if nr.MaxRetries < 1 {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("node %q has invalid max_retries %d (must be >= 1)", nr.ID, nr.MaxRetries), nil)
		}
	}

	for i := range edgeRows {
		edgeRows[i].IsBackEdge = valRes.backEdges[edgeRows[i].ID]
	}

	isoJSON, err := marshalOptionalJSON(req.IsolationPolicy)
	if err != nil {
		return nil, NewError(ErrInvalidSchema, fmt.Sprintf("encode isolation_policy: %v", err), nil)
	}

	meta := req.Metadata
	if meta == nil {
		meta = map[string]any{}
	}

	var resp *GraphSubmitResponse
	var emittedSeq int64
	err = s.store.WithTx(ctx, func(tx *store.Tx) error {
		if cached, ok, idErr := checkIdempotency[GraphSubmitResponse](ctx, tx, globalSubmitScope, req.IdempotencyKey, "graph_submit"); idErr != nil {
			return idErr
		} else if ok {
			resp = cached
			return nil
		}

		run := &store.RunRow{
			RunID:               runID,
			GraphID:             req.GraphID,
			Title:               req.Title,
			SchemaVersion:       1,
			Revision:            1,
			Status:              "running",
			MetadataJSON:        mustMarshalJSON(meta),
			StateSchemaJSON:     mustMarshalJSON(schema),
			StateJSON:           mustMarshalJSON(initState),
			IsolationPolicyJSON: isoJSON,
			DefaultCycleBudget:  cycleBudget,
			MaxTotalSteps:       maxSteps,
			TotalSteps:          0,
			StrictState:         strictState,
			LockedTopology:      req.LockedTopology,
			CreatedAt:           nowStr,
			UpdatedAt:           nowStr,
		}
		if err := tx.InsertRun(ctx, run); err != nil {
			return err
		}
		for i := range nodeRows {
			if err := tx.InsertNode(ctx, &nodeRows[i]); err != nil {
				return err
			}
		}
		for i := range edgeRows {
			if err := tx.InsertEdge(ctx, &edgeRows[i]); err != nil {
				return err
			}
		}

		if _, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         runID,
			TS:            nowStr,
			ActorType:     "system",
			ActorID:       "organon",
			EventType:     "run.created",
			GraphRevision: run.Revision,
			PayloadJSON:   mustMarshalJSON(map[string]any{"graph_id": req.GraphID, "title": req.Title, "node_count": len(nodeRows), "edge_count": len(edgeRows), "locked_topology": req.LockedTopology}),
		}); err != nil {
			return err
		}

		readyNodes, openedGates, err := s.advanceGraph(ctx, tx, run, now)
		if err != nil {
			return err
		}

		// Capture an automatic initial checkpoint so event-seq rollback always has a base snapshot.
		if _, err := tx.SaveCheckpoint(ctx, newID("chk"), runID, "initial", "auto", nowStr); err != nil {
			return err
		}

		emittedSeq, err = tx.LatestEventSeq(ctx, runID)
		if err != nil {
			return err
		}

		resp = &GraphSubmitResponse{
			RunID:          runID,
			GraphID:        run.GraphID,
			Revision:       run.Revision,
			Status:         run.Status,
			LockedTopology: run.LockedTopology,
			ReadyNodes:     readyNodes,
			OpenedGates:    openedGates,
			CyclesDetected: valRes.cyclesDetected,
			VisualizerURL:  s.visualizerURL(runID, ""),
		}
		return saveIdempotency(ctx, tx, globalSubmitScope, req.IdempotencyKey, "graph_submit", resp, now)
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(resp.RunID, emittedSeq)
	return resp, nil
}

// GraphStatus returns the authoritative snapshot of a run.
func (s *Service) GraphStatus(ctx context.Context, req GraphStatusRequest) (*GraphStatusResponse, error) {
	if strings.TrimSpace(req.RunID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id is required", nil)
	}
	includeNodes := req.IncludeNodes == nil || *req.IncludeNodes
	includeEdges := req.IncludeEdges == nil || *req.IncludeEdges
	includeState := req.IncludeState == nil || *req.IncludeState

	now := s.now()
	var resp *GraphStatusResponse
	var sweptSeq int64
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		if swept, seq, err := s.sweepExpiredLeases(ctx, tx, run, now); err != nil {
			return err
		} else if swept {
			sweptSeq = seq
		}
		out, err := s.buildGraphStatusInTx(ctx, tx, run, includeNodes, includeEdges, includeState, req.StatusFilter)
		if err != nil {
			return err
		}
		resp = out
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(req.RunID, sweptSeq)
	return resp, nil
}

func (s *Service) buildGraphStatusInTx(
	ctx context.Context,
	tx *store.Tx,
	run *store.RunRow,
	includeNodes, includeEdges, includeState bool,
	statusFilter []string,
) (*GraphStatusResponse, error) {
	nodes, err := tx.ListNodes(ctx, run.RunID)
	if err != nil {
		return nil, err
	}
	edges, err := tx.ListEdges(ctx, run.RunID)
	if err != nil {
		return nil, err
	}
	openGates, err := tx.ListOpenGates(ctx, run.RunID)
	if err != nil {
		return nil, err
	}

	counts := map[string]int{
		"pending":     0,
		"ready":       0,
		"in_progress": 0,
		"blocked":     0,
		"passed":      0,
		"failed":      0,
		"skipped":     0,
	}
	for _, n := range nodes {
		counts[n.Status]++
	}

	gateViews := make([]GateView, 0, len(openGates))
	for _, g := range openGates {
		gateViews = append(gateViews, toGateView(g))
	}

	activeCycles := make([]ActiveCycleView, 0)
	for _, e := range edges {
		if e.IsBackEdge {
			activeCycles = append(activeCycles, ActiveCycleView{
				EdgeID:         e.ID,
				From:           e.FromNode,
				To:             e.ToNode,
				TraversalCount: e.TraversalCount,
				MaxTraversals:  e.MaxTraversals,
			})
		}
	}

	out := &GraphStatusResponse{
		RunID:          run.RunID,
		GraphID:        run.GraphID,
		Title:          run.Title,
		Status:         run.Status,
		Revision:       run.Revision,
		TotalSteps:     run.TotalSteps,
		MaxTotalSteps:  run.MaxTotalSteps,
		Counts:         counts,
		LockedTopology: run.LockedTopology,
		OpenGates:      gateViews,
		ActiveCycles:   activeCycles,
		VisualizerURL:  s.visualizerURL(run.RunID, ""),
	}

	if includeState {
		out.State = decodeMap(run.StateJSON)
	}
	if includeNodes {
		filterSet := make(map[string]bool, len(statusFilter))
		for _, st := range statusFilter {
			filterSet[st] = true
		}
		views := make([]NodeView, 0, len(nodes))
		for _, n := range nodes {
			if len(filterSet) > 0 && !filterSet[n.Status] {
				continue
			}
			views = append(views, toNodeView(n))
		}
		out.Nodes = views
	}
	if includeEdges {
		eviews := make([]EdgeView, 0, len(edges))
		for _, e := range edges {
			eviews = append(eviews, toEdgeView(e))
		}
		out.Edges = eviews
	}
	return out, nil
}

// GraphNextWork sweeps expired leases and returns ranked ready nodes with redacted state slices.
func (s *Service) GraphNextWork(ctx context.Context, req GraphNextWorkRequest) (*GraphNextWorkResponse, error) {
	if strings.TrimSpace(req.RunID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id is required", nil)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 5
	}
	if limit > 20 {
		limit = 20
	}

	now := s.now()
	var resp *GraphNextWorkResponse
	var sweptSeq int64
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		if swept, seq, err := s.sweepExpiredLeases(ctx, tx, run, now); err != nil {
			return err
		} else if swept {
			sweptSeq = seq
		}

		policy := decodeIsolationPolicy(run.IsolationPolicyJSON)
		if req.Compartment != "" && req.SessionID != "" {
			if err := checkSessionTaint(ctx, tx, run.RunID, req.SessionID, req.Compartment, policy); err != nil {
				return err
			}
		}

		var seenComps []string
		if req.SessionID != "" && policy != nil {
			seenComps, err = tx.ListSessionCompartments(ctx, run.RunID, req.SessionID)
			if err != nil {
				return err
			}
		}

		nodes, err := tx.ListNodes(ctx, run.RunID)
		if err != nil {
			return err
		}
		edges, err := tx.ListEdges(ctx, run.RunID)
		if err != nil {
			return err
		}
		openGates, err := tx.ListOpenGates(ctx, run.RunID)
		if err != nil {
			return err
		}

		nodeByID := make(map[string]store.NodeRow, len(nodes))
		nodeIDs := make([]string, 0, len(nodes))
		blockedSummary := map[string]int{}
		var readyCandidates []store.NodeRow
		for _, n := range nodes {
			nodeByID[n.ID] = n
			nodeIDs = append(nodeIDs, n.ID)
			switch n.Status {
			case "ready":
				readyCandidates = append(readyCandidates, n)
			case "in_progress", "pending", "blocked":
				blockedSummary[n.Status]++
			}
		}

		ranks := topologicalRanks(nodeIDs, toGraphEdges(edges))
		slices.SortFunc(readyCandidates, func(a, b store.NodeRow) int {
			// Higher priority first.
			if c := cmp.Compare(b.Priority, a.Priority); c != 0 {
				return c
			}
			// Earlier topological rank first.
			if c := cmp.Compare(ranks[a.ID], ranks[b.ID]); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})

		state := decodeMap(run.StateJSON)
		readyWork := make([]WorkItem, 0, limit)
		if run.Status != "paused" {
			for _, n := range readyCandidates {
				if len(readyWork) >= limit {
					break
				}
				comp := strVal(n.Compartment)
				if req.Compartment != "" && comp != req.Compartment {
					continue
				}
				if !capabilitiesSatisfied(decodeStringSlice(n.CapabilitiesJSON), req.Capabilities) {
					continue
				}
				if policy != nil && comp != "" && len(seenComps) > 0 {
					tainted := false
					for _, prev := range seenComps {
						if compartmentsDisjoint(policy, prev, comp) {
							tainted = true
							break
						}
					}
					if tainted {
						continue
					}
				}

				item, err := buildWorkItem(ctx, tx, run.RunID, n, state, nodeByID, edges, policy)
				if err != nil {
					return err
				}
				readyWork = append(readyWork, item)
			}
		}

		gateViews := make([]GateView, 0, len(openGates))
		for _, g := range openGates {
			gateViews = append(gateViews, toGateView(g))
		}

		resp = &GraphNextWorkResponse{
			RunID:          run.RunID,
			RunStatus:      run.Status,
			ReadyWork:      readyWork,
			WaitingGates:   gateViews,
			BlockedSummary: blockedSummary,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(req.RunID, sweptSeq)
	return resp, nil
}

// NodeClaim atomically claims a ready node with CAS lease fencing and compartment taint enforcement.
func (s *Service) NodeClaim(ctx context.Context, req NodeClaimRequest) (*NodeClaimResponse, error) {
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.NodeID) == "" || strings.TrimSpace(req.AgentID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id, node_id, and agent_id are required", nil)
	}
	ttl := req.LeaseTTLSeconds
	if ttl == 0 {
		ttl = defaultLeaseTTL
	}
	if ttl < minLeaseTTL || ttl > maxLeaseTTL {
		return nil, NewError(ErrInvalidSchema, fmt.Sprintf("lease_ttl_seconds must be between %d and %d", minLeaseTTL, maxLeaseTTL), nil)
	}

	now := s.now()
	nowStr := formatTime(now)
	expiresStr := formatTime(now.Add(time.Duration(ttl) * time.Second))

	var resp *NodeClaimResponse
	var emittedSeq int64
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if cached, ok, idErr := checkIdempotency[NodeClaimResponse](ctx, tx, req.RunID, req.IdempotencyKey, "node_claim"); idErr != nil {
			return idErr
		} else if ok {
			resp = cached
			return nil
		}

		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		if _, _, err := s.sweepExpiredLeases(ctx, tx, run, now); err != nil {
			return err
		}
		if run.Status == "paused" {
			return NewError(ErrNodeNotReady, fmt.Sprintf("run %q is paused", run.RunID), map[string]any{
				"run_id":     run.RunID,
				"run_status": run.Status,
			})
		}

		if run.TotalSteps >= run.MaxTotalSteps {
			return NewError(ErrCycleBudgetExhausted, fmt.Sprintf("run %q reached max_total_steps (%d)", run.RunID, run.MaxTotalSteps), map[string]any{
				"total_steps":     run.TotalSteps,
				"max_total_steps": run.MaxTotalSteps,
			})
		}

		node, err := tx.GetNode(ctx, req.RunID, req.NodeID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		if node.Status != "ready" {
			return NewError(ErrNodeNotReady, fmt.Sprintf("node %q is %q, expected ready", node.ID, node.Status), map[string]any{
				"node_id": node.ID,
				"status":  node.Status,
			})
		}
		if node.Attempt >= node.MaxRetries {
			return NewError(ErrCycleBudgetExhausted, fmt.Sprintf("node %q exhausted max_retries (%d)", node.ID, node.MaxRetries), map[string]any{
				"node_id":     node.ID,
				"attempt":     node.Attempt,
				"max_retries": node.MaxRetries,
			})
		}

		policy := decodeIsolationPolicy(run.IsolationPolicyJSON)
		comp := strVal(node.Compartment)
		if err := checkSessionTaint(ctx, tx, run.RunID, req.SessionID, comp, policy); err != nil {
			return err
		}

		leaseID := newID("lease")
		node.Status = "in_progress"
		node.Revision++
		node.AssignedAgent = strPtr(req.AgentID)
		node.AssignedSessionID = strPtr(req.SessionID)
		node.LeaseID = strPtr(leaseID)
		node.LeaseExpiresAt = strPtr(expiresStr)
		node.LastHeartbeatAt = strPtr(nowStr)
		node.Attempt++
		node.ProgressPercent = 0
		node.ProgressSummary = ""
		node.UpdatedAt = nowStr

		claimed, err := tx.ClaimNodeCAS(ctx, node)
		if err != nil {
			return err
		}
		if !claimed {
			return NewError(ErrNodeNotReady, fmt.Sprintf("node %q was claimed concurrently", node.ID), map[string]any{"node_id": node.ID})
		}

		if err := tx.InsertNodeAttempt(ctx, &store.NodeAttemptRow{
			RunID:     run.RunID,
			NodeID:    node.ID,
			Attempt:   node.Attempt,
			AgentID:   strPtr(req.AgentID),
			LeaseID:   strPtr(leaseID),
			Status:    "in_progress",
			StartedAt: nowStr,
		}); err != nil {
			return err
		}

		if req.SessionID != "" && comp != "" {
			if err := tx.RecordSessionCompartment(ctx, &store.SessionCompartmentRow{
				RunID:       run.RunID,
				SessionID:   req.SessionID,
				Compartment: comp,
				FirstSeenAt: nowStr,
			}); err != nil {
				return err
			}
		}

		claimSeq, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         run.RunID,
			TS:            nowStr,
			ActorType:     "agent",
			ActorID:       req.AgentID,
			EventType:     "node.claimed",
			NodeID:        strPtr(node.ID),
			GraphRevision: run.Revision,
			PayloadJSON: mustMarshalJSON(map[string]any{
				"attempt":          node.Attempt,
				"lease_id":         leaseID,
				"lease_expires_at": expiresStr,
				"session_id":       req.SessionID,
				"compartment":      comp,
			}),
		})
		if err != nil {
			return err
		}
		emittedSeq = claimSeq

		allNodes, err := tx.ListNodes(ctx, run.RunID)
		if err != nil {
			return err
		}
		allEdges, err := tx.ListEdges(ctx, run.RunID)
		if err != nil {
			return err
		}
		nodeByID := make(map[string]store.NodeRow, len(allNodes))
		for _, n := range allNodes {
			nodeByID[n.ID] = n
		}
		workCtx, err := buildWorkItem(ctx, tx, run.RunID, *node, decodeMap(run.StateJSON), nodeByID, allEdges, policy)
		if err != nil {
			return err
		}

		resp = &NodeClaimResponse{
			RunID:          run.RunID,
			NodeID:         node.ID,
			Status:         node.Status,
			Attempt:        node.Attempt,
			LeaseID:        leaseID,
			LeaseExpiresAt: expiresStr,
			Context:        workCtx,
		}
		return saveIdempotency(ctx, tx, req.RunID, req.IdempotencyKey, "node_claim", resp, now)
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(resp.RunID, emittedSeq)
	return resp, nil
}

// NodeHeartbeat extends an active lease on an in_progress node.
func (s *Service) NodeHeartbeat(ctx context.Context, req NodeHeartbeatRequest) (*NodeHeartbeatResponse, error) {
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.NodeID) == "" || strings.TrimSpace(req.LeaseID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id, node_id, and lease_id are required", nil)
	}
	extend := req.ExtendSeconds
	if extend == 0 {
		extend = defaultLeaseTTL
	}
	if extend < minLeaseTTL || extend > maxLeaseTTL {
		return nil, NewError(ErrInvalidSchema, fmt.Sprintf("extend_seconds must be between %d and %d", minLeaseTTL, maxLeaseTTL), nil)
	}

	now := s.now()
	nowStr := formatTime(now)
	expiresStr := formatTime(now.Add(time.Duration(extend) * time.Second))

	var resp *NodeHeartbeatResponse
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		node, err := s.validateActiveLease(ctx, tx, run, req.NodeID, req.LeaseID, now)
		if err != nil {
			return err
		}

		node.LeaseExpiresAt = strPtr(expiresStr)
		node.LastHeartbeatAt = strPtr(nowStr)
		node.UpdatedAt = nowStr
		if err := tx.UpdateNode(ctx, node); err != nil {
			return err
		}

		resp = &NodeHeartbeatResponse{
			NodeID:         node.ID,
			LeaseID:        req.LeaseID,
			LeaseExpiresAt: expiresStr,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// NodeProgress reports incremental progress, logs, and intermediate artifacts while refreshing the lease.
func (s *Service) NodeProgress(ctx context.Context, req NodeProgressRequest) (*NodeProgressResponse, error) {
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.NodeID) == "" || strings.TrimSpace(req.LeaseID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id, node_id, and lease_id are required", nil)
	}
	if req.Percent != nil && (*req.Percent < 0 || *req.Percent > 100) {
		return nil, NewError(ErrInvalidSchema, "percent must be between 0 and 100", nil)
	}

	now := s.now()
	nowStr := formatTime(now)
	expiresStr := formatTime(now.Add(defaultLeaseTTL * time.Second))

	var resp *NodeProgressResponse
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		node, err := s.validateActiveLease(ctx, tx, run, req.NodeID, req.LeaseID, now)
		if err != nil {
			return err
		}

		if req.Percent != nil {
			node.ProgressPercent = *req.Percent
		}
		if req.Summary != "" {
			node.ProgressSummary = req.Summary
		}
		node.LeaseExpiresAt = strPtr(expiresStr)
		node.LastHeartbeatAt = strPtr(nowStr)
		node.UpdatedAt = nowStr
		if err := tx.UpdateNode(ctx, node); err != nil {
			return err
		}

		artIDs, err := insertArtifacts(ctx, tx, run.RunID, node.ID, node.Attempt, req.Artifacts, nowStr)
		if err != nil {
			return err
		}

		payload := map[string]any{
			"progress_percent": node.ProgressPercent,
			"progress_summary": node.ProgressSummary,
		}
		if req.LogEntry != nil {
			payload["log_entry"] = req.LogEntry
		}
		if len(artIDs) > 0 {
			payload["artifact_ids"] = artIDs
		}

		seq, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         run.RunID,
			TS:            nowStr,
			ActorType:     "agent",
			ActorID:       strVal(node.AssignedAgent),
			EventType:     "node.progress",
			NodeID:        strPtr(node.ID),
			GraphRevision: run.Revision,
			PayloadJSON:   mustMarshalJSON(payload),
		})
		if err != nil {
			return err
		}

		resp = &NodeProgressResponse{
			NodeID:          node.ID,
			ProgressPercent: node.ProgressPercent,
			LeaseExpiresAt:  expiresStr,
			EventSeq:        seq,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(req.RunID, resp.EventSeq)
	return resp, nil
}

// NodeComplete marks a leased node passed (or fails it if opt-in local validators fail), applies reducers,
// evaluates outgoing edges, and unlocks newly ready nodes and gates.
func (s *Service) NodeComplete(ctx context.Context, req NodeCompleteRequest) (*NodeCompleteResponse, error) {
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.NodeID) == "" || strings.TrimSpace(req.LeaseID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id, node_id, and lease_id are required", nil)
	}

	// Execute opt-in local validators outside the SQLite write lock so commands never block WAL commits.
	var (
		valResults    []ValidatorResult
		valPassedPtr  *bool
		ranValidators bool
	)
	if s.opts.AllowLocalValidators {
		var validators []ValidatorSpec
		var cachedResp *NodeCompleteResponse
		err := s.store.WithTx(ctx, func(tx *store.Tx) error {
			if cached, ok, idErr := checkIdempotency[NodeCompleteResponse](ctx, tx, req.RunID, req.IdempotencyKey, "node_complete"); idErr != nil {
				return idErr
			} else if ok {
				cachedResp = cached
				return nil
			}
			run, err := tx.GetRun(ctx, req.RunID)
			if err != nil {
				return mapStoreNotFound(err)
			}
			node, err := s.validateActiveLease(ctx, tx, run, req.NodeID, req.LeaseID, s.now())
			if err != nil {
				return err
			}
			validators = decodeValidators(node.ValidatorsJSON)
			return nil
		})
		if err != nil {
			return nil, err
		}
		if cachedResp != nil {
			return cachedResp, nil
		}
		if len(validators) > 0 {
			var allPassed bool
			valResults, allPassed = runLocalValidators(ctx, validators)
			valPassedPtr = &allPassed
			ranValidators = true
		}
	}

	now := s.now()
	nowStr := formatTime(now)
	var resp *NodeCompleteResponse
	var emittedSeq int64

	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if cached, ok, idErr := checkIdempotency[NodeCompleteResponse](ctx, tx, req.RunID, req.IdempotencyKey, "node_complete"); idErr != nil {
			return idErr
		} else if ok {
			resp = cached
			return nil
		}

		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		if req.ExpectedRevision != nil && *req.ExpectedRevision != run.Revision {
			return NewError(ErrRevisionConflict, fmt.Sprintf("expected revision %d, actual %d", *req.ExpectedRevision, run.Revision), map[string]any{
				"expected_revision": *req.ExpectedRevision,
				"actual_revision":   run.Revision,
			})
		}

		node, err := s.validateActiveLease(ctx, tx, run, req.NodeID, req.LeaseID, now)
		if err != nil {
			return err
		}
		if err := checkWritesState(node, req.StateUpdates); err != nil {
			return err
		}

		// If opt-in local validators failed, route through failure/cycle semantics instead of marking passed.
		if ranValidators && valPassedPtr != nil && !*valPassedPtr {
			failResp, failErr := s.failNodeInTx(ctx, tx, run, node, NodeFailRequest{
				RunID:            req.RunID,
				NodeID:           req.NodeID,
				LeaseID:          req.LeaseID,
				ExpectedRevision: req.ExpectedRevision,
				ErrorSummary:     summarizeValidatorFailures(valResults),
				FailureClass:     "validator_failed",
				Diagnostics:      map[string]any{"validator_results": valResults},
				Artifacts:        req.Artifacts,
				StateUpdates:     req.StateUpdates,
			}, now)
			if failErr != nil {
				return failErr
			}
			resp = &NodeCompleteResponse{
				RunID:            run.RunID,
				NodeID:           node.ID,
				Status:           failResp.Status,
				RunStatus:        failResp.RunStatus,
				NewlyReadyNodes:  failResp.NewlyReadyNodes,
				NewlyOpenedGates: failResp.NewlyOpenedGates,
				ValidatorResults: valResults,
				ValidatorsPassed: valPassedPtr,
				CycleTriggered:   failResp.CycleTriggered,
				StateRevision:    run.Revision,
				EventSeq:         failResp.EventSeq,
			}
			emittedSeq = failResp.EventSeq
			return saveIdempotency(ctx, tx, req.RunID, req.IdempotencyKey, "node_complete", resp, now)
		}

		edges, err := tx.ListEdges(ctx, run.RunID)
		if err != nil {
			return err
		}
		gEdges := toGraphEdges(edges)

		latestSeq, err := tx.LatestEventSeq(ctx, run.RunID)
		if err != nil {
			return err
		}

		updatedState, deltaJSON, err := s.applyStateUpdates(ctx, tx, run, node.ID, req.ExpectedRevision, req.StateUpdates, latestSeq+1, gEdges)
		if err != nil {
			return err
		}

		artIDs, err := insertArtifacts(ctx, tx, run.RunID, node.ID, node.Attempt, req.Artifacts, nowStr)
		if err != nil {
			return err
		}

		agentID := strVal(node.AssignedAgent)
		node.Status = "passed"
		node.Revision++
		node.ProgressPercent = 100
		if req.Summary != "" {
			node.ProgressSummary = req.Summary
		}
		if req.Outputs != nil {
			node.OutputsJSON = mustMarshalJSON(req.Outputs)
		}
		node.LeaseID = nil
		node.LeaseExpiresAt = nil
		node.LastHeartbeatAt = nil
		node.UpdatedAt = nowStr
		if err := tx.UpdateNode(ctx, node); err != nil {
			return err
		}

		attemptDiag := map[string]any{}
		if len(req.CriteriaResults) > 0 {
			attemptDiag["criteria_results"] = req.CriteriaResults
		}
		if ranValidators {
			attemptDiag["validator_results"] = valResults
		}
		var diagJSON *string
		if len(attemptDiag) > 0 {
			s := mustMarshalJSON(attemptDiag)
			diagJSON = &s
		}

		if err := tx.UpdateNodeAttempt(ctx, &store.NodeAttemptRow{
			RunID:           run.RunID,
			NodeID:          node.ID,
			Attempt:         node.Attempt,
			Status:          "passed",
			FinishedAt:      strPtr(nowStr),
			Summary:         strPtr(req.Summary),
			DiagnosticsJSON: diagJSON,
			StateDeltaJSON:  deltaJSON,
		}); err != nil {
			return err
		}

		run.TotalSteps++
		run.Revision++
		run.UpdatedAt = nowStr
		if err := tx.UpdateRun(ctx, run); err != nil {
			return err
		}

		evPayload := map[string]any{
			"attempt":          node.Attempt,
			"summary":          req.Summary,
			"outputs":          req.Outputs,
			"criteria_results": req.CriteriaResults,
		}
		if len(artIDs) > 0 {
			evPayload["artifact_ids"] = artIDs
		}
		if ranValidators {
			evPayload["validator_results"] = valResults
		}

		evSeq, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:          run.RunID,
			TS:             nowStr,
			ActorType:      "agent",
			ActorID:        agentID,
			EventType:      "node.completed",
			NodeID:         strPtr(node.ID),
			GraphRevision:  run.Revision,
			PayloadJSON:    mustMarshalJSON(evPayload),
			StateDeltaJSON: deltaJSON,
		})
		if err != nil {
			return err
		}

		// Evaluate outgoing conditional edges from this completed node.
		evalCtx := map[string]any{
			"state": updatedState,
			"node": map[string]any{
				"id":          node.ID,
				"kind":        node.Kind,
				"status":      node.Status,
				"attempt":     node.Attempt,
				"max_retries": node.MaxRetries,
				"priority":    node.Priority,
				"compartment": strVal(node.Compartment),
			},
			"result": map[string]any{
				"summary":          req.Summary,
				"outputs":          req.Outputs,
				"criteria_results": req.CriteriaResults,
				"passed":           true,
			},
		}

		var cycleTriggered *CycleTriggerView
		for i := range edges {
			e := &edges[i]
			if e.FromNode != node.ID || e.Kind != "conditional" {
				continue
			}
			evalCtx["edge"] = map[string]any{
				"id":               e.ID,
				"kind":             e.Kind,
				"traversal_count":  e.TraversalCount,
				"max_traversals":   e.MaxTraversals,
				"budget_exhausted": e.TraversalCount >= e.MaxTraversals,
			}
			matched, evalErr := expr.EvalBool(strVal(e.ConditionExpr), evalCtx)
			if evalErr != nil {
				return NewError(ErrInvalidCondition, fmt.Sprintf("evaluate condition on edge %q: %v", e.ID, evalErr), map[string]any{"edge_id": e.ID})
			}
			if !matched {
				continue
			}

			if e.IsBackEdge {
				trig, _, trigSeq, trigErr := s.tryTraverseBackEdge(ctx, tx, run, node, e, edges, map[string]any{
					"from_node": node.ID,
					"summary":   req.Summary,
					"outputs":   req.Outputs,
				}, agentID, now)
				if trigErr != nil {
					return trigErr
				}
				if trigSeq > evSeq {
					evSeq = trigSeq
				}
				if trig != nil {
					cycleTriggered = trig
					break
				}
				continue
			}

			e.TraversalCount++
			if err := tx.UpdateEdge(ctx, e); err != nil {
				return err
			}
			tSeq, err := tx.AppendEvent(ctx, &store.EventRow{
				RunID:         run.RunID,
				TS:            nowStr,
				ActorType:     "system",
				ActorID:       "organon",
				EventType:     "edge.traversed",
				NodeID:        strPtr(node.ID),
				EdgeID:        strPtr(e.ID),
				GraphRevision: run.Revision,
				PayloadJSON: mapToJSON(map[string]any{
					"from":            e.FromNode,
					"to":              e.ToNode,
					"kind":            e.Kind,
					"traversal_count": e.TraversalCount,
					"max_traversals":  e.MaxTraversals,
				}),
			})
			if err != nil {
				return err
			}
			evSeq = tSeq
		}

		newlyReady, newlyGates, err := s.advanceGraph(ctx, tx, run, now)
		if err != nil {
			return err
		}

		latestNode, err := tx.GetNode(ctx, run.RunID, node.ID)
		if err != nil {
			return err
		}
		if latest, lErr := tx.LatestEventSeq(ctx, run.RunID); lErr == nil && latest > evSeq {
			evSeq = latest
		}

		resp = &NodeCompleteResponse{
			RunID:            run.RunID,
			NodeID:           node.ID,
			Status:           latestNode.Status,
			RunStatus:        run.Status,
			NewlyReadyNodes:  newlyReady,
			NewlyOpenedGates: newlyGates,
			ValidatorResults: valResults,
			ValidatorsPassed: valPassedPtr,
			CycleTriggered:   cycleTriggered,
			StateRevision:    run.Revision,
			EventSeq:         evSeq,
		}
		emittedSeq = evSeq
		return saveIdempotency(ctx, tx, req.RunID, req.IdempotencyKey, "node_complete", resp, now)
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(resp.RunID, emittedSeq)
	return resp, nil
}

// NodeFail records a node failure, preserves immutable attempt history, evaluates bounded on_fail
// and conditional back-edges, and escalates or terminates when cycle budgets are exhausted.
func (s *Service) NodeFail(ctx context.Context, req NodeFailRequest) (*NodeFailResponse, error) {
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.NodeID) == "" || strings.TrimSpace(req.LeaseID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id, node_id, and lease_id are required", nil)
	}
	if strings.TrimSpace(req.ErrorSummary) == "" {
		return nil, NewError(ErrInvalidSchema, "error_summary is required", nil)
	}

	now := s.now()
	var resp *NodeFailResponse
	var emittedSeq int64
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if cached, ok, idErr := checkIdempotency[NodeFailResponse](ctx, tx, req.RunID, req.IdempotencyKey, "node_fail"); idErr != nil {
			return idErr
		} else if ok {
			resp = cached
			return nil
		}

		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		if req.ExpectedRevision != nil && *req.ExpectedRevision != run.Revision {
			return NewError(ErrRevisionConflict, fmt.Sprintf("expected revision %d, actual %d", *req.ExpectedRevision, run.Revision), nil)
		}

		node, err := s.validateActiveLease(ctx, tx, run, req.NodeID, req.LeaseID, now)
		if err != nil {
			return err
		}
		if err := checkWritesState(node, req.StateUpdates); err != nil {
			return err
		}

		resp, err = s.failNodeInTx(ctx, tx, run, node, req, now)
		if err != nil {
			return err
		}
		emittedSeq = resp.EventSeq
		return saveIdempotency(ctx, tx, req.RunID, req.IdempotencyKey, "node_fail", resp, now)
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(resp.RunID, emittedSeq)
	return resp, nil
}

func (s *Service) failNodeInTx(ctx context.Context, tx *store.Tx, run *store.RunRow, node *store.NodeRow, req NodeFailRequest, now time.Time) (*NodeFailResponse, error) {
	nowStr := formatTime(now)
	edges, err := tx.ListEdges(ctx, run.RunID)
	if err != nil {
		return nil, err
	}
	gEdges := toGraphEdges(edges)

	latestSeq, err := tx.LatestEventSeq(ctx, run.RunID)
	if err != nil {
		return nil, err
	}

	updatedState, deltaJSON, err := s.applyStateUpdates(ctx, tx, run, node.ID, req.ExpectedRevision, req.StateUpdates, latestSeq+1, gEdges)
	if err != nil {
		return nil, err
	}

	artIDs, err := insertArtifacts(ctx, tx, run.RunID, node.ID, node.Attempt, req.Artifacts, nowStr)
	if err != nil {
		return nil, err
	}

	errObj := map[string]any{
		"error_summary":    req.ErrorSummary,
		"failure_class":    req.FailureClass,
		"diagnostics":      req.Diagnostics,
		"failing_criteria": req.FailingCriteria,
		"artifacts":        artIDs,
	}
	errJSON := mustMarshalJSON(errObj)
	agentID := strVal(node.AssignedAgent)

	node.Status = "failed"
	node.Revision++
	node.LeaseID = nil
	node.LeaseExpiresAt = nil
	node.LastHeartbeatAt = nil
	node.LastErrorJSON = &errJSON
	node.UpdatedAt = nowStr
	if err := tx.UpdateNode(ctx, node); err != nil {
		return nil, err
	}

	if err := tx.UpdateNodeAttempt(ctx, &store.NodeAttemptRow{
		RunID:           run.RunID,
		NodeID:          node.ID,
		Attempt:         node.Attempt,
		Status:          "failed",
		FinishedAt:      strPtr(nowStr),
		Summary:         strPtr(req.ErrorSummary),
		DiagnosticsJSON: &errJSON,
		StateDeltaJSON:  deltaJSON,
	}); err != nil {
		return nil, err
	}

	// If _last_failure is declared in state_schema, record it automatically.
	schema := decodeSchema(run.StateSchemaJSON)
	if _, hasLastFail := schema["_last_failure"]; hasLastFail {
		lf := map[string]any{
			"from_node":     node.ID,
			"attempt":       node.Attempt,
			"error_summary": req.ErrorSummary,
			"failure_class": req.FailureClass,
			"diagnostics":   req.Diagnostics,
			"artifacts":     artIDs,
		}
		if nextState, _, applyErr := reducer.Apply(schema, updatedState, map[string]any{"_last_failure": lf}, reducer.ApplyOptions{
			StrictState: run.StrictState,
			Version:     reducer.WriteVersion{EventSeq: latestSeq + 1, NodeID: node.ID},
		}); applyErr == nil {
			updatedState = nextState
			run.StateJSON = mustMarshalJSON(updatedState)
		}
	}

	run.TotalSteps++
	run.Revision++
	run.UpdatedAt = nowStr
	if err := tx.UpdateRun(ctx, run); err != nil {
		return nil, err
	}

	evSeq, err := tx.AppendEvent(ctx, &store.EventRow{
		RunID:          run.RunID,
		TS:             nowStr,
		ActorType:      "agent",
		ActorID:        agentID,
		EventType:      "node.failed",
		NodeID:         strPtr(node.ID),
		GraphRevision:  run.Revision,
		PayloadJSON:    errJSON,
		StateDeltaJSON: deltaJSON,
	})
	if err != nil {
		return nil, err
	}

	failureCtx := map[string]any{
		"from_node":        node.ID,
		"attempt":          node.Attempt,
		"summary":          req.ErrorSummary,
		"error_summary":    req.ErrorSummary,
		"failure_class":    req.FailureClass,
		"diagnostics":      req.Diagnostics,
		"failing_criteria": req.FailingCriteria,
		"artifacts":        artIDs,
	}

	evalCtx := map[string]any{
		"state": updatedState,
		"node": map[string]any{
			"id":          node.ID,
			"kind":        node.Kind,
			"status":      node.Status,
			"attempt":     node.Attempt,
			"max_retries": node.MaxRetries,
			"priority":    node.Priority,
			"compartment": strVal(node.Compartment),
		},
		"result": map[string]any{
			"error_summary":    req.ErrorSummary,
			"failure_class":    req.FailureClass,
			"diagnostics":      req.Diagnostics,
			"failing_criteria": req.FailingCriteria,
			"passed":           false,
		},
	}

	var cycleTriggered *CycleTriggerView
	budgetExhausted := false

	// Pass 1: Evaluate outgoing back-edges (on_fail or conditional back-edges) in deterministic edge.id order.
	for i := range edges {
		e := &edges[i]
		if e.FromNode != node.ID || !e.IsBackEdge {
			continue
		}
		if e.Kind != "on_fail" && e.Kind != "conditional" {
			continue
		}
		if e.ConditionExpr != nil && strings.TrimSpace(*e.ConditionExpr) != "" {
			evalCtx["edge"] = map[string]any{
				"id":               e.ID,
				"kind":             e.Kind,
				"traversal_count":  e.TraversalCount,
				"max_traversals":   e.MaxTraversals,
				"budget_exhausted": e.TraversalCount >= e.MaxTraversals,
			}
			ok, evalErr := expr.EvalBool(*e.ConditionExpr, evalCtx)
			if evalErr != nil {
				return nil, NewError(ErrInvalidCondition, fmt.Sprintf("evaluate condition on edge %q: %v", e.ID, evalErr), map[string]any{"edge_id": e.ID})
			}
			if !ok {
				continue
			}
		}

		trig, exhausted, trigSeq, trigErr := s.tryTraverseBackEdge(ctx, tx, run, node, e, edges, failureCtx, agentID, now)
		if trigErr != nil {
			return nil, trigErr
		}
		if trigSeq > evSeq {
			evSeq = trigSeq
		}
		if trig != nil {
			cycleTriggered = trig
			break
		}
		if exhausted {
			budgetExhausted = true
			break
		}
	}

	// Pass 2: If no cycle back-edge re-opened, evaluate outgoing forward on_fail / conditional escalation edges.
	if cycleTriggered == nil {
		for i := range edges {
			e := &edges[i]
			if e.FromNode != node.ID || e.IsBackEdge {
				continue
			}
			if e.Kind != "on_fail" && e.Kind != "conditional" {
				continue
			}
			if e.ConditionExpr != nil && strings.TrimSpace(*e.ConditionExpr) != "" {
				evalCtx["edge"] = map[string]any{
					"id":               e.ID,
					"kind":             e.Kind,
					"traversal_count":  e.TraversalCount,
					"max_traversals":   e.MaxTraversals,
					"budget_exhausted": budgetExhausted,
				}
				ok, evalErr := expr.EvalBool(*e.ConditionExpr, evalCtx)
				if evalErr != nil {
					return nil, NewError(ErrInvalidCondition, fmt.Sprintf("evaluate condition on edge %q: %v", e.ID, evalErr), map[string]any{"edge_id": e.ID})
				}
				if !ok {
					continue
				}
			}

			e.TraversalCount++
			if err := tx.UpdateEdge(ctx, e); err != nil {
				return nil, err
			}
			// Inject failure context into escalation/fallback target inputs.
			if targetNode, gErr := tx.GetNode(ctx, run.RunID, e.ToNode); gErr == nil {
				inputs := decodeMap(targetNode.InputsJSON)
				inputs["_failure_context"] = failureCtx
				targetNode.InputsJSON = mustMarshalJSON(inputs)
				targetNode.UpdatedAt = nowStr
				_ = tx.UpdateNode(ctx, targetNode)
			}
			tSeq, err := tx.AppendEvent(ctx, &store.EventRow{
				RunID:         run.RunID,
				TS:            nowStr,
				ActorType:     "system",
				ActorID:       "organon",
				EventType:     "edge.traversed",
				NodeID:        strPtr(node.ID),
				EdgeID:        strPtr(e.ID),
				GraphRevision: run.Revision,
				PayloadJSON: mapToJSON(map[string]any{
					"from":             e.FromNode,
					"to":               e.ToNode,
					"kind":             e.Kind,
					"budget_exhausted": budgetExhausted,
					"traversal_count":  e.TraversalCount,
					"max_traversals":   e.MaxTraversals,
				}),
			})
			if err != nil {
				return nil, err
			}
			evSeq = tSeq
		}
	}

	newlyReady, newlyGates, err := s.advanceGraph(ctx, tx, run, now)
	if err != nil {
		return nil, err
	}

	updatedNode, err := tx.GetNode(ctx, run.RunID, node.ID)
	if err != nil {
		return nil, err
	}
	if latest, lErr := tx.LatestEventSeq(ctx, run.RunID); lErr == nil && latest > evSeq {
		evSeq = latest
	}

	return &NodeFailResponse{
		RunID:            run.RunID,
		NodeID:           node.ID,
		Status:           updatedNode.Status,
		CycleTriggered:   cycleTriggered,
		BudgetExhausted:  budgetExhausted,
		NewlyReadyNodes:  newlyReady,
		NewlyOpenedGates: newlyGates,
		RunStatus:        run.Status,
		EventSeq:         evSeq,
	}, nil
}

func (s *Service) tryTraverseBackEdge(
	ctx context.Context,
	tx *store.Tx,
	run *store.RunRow,
	sourceNode *store.NodeRow,
	edge *store.EdgeRow,
	allEdges []store.EdgeRow,
	failureCtx map[string]any,
	actorID string,
	now time.Time,
) (*CycleTriggerView, bool, int64, error) {
	nowStr := formatTime(now)
	targetNode, err := tx.GetNode(ctx, run.RunID, edge.ToNode)
	if err != nil {
		return nil, false, 0, err
	}

	exhaustedReason := ""
	switch {
	case edge.TraversalCount >= edge.MaxTraversals:
		exhaustedReason = "edge_max_traversals_exhausted"
	case targetNode.Attempt >= targetNode.MaxRetries:
		exhaustedReason = "target_max_retries_exhausted"
	case run.TotalSteps >= run.MaxTotalSteps:
		exhaustedReason = "run_max_total_steps_exhausted"
	}

	if exhaustedReason != "" {
		seq, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         run.RunID,
			TS:            nowStr,
			ActorType:     "system",
			ActorID:       "organon",
			EventType:     "cycle.budget_exhausted",
			NodeID:        strPtr(sourceNode.ID),
			EdgeID:        strPtr(edge.ID),
			GraphRevision: run.Revision,
			PayloadJSON: mapToJSON(map[string]any{
				"reason":          exhaustedReason,
				"target_node":     targetNode.ID,
				"traversal_count": edge.TraversalCount,
				"max_traversals":  edge.MaxTraversals,
				"target_attempt":  targetNode.Attempt,
				"target_retries":  targetNode.MaxRetries,
				"total_steps":     run.TotalSteps,
				"max_total_steps": run.MaxTotalSteps,
			}),
		})
		return nil, true, seq, err
	}

	// Auto-capture cycle_boundary checkpoint before resetting cycle nodes.
	if _, err := tx.SaveCheckpoint(ctx, newID("chk"), run.RunID, fmt.Sprintf("cycle_%s_%d", edge.ID, edge.TraversalCount+1), "cycle_boundary", nowStr); err != nil {
		return nil, false, 0, err
	}

	edge.TraversalCount++
	if err := tx.UpdateEdge(ctx, edge); err != nil {
		return nil, false, 0, err
	}

	resetIDs := computeCycleResetSet(targetNode.ID, sourceNode.ID, toGraphEdges(allEdges))

	for _, id := range resetIDs {
		n, err := tx.GetNode(ctx, run.RunID, id)
		if err != nil {
			return nil, false, 0, err
		}
		if id == targetNode.ID {
			n.Status = "ready"
			inputs := decodeMap(n.InputsJSON)
			inputs["_failure_context"] = failureCtx
			n.InputsJSON = mustMarshalJSON(inputs)
		} else {
			n.Status = "pending"
		}
		n.Revision++
		n.LeaseID = nil
		n.LeaseExpiresAt = nil
		n.LastHeartbeatAt = nil
		n.AssignedAgent = nil
		n.AssignedSessionID = nil
		n.ProgressPercent = 0
		n.ProgressSummary = ""
		n.UpdatedAt = nowStr
		if err := tx.UpdateNode(ctx, n); err != nil {
			return nil, false, 0, err
		}
	}

	if _, err := tx.AppendEvent(ctx, &store.EventRow{
		RunID:         run.RunID,
		TS:            nowStr,
		ActorType:     "agent",
		ActorID:       actorID,
		EventType:     "edge.traversed",
		NodeID:        strPtr(sourceNode.ID),
		EdgeID:        strPtr(edge.ID),
		GraphRevision: run.Revision,
		PayloadJSON: mapToJSON(map[string]any{
			"from":            edge.FromNode,
			"to":              edge.ToNode,
			"kind":            edge.Kind,
			"is_back_edge":    true,
			"traversal_count": edge.TraversalCount,
			"max_traversals":  edge.MaxTraversals,
		}),
	}); err != nil {
		return nil, false, 0, err
	}

	seq, err := tx.AppendEvent(ctx, &store.EventRow{
		RunID:         run.RunID,
		TS:            nowStr,
		ActorType:     "system",
		ActorID:       "organon",
		EventType:     "cycle.reopened",
		NodeID:        strPtr(targetNode.ID),
		EdgeID:        strPtr(edge.ID),
		GraphRevision: run.Revision,
		PayloadJSON: mapToJSON(map[string]any{
			"source_node":     sourceNode.ID,
			"target_node":     targetNode.ID,
			"traversal_count": edge.TraversalCount,
			"max_traversals":  edge.MaxTraversals,
			"reset_nodes":     resetIDs,
			"failure_context": failureCtx,
		}),
	})
	if err != nil {
		return nil, false, 0, err
	}

	return &CycleTriggerView{
		EdgeID:         edge.ID,
		TargetNode:     targetNode.ID,
		TraversalCount: edge.TraversalCount,
		MaxTraversals:  edge.MaxTraversals,
		ResetNodes:     resetIDs,
	}, false, seq, nil
}

// validateActiveLease sweeps expired leases and validates that leaseID owns nodeID.
func (s *Service) validateActiveLease(ctx context.Context, tx *store.Tx, run *store.RunRow, nodeID, leaseID string, now time.Time) (*store.NodeRow, error) {
	node, err := tx.GetNode(ctx, run.RunID, nodeID)
	if err != nil {
		return nil, mapStoreNotFound(err)
	}

	// Check if this specific lease just expired before sweeping.
	if node.Status == "in_progress" && strVal(node.LeaseID) == leaseID && node.LeaseExpiresAt != nil {
		if exp, parseErr := parseTime(*node.LeaseExpiresAt); parseErr == nil && !now.Before(exp) {
			if _, _, sweepErr := s.sweepExpiredLeases(ctx, tx, run, now); sweepErr != nil {
				return nil, sweepErr
			}
			return nil, NewError(ErrLeaseExpired, fmt.Sprintf("lease %q on node %q has expired", leaseID, nodeID), map[string]any{
				"node_id":  nodeID,
				"lease_id": leaseID,
			})
		}
	}

	if _, _, err := s.sweepExpiredLeases(ctx, tx, run, now); err != nil {
		return nil, err
	}

	node, err = tx.GetNode(ctx, run.RunID, nodeID)
	if err != nil {
		return nil, mapStoreNotFound(err)
	}

	if node.Status == "in_progress" && strVal(node.LeaseID) == leaseID {
		return node, nil
	}

	// Distinguish previously expired lease vs mismatched lease.
	attempts, err := tx.ListNodeAttempts(ctx, run.RunID, nodeID)
	if err == nil {
		for _, a := range attempts {
			if strVal(a.LeaseID) == leaseID && a.Status == "lease_expired" {
				return nil, NewError(ErrLeaseExpired, fmt.Sprintf("lease %q on node %q expired", leaseID, nodeID), map[string]any{
					"node_id":  nodeID,
					"lease_id": leaseID,
				})
			}
		}
	}

	return nil, NewError(ErrLeaseMismatch, fmt.Sprintf("lease %q does not own node %q (status=%s)", leaseID, nodeID, node.Status), map[string]any{
		"node_id":        nodeID,
		"lease_id":       leaseID,
		"current_status": node.Status,
	})
}

func (s *Service) sweepExpiredLeases(ctx context.Context, tx *store.Tx, run *store.RunRow, now time.Time) (bool, int64, error) {
	nodes, err := tx.ListNodes(ctx, run.RunID)
	if err != nil {
		return false, 0, err
	}
	nowStr := formatTime(now)
	swept := false
	var maxSeq int64

	for i := range nodes {
		n := &nodes[i]
		if n.Status != "in_progress" || n.LeaseExpiresAt == nil {
			continue
		}
		exp, parseErr := parseTime(*n.LeaseExpiresAt)
		if parseErr != nil || now.Before(exp) {
			continue
		}

		expiredLease := strVal(n.LeaseID)
		expiredAgent := strVal(n.AssignedAgent)

		if err := tx.UpdateNodeAttempt(ctx, &store.NodeAttemptRow{
			RunID:      run.RunID,
			NodeID:     n.ID,
			Attempt:    n.Attempt,
			Status:     "lease_expired",
			FinishedAt: strPtr(nowStr),
			Summary:    strPtr("lease expired"),
		}); err != nil {
			return false, 0, err
		}

		requeued := n.Attempt < n.MaxRetries
		if requeued {
			n.Status = "ready"
		} else {
			n.Status = "failed"
		}
		n.Revision++
		n.LeaseID = nil
		n.LeaseExpiresAt = nil
		n.LastHeartbeatAt = nil
		n.AssignedAgent = nil
		n.AssignedSessionID = nil
		n.UpdatedAt = nowStr
		if err := tx.UpdateNode(ctx, n); err != nil {
			return false, 0, err
		}

		seq, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         run.RunID,
			TS:            nowStr,
			ActorType:     "system",
			ActorID:       "organon",
			EventType:     "lease.expired",
			NodeID:        strPtr(n.ID),
			GraphRevision: run.Revision,
			PayloadJSON: mapToJSON(map[string]any{
				"expired_lease_id":  expiredLease,
				"expired_agent_id":  expiredAgent,
				"attempt":           n.Attempt,
				"requeued":          requeued,
				"new_node_status":   n.Status,
				"retries_exhausted": !requeued,
			}),
		})
		if err != nil {
			return false, 0, err
		}
		if seq > maxSeq {
			maxSeq = seq
		}
		swept = true
	}

	if swept {
		if _, _, err := s.advanceGraph(ctx, tx, run, now); err != nil {
			return false, 0, err
		}
		if latest, lErr := tx.LatestEventSeq(ctx, run.RunID); lErr == nil && latest > maxSeq {
			maxSeq = latest
		}
	}
	return swept, maxSeq, nil
}

// advanceGraph evaluates node readiness, conditional pruning, automatic gate opening,
// subgraph/join completion, and run-level terminal status transitions.
func (s *Service) advanceGraph(ctx context.Context, tx *store.Tx, run *store.RunRow, now time.Time) ([]string, []string, error) {
	nowStr := formatTime(now)
	newlyReady := make([]string, 0)
	newlyOpenedGates := make([]string, 0)

	// Iterate to fixed point (handles chained auto-complete joins, subgraphs, or skipped branches).
	for range 64 {
		nodes, err := tx.ListNodes(ctx, run.RunID)
		if err != nil {
			return nil, nil, err
		}
		edges, err := tx.ListEdges(ctx, run.RunID)
		if err != nil {
			return nil, nil, err
		}

		nodeByID := make(map[string]*store.NodeRow, len(nodes))
		childrenByParent := make(map[string][]*store.NodeRow)
		for i := range nodes {
			n := &nodes[i]
			nodeByID[n.ID] = n
			if n.ParentNodeID != nil && *n.ParentNodeID != "" {
				childrenByParent[*n.ParentNodeID] = append(childrenByParent[*n.ParentNodeID], n)
			}
		}

		inFwd := make(map[string][]store.EdgeRow, len(nodes))
		outFwd := make(map[string][]store.EdgeRow, len(nodes))
		for _, e := range edges {
			if e.IsBackEdge {
				continue
			}
			inFwd[e.ToNode] = append(inFwd[e.ToNode], e)
			outFwd[e.FromNode] = append(outFwd[e.FromNode], e)
		}

		changed := false

		// 1. Evaluate pending nodes for readiness or conditional skipping.
		for i := range nodes {
			n := &nodes[i]
			if n.Status != "pending" {
				continue
			}
			incoming := inFwd[n.ID]
			decision := evaluateIncomingReadiness(n, incoming, nodeByID)
			switch decision {
			case "skip":
				n.Status = "skipped"
				n.Revision++
				n.UpdatedAt = nowStr
				if err := tx.UpdateNode(ctx, n); err != nil {
					return nil, nil, err
				}
				if _, err := tx.AppendEvent(ctx, &store.EventRow{
					RunID:         run.RunID,
					TS:            nowStr,
					ActorType:     "system",
					ActorID:       "organon",
					EventType:     "node.skipped",
					NodeID:        strPtr(n.ID),
					GraphRevision: run.Revision,
					PayloadJSON:   `{"reason":"incoming_branch_not_taken"}`,
				}); err != nil {
					return nil, nil, err
				}
				changed = true

			case "ready":
				if n.Kind == "gate" {
					gateID, err := s.openGateForNode(ctx, tx, run, n, "", nil, now)
					if err != nil {
						return nil, nil, err
					}
					newlyOpenedGates = append(newlyOpenedGates, gateID)
					changed = true
					continue
				}
				if n.Kind == "join" {
					inputs := decodeMap(n.InputsJSON)
					if auto, ok := inputs["auto_complete"].(bool); ok && auto {
						n.Status = "passed"
						n.Revision++
						n.ProgressPercent = 100
						n.UpdatedAt = nowStr
						if err := tx.UpdateNode(ctx, n); err != nil {
							return nil, nil, err
						}
						if _, err := tx.AppendEvent(ctx, &store.EventRow{
							RunID:         run.RunID,
							TS:            nowStr,
							ActorType:     "system",
							ActorID:       "organon",
							EventType:     "node.completed",
							NodeID:        strPtr(n.ID),
							GraphRevision: run.Revision,
							PayloadJSON:   `{"auto_completed":true,"kind":"join"}`,
						}); err != nil {
							return nil, nil, err
						}
						changed = true
						continue
					}
				}

				n.Status = "ready"
				n.Revision++
				n.UpdatedAt = nowStr
				if err := tx.UpdateNode(ctx, n); err != nil {
					return nil, nil, err
				}
				newlyReady = append(newlyReady, n.ID)
				changed = true
			}
		}

		// 2. Auto-complete subgraph containers when all their children have settled as passed/skipped.
		for i := range nodes {
			n := &nodes[i]
			if n.Kind != "subgraph" || (n.Status != "ready" && n.Status != "in_progress") {
				continue
			}
			children := childrenByParent[n.ID]
			if len(children) == 0 {
				continue
			}
			allDone := true
			anyPassed := false
			for _, ch := range children {
				if ch.Status == "passed" {
					anyPassed = true
					continue
				}
				if ch.Status == "skipped" {
					continue
				}
				allDone = false
				break
			}
			if allDone && anyPassed {
				n.Status = "passed"
				n.Revision++
				n.ProgressPercent = 100
				n.LeaseID = nil
				n.LeaseExpiresAt = nil
				n.UpdatedAt = nowStr
				if err := tx.UpdateNode(ctx, n); err != nil {
					return nil, nil, err
				}
				if _, err := tx.AppendEvent(ctx, &store.EventRow{
					RunID:         run.RunID,
					TS:            nowStr,
					ActorType:     "system",
					ActorID:       "organon",
					EventType:     "node.completed",
					NodeID:        strPtr(n.ID),
					GraphRevision: run.Revision,
					PayloadJSON:   `{"auto_completed":true,"kind":"subgraph"}`,
				}); err != nil {
					return nil, nil, err
				}
				changed = true
			}
		}

		if !changed {
			break
		}
	}

	// Recompute run status from final node and gate states.
	nodes, err := tx.ListNodes(ctx, run.RunID)
	if err != nil {
		return nil, nil, err
	}
	openGates, err := tx.ListOpenGates(ctx, run.RunID)
	if err != nil {
		return nil, nil, err
	}

	var hasReady, hasInProgress, hasBlocked, hasPending, hasFailed bool
	for _, n := range nodes {
		switch n.Status {
		case "ready":
			hasReady = true
		case "in_progress":
			hasInProgress = true
		case "blocked":
			hasBlocked = true
		case "pending":
			hasPending = true
		case "failed":
			hasFailed = true
		}
	}

	var newRunStatus string
	switch {
	case run.Status == "paused":
		newRunStatus = "paused"
	case len(openGates) > 0:
		newRunStatus = "waiting_gate"
	case hasInProgress || hasReady:
		newRunStatus = "running"
	case hasBlocked:
		newRunStatus = "waiting_gate"
	case hasFailed:
		newRunStatus = "failed"
	case !hasPending:
		newRunStatus = "completed"
	default:
		// Remaining pending nodes cannot unlock (e.g., deadlocked/failed predecessor).
		newRunStatus = "failed"
	}

	if newRunStatus != run.Status {
		run.Status = newRunStatus
		run.UpdatedAt = nowStr
		if err := tx.UpdateRun(ctx, run); err != nil {
			return nil, nil, err
		}
		evType := "run.status_changed"
		switch newRunStatus {
		case "completed":
			evType = "run.completed"
		case "failed":
			evType = "run.failed"
		case "aborted":
			evType = "run.aborted"
		}
		if _, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         run.RunID,
			TS:            nowStr,
			ActorType:     "system",
			ActorID:       "organon",
			EventType:     evType,
			GraphRevision: run.Revision,
			PayloadJSON:   mapToJSON(map[string]any{"status": newRunStatus}),
		}); err != nil {
			return nil, nil, err
		}
	}

	slices.Sort(newlyReady)
	slices.Sort(newlyOpenedGates)
	return newlyReady, newlyOpenedGates, nil
}

func evaluateIncomingReadiness(node *store.NodeRow, incoming []store.EdgeRow, nodeByID map[string]*store.NodeRow) string {
	if len(incoming) == 0 {
		return "ready"
	}

	var stdEdges []store.EdgeRow
	var trigEdges []store.EdgeRow
	for _, e := range incoming {
		if e.Kind == "depends_on" || e.Kind == "on_pass" {
			stdEdges = append(stdEdges, e)
		} else {
			trigEdges = append(trigEdges, e)
		}
	}

	// Check standard dependency edges (depends_on / on_pass).
	stdSatisfied := true
	stdAllSkipped := len(stdEdges) > 0
	for _, e := range stdEdges {
		pred := nodeByID[e.FromNode]
		if pred == nil {
			return "wait"
		}
		if pred.Status != "skipped" {
			stdAllSkipped = false
		}
		if node.Kind == "join" {
			if pred.Status != "passed" && pred.Status != "skipped" {
				stdSatisfied = false
			}
		} else {
			if pred.Status != "passed" {
				stdSatisfied = false
			}
		}
	}

	if len(stdEdges) > 0 && stdAllSkipped && len(trigEdges) == 0 {
		return "skip"
	}

	// Check triggered forward edges (on_fail / conditional).
	if len(trigEdges) > 0 {
		anyTaken := false
		allUntakenSettled := true
		for _, e := range trigEdges {
			if e.TraversalCount > 0 {
				anyTaken = true
				continue
			}
			pred := nodeByID[e.FromNode]
			if pred == nil {
				allUntakenSettled = false
				continue
			}
			// Only treat an untaken conditional/on_fail edge as permanently untaken if pred is
			// passed or skipped (if pred is still pending/ready/in_progress/blocked, it may still fire).
			if pred.Status != "passed" && pred.Status != "skipped" {
				allUntakenSettled = false
			}
		}

		if len(stdEdges) == 0 {
			if anyTaken {
				return "ready"
			}
			if allUntakenSettled {
				return "skip"
			}
			return "wait"
		}

		// Node has BOTH standard edges and triggered edges.
		if node.Kind == "join" {
			if !stdSatisfied {
				return "wait"
			}
			if anyTaken || allUntakenSettled {
				if stdAllSkipped && !anyTaken {
					return "skip"
				}
				return "ready"
			}
			return "wait"
		}
		if stdSatisfied && anyTaken {
			return "ready"
		}
		if allUntakenSettled && !anyTaken {
			return "skip"
		}
		return "wait"
	}

	if stdSatisfied {
		return "ready"
	}
	return "wait"
}

func (s *Service) openGateForNode(ctx context.Context, tx *store.Tx, run *store.RunRow, node *store.NodeRow, prompt string, gateCtx map[string]any, now time.Time) (string, error) {
	nowStr := formatTime(now)
	if strings.TrimSpace(prompt) == "" {
		if strings.TrimSpace(node.Description) != "" {
			prompt = node.Description
		} else {
			prompt = "Approval required for " + node.Title
		}
	}
	if gateCtx == nil {
		gateCtx = decodeMap(node.InputsJSON)
	}

	// Capture automatic pre_gate checkpoint before transitioning node to blocked.
	chk, err := tx.SaveCheckpoint(ctx, newID("chk"), run.RunID, "pre_gate_"+node.ID, "pre_gate", nowStr)
	if err != nil {
		return "", err
	}

	gateID := newID("gate")
	gate := &store.GateRow{
		GateID:      gateID,
		RunID:       run.RunID,
		NodeID:      node.ID,
		Status:      "open",
		Prompt:      prompt,
		ContextJSON: mustMarshalJSON(gateCtx),
		CreatedAt:   nowStr,
	}
	if err := tx.InsertGate(ctx, gate); err != nil {
		return "", err
	}

	node.Status = "blocked"
	node.Revision++
	node.LeaseID = nil
	node.LeaseExpiresAt = nil
	node.LastHeartbeatAt = nil
	node.UpdatedAt = nowStr
	if err := tx.UpdateNode(ctx, node); err != nil {
		return "", err
	}

	run.Status = "waiting_gate"
	run.UpdatedAt = nowStr
	if err := tx.UpdateRun(ctx, run); err != nil {
		return "", err
	}

	if _, err := tx.AppendEvent(ctx, &store.EventRow{
		RunID:         run.RunID,
		TS:            nowStr,
		ActorType:     "system",
		ActorID:       "organon",
		EventType:     "gate.opened",
		NodeID:        strPtr(node.ID),
		GraphRevision: run.Revision,
		PayloadJSON: mapToJSON(map[string]any{
			"gate_id":       gateID,
			"prompt":        prompt,
			"checkpoint_id": chk.CheckpointID,
			"context":       gateCtx,
		}),
	}); err != nil {
		return "", err
	}

	return gateID, nil
}

func (s *Service) applyStateUpdates(
	ctx context.Context,
	tx *store.Tx,
	run *store.RunRow,
	nodeID string,
	expectedRev *int,
	updates map[string]any,
	eventSeq int64,
	gEdges []graphEdge,
) (map[string]any, *string, error) {
	currentState := decodeMap(run.StateJSON)
	if len(updates) == 0 {
		return currentState, nil, nil
	}

	schema := decodeSchema(run.StateSchemaJSON)
	deltaEvents, err := tx.ListStateDeltaEvents(ctx, run.RunID)
	if err != nil {
		return nil, nil, err
	}

	lastVersions := make(map[string]reducer.WriteVersion)
	lastWriterNode := make(map[string]string)
	for _, ev := range deltaEvents {
		dm := decodeOptionalMap(ev.StateDeltaJSON)
		for k := range dm {
			lastVersions[k] = reducer.WriteVersion{EventSeq: ev.Seq, NodeID: strVal(ev.NodeID)}
			if ev.NodeID != nil && *ev.NodeID != "" {
				lastWriterNode[k] = *ev.NodeID
			}
		}
	}

	// Enforce replace concurrency safety: reject unserialized concurrent writes unless
	// expected_revision was supplied OR the prior writer has sequential forward ancestry to nodeID.
	replaceConflict := make(map[string]bool)
	if expectedRev == nil && nodeID != "" {
		for k := range updates {
			spec, ok := schema[k]
			if !ok || spec.Reducer != reducer.ReducerReplace {
				continue
			}
			prevWriter := lastWriterNode[k]
			if prevWriter == "" || prevWriter == nodeID {
				continue
			}
			if !hasForwardPath(prevWriter, nodeID, gEdges) {
				replaceConflict[k] = true
			}
		}
	}

	nextState, _, err := reducer.Apply(schema, currentState, updates, reducer.ApplyOptions{
		StrictState:     run.StrictState,
		Version:         reducer.WriteVersion{EventSeq: eventSeq, NodeID: nodeID},
		LastVersions:    lastVersions,
		ReplaceConflict: replaceConflict,
	})
	if err != nil {
		switch {
		case errors.Is(err, reducer.ErrStateConflict):
			return nil, nil, NewError(ErrStateConflict, err.Error(), map[string]any{"node_id": nodeID})
		case errors.Is(err, reducer.ErrInvalidSchema):
			return nil, nil, NewError(ErrInvalidSchema, err.Error(), map[string]any{"node_id": nodeID})
		default:
			return nil, nil, err
		}
	}

	run.StateJSON = mustMarshalJSON(nextState)
	deltaStr := mustMarshalJSON(updates)
	return nextState, &deltaStr, nil
}

func buildWorkItem(
	ctx context.Context,
	tx *store.Tx,
	runID string,
	n store.NodeRow,
	state map[string]any,
	nodeByID map[string]store.NodeRow,
	edges []store.EdgeRow,
	policy *IsolationPolicy,
) (WorkItem, error) {
	inputs := decodeMap(n.InputsJSON)
	var failCtx map[string]any
	if rawFC, ok := inputs["_failure_context"].(map[string]any); ok {
		failCtx = rawFC
	}

	// Collect direct upstream nodes along forward edges (and from failure context source if present).
	upSet := make(map[string]bool)
	for _, e := range edges {
		if !e.IsBackEdge && e.ToNode == n.ID {
			upSet[e.FromNode] = true
		}
	}
	if failCtx != nil {
		if fn, ok := failCtx["from_node"].(string); ok && fn != "" {
			upSet[fn] = true
		}
	}

	targetComp := strVal(n.Compartment)
	upIDs := make([]string, 0, len(upSet))
	for id := range upSet {
		if upNode, ok := nodeByID[id]; ok {
			if compartmentsDisjoint(policy, strVal(upNode.Compartment), targetComp) {
				continue
			}
		}
		upIDs = append(upIDs, id)
	}
	slices.Sort(upIDs)

	artRows, err := tx.ListArtifactsForNodes(ctx, runID, upIDs)
	if err != nil {
		return WorkItem{}, err
	}
	artViews := make([]ArtifactView, 0, len(artRows))
	for _, a := range artRows {
		artViews = append(artViews, toArtifactView(a))
	}

	return WorkItem{
		NodeID:             n.ID,
		Kind:               n.Kind,
		Title:              n.Title,
		Description:        n.Description,
		Priority:           n.Priority,
		Compartment:        targetComp,
		Attempt:            n.Attempt,
		MaxRetries:         n.MaxRetries,
		AcceptanceCriteria: decodeStringSlice(n.AcceptanceCriteriaJSON),
		Inputs:             inputs,
		FailureContext:     failCtx,
		StateSlice:         projectState(state, n.ReadsStateJSON),
		UpstreamArtifacts:  artViews,
	}, nil
}

func capabilitiesSatisfied(required, provided []string) bool {
	if len(required) == 0 || len(provided) == 0 {
		return true
	}
	for _, r := range required {
		if !slices.Contains(provided, r) {
			return false
		}
	}
	return true
}

func insertArtifacts(ctx context.Context, tx *store.Tx, runID, nodeID string, attempt int, inputs []ArtifactInput, nowStr string) ([]string, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(inputs))
	for _, in := range inputs {
		if strings.TrimSpace(in.Kind) == "" || strings.TrimSpace(in.URIOrPath) == "" {
			return nil, NewError(ErrInvalidSchema, "artifact kind and uri_or_path are required", nil)
		}
		artID := strings.TrimSpace(in.ArtifactID)
		if artID == "" {
			artID = newID("art")
		}
		meta := in.Metadata
		if meta == nil {
			meta = map[string]any{}
		}
		if err := tx.InsertArtifact(ctx, &store.ArtifactRow{
			ArtifactID:   artID,
			RunID:        runID,
			NodeID:       nodeID,
			Attempt:      attempt,
			Kind:         in.Kind,
			URIOrPath:    in.URIOrPath,
			SHA256:       strPtr(in.SHA256),
			MIMEType:     strPtr(in.MIMEType),
			MetadataJSON: mustMarshalJSON(meta),
			CreatedAt:    nowStr,
		}); err != nil {
			return nil, err
		}
		ids = append(ids, artID)
	}
	return ids, nil
}

func summarizeValidatorFailures(results []ValidatorResult) string {
	var failed []string
	for _, r := range results {
		if !r.Passed {
			failed = append(failed, fmt.Sprintf("%s (exit=%d)", r.Name, r.ExitCode))
		}
	}
	return "local validators failed: " + strings.Join(failed, ", ")
}

func mapToJSON(m map[string]any) string {
	return mustMarshalJSON(m)
}
