package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/exokomodo/organon/internal/store"
)

// ListRuns returns summaries for all runs stored in the database ordered by creation time descending.
func (s *Service) ListRuns(ctx context.Context) ([]RunSummaryView, error) {
	var out []RunSummaryView
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		runs, err := tx.ListRuns(ctx)
		if err != nil {
			return err
		}
		out = make([]RunSummaryView, 0, len(runs))
		for _, r := range runs {
			nodes, err := tx.ListNodes(ctx, r.RunID)
			if err != nil {
				return err
			}
			openGates, err := tx.ListOpenGates(ctx, r.RunID)
			if err != nil {
				return err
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
			out = append(out, RunSummaryView{
				RunID:          r.RunID,
				GraphID:        r.GraphID,
				Title:          r.Title,
				Status:         r.Status,
				Revision:       r.Revision,
				TotalSteps:     r.TotalSteps,
				MaxTotalSteps:  r.MaxTotalSteps,
				Counts:         counts,
				LockedTopology: r.LockedTopology,
				OpenGateCount:  len(openGates),
				CreatedAt:      r.CreatedAt,
				UpdatedAt:      r.UpdatedAt,
				VisualizerURL:  s.visualizerURL(r.RunID, ""),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetNodeDetail returns the full node view, attempt history, artifacts, node events, and failure context.
func (s *Service) GetNodeDetail(ctx context.Context, runID, nodeID string) (*NodeDetailView, error) {
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(nodeID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id and node_id are required", nil)
	}

	var detail *NodeDetailView
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if _, err := tx.GetRun(ctx, runID); err != nil {
			return mapStoreNotFound(err)
		}
		node, err := tx.GetNode(ctx, runID, nodeID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		attemptRows, err := tx.ListNodeAttempts(ctx, runID, nodeID)
		if err != nil {
			return err
		}
		artRows, err := tx.ListArtifactsForNodes(ctx, runID, []string{nodeID})
		if err != nil {
			return err
		}
		eventRows, _, err := tx.ListEvents(ctx, store.EventFilter{
			RunID:  runID,
			NodeID: nodeID,
			Limit:  200,
		})
		if err != nil {
			return err
		}

		attempts := make([]NodeAttemptView, 0, len(attemptRows))
		for _, a := range attemptRows {
			attempts = append(attempts, NodeAttemptView{
				Attempt:     a.Attempt,
				AgentID:     strVal(a.AgentID),
				LeaseID:     strVal(a.LeaseID),
				Status:      a.Status,
				StartedAt:   a.StartedAt,
				FinishedAt:  strVal(a.FinishedAt),
				Summary:     strVal(a.Summary),
				Diagnostics: decodeOptionalMap(a.DiagnosticsJSON),
				StateDelta:  decodeOptionalMap(a.StateDeltaJSON),
			})
		}

		artifacts := make([]ArtifactView, 0, len(artRows))
		for _, a := range artRows {
			artifacts = append(artifacts, toArtifactView(a))
		}

		events := make([]EventView, 0, len(eventRows))
		for _, ev := range eventRows {
			events = append(events, toEventView(ev))
		}

		inputs := decodeMap(node.InputsJSON)
		var failureCtx map[string]any
		if fc, ok := inputs["_failure_context"].(map[string]any); ok {
			failureCtx = fc
		}

		detail = &NodeDetailView{
			RunID:          runID,
			Node:           toNodeView(*node),
			Attempts:       attempts,
			Artifacts:      artifacts,
			Events:         events,
			FailureContext: failureCtx,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return detail, nil
}

// GetRunState returns the current materialized shared state and state_schema reducer definitions.
func (s *Service) GetRunState(ctx context.Context, runID string) (*RunStateView, error) {
	if strings.TrimSpace(runID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id is required", nil)
	}

	var out *RunStateView
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		run, err := tx.GetRun(ctx, runID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		out = &RunStateView{
			RunID:       run.RunID,
			Revision:    run.Revision,
			StrictState: run.StrictState,
			StateSchema: decodeSchema(run.StateSchemaJSON),
			State:       decodeMap(run.StateJSON),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListCheckpoints returns all checkpoints for a run ordered by event_seq ascending.
func (s *Service) ListCheckpoints(ctx context.Context, runID string) ([]CheckpointView, error) {
	if strings.TrimSpace(runID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id is required", nil)
	}

	var out []CheckpointView
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if _, err := tx.GetRun(ctx, runID); err != nil {
			return mapStoreNotFound(err)
		}
		rows, err := tx.ListCheckpoints(ctx, runID)
		if err != nil {
			return err
		}
		out = make([]CheckpointView, 0, len(rows))
		for _, c := range rows {
			out = append(out, CheckpointView{
				CheckpointID: c.CheckpointID,
				RunID:        c.RunID,
				EventSeq:     c.EventSeq,
				Label:        c.Label,
				Reason:       c.Reason,
				CreatedAt:    c.CreatedAt,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetCheckpointDetail returns checkpoint metadata together with its decoded graph snapshot.
func (s *Service) GetCheckpointDetail(ctx context.Context, runID, checkpointID string) (*CheckpointDetailView, error) {
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(checkpointID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id and checkpoint_id are required", nil)
	}

	var out *CheckpointDetailView
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		if _, err := tx.GetRun(ctx, runID); err != nil {
			return mapStoreNotFound(err)
		}
		chk, err := tx.GetCheckpoint(ctx, runID, checkpointID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		snap, err := store.DecodeSnapshot(chk)
		if err != nil {
			return err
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
		nodes := make([]NodeView, 0, len(snap.Nodes))
		for _, n := range snap.Nodes {
			counts[n.Status]++
			nodes = append(nodes, toNodeView(n))
		}
		edges := make([]EdgeView, 0, len(snap.Edges))
		for _, e := range snap.Edges {
			edges = append(edges, toEdgeView(e))
		}
		openGates := make([]GateView, 0)
		for _, g := range snap.Gates {
			if g.Status == "open" {
				openGates = append(openGates, toGateView(g))
			}
		}

		out = &CheckpointDetailView{
			Checkpoint: CheckpointView{
				CheckpointID: chk.CheckpointID,
				RunID:        chk.RunID,
				EventSeq:     chk.EventSeq,
				Label:        chk.Label,
				Reason:       chk.Reason,
				CreatedAt:    chk.CreatedAt,
			},
			Snapshot: CheckpointSnapshotView{
				EventSeq:   snap.EventSeq,
				Status:     snap.Run.Status,
				Revision:   snap.Run.Revision,
				TotalSteps: snap.Run.TotalSteps,
				State:      decodeMap(snap.Run.StateJSON),
				Counts:     counts,
				Nodes:      nodes,
				Edges:      edges,
				OpenGates:  openGates,
			},
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SweepAllExpiredLeases sweeps expired leases across all active runs and returns emitted run/seq pairs.
func (s *Service) SweepAllExpiredLeases(ctx context.Context) ([]SweptRunEvents, error) {
	now := s.now()
	var results []SweptRunEvents

	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		runs, err := tx.ListRuns(ctx)
		if err != nil {
			return err
		}
		for i := range runs {
			r := &runs[i]
			switch r.Status {
			case "completed", "failed", "aborted":
				continue
			}
			swept, maxSeq, err := s.sweepExpiredLeases(ctx, tx, r, now)
			if err != nil {
				return err
			}
			if swept && maxSeq > 0 {
				results = append(results, SweptRunEvents{
					RunID:    r.RunID,
					EventSeq: maxSeq,
				})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, ev := range results {
		s.notifyEvent(ev.RunID, ev.EventSeq)
	}
	return results, nil
}

// HasInProgressNodes reports whether any run currently has an in_progress node lease.
func (s *Service) HasInProgressNodes(ctx context.Context) (bool, error) {
	var has bool
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		var qErr error
		has, qErr = tx.HasInProgressNodes(ctx)
		return qErr
	})
	return has, err
}

// LatestEventSeq returns the highest monotonic event sequence number recorded for runID.
func (s *Service) LatestEventSeq(ctx context.Context, runID string) (int64, error) {
	if strings.TrimSpace(runID) == "" {
		return 0, NewError(ErrInvalidSchema, "run_id is required", nil)
	}
	var seq int64
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		var qErr error
		seq, qErr = tx.LatestEventSeq(ctx, runID)
		return qErr
	})
	return seq, err
}

// SetRunPaused pauses or resumes a run, emitting an audit event and returning the updated status snapshot.
func (s *Service) SetRunPaused(ctx context.Context, req SetRunPausedRequest) (*GraphStatusResponse, error) {
	if strings.TrimSpace(req.RunID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id is required", nil)
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "operator"
	}

	now := s.now()
	nowStr := formatTime(now)
	var resp *GraphStatusResponse
	var emittedSeq int64

	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}

		prevStatus := run.Status
		if req.Paused {
			switch run.Status {
			case "completed", "failed", "aborted":
				return NewError(ErrInvalidSchema, fmt.Sprintf("cannot pause run %q in terminal status %q", run.RunID, run.Status), map[string]any{
					"run_id": run.RunID,
					"status": run.Status,
				})
			}
			if run.Status != "paused" {
				run.Status = "paused"
				run.Revision++
				run.UpdatedAt = nowStr
				if err := tx.UpdateRun(ctx, run); err != nil {
					return err
				}
				seq, err := tx.AppendEvent(ctx, &store.EventRow{
					RunID:         run.RunID,
					TS:            nowStr,
					ActorType:     "human",
					ActorID:       actor,
					EventType:     "run.paused",
					GraphRevision: run.Revision,
					PayloadJSON: mapToJSON(map[string]any{
						"previous_status": prevStatus,
						"status":          "paused",
						"reason":          req.Reason,
					}),
				})
				if err != nil {
					return err
				}
				emittedSeq = seq
			}
		} else {
			switch run.Status {
			case "completed", "failed", "aborted":
				return NewError(ErrInvalidSchema, fmt.Sprintf("cannot resume run %q in terminal status %q", run.RunID, run.Status), map[string]any{
					"run_id": run.RunID,
					"status": run.Status,
				})
			}
			if run.Status == "paused" {
				run.Status = "running"
				run.Revision++
				run.UpdatedAt = nowStr
				if err := tx.UpdateRun(ctx, run); err != nil {
					return err
				}
				if _, _, err := s.advanceGraph(ctx, tx, run, now); err != nil {
					return err
				}
				seq, err := tx.AppendEvent(ctx, &store.EventRow{
					RunID:         run.RunID,
					TS:            nowStr,
					ActorType:     "human",
					ActorID:       actor,
					EventType:     "run.resumed",
					GraphRevision: run.Revision,
					PayloadJSON: mapToJSON(map[string]any{
						"previous_status": prevStatus,
						"status":          run.Status,
						"reason":          req.Reason,
					}),
				})
				if err != nil {
					return err
				}
				emittedSeq = seq
			}
		}

		out, err := s.buildGraphStatusInTx(ctx, tx, run, true, true, true, nil)
		if err != nil {
			return err
		}
		resp = out
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(req.RunID, emittedSeq)
	return resp, nil
}

// OverrideNode applies an operator override action (retry, release_lease, bump_budget) to a node.
func (s *Service) OverrideNode(ctx context.Context, req OverrideNodeRequest) (*GraphStatusResponse, error) {
	if strings.TrimSpace(req.RunID) == "" || strings.TrimSpace(req.NodeID) == "" {
		return nil, NewError(ErrInvalidSchema, "run_id and node_id are required", nil)
	}
	switch req.Action {
	case "retry", "release_lease", "bump_budget":
	default:
		return nil, NewError(ErrInvalidSchema, fmt.Sprintf("unsupported override action %q (want retry, release_lease, or bump_budget)", req.Action), map[string]any{
			"action": req.Action,
		})
	}
	if req.ExtraBudget < 0 {
		return nil, NewError(ErrInvalidSchema, "extra_budget must be >= 0", nil)
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "operator"
	}

	now := s.now()
	nowStr := formatTime(now)
	var resp *GraphStatusResponse
	var emittedSeq int64

	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		run, err := tx.GetRun(ctx, req.RunID)
		if err != nil {
			return mapStoreNotFound(err)
		}
		node, err := tx.GetNode(ctx, run.RunID, req.NodeID)
		if err != nil {
			return mapStoreNotFound(err)
		}

		payload := map[string]any{
			"action":          req.Action,
			"reason":          req.Reason,
			"previous_status": node.Status,
		}

		switch req.Action {
		case "retry":
			if node.Status != "failed" && node.Status != "blocked" {
				return NewError(ErrInvalidSchema, fmt.Sprintf("cannot retry node %q in status %q (must be failed or blocked)", node.ID, node.Status), map[string]any{
					"node_id": node.ID,
					"status":  node.Status,
				})
			}
			// Cancel any open gates on this node so the run can resume cleanly.
			openGates, err := tx.ListOpenGates(ctx, run.RunID)
			if err != nil {
				return err
			}
			var cancelledGates []string
			for i := range openGates {
				g := &openGates[i]
				if g.NodeID == node.ID {
					g.Status = "cancelled"
					g.ResolvedBy = strPtr(actor)
					g.ResolvedAt = strPtr(nowStr)
					resJSON := mustMarshalJSON(map[string]any{"decision": "cancelled", "reason": req.Reason, "action": "override_retry"})
					g.ResolutionJSON = &resJSON
					if err := tx.UpdateGate(ctx, g); err != nil {
						return err
					}
					cancelledGates = append(cancelledGates, g.GateID)
				}
			}
			if len(cancelledGates) > 0 {
				payload["cancelled_gates"] = cancelledGates
			}

			extra := req.ExtraBudget
			if node.Attempt >= node.MaxRetries {
				if extra <= 0 {
					extra = 1
				}
				node.MaxRetries = node.Attempt + extra
			} else if extra > 0 {
				node.MaxRetries += extra
			}
			node.Status = "ready"
			node.Revision++
			node.LeaseID = nil
			node.LeaseExpiresAt = nil
			node.LastHeartbeatAt = nil
			node.AssignedAgent = nil
			node.AssignedSessionID = nil
			node.ProgressPercent = 0
			node.ProgressSummary = ""
			node.UpdatedAt = nowStr
			if err := tx.UpdateNode(ctx, node); err != nil {
				return err
			}
			payload["new_status"] = node.Status
			payload["max_retries"] = node.MaxRetries

		case "release_lease":
			if node.Status != "in_progress" {
				return NewError(ErrInvalidSchema, fmt.Sprintf("cannot release lease on node %q in status %q (must be in_progress)", node.ID, node.Status), map[string]any{
					"node_id": node.ID,
					"status":  node.Status,
				})
			}
			releasedLease := strVal(node.LeaseID)
			releasedAgent := strVal(node.AssignedAgent)
			if err := tx.UpdateNodeAttempt(ctx, &store.NodeAttemptRow{
				RunID:      run.RunID,
				NodeID:     node.ID,
				Attempt:    node.Attempt,
				Status:     "lease_released",
				FinishedAt: strPtr(nowStr),
				Summary:    strPtr("lease force-released by operator"),
			}); err != nil {
				return err
			}
			if node.Attempt >= node.MaxRetries {
				node.MaxRetries = node.Attempt + 1
			}
			node.Status = "ready"
			node.Revision++
			node.LeaseID = nil
			node.LeaseExpiresAt = nil
			node.LastHeartbeatAt = nil
			node.AssignedAgent = nil
			node.AssignedSessionID = nil
			node.UpdatedAt = nowStr
			if err := tx.UpdateNode(ctx, node); err != nil {
				return err
			}
			payload["released_lease_id"] = releasedLease
			payload["released_agent_id"] = releasedAgent
			payload["new_status"] = node.Status
			payload["max_retries"] = node.MaxRetries

		case "bump_budget":
			extra := req.ExtraBudget
			if extra == 0 {
				extra = 1
			}
			edges, err := tx.ListEdges(ctx, run.RunID)
			if err != nil {
				return err
			}

			updatedEdges := make([]string, 0)
			bumpedNodes := map[string]bool{}
			if strings.TrimSpace(req.EdgeID) != "" {
				found := false
				for i := range edges {
					e := &edges[i]
					if e.ID != req.EdgeID {
						continue
					}
					found = true
					e.MaxTraversals += extra
					if err := tx.UpdateEdge(ctx, e); err != nil {
						return err
					}
					updatedEdges = append(updatedEdges, e.ID)
					bumpedNodes[e.ToNode] = true
				}
				if !found {
					return NewError(ErrNotFound, fmt.Sprintf("edge %q not found in run %q", req.EdgeID, run.RunID), map[string]any{
						"edge_id": req.EdgeID,
					})
				}
			} else {
				for i := range edges {
					e := &edges[i]
					if e.IsBackEdge && (e.FromNode == node.ID || e.ToNode == node.ID) {
						e.MaxTraversals += extra
						if err := tx.UpdateEdge(ctx, e); err != nil {
							return err
						}
						updatedEdges = append(updatedEdges, e.ID)
						bumpedNodes[e.ToNode] = true
					}
				}
			}
			bumpedNodes[node.ID] = true

			bumpedIDs := make([]string, 0, len(bumpedNodes))
			for nid := range bumpedNodes {
				bumpedIDs = append(bumpedIDs, nid)
			}
			slices.Sort(bumpedIDs)
			for _, nid := range bumpedIDs {
				target, err := tx.GetNode(ctx, run.RunID, nid)
				if err != nil {
					return err
				}
				target.MaxRetries += extra
				target.Revision++
				target.UpdatedAt = nowStr
				if err := tx.UpdateNode(ctx, target); err != nil {
					return err
				}
			}
			payload["extra_budget"] = extra
			payload["updated_edges"] = updatedEdges
			payload["updated_nodes"] = bumpedIDs
		}

		run.Revision++
		run.UpdatedAt = nowStr
		if err := tx.UpdateRun(ctx, run); err != nil {
			return err
		}

		seq, err := tx.AppendEvent(ctx, &store.EventRow{
			RunID:         run.RunID,
			TS:            nowStr,
			ActorType:     "human",
			ActorID:       actor,
			EventType:     "node.overridden",
			NodeID:        strPtr(node.ID),
			EdgeID:        strPtr(req.EdgeID),
			GraphRevision: run.Revision,
			PayloadJSON:   mapToJSON(payload),
		})
		if err != nil {
			return err
		}

		if _, _, err := s.advanceGraph(ctx, tx, run, now); err != nil {
			return err
		}
		if latest, lErr := tx.LatestEventSeq(ctx, run.RunID); lErr == nil && latest > seq {
			seq = latest
		}
		emittedSeq = seq

		out, err := s.buildGraphStatusInTx(ctx, tx, run, true, true, true, nil)
		if err != nil {
			return err
		}
		resp = out
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.notifyEvent(req.RunID, emittedSeq)
	return resp, nil
}
