package engine

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/exokomodo/organon/internal/reducer"
)

// Options configures optional engine behaviors.
type Options struct {
	AllowLocalValidators bool
	VisualizerBaseURL    string
	VisualizerToken      string
	OnEvent              func(runID string, seq int64)
	Now                  func() time.Time
}

// StringOrSlice unmarshals either a single JSON string or a JSON array of strings.
type StringOrSlice []string

// UnmarshalJSON accepts either `"firewall"` or `["firewall", "sanitiser"]`.
func (s *StringOrSlice) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		if single != "" {
			*s = StringOrSlice{single}
		} else {
			*s = nil
		}
		return nil
	}
	var multi []string
	if err := json.Unmarshal(data, &multi); err != nil {
		return fmt.Errorf("expected string or string array: %w", err)
	}
	*s = StringOrSlice(multi)
	return nil
}

// CutSetRule mandates that every directed path from From to To traverses at least one Via compartment.
type CutSetRule struct {
	From string        `json:"from"`
	To   string        `json:"to"`
	Via  StringOrSlice `json:"via"`
}

// IsolationPolicy defines optional clean-room compartment taint and cut-set rules.
type IsolationPolicy struct {
	DisjointSessionCompartments [][]string   `json:"disjoint_session_compartments,omitempty"`
	RequiredCutSets             []CutSetRule `json:"required_cut_sets,omitempty"`
}

// ValidatorSpec declares an optional local verification check executed when --allow-local-validators is enabled.
type ValidatorSpec struct {
	Name           string   `json:"name"`
	Kind           string   `json:"kind"` // shell, command, file_exists, file_contains
	Command        string   `json:"command,omitempty"`
	Args           []string `json:"args,omitempty"`
	Path           string   `json:"path,omitempty"`
	Contains       string   `json:"contains,omitempty"`
	WorkDir        string   `json:"work_dir,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
}

// ValidatorResult records the execution result of a local validator.
type ValidatorResult struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Passed     bool   `json:"passed"`
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout,omitempty"`
	Stderr     string `json:"stderr,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

// NodeSpec declares a node in graph_submit, graph_expand, or graph_patch.
type NodeSpec struct {
	ID                 string          `json:"id"`
	ParentNodeID       string          `json:"parent_node_id,omitempty"`
	Kind               string          `json:"kind"`
	Title              string          `json:"title"`
	Description        string          `json:"description,omitempty"`
	Priority           int             `json:"priority,omitempty"`
	Capabilities       []string        `json:"capabilities,omitempty"`
	Compartment        string          `json:"compartment,omitempty"`
	ReadsState         []string        `json:"reads_state,omitempty"`
	WritesState        []string        `json:"writes_state,omitempty"`
	Inputs             map[string]any  `json:"inputs,omitempty"`
	Outputs            map[string]any  `json:"outputs,omitempty"`
	AcceptanceCriteria []string        `json:"acceptance_criteria,omitempty"`
	Validators         []ValidatorSpec `json:"validators,omitempty"`
	MaxRetries         *int            `json:"max_retries,omitempty"`
}

// EdgeSpec declares a directed edge in graph_submit, graph_expand, or graph_patch.
type EdgeSpec struct {
	ID            string `json:"id,omitempty"`
	From          string `json:"from"`
	To            string `json:"to"`
	Kind          string `json:"kind"`
	Condition     string `json:"condition,omitempty"`
	MaxTraversals *int   `json:"max_traversals,omitempty"`
}

// ArtifactInput is an artifact attached during node_progress, node_complete, or node_fail.
type ArtifactInput struct {
	ArtifactID string         `json:"artifact_id,omitempty"`
	Kind       string         `json:"kind"`
	URIOrPath  string         `json:"uri_or_path"`
	SHA256     string         `json:"sha256,omitempty"`
	MIMEType   string         `json:"mime_type,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
}

