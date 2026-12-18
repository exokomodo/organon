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

// GraphCheckpoint creates a named durable snapshot of a run at its current event_seq.
func (s *Service) GraphCheckpoint(ctx context.Context, req GraphCheckpointRequest) (*GraphCheckpointResponse, error) {
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.Label) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id and label are required", nil)
	}

	now := s.now()
	nowStr := formatTime(now)
	var resp *GraphCheckpointResponse
	var emittedSeq int64

	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if cached, ok, idErr := checkIdempotency[GraphCheckpointResponse](ctx, tx, req.RunID, req.IdempotencyKey, "graph_checkpoint"); idErr != nil {
			return idErr
		} else if ok {
			resp = cached
			return nil
		}

		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}

		chk, err := tx.SaveCheckpoint(ctx, newID("chk"), run.RunID, req.Label, "manual", nowStr)
		if err != nil {
			return err
		}

		chkSeq, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         run.RunID,
			TS:            nowStr,
			ActorType:     "agent",
			ActorID:       "orchestrator",
			EventType:     "checkpoint.created",
			GraphRevision: run.Revision,
			PayloadJSON: mapToJSON(map[string]any{
				"checkpoint_id": chk.CheckpointID,
				"label":         chk.Label,
				"event_seq":     chk.EventSeq,
			}),
		})
		if err != nil {
			return err
		}
		emittedSeq = chkSeq

		resp = &GraphCheckpointResponse{
			CheckpointID: chk.CheckpointID,
			RunID:        chk.RunID,
			EventSeq:     chk.EventSeq,
			Label:        chk.Label,
			CreatedAt:    chk.CreatedAt,
		}
		return saveIdempotency(ctx, tx, req.RunID, req.IdempotencyKey, "graph_checkpoint", resp, now)
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(req.RunID, emittedSeq)
	return resp, nil
}

