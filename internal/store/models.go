package store

// RunRow represents a row in the runs table.
type RunRow struct {
	RunID               string  `json:"run_id"`
	GraphID             string  `json:"graph_id"`
	Title               string  `json:"title"`
	SchemaVersion       int     `json:"schema_version"`
	Revision            int     `json:"revision"`
	Status              string  `json:"status"`
	MetadataJSON        string  `json:"metadata_json"`
	StateSchemaJSON     string  `json:"state_schema_json"`
	StateJSON           string  `json:"state_json"`
	IsolationPolicyJSON *string `json:"isolation_policy_json,omitempty"`
	DefaultCycleBudget  int     `json:"default_cycle_budget"`
	MaxTotalSteps       int     `json:"max_total_steps"`
	TotalSteps          int     `json:"total_steps"`
	StrictState         bool    `json:"strict_state"`
	LockedTopology      bool    `json:"locked_topology"`
	CreatedAt           string  `json:"created_at"`
	UpdatedAt           string  `json:"updated_at"`
}

// NodeRow represents a row in the nodes table.
type NodeRow struct {
	RunID                  string  `json:"run_id"`
	ID                     string  `json:"id"`
	ParentNodeID           *string `json:"parent_node_id,omitempty"`
	Kind                   string  `json:"kind"`
	Title                  string  `json:"title"`
	Description            string  `json:"description"`
	Status                 string  `json:"status"`
	Revision               int     `json:"revision"`
	Priority               int     `json:"priority"`
	CapabilitiesJSON       string  `json:"capabilities_json"`
	Compartment            *string `json:"compartment,omitempty"`
	ReadsStateJSON         *string `json:"reads_state_json,omitempty"`
	WritesStateJSON        *string `json:"writes_state_json,omitempty"`
	InputsJSON             string  `json:"inputs_json"`
	OutputsJSON            string  `json:"outputs_json"`
	AcceptanceCriteriaJSON string  `json:"acceptance_criteria_json"`
	ValidatorsJSON         string  `json:"validators_json"`
	AssignedAgent          *string `json:"assigned_agent,omitempty"`
	AssignedSessionID      *string `json:"assigned_session_id,omitempty"`
	LeaseID                *string `json:"lease_id,omitempty"`
	LeaseExpiresAt         *string `json:"lease_expires_at,omitempty"`
	LastHeartbeatAt        *string `json:"last_heartbeat_at,omitempty"`
	Attempt                int     `json:"attempt"`
	MaxRetries             int     `json:"max_retries"`
	ProgressPercent        int     `json:"progress_percent"`
	ProgressSummary        string  `json:"progress_summary"`
	LastErrorJSON          *string `json:"last_error_json,omitempty"`
	CreatedAt              string  `json:"created_at"`
	UpdatedAt              string  `json:"updated_at"`
}

// EdgeRow represents a row in the edges table.
type EdgeRow struct {
	RunID          string  `json:"run_id"`
	ID             string  `json:"id"`
	FromNode       string  `json:"from_node"`
	ToNode         string  `json:"to_node"`
	Kind           string  `json:"kind"`
	ConditionExpr  *string `json:"condition_expr,omitempty"`
	MaxTraversals  int     `json:"max_traversals"`
	TraversalCount int     `json:"traversal_count"`
	IsBackEdge     bool    `json:"is_back_edge"`
}

// NodeAttemptRow represents a row in the node_attempts table.
type NodeAttemptRow struct {
	RunID           string  `json:"run_id"`
	NodeID          string  `json:"node_id"`
	Attempt         int     `json:"attempt"`
	AgentID         *string `json:"agent_id,omitempty"`
	LeaseID         *string `json:"lease_id,omitempty"`
	Status          string  `json:"status"`
	StartedAt       string  `json:"started_at"`
	FinishedAt      *string `json:"finished_at,omitempty"`
	Summary         *string `json:"summary,omitempty"`
	DiagnosticsJSON *string `json:"diagnostics_json,omitempty"`
	StateDeltaJSON  *string `json:"state_delta_json,omitempty"`
}

// ArtifactRow represents a row in the artifacts table.
type ArtifactRow struct {
	ArtifactID   string  `json:"artifact_id"`
	RunID        string  `json:"run_id"`
	NodeID       string  `json:"node_id"`
	Attempt      int     `json:"attempt"`
	Kind         string  `json:"kind"`
	URIOrPath    string  `json:"uri_or_path"`
	SHA256       *string `json:"sha256,omitempty"`
	MIMEType     *string `json:"mime_type,omitempty"`
	MetadataJSON string  `json:"metadata_json"`
	CreatedAt    string  `json:"created_at"`
}

// GateRow represents a row in the gates table.
type GateRow struct {
	GateID         string  `json:"gate_id"`
	RunID          string  `json:"run_id"`
	NodeID         string  `json:"node_id"`
	Status         string  `json:"status"`
	Prompt         string  `json:"prompt"`
	ContextJSON    string  `json:"context_json"`
	ResolutionJSON *string `json:"resolution_json,omitempty"`
	ResolvedBy     *string `json:"resolved_by,omitempty"`
	CreatedAt      string  `json:"created_at"`
	ResolvedAt     *string `json:"resolved_at,omitempty"`
}

// EventRow represents a row in the events table.
type EventRow struct {
	Seq            int64   `json:"seq"`
	RunID          string  `json:"run_id"`
	TS             string  `json:"ts"`
	ActorType      string  `json:"actor_type"`
	ActorID        string  `json:"actor_id"`
	EventType      string  `json:"event_type"`
	NodeID         *string `json:"node_id,omitempty"`
	EdgeID         *string `json:"edge_id,omitempty"`
	GraphRevision  int     `json:"graph_revision"`
	PayloadJSON    string  `json:"payload_json"`
	StateDeltaJSON *string `json:"state_delta_json,omitempty"`
}

// CheckpointRow represents a row in the checkpoints table.
type CheckpointRow struct {
	CheckpointID string `json:"checkpoint_id"`
	RunID        string `json:"run_id"`
	EventSeq     int64  `json:"event_seq"`
	Label        string `json:"label"`
	Reason       string `json:"reason"`
	SnapshotJSON string `json:"snapshot_json"`
	CreatedAt    string `json:"created_at"`
}

// SessionCompartmentRow represents a row in the session_compartments table.
type SessionCompartmentRow struct {
	RunID       string `json:"run_id"`
	SessionID   string `json:"session_id"`
	Compartment string `json:"compartment"`
	FirstSeenAt string `json:"first_seen_at"`
}

// IdempotencyRow represents a cached response in the idempotency_keys table.
type IdempotencyRow struct {
	RunID        string `json:"run_id"`
	Key          string `json:"key"`
	ToolName     string `json:"tool_name"`
	ResponseJSON string `json:"response_json"`
	CreatedAt    string `json:"created_at"`
}

// CheckpointSnapshot is the full JSON-serializable state captured in checkpoints.snapshot_json.
type CheckpointSnapshot struct {
	EventSeq            int64                   `json:"event_seq"`
	Run                 RunRow                  `json:"run"`
	Nodes               []NodeRow               `json:"nodes"`
	Edges               []EdgeRow               `json:"edges"`
	Gates               []GateRow               `json:"gates"`
	SessionCompartments []SessionCompartmentRow `json:"session_compartments,omitempty"`
}

// EventFilter configures pagination and filtering for ListEvents.
type EventFilter struct {
	RunID      string
	AfterSeq   int64
	Limit      int
	NodeID     string
	EventTypes []string
}