// ArtifactView is the serialized artifact returned in tool responses.
type ArtifactView struct {
	ArtifactID string         `json:"artifact_id"`
	NodeID     string         `json:"node_id"`
	Attempt    int            `json:"attempt"`
	Kind       string         `json:"kind"`
	URIOrPath  string         `json:"uri_or_path"`
	SHA256     string         `json:"sha256,omitempty"`
	MIMEType   string         `json:"mime_type,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	CreatedAt  string         `json:"created_at"`
}

// CriteriaResult records an agent-attested acceptance criterion result.
type CriteriaResult struct {
	Criterion string `json:"criterion"`
	Passed    bool   `json:"passed"`
	Evidence  string `json:"evidence,omitempty"`
}

// LogEntry is a structured progress log entry.
type LogEntry struct {
	Level   string         `json:"level,omitempty"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data,omitempty"`
}

// DetectedCycle summarizes a bounded cycle detected during graph validation.
type DetectedCycle struct {
	Edges         []string `json:"edges"`
	MaxTraversals int      `json:"max_traversals"`
}

// --- 1. graph_submit ---

// GraphSubmitRequest is the input payload for graph_submit.
type GraphSubmitRequest struct {
	GraphID            string           `json:"graph_id"`
	Title              string           `json:"title"`
	Metadata           map[string]any   `json:"metadata,omitempty"`
	StateSchema        reducer.Schema   `json:"state_schema,omitempty"`
	InitialState       map[string]any   `json:"initial_state,omitempty"`
	StrictState        *bool            `json:"strict_state,omitempty"`
	LockedTopology     bool             `json:"locked_topology,omitempty"`
	IsolationPolicy    *IsolationPolicy `json:"isolation_policy,omitempty"`
	DefaultCycleBudget int              `json:"default_cycle_budget,omitempty"`
	MaxTotalSteps      int              `json:"max_total_steps,omitempty"`
	Nodes              []NodeSpec       `json:"nodes"`
	Edges              []EdgeSpec       `json:"edges"`
	IdempotencyKey     string           `json:"idempotency_key,omitempty"`
}

// GraphSubmitResponse is the output payload for graph_submit.
type GraphSubmitResponse struct {
	RunID          string          `json:"run_id"`
	GraphID        string          `json:"graph_id"`
	Revision       int             `json:"revision"`
	Status         string          `json:"status"`
	LockedTopology bool            `json:"locked_topology,omitempty"`
	ReadyNodes     []string        `json:"ready_nodes"`
	OpenedGates    []string        `json:"opened_gates,omitempty"`
	CyclesDetected []DetectedCycle `json:"cycles_detected"`
	VisualizerURL  string          `json:"visualizer_url,omitempty"`
}

// --- 2. graph_expand & graph_patch ---

// GraphExpandRequest is the input payload for graph_expand.
type GraphExpandRequest struct {
	RunID                string         `json:"run_id"`
	ParentNodeID         string         `json:"parent_node_id"`
	ExpectedRevision     *int           `json:"expected_revision,omitempty"`
	Nodes                []NodeSpec     `json:"nodes"`
	Edges                []EdgeSpec     `json:"edges"`
	WireExitTo           []EdgeSpec     `json:"wire_exit_to,omitempty"`
	StateSchemaAdditions reducer.Schema `json:"state_schema_additions,omitempty"`
	IdempotencyKey       string         `json:"idempotency_key,omitempty"`
}

// PatchOperation describes a single operation in graph_patch.
type PatchOperation struct {
	Op      string          `json:"op"` // add_node, update_node, add_edge, remove_edge, update_edge_budget
	Payload json.RawMessage `json:"payload"`
}

// GraphPatchRequest is the input payload for graph_patch.
type GraphPatchRequest struct {
	RunID            string           `json:"run_id"`
	ExpectedRevision *int             `json:"expected_revision,omitempty"`
	Operations       []PatchOperation `json:"operations"`
	IdempotencyKey   string           `json:"idempotency_key,omitempty"`
}

// GraphMutationResponse is returned by both graph_expand and graph_patch.
type GraphMutationResponse struct {
	RunID        string   `json:"run_id"`
	Revision     int      `json:"revision"`
	CheckpointID string   `json:"checkpoint_id"`
	AddedNodes   []string `json:"added_nodes"`
	ReadyNodes   []string `json:"ready_nodes"`
}

// --- 3. graph_status ---