// GraphRollback rewinds a run to a prior checkpoint or target_event_seq in either in_place or fork mode.
func (s *Service) GraphRollback(ctx context.Context, req GraphRollbackRequest) (*GraphRollbackResponse, error) {
	if strings.TrimSpace(req.RunID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id is required", nil)
	}
	if strings.TrimSpace(req.CheckpointID) == "" && req.TargetEventSeq == nil {
		return nil, NewError(ErrInvalidSchema, "either checkpoint_id or target_event_seq is required", nil)
	}
	mode := req.Mode
	if mode == "" {
		mode = "in_place"
	}
	if mode != "in_place" && mode != "fork" {
		return nil, NewError(ErrInvalidSchema, fmt.Sprintf("invalid rollback mode %q (want in_place or fork)", mode), nil)
	}

	now := s.now()
	nowStr := formatTime(now)
	var resp *GraphRollbackResponse
	var emittedRunID string
	var emittedSeq int64

	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if cached, ok, idErr := checkIdempotency[GraphRollbackResponse](ctx, tx, req.RunID, req.IdempotencyKey, "graph_rollback"); idErr != nil {
			return idErr
		} else if ok {
			resp = cached
			return nil
		}

		origRun, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}

		var (
			snap        *store.CheckpointSnapshot
			sourceChkID string
			restoredSeq int64
		)
		if strings.TrimSpace(req.CheckpointID) != "" {
			chk, err := tx.GetCheckpoint(ctx, req.RunID, req.CheckpointID)
			if err != nil {
				return mapStoreNotFound(err)
			}
			snap, err = store.DecodeSnapshot(chk)
			if err != nil {
				return err
			}
			sourceChkID = chk.CheckpointID
			restoredSeq = chk.EventSeq
		} else {
			targetSeq := *req.TargetEventSeq
			if targetSeq < 0 {
				return NewError(ErrInvalidSchema, "target_event_seq must be >= 0", nil)
			}
			chk, err := tx.GetLatestCheckpointAtOrBefore(ctx, req.RunID, targetSeq)
			if err != nil {
				return mapStoreNotFound(err)
			}
			snap, err = store.DecodeSnapshot(chk)
			if err != nil {
				return err
			}
			sourceChkID = chk.CheckpointID
			events, err := tx.ListEventsRange(ctx, req.RunID, chk.EventSeq, targetSeq)
			if err != nil {
				return err
			}
			if err := replayEventsOntoSnapshot(snap, events); err != nil {
				return err
			}
			restoredSeq = targetSeq
		}

		switch mode {
		case "in_place":
			currentNodes, err := tx.ListNodes(ctx, req.RunID)
			if err != nil {
				return err
			}
			revokedLeases := make([]string, 0)
			currentNodeSet := make(map[string]bool, len(currentNodes))
			for _, cn := range currentNodes {
				currentNodeSet[cn.ID] = true
				if cn.LeaseID != nil && *cn.LeaseID != "" {
					revokedLeases = append(revokedLeases, *cn.LeaseID)
				}
			}
			slices.Sort(revokedLeases)

			// Update run fields while keeping revision strictly monotonic.
			restoredRun := snap.Run
			restoredRun.RunID = origRun.RunID
			restoredRun.Revision = origRun.Revision + 1
			restoredRun.UpdatedAt = nowStr
			if err := tx.UpdateRun(ctx, &restoredRun); err != nil {
				return err
			}

			// Remove edges first so FK constraints remain valid when deleting newly-added nodes.
			if err := tx.DeleteEdgesForRun(ctx, req.RunID); err != nil {
				return err
			}

			// Restore nodes: update existing snapshot nodes IN PLACE so immutable node_attempts are preserved!
			snapNodeSet := make(map[string]bool, len(snap.Nodes))
			for i := range snap.Nodes {
				sn := snap.Nodes[i]
				sn.RunID = origRun.RunID
				// Clear any active leases from the snapshot and reopen in_progress nodes as ready.
				if sn.Status == "in_progress" {
					sn.Status = "ready"
				}
				sn.LeaseID = nil
				sn.LeaseExpiresAt = nil
				sn.LastHeartbeatAt = nil
				sn.AssignedAgent = nil
				sn.AssignedSessionID = nil
				sn.UpdatedAt = nowStr
				snapNodeSet[sn.ID] = true

				if currentNodeSet[sn.ID] {
					if err := tx.UpdateNode(ctx, &sn); err != nil {
						return err
					}
				} else {
					if err := tx.InsertNode(ctx, &sn); err != nil {
						return err
					}
				}
			}
			// Remove nodes that were added after the checkpoint.
			for _, cn := range currentNodes {
				if !snapNodeSet[cn.ID] {
					if err := tx.DeleteNode(ctx, req.RunID, cn.ID); err != nil {
						return err
					}
				}
			}

			// Re-insert snapshot edges.
			for i := range snap.Edges {
				se := snap.Edges[i]
				se.RunID = origRun.RunID
				if err := tx.InsertEdge(ctx, &se); err != nil {
					return err
				}
			}

			// Restore gates.
			if err := tx.DeleteGatesForRun(ctx, req.RunID); err != nil {
				return err
			}
			for i := range snap.Gates {
				sg := snap.Gates[i]
				sg.RunID = origRun.RunID
				if err := tx.InsertGate(ctx, &sg); err != nil {
					return err
				}
			}

			// Restore session compartments.
			if err := tx.DeleteSessionCompartmentsForRun(ctx, req.RunID); err != nil {
				return err
			}
			for i := range snap.SessionCompartments {
				sc := snap.SessionCompartments[i]
				sc.RunID = origRun.RunID
				if err := tx.RecordSessionCompartment(ctx, &sc); err != nil {
					return err
				}
			}

			rbSeq, err := tx.AppendEvent(ctx, &store.EventRow{
				RunID:         origRun.RunID,
				TS:            nowStr,
				ActorType:     "human",
				ActorID:       "operator",
				EventType:     "run.rolled_back",
				GraphRevision: restoredRun.Revision,
				PayloadJSON: mapToJSON(map[string]any{
					"mode":            "in_place",
					"checkpoint_id":   sourceChkID,
					"restored_to_seq": restoredSeq,
					"revoked_leases":  revokedLeases,
					"reason":          req.Reason,
				}),
			})
			if err != nil {
				return err
			}
			emittedRunID = origRun.RunID
			emittedSeq = rbSeq

			readyNodes, err := listReadyNodeIDs(ctx, tx, origRun.RunID)
			if err != nil {
				return err
			}

			resp = &GraphRollbackResponse{
				RunID:         origRun.RunID,
				RestoredRunID: origRun.RunID,
				RestoredToSeq: restoredSeq,
				NewRevision:   restoredRun.Revision,
				RevokedLeases: revokedLeases,
				ReadyNodes:    readyNodes,
			}

		case "fork":
			forkRunID := newID("run")
			meta := decodeMap(snap.Run.MetadataJSON)
			meta["forked_from_run_id"] = origRun.RunID
			if sourceChkID != "" {
				meta["forked_from_checkpoint_id"] = sourceChkID
			}
			meta["forked_from_seq"] = restoredSeq
			if req.Reason != "" {
				meta["fork_reason"] = req.Reason
			}

			forkRun := snap.Run
			forkRun.RunID = forkRunID
			forkRun.Revision = 1
			forkRun.MetadataJSON = mustMarshalJSON(meta)
			forkRun.CreatedAt = nowStr
			forkRun.UpdatedAt = nowStr
			if err := tx.InsertRun(ctx, &forkRun); err != nil {
				return err
			}

			for i := range snap.Nodes {
				sn := snap.Nodes[i]
				sn.RunID = forkRunID
				if sn.Status == "in_progress" {
					sn.Status = "ready"
				}
				sn.LeaseID = nil
				sn.LeaseExpiresAt = nil
				sn.LastHeartbeatAt = nil
				sn.AssignedAgent = nil
				sn.AssignedSessionID = nil
				sn.CreatedAt = nowStr
				sn.UpdatedAt = nowStr
				if err := tx.InsertNode(ctx, &sn); err != nil {
					return err
				}
			}
			for i := range snap.Edges {
				se := snap.Edges[i]
				se.RunID = forkRunID
				if err := tx.InsertEdge(ctx, &se); err != nil {
					return err
				}
			}
			for i := range snap.Gates {
				sg := snap.Gates[i]
				sg.RunID = forkRunID
				sg.GateID = newID("gate")
				if err := tx.InsertGate(ctx, &sg); err != nil {
					return err
				}
			}
			for i := range snap.SessionCompartments {
				sc := snap.SessionCompartments[i]
				sc.RunID = forkRunID
				if err := tx.RecordSessionCompartment(ctx, &sc); err != nil {
					return err
				}
			}

			forkSeq, err := tx.AppendEvent(ctx, &store.EventRow{
				RunID:         forkRunID,
				TS:            nowStr,
				ActorType:     "human",
				ActorID:       "operator",
				EventType:     "run.forked",
				GraphRevision: 1,
				PayloadJSON: mapToJSON(map[string]any{
					"forked_from_run_id":        origRun.RunID,
					"forked_from_checkpoint_id": sourceChkID,
					"restored_to_seq":           restoredSeq,
					"reason":                    req.Reason,
				}),
			})
			if err != nil {
				return err
			}
			emittedRunID = forkRunID
			emittedSeq = forkSeq

			if _, err := tx.SaveCheckpoint(ctx, newID("chk"), forkRunID, "fork_initial", "auto", nowStr); err != nil {
				return err
			}

			readyNodes, err := listReadyNodeIDs(ctx, tx, forkRunID)
			if err != nil {
				return err
			}

			resp = &GraphRollbackResponse{
				RunID:         origRun.RunID,
				RestoredRunID: forkRunID,
				RestoredToSeq: restoredSeq,
				NewRevision:   1,
				RevokedLeases: []string{},
				ReadyNodes:    readyNodes,
			}
		}

		return saveIdempotency(ctx, tx, req.RunID, req.IdempotencyKey, "graph_rollback", resp, now)
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(emittedRunID, emittedSeq)
	return resp, nil
}

