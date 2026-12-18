package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/exokomodo/organon/internal/reducer"
	"github.com/exokomodo/organon/internal/store"
)

// GraphExpand atomically expands a subgraph beneath parent_node_id after capturing a pre_expand
// checkpoint and validating the post-expansion graph (Tarjan SCC, conditions, required_cut_sets).
func (s *Service) GraphExpand(ctx context.Context, req GraphExpandRequest) (*GraphMutationResponse, error) {
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.ParentNodeID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id and parent_node_id are required", nil)
	}
	if len(req.Nodes) == 0 && len(req.Edges) == 0 && len(req.WireExitTo) == 0 {
		return nil, NewError(ErrInvalidSchema, "graph_expand requires at least one node or edge", nil)
	}

	now := s.now()
	nowStr := formatTime(now)
	var resp *GraphMutationResponse
	var emittedSeq int64

	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if cached, ok, idErr := checkIdempotency[GraphMutationResponse](ctx, tx, req.RunID, req.IdempotencyKey, "graph_expand"); idErr != nil {
			return idErr
		} else if ok {
			resp = cached
			return nil
		}

		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		if run.LockedTopology {
			return NewError(ErrTopologyLocked, fmt.Sprintf("run %q has locked_topology enabled; graph_expand is not permitted", run.RunID), map[string]any{
				"run_id":    run.RunID,
				"operation": "graph_expand",
			})
		}
		if req.ExpectedRevision != nil && *req.ExpectedRevision != run.Revision {
			return NewError(ErrRevisionConflict, fmt.Sprintf("expected revision %d, actual %d", *req.ExpectedRevision, run.Revision), map[string]any{
				"expected_revision": *req.ExpectedRevision,
				"actual_revision":   run.Revision,
			})
		}

		if _, err := tx.GetNode(ctx, run.RunID, req.ParentNodeID); err != nil {
			return mapStoreNotFound(err)
		}

		existingNodes, err := tx.ListNodes(ctx, run.RunID)
		if err != nil {
			return err
		}
		existingEdges, err := tx.ListEdges(ctx, run.RunID)
		if err != nil {
			return err
		}

		// Validate state_schema_additions before mutating.
		schema := decodeSchema(run.StateSchemaJSON)
		state := decodeMap(run.StateJSON)
		if len(req.StateSchemaAdditions) > 0 {
			if err := reducer.Validate(req.StateSchemaAdditions); err != nil {
				return NewError(ErrInvalidSchema, err.Error(), nil)
			}
			for k, spec := range req.StateSchemaAdditions {
				if _, exists := schema[k]; exists {
					return NewError(ErrInvalidSchema, fmt.Sprintf("state_schema key %q already exists", k), map[string]any{"key": k})
				}
				schema[k] = spec
			}
			addedDefaults, err := reducer.InitState(req.StateSchemaAdditions, nil, run.StrictState)
			if err != nil {
				return NewError(ErrInvalidSchema, err.Error(), nil)
			}
			for k, v := range addedDefaults {
				state[k] = v
			}
		}

		// Build candidate new nodes stamped with parent_node_id.
		newNodes := make([]store.NodeRow, 0, len(req.Nodes))
		addedNodeIDs := make([]string, 0, len(req.Nodes))
		for _, ns := range req.Nodes {
			if ns.ParentNodeID == "" {
				ns.ParentNodeID = req.ParentNodeID
			}
			nr, buildErr := buildNodeRow(run.RunID, ns, nowStr)
			if buildErr != nil {
				return buildErr
			}
			if nr.MaxRetries < 1 {
				return NewError(ErrInvalidSchema, fmt.Sprintf("node %q has invalid max_retries %d", nr.ID, nr.MaxRetries), nil)
			}
			newNodes = append(newNodes, nr)
			addedNodeIDs = append(addedNodeIDs, nr.ID)
		}

		allNewEdgeSpecs := make([]EdgeSpec, 0, len(req.Edges)+len(req.WireExitTo))
		allNewEdgeSpecs = append(allNewEdgeSpecs, req.Edges...)
		allNewEdgeSpecs = append(allNewEdgeSpecs, req.WireExitTo...)

		newEdges := make([]store.EdgeRow, 0, len(allNewEdgeSpecs))
		newGEdges := make([]graphEdge, 0, len(allNewEdgeSpecs))
		baseIdx := len(existingEdges)
		for i, es := range allNewEdgeSpecs {
			er, ge, buildErr := buildEdgeRow(run.RunID, es, baseIdx+i)
			if buildErr != nil {
				return buildErr
			}
			newEdges = append(newEdges, er)
			newGEdges = append(newGEdges, ge)
		}

		// Validate complete post-expansion graph in memory before writing.
		combinedNodes := make([]graphNode, 0, len(existingNodes)+len(newNodes))
		combinedNodes = append(combinedNodes, toGraphNodes(existingNodes)...)
		combinedNodes = append(combinedNodes, toGraphNodes(newNodes)...)

		combinedEdges := make([]graphEdge, 0, len(existingEdges)+len(newEdges))
		combinedEdges = append(combinedEdges, toGraphEdges(existingEdges)...)
		combinedEdges = append(combinedEdges, newGEdges...)

		policy := decodeIsolationPolicy(run.IsolationPolicyJSON)
		valRes, err := validateGraph(combinedNodes, combinedEdges, policy)
		if err != nil {
			return err
		}

		// Capture automatic pre_expand checkpoint before mutating topology.
		chk, err := tx.SaveCheckpoint(ctx, newID("chk"), run.RunID, "pre_expand_"+req.ParentNodeID, "pre_expand", nowStr)
		if err != nil {
			return err
		}

		for i := range newNodes {
			if err := tx.InsertNode(ctx, &newNodes[i]); err != nil {
				return err
			}
		}
		for i := range newEdges {
			newEdges[i].IsBackEdge = valRes.backEdges[newEdges[i].ID]
			if err := tx.InsertEdge(ctx, &newEdges[i]); err != nil {
				return err
			}
		}
		for i := range existingEdges {
			wantBack := valRes.backEdges[existingEdges[i].ID]
			if existingEdges[i].IsBackEdge != wantBack {
				existingEdges[i].IsBackEdge = wantBack
				if err := tx.UpdateEdge(ctx, &existingEdges[i]); err != nil {
					return err
				}
			}
		}

		run.StateSchemaJSON = mustMarshalJSON(schema)
		run.StateJSON = mustMarshalJSON(state)
		run.Revision++
		run.UpdatedAt = nowStr
		if err := tx.UpdateRun(ctx, run); err != nil {
			return err
		}

		if _, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         run.RunID,
			TS:            nowStr,
			ActorType:     "agent",
			ActorID:       "orchestrator",
			EventType:     "graph.expanded",
			NodeID:        strPtr(req.ParentNodeID),
			GraphRevision: run.Revision,
			PayloadJSON: mapToJSON(map[string]any{
				"parent_node_id":         req.ParentNodeID,
				"checkpoint_id":          chk.CheckpointID,
				"added_nodes":            addedNodeIDs,
				"nodes":                  newNodes,
				"edges":                  newEdges,
				"state_schema_additions": req.StateSchemaAdditions,
			}),
		}); err != nil {
			return err
		}

		readyNodes, _, err := s.advanceGraph(ctx, tx, run, now)
		if err != nil {
			return err
		}
		emittedSeq, err = tx.LatestEventSeq(ctx, run.RunID)
		if err != nil {
			return err
		}

		slices.Sort(addedNodeIDs)
		resp = &GraphMutationResponse{
			RunID:        run.RunID,
			Revision:     run.Revision,
			CheckpointID: chk.CheckpointID,
			AddedNodes:   addedNodeIDs,
			ReadyNodes:   readyNodes,
		}
		return saveIdempotency(ctx, tx, req.RunID, req.IdempotencyKey, "graph_expand", resp, now)
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(resp.RunID, emittedSeq)
	return resp, nil
}