// GraphStatusRequest is the input payload for graph_status.
type GraphStatusRequest struct {
	RunID        string   `json:"run_id"`
	IncludeNodes *bool    `json:"include_nodes,omitempty"`
	IncludeEdges *bool    `json:"include_edges,omitempty"`
	IncludeState *bool    `json:"include_state,omitempty"`
	StatusFilter []string `json:"status_filter,omitempty"`
}

// NodeView is the JSON representation of a node returned by graph_status.
type NodeView struct {
	ID                 string          `json:"id"`
	ParentNodeID       string          `json:"parent_node_id,omitempty"`
	Kind               string          `json:"kind"`
	Title              string          `json:"title"`
	Description        string          `json:"description,omitempty"`
	Status             string          `json:"status"`
	Revision           int             `json:"revision"`
	Priority           int             `json:"priority"`
	Capabilities       []string        `json:"capabilities,omitempty"`
	Compartment        string          `json:"compartment,omitempty"`
	ReadsState         []string        `json:"reads_state,omitempty"`
	WritesState        []string        `json:"writes_state,omitempty"`
	Inputs             map[string]any  `json:"inputs,omitempty"`
	Outputs            map[string]any  `json:"outputs,omitempty"`
	AcceptanceCriteria []string        `json:"acceptance_criteria,omitempty"`
	Validators         []ValidatorSpec `json:"validators,omitempty"`
	AssignedAgent      string          `json:"assigned_agent,omitempty"`
	AssignedSessionID  string          `json:"assigned_session_id,omitempty"`
	LeaseID            string          `json:"lease_id,omitempty"`
	LeaseExpiresAt     string          `json:"lease_expires_at,omitempty"`
	Attempt            int             `json:"attempt"`
	MaxRetries         int             `json:"max_retries"`
	ProgressPercent    int             `json:"progress_percent"`
	ProgressSummary    string          `json:"progress_summary,omitempty"`
	LastError          map[string]any  `json:"last_error,omitempty"`
}

// EdgeView is the JSON representation of an edge returned by graph_status.
type EdgeView struct {
	ID             string `json:"id"`
	From           string `json:"from"`
	To             string `json:"to"`
	Kind           string `json:"kind"`
	Condition      string `json:"condition,omitempty"`
	MaxTraversals  int    `json:"max_traversals"`
	TraversalCount int    `json:"traversal_count"`
	IsBackEdge     bool   `json:"is_back_edge"`
}

// GateView is the JSON representation of a gate.
type GateView struct {
	GateID     string         `json:"gate_id"`
	NodeID     string         `json:"node_id"`
	Status     string         `json:"status"`
	Prompt     string         `json:"prompt"`
	Context    map[string]any `json:"context,omitempty"`
	ResolvedBy string         `json:"resolved_by,omitempty"`
	CreatedAt  string         `json:"created_at"`
	ResolvedAt string         `json:"resolved_at,omitempty"`
}

// ActiveCycleView summarizes a cyclic back-edge's budget usage.
type ActiveCycleView struct {
	EdgeID         string `json:"edge_id"`
	From           string `json:"from"`
	To             string `json:"to"`
	TraversalCount int    `json:"traversal_count"`
	MaxTraversals  int    `json:"max_traversals"`
}

// GraphStatusResponse is the output payload for graph_status.
type GraphStatusResponse struct {
	RunID          string            `json:"run_id"`
	GraphID        string            `json:"graph_id"`
	Title          string            `json:"title"`
	Status         string            `json:"status"`
	Revision       int               `json:"revision"`
	TotalSteps     int               `json:"total_steps"`
	MaxTotalSteps  int               `json:"max_total_steps"`
	Counts         map[string]int    `json:"counts"`
	LockedTopology bool              `json:"locked_topology,omitempty"`
	OpenGates      []GateView        `json:"open_gates"`
	ActiveCycles   []ActiveCycleView `json:"active_cycles"`
	State          map[string]any    `json:"state,omitempty"`
	Nodes          []NodeView        `json:"nodes,omitempty"`
	Edges          []EdgeView        `json:"edges,omitempty"`
	VisualizerURL  string            `json:"visualizer_url,omitempty"`
}

// --- 4. graph_next_work ---