// GraphEvents pages through the append-only audit event log for a run.
func (s *Service) GraphEvents(ctx context.Context, req GraphEventsRequest) (*GraphEventsResponse, error) {
	if strings.TrimSpace(req.RunID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id is required", nil)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}

	var resp *GraphEventsResponse
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if _, err := tx.GetRun(ctx, req.RunID); err != nil {
			return mapStoreNotFound(err)
		}
		rows, hasMore, err := tx.ListEvents(ctx, store.EventFilter{
			RunID:      req.RunID,
			AfterSeq:   req.AfterSeq,
			Limit:      limit,
			NodeID:     req.NodeID,
			EventTypes: req.EventTypes,
		})
		if err != nil {
			return err
		}

		views := make([]EventView, 0, len(rows))
		nextAfter := req.AfterSeq
		for _, r := range rows {
			views = append(views, toEventView(r))
			if r.Seq > nextAfter {
				nextAfter = r.Seq
			}
		}

		resp = &GraphEventsResponse{
			RunID:        req.RunID,
			Events:       views,
			NextAfterSeq: nextAfter,
			HasMore:      hasMore,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// replayEventsOntoSnapshot deterministically replays events onto a prior CheckpointSnapshot.
func replayEventsOntoSnapshot(snap *store.CheckpointSnapshot, events []store.EventRow) error {
	nodeMap := make(map[string]store.NodeRow, len(snap.Nodes))
	for _, n := range snap.Nodes {
		nodeMap[n.ID] = n
	}
	edgeMap := make(map[string]store.EdgeRow, len(snap.Edges))
	for _, e := range snap.Edges {
		edgeMap[e.ID] = e
	}
	gateMap := make(map[string]store.GateRow, len(snap.Gates))
	for _, g := range snap.Gates {
		gateMap[g.GateID] = g
	}

	schema := decodeSchema(snap.Run.StateSchemaJSON)
	state := decodeMap(snap.Run.StateJSON)
	lastVersions := make(map[string]reducer.WriteVersion)

	for _, ev := range events {
		payload := decodeMap(ev.PayloadJSON)
		nodeID := strVal(ev.NodeID)
		edgeID := strVal(ev.EdgeID)

		// Apply any state delta deterministically through the declared reducers.
		if ev.StateDeltaJSON != nil && strings.TrimSpace(*ev.StateDeltaJSON) != "" {
			delta := decodeMap(*ev.StateDeltaJSON)
			nextState, nextVers, err := reducer.Apply(schema, state, delta, reducer.ApplyOptions{
				StrictState:  snap.Run.StrictState,
				Version:      reducer.WriteVersion{EventSeq: ev.Seq, NodeID: nodeID},
				LastVersions: lastVersions,
			})
			if err != nil {
				return fmt.Errorf("replay state delta at seq %d: %w", ev.Seq, err)
			}
			state = nextState
			lastVersions = nextVers
		}

		switch ev.EventType {
		case "node.claimed":
			if n, ok := nodeMap[nodeID]; ok {
				n.Status = "in_progress"
				if att, ok := asInt(payload["attempt"]); ok {
					n.Attempt = att
				}
				if lid, ok := payload["lease_id"].(string); ok {
					n.LeaseID = strPtr(lid)
				}
				if exp, ok := payload["lease_expires_at"].(string); ok {
					n.LeaseExpiresAt = strPtr(exp)
				}
				n.AssignedAgent = strPtr(ev.ActorID)
				if sid, ok := payload["session_id"].(string); ok {
					n.AssignedSessionID = strPtr(sid)
					if comp, ok := payload["compartment"].(string); ok && sid != "" && comp != "" {
						snap.SessionCompartments = append(snap.SessionCompartments, store.SessionCompartmentRow{
							RunID:       snap.Run.RunID,
							SessionID:   sid,
							Compartment: comp,
							FirstSeenAt: ev.TS,
						})
					}
				}
				nodeMap[nodeID] = n
			}

		case "node.progress":
			if n, ok := nodeMap[nodeID]; ok {
				if pct, ok := asInt(payload["progress_percent"]); ok {
					n.ProgressPercent = pct
				}
				if sum, ok := payload["progress_summary"].(string); ok {
					n.ProgressSummary = sum
				}
				nodeMap[nodeID] = n
			}

		case "node.completed":
			if n, ok := nodeMap[nodeID]; ok {
				n.Status = "passed"
				n.ProgressPercent = 100
				if sum, ok := payload["summary"].(string); ok && sum != "" {
					n.ProgressSummary = sum
				}
				if out, ok := payload["outputs"].(map[string]any); ok {
					n.OutputsJSON = mustMarshalJSON(out)
				}
				n.LeaseID = nil
				n.LeaseExpiresAt = nil
				nodeMap[nodeID] = n
			}
			if auto, _ := payload["auto_completed"].(bool); !auto {
				snap.Run.TotalSteps++
			}

		case "node.failed":
			if n, ok := nodeMap[nodeID]; ok {
				n.Status = "failed"
				n.LeaseID = nil
				n.LeaseExpiresAt = nil
				n.LastErrorJSON = strPtr(ev.PayloadJSON)
				nodeMap[nodeID] = n
			}
			snap.Run.TotalSteps++

		case "node.skipped":
			if n, ok := nodeMap[nodeID]; ok {
				n.Status = "skipped"
				nodeMap[nodeID] = n
			}

		case "lease.expired":
			if n, ok := nodeMap[nodeID]; ok {
				if st, ok := payload["new_node_status"].(string); ok && st != "" {
					n.Status = st
				}
				n.LeaseID = nil
				n.LeaseExpiresAt = nil
				n.AssignedAgent = nil
				n.AssignedSessionID = nil
				nodeMap[nodeID] = n
			}

		case "edge.traversed":
			if e, ok := edgeMap[edgeID]; ok {
				if tc, ok := asInt(payload["traversal_count"]); ok {
					e.TraversalCount = tc
				} else {
					e.TraversalCount++
				}
				edgeMap[edgeID] = e
			}

		case "cycle.reopened":
			targetID, _ := payload["target_node"].(string)
			failCtx, _ := payload["failure_context"].(map[string]any)
			if rawReset, ok := payload["reset_nodes"].([]any); ok {
				for _, r := range rawReset {
					rid, _ := r.(string)
					if n, ok := nodeMap[rid]; ok {
						if rid == targetID {
							n.Status = "ready"
							inputs := decodeMap(n.InputsJSON)
							inputs["_failure_context"] = failCtx
							n.InputsJSON = mustMarshalJSON(inputs)
						} else {
							n.Status = "pending"
						}
						n.LeaseID = nil
						n.LeaseExpiresAt = nil
						n.ProgressPercent = 0
						n.ProgressSummary = ""
						nodeMap[rid] = n
					}
				}
			}

		case "gate.opened":
			if n, ok := nodeMap[nodeID]; ok {
				n.Status = "blocked"
				n.LeaseID = nil
				n.LeaseExpiresAt = nil
				nodeMap[nodeID] = n
			}
			gid, _ := payload["gate_id"].(string)
			prompt, _ := payload["prompt"].(string)
			if gid != "" {
				gateMap[gid] = store.GateRow{
					GateID:      gid,
					RunID:       snap.Run.RunID,
					NodeID:      nodeID,
					Status:      "open",
					Prompt:      prompt,
					ContextJSON: mustMarshalJSON(payload["context"]),
					CreatedAt:   ev.TS,
				}
			}

		case "gate.resolved":
			gid, _ := payload["gate_id"].(string)
			dec, _ := payload["decision"].(string)
			if g, ok := gateMap[gid]; ok {
				g.Status = dec
				g.ResolvedBy = strPtr(ev.ActorID)
				g.ResolvedAt = strPtr(ev.TS)
				gateMap[gid] = g
			}
			if n, ok := nodeMap[nodeID]; ok {
				if ns, ok := payload["node_status"].(string); ok && ns != "" {
					n.Status = ns
				}
				nodeMap[nodeID] = n
			}

		case "graph.expanded":
			var exp struct {
				Nodes                []store.NodeRow `json:"nodes"`
				Edges                []store.EdgeRow `json:"edges"`
				StateSchemaAdditions reducer.Schema  `json:"state_schema_additions"`
			}
			if err := json.Unmarshal([]byte(ev.PayloadJSON), &exp); err == nil {
				for _, n := range exp.Nodes {
					nodeMap[n.ID] = n
				}
				for _, e := range exp.Edges {
					edgeMap[e.ID] = e
				}
				for k, v := range exp.StateSchemaAdditions {
					schema[k] = v
				}
			}

		case "graph.patched":
			var patch struct {
				AddedNodes   []store.NodeRow `json:"added_nodes"`
				UpdatedNodes []store.NodeRow `json:"updated_nodes"`
				AddedEdges   []store.EdgeRow `json:"added_edges"`
				UpdatedEdges []store.EdgeRow `json:"updated_edges"`
				RemovedEdges []string        `json:"removed_edges"`
			}
			if err := json.Unmarshal([]byte(ev.PayloadJSON), &patch); err == nil {
				for _, n := range patch.AddedNodes {
					nodeMap[n.ID] = n
				}
				for _, n := range patch.UpdatedNodes {
					nodeMap[n.ID] = n
				}
				for _, eid := range patch.RemovedEdges {
					delete(edgeMap, eid)
				}
				for _, e := range patch.AddedEdges {
					edgeMap[e.ID] = e
				}
				for _, e := range patch.UpdatedEdges {
					edgeMap[e.ID] = e
				}
			}

		case "run.status_changed":
			if st, ok := payload["status"].(string); ok && st != "" {
				snap.Run.Status = st
			}

		case "run.completed":
			snap.Run.Status = "completed"

		case "run.failed":
			snap.Run.Status = "failed"

		case "run.aborted":
			snap.Run.Status = "aborted"

		case "run.paused":
			snap.Run.Status = "paused"

		case "run.resumed":
			if st, ok := payload["status"].(string); ok && st != "" {
				snap.Run.Status = st
			} else {
				snap.Run.Status = "running"
			}
		}

		// Recompute readiness for pending nodes after node completion/expansion during replay.
		if ev.EventType == "node.completed" || ev.EventType == "gate.resolved" || ev.EventType == "graph.expanded" || ev.EventType == "graph.patched" {
			recomputePendingInMemory(nodeMap, edgeMap)
		}
		snap.Run.Revision = ev.GraphRevision
		snap.EventSeq = ev.Seq
	}

	snap.Run.StateSchemaJSON = mustMarshalJSON(schema)
	snap.Run.StateJSON = mustMarshalJSON(state)

	nodes := make([]store.NodeRow, 0, len(nodeMap))
	for _, n := range nodeMap {
		nodes = append(nodes, n)
	}
	slices.SortFunc(nodes, func(a, b store.NodeRow) int { return strings.Compare(a.ID, b.ID) })
	snap.Nodes = nodes

	edges := make([]store.EdgeRow, 0, len(edgeMap))
	for _, e := range edgeMap {
		edges = append(edges, e)
	}
	slices.SortFunc(edges, func(a, b store.EdgeRow) int { return strings.Compare(a.ID, b.ID) })
	snap.Edges = edges

	gates := make([]store.GateRow, 0, len(gateMap))
	for _, g := range gateMap {
		gates = append(gates, g)
	}
	slices.SortFunc(gates, func(a, b store.GateRow) int { return strings.Compare(a.GateID, b.GateID) })
	snap.Gates = gates
	return nil
}

func recomputePendingInMemory(nodeMap map[string]store.NodeRow, edgeMap map[string]store.EdgeRow) {
	ptrs := make(map[string]*store.NodeRow, len(nodeMap))
	for id, n := range nodeMap {
		cp := n
		ptrs[id] = &cp
	}
	inFwd := make(map[string][]store.EdgeRow)
	for _, e := range edgeMap {
		if !e.IsBackEdge {
			inFwd[e.ToNode] = append(inFwd[e.ToNode], e)
		}
	}
	for id, n := range ptrs {
		if n.Status != "pending" {
			continue
		}
		switch evaluateIncomingReadiness(n, inFwd[id], ptrs) {
		case "ready":
			if n.Kind != "gate" {
				n.Status = "ready"
				nodeMap[id] = *n
			}
		case "skip":
			n.Status = "skipped"
			nodeMap[id] = *n
		}
	}
}

func asInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case int64:
		return int(x), true
	default:
		return 0, false
	}
}

func listReadyNodeIDs(ctx context.Context, tx *store.Tx, runID string) ([]string, error) {
	nodes, err := tx.ListNodes(ctx, runID)
	if err != nil {
		return nil, err
	}
	ready := make([]string, 0)
	for _, n := range nodes {
		if n.Status == "ready" {
			ready = append(ready, n.ID)
		}
	}
	slices.Sort(ready)
	return ready, nil
}

// ToolNames lists all supported canonical Organon tool names.
func ToolNames() []string {
	return []string{
		"graph_submit",
		"graph_expand",
		"graph_patch",
		"graph_status",
		"graph_next_work",
		"node_claim",
		"node_heartbeat",
		"node_progress",
		"node_complete",
		"node_fail",
		"gate_request",
		"gate_resolve",
		"graph_checkpoint",
		"graph_rollback",
		"graph_events",
	}
}

// DispatchJSON unmarshals rawPayload and invokes the named Organon tool.
func (s *Service) DispatchJSON(ctx context.Context, tool string, rawPayload []byte) (any, error) {
	trimmed := strings.TrimSpace(string(rawPayload))
	if trimmed == "" {
		trimmed = "{}"
	}
	data := []byte(trimmed)

	switch tool {
	case "graph_submit":
		var req GraphSubmitRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode graph_submit payload: %v", err), nil)
		}
		return s.GraphSubmit(ctx, req)
	case "graph_expand":
		var req GraphExpandRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode graph_expand payload: %v", err), nil)
		}
		return s.GraphExpand(ctx, req)
	case "graph_patch":
		var req GraphPatchRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode graph_patch payload: %v", err), nil)
		}
		return s.GraphPatch(ctx, req)
	case "graph_status":
		var req GraphStatusRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode graph_status payload: %v", err), nil)
		}
		return s.GraphStatus(ctx, req)
	case "graph_next_work":
		var req GraphNextWorkRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode graph_next_work payload: %v", err), nil)
		}
		return s.GraphNextWork(ctx, req)
	case "node_claim":
		var req NodeClaimRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode node_claim payload: %v", err), nil)
		}
		return s.NodeClaim(ctx, req)
	case "node_heartbeat":
		var req NodeHeartbeatRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode node_heartbeat payload: %v", err), nil)
		}
		return s.NodeHeartbeat(ctx, req)
	case "node_progress":
		var req NodeProgressRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode node_progress payload: %v", err), nil)
		}
		return s.NodeProgress(ctx, req)
	case "node_complete":
		var req NodeCompleteRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode node_complete payload: %v", err), nil)
		}
		return s.NodeComplete(ctx, req)
	case "node_fail":
		var req NodeFailRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode node_fail payload: %v", err), nil)
		}
		return s.NodeFail(ctx, req)
	case "gate_request":
		var req GateRequestInput
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode gate_request payload: %v", err), nil)
		}
		return s.GateRequest(ctx, req)
	case "gate_resolve":
		var req GateResolveRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode gate_resolve payload: %v", err), nil)
		}
		return s.GateResolve(ctx, req)
	case "graph_checkpoint":
		var req GraphCheckpointRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode graph_checkpoint payload: %v", err), nil)
		}
		return s.GraphCheckpoint(ctx, req)
	case "graph_rollback":
		var req GraphRollbackRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode graph_rollback payload: %v", err), nil)
		}
		return s.GraphRollback(ctx, req)
	case "graph_events":
		var req GraphEventsRequest
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("decode graph_events payload: %v", err), nil)
		}
		return s.GraphEvents(ctx, req)
	default:
		return nil, NewError(ErrInvalidSchema, fmt.Sprintf("unknown tool %q", tool), map[string]any{
			"tool":            tool,
			"available_tools": ToolNames(),
		})
	}
}