// GraphPatch applies validated surgical mutations to non-completed portions of a run graph.
func (s *Service) GraphPatch(ctx context.Context, req GraphPatchRequest) (*GraphMutationResponse, error) {
	if strings.TrimSpace(req.RunID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id is required", nil)
	}
	if len(req.Operations) == 0 {
		return nil, NewError(ErrInvalidSchema, "operations must not be empty", nil)
	}

	now := s.now()
	nowStr := formatTime(now)
	var resp *GraphMutationResponse
	var emittedSeq int64

	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if cached, ok, idErr := checkIdempotency[GraphMutationResponse](ctx, tx, req.RunID, req.IdempotencyKey, "graph_patch"); idErr != nil {
			return idErr
		} else if ok {
			resp = cached
			return nil
		}

		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		if run.LockedTopology {
			return NewError(ErrTopologyLocked, fmt.Sprintf("run %q has locked_topology enabled; graph_patch is not permitted", run.RunID), map[string]any{
				"run_id":    run.RunID,
				"operation": "graph_patch",
			})
		}
		if req.ExpectedRevision != nil && *req.ExpectedRevision != run.Revision {
			return NewError(ErrRevisionConflict, fmt.Sprintf("expected revision %d, actual %d", *req.ExpectedRevision, run.Revision), map[string]any{
				"expected_revision": *req.ExpectedRevision,
				"actual_revision":   run.Revision,
			})
		}

		nodes, err := tx.ListNodes(ctx, run.RunID)
		if err != nil {
			return err
		}
		edges, err := tx.ListEdges(ctx, run.RunID)
		if err != nil {
			return err
		}

		nodeByID := make(map[string]store.NodeRow, len(nodes))
		for _, n := range nodes {
			nodeByID[n.ID] = n
		}
		edgeByID := make(map[string]store.EdgeRow, len(edges))
		explicitBounded := make(map[string]bool, len(edges))
		for _, e := range edges {
			edgeByID[e.ID] = e
			explicitBounded[e.ID] = e.IsBackEdge && e.MaxTraversals >= 1
		}

		var addedNodes []store.NodeRow
		var updatedNodes []store.NodeRow
		var addedEdges []store.EdgeRow
		var updatedEdges []store.EdgeRow
		var removedEdgeIDs []string
		addedNodeIDs := make([]string, 0)

		for idx, op := range req.Operations {
			switch op.Op {
			case "add_node":
				var spec NodeSpec
				if err := json.Unmarshal(op.Payload, &spec); err != nil {
					return NewError(ErrInvalidSchema, fmt.Sprintf("invalid add_node payload: %v", err), nil)
				}
				if _, exists := nodeByID[spec.ID]; exists {
					return NewError(ErrInvalidSchema, fmt.Sprintf("node %q already exists", spec.ID), map[string]any{"node_id": spec.ID})
				}
				nr, err := buildNodeRow(run.RunID, spec, nowStr)
				if err != nil {
					return err
				}
				if nr.MaxRetries < 1 {
					return NewError(ErrInvalidSchema, fmt.Sprintf("node %q has invalid max_retries %d", nr.ID, nr.MaxRetries), nil)
				}
				nodeByID[nr.ID] = nr
				addedNodes = append(addedNodes, nr)
				addedNodeIDs = append(addedNodeIDs, nr.ID)

			case "update_node":
				var patch struct {
					ID                 string          `json:"id"`
					Title              *string         `json:"title,omitempty"`
					Description        *string         `json:"description,omitempty"`
					Priority           *int            `json:"priority,omitempty"`
					MaxRetries         *int            `json:"max_retries,omitempty"`
					Inputs             map[string]any  `json:"inputs,omitempty"`
					AcceptanceCriteria []string        `json:"acceptance_criteria,omitempty"`
					Compartment        *string         `json:"compartment,omitempty"`
					ReadsState         []string        `json:"reads_state,omitempty"`
					WritesState        []string        `json:"writes_state,omitempty"`
					Validators         []ValidatorSpec `json:"validators,omitempty"`
				}
				if err := json.Unmarshal(op.Payload, &patch); err != nil {
					return NewError(ErrInvalidSchema, fmt.Sprintf("invalid update_node payload: %v", err), nil)
				}
				n, exists := nodeByID[patch.ID]
				if !exists {
					return NewError(ErrNotFound, fmt.Sprintf("node %q not found", patch.ID), map[string]any{"node_id": patch.ID})
				}
				if n.Status == "passed" || n.Status == "in_progress" {
					return NewError(ErrInvalidSchema, fmt.Sprintf("cannot patch node %q in status %q", n.ID, n.Status), map[string]any{"node_id": n.ID, "status": n.Status})
				}
				if patch.Title != nil {
					n.Title = *patch.Title
				}
				if patch.Description != nil {
					n.Description = *patch.Description
				}
				if patch.Priority != nil {
					n.Priority = *patch.Priority
				}
				if patch.MaxRetries != nil {
					if *patch.MaxRetries < 1 {
						return NewError(ErrUnboundedCycle, fmt.Sprintf("max_retries must be >= 1 on node %q", n.ID), nil)
					}
					n.MaxRetries = *patch.MaxRetries
				}
				if patch.Inputs != nil {
					n.InputsJSON = mustMarshalJSON(patch.Inputs)
				}
				if patch.AcceptanceCriteria != nil {
					n.AcceptanceCriteriaJSON = mustMarshalJSON(patch.AcceptanceCriteria)
				}
				if patch.Compartment != nil {
					n.Compartment = strPtr(*patch.Compartment)
				}
				if patch.ReadsState != nil {
					s := mustMarshalJSON(patch.ReadsState)
					n.ReadsStateJSON = &s
				}
				if patch.WritesState != nil {
					s := mustMarshalJSON(patch.WritesState)
					n.WritesStateJSON = &s
				}
				if patch.Validators != nil {
					n.ValidatorsJSON = mustMarshalJSON(patch.Validators)
				}
				n.Revision++
				n.UpdatedAt = nowStr
				nodeByID[n.ID] = n
				updatedNodes = append(updatedNodes, n)

			case "add_edge":
				var spec EdgeSpec
				if err := json.Unmarshal(op.Payload, &spec); err != nil {
					return NewError(ErrInvalidSchema, fmt.Sprintf("invalid add_edge payload: %v", err), nil)
				}
				er, ge, err := buildEdgeRow(run.RunID, spec, len(edgeByID)+idx)
				if err != nil {
					return err
				}
				if _, exists := edgeByID[er.ID]; exists {
					return NewError(ErrInvalidSchema, fmt.Sprintf("edge %q already exists", er.ID), map[string]any{"edge_id": er.ID})
				}
				edgeByID[er.ID] = er
				explicitBounded[er.ID] = ge.explicitBounded
				addedEdges = append(addedEdges, er)

			case "remove_edge":
				var payload struct {
					ID     string `json:"id"`
					EdgeID string `json:"edge_id"`
				}
				if err := json.Unmarshal(op.Payload, &payload); err != nil {
					return NewError(ErrInvalidSchema, fmt.Sprintf("invalid remove_edge payload: %v", err), nil)
				}
				eid := payload.ID
				if eid == "" {
					eid = payload.EdgeID
				}
				e, exists := edgeByID[eid]
				if !exists {
					return NewError(ErrNotFound, fmt.Sprintf("edge %q not found", eid), map[string]any{"edge_id": eid})
				}
				if dst, ok := nodeByID[e.ToNode]; ok && dst.Status == "passed" {
					return NewError(ErrInvalidSchema, fmt.Sprintf("cannot remove edge %q targeting completed node %q", eid, e.ToNode), nil)
				}
				delete(edgeByID, eid)
				delete(explicitBounded, eid)
				removedEdgeIDs = append(removedEdgeIDs, eid)

			case "update_edge_budget":
				var payload struct {
					ID            string `json:"id"`
					EdgeID        string `json:"edge_id"`
					MaxTraversals int    `json:"max_traversals"`
				}
				if err := json.Unmarshal(op.Payload, &payload); err != nil {
					return NewError(ErrInvalidSchema, fmt.Sprintf("invalid update_edge_budget payload: %v", err), nil)
				}
				eid := payload.ID
				if eid == "" {
					eid = payload.EdgeID
				}
				e, exists := edgeByID[eid]
				if !exists {
					return NewError(ErrNotFound, fmt.Sprintf("edge %q not found", eid), map[string]any{"edge_id": eid})
				}
				if payload.MaxTraversals < 1 {
					return NewError(ErrUnboundedCycle, fmt.Sprintf("max_traversals must be >= 1 on edge %q", eid), nil)
				}
				e.MaxTraversals = payload.MaxTraversals
				edgeByID[eid] = e
				explicitBounded[eid] = true
				updatedEdges = append(updatedEdges, e)

			default:
				return NewError(ErrInvalidSchema, fmt.Sprintf("unsupported patch op %q", op.Op), map[string]any{"op": op.Op})
			}
		}

		// Validate complete post-patch graph (Tarjan SCC, conditions, required_cut_sets).
		gNodes := make([]graphNode, 0, len(nodeByID))
		for _, n := range nodeByID {
			gNodes = append(gNodes, graphNode{
				id:          n.ID,
				compartment: strVal(n.Compartment),
				maxRetries:  n.MaxRetries,
			})
		}
		gEdges := make([]graphEdge, 0, len(edgeByID))
		for _, e := range edgeByID {
			gEdges = append(gEdges, graphEdge{
				id:              e.ID,
				from:            e.FromNode,
				to:              e.ToNode,
				kind:            e.Kind,
				condition:       strVal(e.ConditionExpr),
				maxTraversals:   e.MaxTraversals,
				explicitBounded: explicitBounded[e.ID],
				isBackEdge:      e.IsBackEdge,
			})
		}

		policy := decodeIsolationPolicy(run.IsolationPolicyJSON)
		valRes, err := validateGraph(gNodes, gEdges, policy)
		if err != nil {
			return err
		}

		// Capture pre_expand checkpoint before applying patch.
		chk, err := tx.SaveCheckpoint(ctx, newID("chk"), run.RunID, fmt.Sprintf("pre_patch_rev_%d", run.Revision), "pre_expand", nowStr)
		if err != nil {
			return err
		}

		for i := range addedNodes {
			if err := tx.InsertNode(ctx, &addedNodes[i]); err != nil {
				return err
			}
		}
		for i := range updatedNodes {
			if err := tx.UpdateNode(ctx, &updatedNodes[i]); err != nil {
				return err
			}
		}
		for _, eid := range removedEdgeIDs {
			if err := tx.DeleteEdge(ctx, run.RunID, eid); err != nil {
				return err
			}
		}
		for i := range addedEdges {
			addedEdges[i].IsBackEdge = valRes.backEdges[addedEdges[i].ID]
			if err := tx.InsertEdge(ctx, &addedEdges[i]); err != nil {
				return err
			}
		}
		for i := range updatedEdges {
			updatedEdges[i].IsBackEdge = valRes.backEdges[updatedEdges[i].ID]
			if err := tx.UpdateEdge(ctx, &updatedEdges[i]); err != nil {
				return err
			}
		}
		// Refresh is_back_edge on any untouched existing edges whose classification changed.
		for _, e := range edgeByID {
			wantBack := valRes.backEdges[e.ID]
			if e.IsBackEdge != wantBack {
				e.IsBackEdge = wantBack
				if err := tx.UpdateEdge(ctx, &e); err != nil {
					return err
				}
			}
		}

		run.Revision++
		run.UpdatedAt = nowStr
		if err := tx.UpdateRun(ctx, run); err != nil {
			return err
		}

		if _, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         run.RunID,
			TS:            nowStr,
			ActorType:     "agent",
			ActorID:       "orchestrator",
			EventType:     "graph.patched",
			GraphRevision: run.Revision,
			PayloadJSON: mapToJSON(map[string]any{
				"checkpoint_id":   chk.CheckpointID,
				"added_nodes":     addedNodes,
				"updated_nodes":   updatedNodes,
				"added_edges":     addedEdges,
				"updated_edges":   updatedEdges,
				"removed_edges":   removedEdgeIDs,
				"operation_count": len(req.Operations),
			}),
		}); err != nil {
			return err
		}

		readyNodes, _, err := s.advanceGraph(ctx, tx, run, now)
		if err != nil {
			return err
		}
		emittedSeq, err = tx.LatestEventSeq(ctx, run.RunID)
		if err != nil {
			return err
		}

		slices.Sort(addedNodeIDs)
		resp = &GraphMutationResponse{
			RunID:        run.RunID,
			Revision:     run.Revision,
			CheckpointID: chk.CheckpointID,
			AddedNodes:   addedNodeIDs,
			ReadyNodes:   readyNodes,
		}
		return saveIdempotency(ctx, tx, req.RunID, req.IdempotencyKey, "graph_patch", resp, now)
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(resp.RunID, emittedSeq)
	return resp, nil
}