// GraphNextWorkRequest is the input payload for graph_next_work.
type GraphNextWorkRequest struct {
	RunID        string   `json:"run_id"`
	AgentID      string   `json:"agent_id,omitempty"`
	SessionID    string   `json:"session_id,omitempty"`
	Compartment  string   `json:"compartment,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Limit        int      `json:"limit,omitempty"`
}

// WorkItem describes a single ready node returned by graph_next_work or hydrated on node_claim.
type WorkItem struct {
	NodeID             string         `json:"node_id"`
	Kind               string         `json:"kind"`
	Title              string         `json:"title"`
	Description        string         `json:"description,omitempty"`
	Priority           int            `json:"priority"`
	Compartment        string         `json:"compartment,omitempty"`
	Attempt            int            `json:"attempt"`
	MaxRetries         int            `json:"max_retries"`
	AcceptanceCriteria []string       `json:"acceptance_criteria,omitempty"`
	Inputs             map[string]any `json:"inputs,omitempty"`
	FailureContext     map[string]any `json:"failure_context,omitempty"`
	StateSlice         map[string]any `json:"state_slice"`
	UpstreamArtifacts  []ArtifactView `json:"upstream_artifacts"`
}

// GraphNextWorkResponse is the output payload for graph_next_work.
type GraphNextWorkResponse struct {
	RunID          string         `json:"run_id"`
	RunStatus      string         `json:"run_status"`
	ReadyWork      []WorkItem     `json:"ready_work"`
	WaitingGates   []GateView     `json:"waiting_gates"`
	BlockedSummary map[string]int `json:"blocked_summary"`
}

// --- 5. node_claim ---

// NodeClaimRequest is the input payload for node_claim.
type NodeClaimRequest struct {
	RunID           string `json:"run_id"`
	NodeID          string `json:"node_id"`
	AgentID         string `json:"agent_id"`
	SessionID       string `json:"session_id,omitempty"`
	LeaseTTLSeconds int    `json:"lease_ttl_seconds,omitempty"`
	IdempotencyKey  string `json:"idempotency_key,omitempty"`
}

// NodeClaimResponse is the output payload for node_claim.
type NodeClaimResponse struct {
	RunID          string   `json:"run_id"`
	NodeID         string   `json:"node_id"`
	Status         string   `json:"status"`
	Attempt        int      `json:"attempt"`
	LeaseID        string   `json:"lease_id"`
	LeaseExpiresAt string   `json:"lease_expires_at"`
	Context        WorkItem `json:"context"`
}

// --- 6. node_heartbeat ---

// NodeHeartbeatRequest is the input payload for node_heartbeat.
type NodeHeartbeatRequest struct {
	RunID         string `json:"run_id"`
	NodeID        string `json:"node_id"`
	LeaseID       string `json:"lease_id"`
	ExtendSeconds int    `json:"extend_seconds,omitempty"`
}

// NodeHeartbeatResponse is the output payload for node_heartbeat.
type NodeHeartbeatResponse struct {
	NodeID         string `json:"node_id"`
	LeaseID        string `json:"lease_id"`
	LeaseExpiresAt string `json:"lease_expires_at"`
}

// --- 7. node_progress ---

// NodeProgressRequest is the input payload for node_progress.
type NodeProgressRequest struct {
	RunID     string          `json:"run_id"`
	NodeID    string          `json:"node_id"`
	LeaseID   string          `json:"lease_id"`
	Percent   *int            `json:"percent,omitempty"`
	Summary   string          `json:"summary,omitempty"`
	LogEntry  *LogEntry       `json:"log_entry,omitempty"`
	Artifacts []ArtifactInput `json:"artifacts,omitempty"`
}

// NodeProgressResponse is the output payload for node_progress.
type NodeProgressResponse struct {
	NodeID          string `json:"node_id"`
	ProgressPercent int    `json:"progress_percent"`
	LeaseExpiresAt  string `json:"lease_expires_at"`
	EventSeq        int64  `json:"event_seq"`
}

// --- 8. node_complete ---

// NodeCompleteRequest is the input payload for node_complete.
type NodeCompleteRequest struct {
	RunID            string           `json:"run_id"`
	NodeID           string           `json:"node_id"`
	LeaseID          string           `json:"lease_id"`
	ExpectedRevision *int             `json:"expected_revision,omitempty"`
	Summary          string           `json:"summary,omitempty"`
	Outputs          map[string]any   `json:"outputs,omitempty"`
	StateUpdates     map[string]any   `json:"state_updates,omitempty"`
	Artifacts        []ArtifactInput  `json:"artifacts,omitempty"`
	CriteriaResults  []CriteriaResult `json:"criteria_results,omitempty"`
	IdempotencyKey   string           `json:"idempotency_key,omitempty"`
}

// NodeCompleteResponse is the output payload for node_complete.
type NodeCompleteResponse struct {
	RunID            string            `json:"run_id"`
	NodeID           string            `json:"node_id"`
	Status           string            `json:"status"`
	RunStatus        string            `json:"run_status"`
	NewlyReadyNodes  []string          `json:"newly_ready_nodes"`
	NewlyOpenedGates []string          `json:"newly_opened_gates"`
	ValidatorResults []ValidatorResult `json:"validator_results,omitempty"`
	ValidatorsPassed *bool             `json:"validators_passed,omitempty"`
	CycleTriggered   *CycleTriggerView `json:"cycle_triggered,omitempty"`
	StateRevision    int               `json:"state_revision"`
	EventSeq         int64             `json:"event_seq"`
}

// --- 9. node_fail ---

// NodeFailRequest is the input payload for node_fail.
type NodeFailRequest struct {
	RunID            string          `json:"run_id"`
	NodeID           string          `json:"node_id"`
	LeaseID          string          `json:"lease_id"`
	ExpectedRevision *int            `json:"expected_revision,omitempty"`
	ErrorSummary     string          `json:"error_summary"`
	FailureClass     string          `json:"failure_class,omitempty"`
	Diagnostics      map[string]any  `json:"diagnostics,omitempty"`
	FailingCriteria  []string        `json:"failing_criteria,omitempty"`
	Artifacts        []ArtifactInput `json:"artifacts,omitempty"`
	StateUpdates     map[string]any  `json:"state_updates,omitempty"`
	IdempotencyKey   string          `json:"idempotency_key,omitempty"`
}

// CycleTriggerView describes a back-edge traversal triggered by node_fail or gate revision.
type CycleTriggerView struct {
	EdgeID         string   `json:"edge_id"`
	TargetNode     string   `json:"target_node"`
	TraversalCount int      `json:"traversal_count"`
	MaxTraversals  int      `json:"max_traversals"`
	ResetNodes     []string `json:"reset_nodes"`
}

// NodeFailResponse is the output payload for node_fail.
type NodeFailResponse struct {
	RunID            string            `json:"run_id"`
	NodeID           string            `json:"node_id"`
	Status           string            `json:"status"`
	CycleTriggered   *CycleTriggerView `json:"cycle_triggered,omitempty"`
	BudgetExhausted  bool              `json:"budget_exhausted"`
	NewlyReadyNodes  []string          `json:"newly_ready_nodes,omitempty"`
	NewlyOpenedGates []string          `json:"newly_opened_gates,omitempty"`
	RunStatus        string            `json:"run_status"`
	EventSeq         int64             `json:"event_seq"`
}

// --- 10. gate_request ---

// GateRequestInput is the input payload for gate_request.
type GateRequestInput struct {
	RunID          string         `json:"run_id"`
	NodeID         string         `json:"node_id"`
	LeaseID        string         `json:"lease_id,omitempty"`
	Prompt         string         `json:"prompt"`
	Options        []string       `json:"options,omitempty"`
	Context        map[string]any `json:"context,omitempty"`
	ArtifactIDs    []string       `json:"artifact_ids,omitempty"`
	IdempotencyKey string         `json:"idempotency_key,omitempty"`
}

// GateRequestResponse is the output payload for gate_request.
type GateRequestResponse struct {
	GateID        string `json:"gate_id"`
	NodeID        string `json:"node_id"`
	Status        string `json:"status"`
	CheckpointID  string `json:"checkpoint_id"`
	VisualizerURL string `json:"visualizer_url,omitempty"`
}

// --- 11. gate_resolve ---

// GateResolveRequest is the input payload for gate_resolve.
type GateResolveRequest struct {
	RunID            string         `json:"run_id"`
	GateID           string         `json:"gate_id"`
	Decision         string         `json:"decision"` // approved, rejected, revision_requested
	ResolvedBy       string         `json:"resolved_by"`
	Comment          string         `json:"comment,omitempty"`
	StateUpdates     map[string]any `json:"state_updates,omitempty"`
	ExtraCycleBudget int            `json:"extra_cycle_budget,omitempty"`
	IdempotencyKey   string         `json:"idempotency_key,omitempty"`
}

// GateResolveResponse is the output payload for gate_resolve.
type GateResolveResponse struct {
	GateID          string            `json:"gate_id"`
	Status          string            `json:"status"`
	NodeStatus      string            `json:"node_status"`
	NewlyReadyNodes []string          `json:"newly_ready_nodes"`
	CycleTriggered  *CycleTriggerView `json:"cycle_triggered,omitempty"`
	RunStatus       string            `json:"run_status"`
	EventSeq        int64             `json:"event_seq"`
}

// --- 12. graph_checkpoint ---

// GraphCheckpointRequest is the input payload for graph_checkpoint.
type GraphCheckpointRequest struct {
	RunID          string `json:"run_id"`
	Label          string `json:"label"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// GraphCheckpointResponse is the output payload for graph_checkpoint.
type GraphCheckpointResponse struct {
	CheckpointID string `json:"checkpoint_id"`
	RunID        string `json:"run_id"`
	EventSeq     int64  `json:"event_seq"`
	Label        string `json:"label"`
	CreatedAt    string `json:"created_at"`
}

// --- 13. graph_rollback ---

// GraphRollbackRequest is the input payload for graph_rollback.
type GraphRollbackRequest struct {
	RunID          string `json:"run_id"`
	CheckpointID   string `json:"checkpoint_id,omitempty"`
	TargetEventSeq *int64 `json:"target_event_seq,omitempty"`
	Mode           string `json:"mode,omitempty"` // in_place (default), fork
	Reason         string `json:"reason,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// GraphRollbackResponse is the output payload for graph_rollback.
type GraphRollbackResponse struct {
	RunID         string   `json:"run_id"`
	RestoredRunID string   `json:"restored_run_id"`
	RestoredToSeq int64    `json:"restored_to_seq"`
	NewRevision   int      `json:"new_revision"`
	RevokedLeases []string `json:"revoked_leases"`
	ReadyNodes    []string `json:"ready_nodes"`
}

// --- 14. graph_events ---

// GraphEventsRequest is the input payload for graph_events.
type GraphEventsRequest struct {
	RunID      string   `json:"run_id"`
	AfterSeq   int64    `json:"after_seq,omitempty"`
	Limit      int      `json:"limit,omitempty"`
	NodeID     string   `json:"node_id,omitempty"`
	EventTypes []string `json:"event_types,omitempty"`
}

// EventView is the JSON representation of an audit event.
type EventView struct {
	Seq           int64          `json:"seq"`
	TS            string         `json:"ts"`
	ActorType     string         `json:"actor_type"`
	ActorID       string         `json:"actor_id"`
	EventType     string         `json:"event_type"`
	NodeID        string         `json:"node_id,omitempty"`
	EdgeID        string         `json:"edge_id,omitempty"`
	GraphRevision int            `json:"graph_revision"`
	Payload       map[string]any `json:"payload"`
	StateDelta    map[string]any `json:"state_delta,omitempty"`
}

// GraphEventsResponse is the output payload for graph_events.
type GraphEventsResponse struct {
	RunID        string      `json:"run_id"`
	Events       []EventView `json:"events"`
	NextAfterSeq int64       `json:"next_after_seq"`
	HasMore      bool        `json:"has_more"`
}

// --- Read & Operator Helper Views (Phase 2 Hub & MCP Resources) ---

// RunSummaryView summarizes a single run in ListRuns.
type RunSummaryView struct {
	RunID          string         `json:"run_id"`
	GraphID        string         `json:"graph_id"`
	Title          string         `json:"title"`
	Status         string         `json:"status"`
	Revision       int            `json:"revision"`
	TotalSteps     int            `json:"total_steps"`
	MaxTotalSteps  int            `json:"max_total_steps"`
	Counts         map[string]int `json:"counts"`
	LockedTopology bool           `json:"locked_topology,omitempty"`
	OpenGateCount  int            `json:"open_gate_count"`
	CreatedAt      string         `json:"created_at"`
	UpdatedAt      string         `json:"updated_at"`
	VisualizerURL  string         `json:"visualizer_url,omitempty"`
}

// NodeAttemptView is the JSON representation of a historical node execution attempt.
type NodeAttemptView struct {
	Attempt     int            `json:"attempt"`
	AgentID     string         `json:"agent_id,omitempty"`
	LeaseID     string         `json:"lease_id,omitempty"`
	Status      string         `json:"status"`
	StartedAt   string         `json:"started_at"`
	FinishedAt  string         `json:"finished_at,omitempty"`
	Summary     string         `json:"summary,omitempty"`
	Diagnostics map[string]any `json:"diagnostics,omitempty"`
	StateDelta  map[string]any `json:"state_delta,omitempty"`
}

// NodeDetailView returns full node metadata, attempt history, artifacts, node events, and failure context.
type NodeDetailView struct {
	RunID          string            `json:"run_id"`
	Node           NodeView          `json:"node"`
	Attempts       []NodeAttemptView `json:"attempts"`
	Artifacts      []ArtifactView    `json:"artifacts"`
	Events         []EventView       `json:"events,omitempty"`
	FailureContext map[string]any    `json:"failure_context,omitempty"`
}

// RunStateView returns the current materialized shared state and reducer schema for a run.
type RunStateView struct {
	RunID       string         `json:"run_id"`
	Revision    int            `json:"revision"`
	StrictState bool           `json:"strict_state"`
	StateSchema reducer.Schema `json:"state_schema"`
	State       map[string]any `json:"state"`
}

// CheckpointView summarizes a durable run checkpoint.
type CheckpointView struct {
	CheckpointID string `json:"checkpoint_id"`
	RunID        string `json:"run_id"`
	EventSeq     int64  `json:"event_seq"`
	Label        string `json:"label"`
	Reason       string `json:"reason"`
	CreatedAt    string `json:"created_at"`
}

// CheckpointSnapshotView returns the decoded graph snapshot stored inside a checkpoint.
type CheckpointSnapshotView struct {
	EventSeq   int64          `json:"event_seq"`
	Status     string         `json:"status"`
	Revision   int            `json:"revision"`
	TotalSteps int            `json:"total_steps"`
	State      map[string]any `json:"state"`
	Counts     map[string]int `json:"counts"`
	Nodes      []NodeView     `json:"nodes"`
	Edges      []EdgeView     `json:"edges"`
	OpenGates  []GateView     `json:"open_gates"`
}

// CheckpointDetailView combines checkpoint metadata with its full decoded snapshot.
type CheckpointDetailView struct {
	Checkpoint CheckpointView         `json:"checkpoint"`
	Snapshot   CheckpointSnapshotView `json:"snapshot"`
}

// SweptRunEvents pairs a run ID with the latest event sequence emitted during a lease sweep.
type SweptRunEvents struct {
	RunID    string `json:"run_id"`
	EventSeq int64  `json:"event_seq"`
}

// SetRunPausedRequest configures operator pause/resume transitions.
type SetRunPausedRequest struct {
	RunID  string `json:"run_id"`
	Paused bool   `json:"paused"`
	Actor  string `json:"actor,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// OverrideNodeRequest configures manual operator overrides on a node.
type OverrideNodeRequest struct {
	RunID       string `json:"run_id"`
	NodeID      string `json:"node_id"`
	Action      string `json:"action"` // retry, release_lease, bump_budget
	Actor       string `json:"actor,omitempty"`
	Reason      string `json:"reason,omitempty"`
	EdgeID      string `json:"edge_id,omitempty"`
	ExtraBudget int    `json:"extra_budget,omitempty"`
}
