// Strict TypeScript interfaces mirroring Go JSON contracts in internal/engine,
// internal/reducer, and internal/hub.
// Copyright 2026 ExoKomodo (MIT-0).

export type NodeKind =
  | "task"
  | "verification"
  | "gate"
  | "fanout"
  | "join"
  | "subgraph";

export type NodeStatus =
  | "pending"
  | "ready"
  | "in_progress"
  | "blocked"
  | "passed"
  | "failed"
  | "skipped";

export type EdgeKind = "depends_on" | "on_pass" | "on_fail" | "conditional";

export type RunStatus =
  | "created"
  | "running"
  | "waiting_gate"
  | "paused"
  | "completed"
  | "failed"
  | "aborted";

export type GateStatus =
  | "open"
  | "approved"
  | "rejected"
  | "revision_requested"
  | "cancelled";

export type GateDecision = "approved" | "rejected" | "revision_requested";

export type ReducerKind =
  | "replace"
  | "last_write_versioned"
  | "append"
  | "set_union"
  | "merge_map"
  | "counter_add"
  | "max"
  | "min";

export interface ValidatorSpec {
  name: string;
  kind: string;
  command?: string;
  args?: string[];
  path?: string;
  contains?: string;
  work_dir?: string;
  timeout_seconds?: number;
}

export interface ValidatorResult {
  name: string;
  kind: string;
  passed: boolean;
  exit_code: number;
  stdout?: string;
  stderr?: string;
  error?: string;
  duration_ms: number;
}

export interface CriteriaResult {
  criterion: string;
  passed: boolean;
  evidence?: string;
}

export interface NodeView {
  id: string;
  parent_node_id?: string;
  kind: NodeKind;
  title: string;
  description?: string;
  status: NodeStatus;
  revision: number;
  priority: number;
  capabilities?: string[];
  compartment?: string;
  reads_state?: string[];
  writes_state?: string[];
  inputs?: Record<string, unknown>;
  outputs?: Record<string, unknown>;
  acceptance_criteria?: string[];
  validators?: ValidatorSpec[];
  assigned_agent?: string;
  assigned_session_id?: string;
  lease_id?: string;
  lease_expires_at?: string;
  attempt: number;
  max_retries: number;
  progress_percent: number;
  progress_summary?: string;
  last_error?: Record<string, unknown>;
}

export interface EdgeView {
  id: string;
  from: string;
  to: string;
  kind: EdgeKind;
  condition?: string;
  max_traversals: number;
  traversal_count: number;
  is_back_edge: boolean;
}

export interface GateView {
  gate_id: string;
  node_id: string;
  status: GateStatus;
  prompt: string;
  context?: Record<string, unknown>;
  resolved_by?: string;
  created_at: string;
  resolved_at?: string;
}

export interface ActiveCycleView {
  edge_id: string;
  from: string;
  to: string;
  traversal_count: number;
  max_traversals: number;
}

export interface GraphStatusResponse {
  run_id: string;
  graph_id: string;
  title: string;
  status: RunStatus;
  revision: number;
  total_steps: number;
  max_total_steps: number;
  counts: Record<string, number>;
  locked_topology?: boolean;
  open_gates: GateView[];
  active_cycles: ActiveCycleView[];
  state?: Record<string, unknown>;
  nodes?: NodeView[];
  edges?: EdgeView[];
  visualizer_url?: string;
}

export interface RunSummaryView {
  run_id: string;
  graph_id: string;
  title: string;
  status: RunStatus;
  revision: number;
  total_steps: number;
  max_total_steps: number;
  counts: Record<string, number>;
  locked_topology?: boolean;
  open_gate_count: number;
  created_at: string;
  updated_at: string;
  visualizer_url?: string;
}

export interface RunsListResponse {
  runs: RunSummaryView[];
}

export interface ArtifactView {
  artifact_id: string;
  node_id: string;
  attempt: number;
  kind: string;
  uri_or_path: string;
  sha256?: string;
  mime_type?: string;
  metadata?: Record<string, unknown>;
  created_at: string;
}

export interface NodeAttemptView {
  attempt: number;
  agent_id?: string;
  lease_id?: string;
  status: string;
  started_at: string;
  finished_at?: string;
  summary?: string;
  diagnostics?: Record<string, unknown>;
  state_delta?: Record<string, unknown>;
}

export interface EventView {
  seq: number;
  ts: string;
  actor_type: "agent" | "human" | "system";
  actor_id: string;
  event_type: string;
  node_id?: string;
  edge_id?: string;
  graph_revision: number;
  payload: Record<string, unknown>;
  state_delta?: Record<string, unknown>;
}

export interface NodeDetailView {
  run_id: string;
  node: NodeView;
  attempts: NodeAttemptView[];
  artifacts: ArtifactView[];
  events?: EventView[];
  failure_context?: Record<string, unknown>;
}

export interface KeySchema {
  type?: string;
  reducer: ReducerKind | string;
  conflict?: string;
  default?: unknown;
  value_reducer?: KeySchema;
}

export type StateSchema = Record<string, KeySchema>;

export interface RunStateView {
  run_id: string;
  revision: number;
  strict_state: boolean;
  state_schema: StateSchema;
  state: Record<string, unknown>;
}

export interface CheckpointView {
  checkpoint_id: string;
  run_id: string;
  event_seq: number;
  label: string;
  reason: string;
  created_at: string;
}

export interface CheckpointSnapshotView {
  event_seq: number;
  status: RunStatus;
  revision: number;
  total_steps: number;
  state: Record<string, unknown>;
  counts: Record<string, number>;
  nodes: NodeView[];
  edges: EdgeView[];
  open_gates: GateView[];
}

export interface CheckpointDetailView {
  checkpoint: CheckpointView;
  snapshot: CheckpointSnapshotView;
}

export interface CheckpointsListResponse {
  run_id: string;
  checkpoints: CheckpointView[];
}

export interface GraphCheckpointResponse {
  checkpoint_id: string;
  run_id: string;
  event_seq: number;
  label: string;
  created_at: string;
}

export interface GraphEventsResponse {
  run_id: string;
  events: EventView[];
  next_after_seq: number;
  has_more: boolean;
}

export interface CycleTriggerView {
  edge_id: string;
  target_node: string;
  traversal_count: number;
  max_traversals: number;
  reset_nodes: string[];
}

export interface GateResolveRequest {
  decision: GateDecision;
  resolved_by: string;
  comment?: string;
  state_updates?: Record<string, unknown>;
  extra_cycle_budget?: number;
}

export interface GateResolveResponse {
  gate_id: string;
  status: GateStatus;
  node_status: NodeStatus;
  newly_ready_nodes: string[];
  cycle_triggered?: CycleTriggerView;
  run_status: RunStatus;
  event_seq: number;
}

export interface OverrideNodeRequest {
  action: "retry" | "release_lease" | "bump_budget";
  actor?: string;
  reason?: string;
  edge_id?: string;
  extra_budget?: number;
}

export interface GraphRollbackRequest {
  checkpoint_id?: string;
  target_event_seq?: number;
  mode?: "in_place" | "fork";
  reason?: string;
}

export interface GraphRollbackResponse {
  run_id: string;
  restored_run_id: string;
  restored_to_seq: number;
  new_revision: number;
  revoked_leases: string[];
  ready_nodes: string[];
}

export interface HealthResponse {
  status: string;
  pid: number;
  port: number;
  db_path: string;
  version: string;
  started_at: string;
  active_sse_clients: number;
}

export interface ErrorEnvelope {
  error: {
    code: string;
    message: string;
    details?: Record<string, unknown>;
  };
}