// GateRequest explicitly opens an HITL approval gate on a node, creates a pre_gate checkpoint,
// and transitions the node/run to blocked/waiting_gate.
func (s *Service) GateRequest(ctx context.Context, req GateRequestInput) (*GateRequestResponse, error) {
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.NodeID) == "" || strings.TrimSpace(req.Prompt) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id, node_id, and prompt are required", nil)
	}

	now := s.now()
	nowStr := formatTime(now)
	var resp *GateRequestResponse
	var emittedSeq int64

	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if cached, ok, idErr := checkIdempotency[GateRequestResponse](ctx, tx, req.RunID, req.IdempotencyKey, "gate_request"); idErr != nil {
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

		node, err := tx.GetNode(ctx, run.RunID, req.NodeID)
		if err != nil {
			return mapStoreNotFound(err)
		}

		if req.LeaseID != "" {
			if _, err := s.validateActiveLease(ctx, tx, run, req.NodeID, req.LeaseID, now); err != nil {
				return err
			}
		}

		// Prevent opening a duplicate open gate on the same node.
		openGates, err := tx.ListOpenGates(ctx, run.RunID)
		if err != nil {
			return err
		}
		for _, og := range openGates {
			if og.NodeID == node.ID {
				return NewError(ErrGateOpen, fmt.Sprintf("node %q already has an open gate %q", node.ID, og.GateID), map[string]any{
					"node_id": node.ID,
					"gate_id": og.GateID,
				})
			}
		}

		gateCtx := map[string]any{}
		for k, v := range req.Context {
			gateCtx[k] = v
		}
		options := req.Options
		if len(options) == 0 {
			options = []string{"approve", "request_revision", "reject"}
		}
		gateCtx["options"] = options
		if len(req.ArtifactIDs) > 0 {
			gateCtx["artifact_ids"] = req.ArtifactIDs
		}

		chk, err := tx.SaveCheckpoint(ctx, newID("chk"), run.RunID, "pre_gate_"+node.ID, "pre_gate", nowStr)
		if err != nil {
			return err
		}

		gateID := newID("gate")
		if err := tx.InsertGate(ctx, &store.GateRow{
			GateID:      gateID,
			RunID:       run.RunID,
			NodeID:      node.ID,
			Status:      "open",
			Prompt:      req.Prompt,
			ContextJSON: mustMarshalJSON(gateCtx),
			CreatedAt:   nowStr,
		}); err != nil {
			return err
		}

		node.Status = "blocked"
		node.Revision++
		node.LeaseID = nil
		node.LeaseExpiresAt = nil
		node.LastHeartbeatAt = nil
		node.UpdatedAt = nowStr
		if err := tx.UpdateNode(ctx, node); err != nil {
			return err
		}

		run.Status = "waiting_gate"
		run.Revision++
		run.UpdatedAt = nowStr
		if err := tx.UpdateRun(ctx, run); err != nil {
			return err
		}

		gateSeq, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         run.RunID,
			TS:            nowStr,
			ActorType:     "agent",
			ActorID:       strVal(node.AssignedAgent),
			EventType:     "gate.opened",
			NodeID:        strPtr(node.ID),
			GraphRevision: run.Revision,
			PayloadJSON: mapToJSON(map[string]any{
				"gate_id":       gateID,
				"prompt":        req.Prompt,
				"checkpoint_id": chk.CheckpointID,
				"context":       gateCtx,
			}),
		})
		if err != nil {
			return err
		}
		emittedSeq = gateSeq

		resp = &GateRequestResponse{
			GateID:        gateID,
			NodeID:        node.ID,
			Status:        "open",
			CheckpointID:  chk.CheckpointID,
			VisualizerURL: s.visualizerURL(run.RunID, gateID),
		}
		return saveIdempotency(ctx, tx, req.RunID, req.IdempotencyKey, "gate_request", resp, now)
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(req.RunID, emittedSeq)
	return resp, nil
}

// GateResolve resolves an open HITL gate with approved, rejected, or revision_requested.
func (s *Service) GateResolve(ctx context.Context, req GateResolveRequest) (*GateResolveResponse, error) {
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.GateID) == "" || strings.TrimSpace(req.ResolvedBy) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id, gate_id, and resolved_by are required", nil)
	}
	switch req.Decision {
	case "approved", "rejected", "revision_requested":
	default:
		return nil, NewError(ErrInvalidSchema, fmt.Sprintf("invalid gate decision %q (want approved, rejected, or revision_requested)", req.Decision), nil)
	}
	if req.ExtraCycleBudget < 0 {
		return nil, NewError(ErrInvalidSchema, "extra_cycle_budget must be >= 0", nil)
	}

	now := s.now()
	nowStr := formatTime(now)
	var resp *GateResolveResponse
	var emittedSeq int64

	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if cached, ok, idErr := checkIdempotency[GateResolveResponse](ctx, tx, req.RunID, req.IdempotencyKey, "gate_resolve"); idErr != nil {
			return idErr
		} else if ok {
			resp = cached
			return nil
		}

		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		gate, err := tx.GetGate(ctx, run.RunID, req.GateID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		if gate.Status != "open" {
			return NewError(ErrInvalidSchema, fmt.Sprintf("gate %q is already %q", gate.GateID, gate.Status), map[string]any{
				"gate_id": gate.GateID,
				"status":  gate.Status,
			})
		}

		node, err := tx.GetNode(ctx, run.RunID, gate.NodeID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		edges, err := tx.ListEdges(ctx, run.RunID)
		if err != nil {
			return err
		}

		latestSeq, err := tx.LatestEventSeq(ctx, run.RunID)
		if err != nil {
			return err
		}

		_, deltaJSON, err := s.applyStateUpdates(ctx, tx, run, node.ID, nil, req.StateUpdates, latestSeq+1, toGraphEdges(edges))
		if err != nil {
			return err
		}

		// Grant extra_cycle_budget to exhausted back-edges (and bump target max_retries accordingly).
		if req.ExtraCycleBudget > 0 {
			for i := range edges {
				e := &edges[i]
				if !e.IsBackEdge {
					continue
				}
				if e.TraversalCount >= e.MaxTraversals || e.FromNode == node.ID {
					e.MaxTraversals += req.ExtraCycleBudget
					if err := tx.UpdateEdge(ctx, e); err != nil {
						return err
					}
					if target, gErr := tx.GetNode(ctx, run.RunID, e.ToNode); gErr == nil {
						target.MaxRetries += req.ExtraCycleBudget
						target.UpdatedAt = nowStr
						_ = tx.UpdateNode(ctx, target)
					}
				}
			}
		}

		resPayload := map[string]any{
			"decision":           req.Decision,
			"comment":            req.Comment,
			"extra_cycle_budget": req.ExtraCycleBudget,
		}
		resJSON := mustMarshalJSON(resPayload)
		gate.Status = req.Decision
		gate.ResolutionJSON = &resJSON
		gate.ResolvedBy = strPtr(req.ResolvedBy)
		gate.ResolvedAt = strPtr(nowStr)
		if err := tx.UpdateGate(ctx, gate); err != nil {
			return err
		}

		var cycleTriggered *CycleTriggerView
		switch req.Decision {
		case "approved":
			if node.Kind == "gate" {
				node.Status = "passed"
				node.ProgressPercent = 100
			} else {
				node.Status = "ready"
			}
			node.Revision++
			node.UpdatedAt = nowStr
			if err := tx.UpdateNode(ctx, node); err != nil {
				return err
			}

		case "rejected":
			node.Status = "failed"
			node.Revision++
			node.UpdatedAt = nowStr
			if err := tx.UpdateNode(ctx, node); err != nil {
				return err
			}

		case "revision_requested":
			// Try traversing an outgoing on_fail/conditional back-edge from the gate node.
			revCtx := map[string]any{
				"from_node":   node.ID,
				"gate_id":     gate.GateID,
				"decision":    req.Decision,
				"comment":     req.Comment,
				"resolved_by": req.ResolvedBy,
			}
			for i := range edges {
				e := &edges[i]
				if e.FromNode != node.ID {
					continue
				}
				if e.Kind != "on_fail" && (e.Kind != "conditional" || !e.IsBackEdge) {
					continue
				}
				if e.IsBackEdge {
					trig, _, _, trigErr := s.tryTraverseBackEdge(ctx, tx, run, node, e, edges, revCtx, req.ResolvedBy, now)
					if trigErr != nil {
						return trigErr
					}
					if trig != nil {
						cycleTriggered = trig
						break
					}
				}
			}
			if cycleTriggered == nil {
				if node.Kind == "gate" {
					node.Status = "failed"
				} else {
					inputs := decodeMap(node.InputsJSON)
					inputs["_failure_context"] = revCtx
					node.InputsJSON = mustMarshalJSON(inputs)
					node.Status = "ready"
				}
				node.Revision++
				node.UpdatedAt = nowStr
				if err := tx.UpdateNode(ctx, node); err != nil {
					return err
				}
			}
		}

		run.Revision++
		run.UpdatedAt = nowStr
		if err := tx.UpdateRun(ctx, run); err != nil {
			return err
		}

		evSeq, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:          run.RunID,
			TS:             nowStr,
			ActorType:      "human",
			ActorID:        req.ResolvedBy,
			EventType:      "gate.resolved",
			NodeID:         strPtr(node.ID),
			GraphRevision:  run.Revision,
			StateDeltaJSON: deltaJSON,
			PayloadJSON: mapToJSON(map[string]any{
				"gate_id":            gate.GateID,
				"decision":           req.Decision,
				"comment":            req.Comment,
				"extra_cycle_budget": req.ExtraCycleBudget,
				"node_status":        node.Status,
			}),
		})
		if err != nil {
			return err
		}

		newlyReady, _, err := s.advanceGraph(ctx, tx, run, now)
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

		resp = &GateResolveResponse{
			GateID:          gate.GateID,
			Status:          gate.Status,
			NodeStatus:      latestNode.Status,
			NewlyReadyNodes: newlyReady,
			CycleTriggered:  cycleTriggered,
			RunStatus:       run.Status,
			EventSeq:        evSeq,
		}
		emittedSeq = evSeq
		return saveIdempotency(ctx, tx, req.RunID, req.IdempotencyKey, "gate_resolve", resp, now)
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(req.RunID, emittedSeq)
	return resp, nil
}
