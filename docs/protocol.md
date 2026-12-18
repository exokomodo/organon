# Organon Protocol Reference

> Dedicated to the public domain by ExoKomodo (2026) under `CC0-1.0`.

This document summarizes the wire contract exposed identically across Organon's MCP stdio server (`organon mcp`), MCP Streamable HTTP endpoint (`organon serve --mcp-http` at `/mcp`), 1:1 JSON CLI (`organon cli <tool>`), and local visualizer hub HTTP/SSE API.

---

## 1. MCP & CLI Tools (15 Tools)

All mutating tools accept an optional `idempotency_key` (safe retries without duplicating events or double-applying reducers). Graph topology mutations accept optional `expected_revision` (optimistic locking). Active node execution tools require a valid fenced `lease_id`.

| # | Tool | Mutating | Purpose |
| --- | --- | --- | --- |
| 1 | `graph_submit` | Yes | Submit a declarative DCG (`nodes`, `edges`, `state_schema`, optional `locked_topology` and `isolation_policy`), run Tarjan SCC bounded-cycle & cut-set validation, activate root nodes, and return `run_id` + `visualizer_url`. |
| 2 | `graph_expand` | Yes | Capture an automatic `pre_expand` checkpoint, validate the combined post-expansion graph, and atomically insert child `nodes`, `edges`, `wire_exit_to`, and `state_schema_additions` beneath `parent_node_id` (rejected with `ERR_TOPOLOGY_LOCKED` when `locked_topology: true`). |
| 3 | `graph_patch` | Yes | Apply validated surgical operations (`add_node`, `update_node`, `add_edge`, `remove_edge`, `update_edge_budget`) to non-completed portions of a run graph (rejected with `ERR_TOPOLOGY_LOCKED` when `locked_topology: true`). |
| 4 | `graph_status` | No | Return the authoritative snapshot of a run: status, revision, step counters, status counts, `open_gates`, `active_cycles`, materialized `state`, `nodes`, `edges`, and `visualizer_url`. |
| 5 | `graph_next_work` | No | Sweep expired leases and return ranked runnable `ready` nodes with compartment taint filtering, `reads_state`-redacted `state_slice`, `failure_context`, and `upstream_artifacts`. |
| 6 | `node_claim` | Yes | Atomically claim a `ready` node via SQLite CAS, enforcing `isolation_policy` session taint rules, and return a fenced `lease_id`, `lease_expires_at`, and hydrated execution `context`. |
| 7 | `node_heartbeat` | No | Extend an active lease (`extend_seconds`, default 120s, bounds 15–3600s) on an `in_progress` node. |
| 8 | `node_progress` | Yes | Report incremental progress (`0..100`), structured `log_entry`, and intermediate `artifacts` while implicitly refreshing the active lease. |
| 9 | `node_complete` | Yes | Mark a leased node `passed` (running opt-in local validators if `--allow-local-validators` is enabled), apply `state_updates` via reducers, attach `artifacts`, evaluate outgoing edges, and unlock downstream nodes/gates. |
| 10 | `node_fail` | Yes | Record a failed attempt with `error_summary`, `failure_class`, `diagnostics`, `artifacts`, and optional `state_updates`; traverse matching bounded `on_fail` / `conditional` back-edges (reopening target + resetting intermediate forward path) or escalate/fail if budget is exhausted. |
| 11 | `gate_request` | Yes | Explicitly open an HITL approval gate on a node, capturing an automatic `pre_gate` checkpoint and setting status to `blocked` / `waiting_gate`. |
| 12 | `gate_resolve` | Yes | Resolve an open HITL gate with `decision` (`approved`, `rejected`, or `revision_requested`), `resolved_by`, optional `comment`, `state_updates`, and `extra_cycle_budget`. |
| 13 | `graph_checkpoint` | Yes | Capture a named durable snapshot of the run (`label`) at the current `event_seq`. |
| 14 | `graph_rollback` | Yes | Rewind a run to a `checkpoint_id` or `target_event_seq` in `in_place` (revoking active leases while keeping full append-only history) or `fork` mode (spawning a new independent `run_id`). |
| 15 | `graph_events` | No | Page through the append-only audit event log with `after_seq`, `limit` (1–500), `node_id`, and `event_types` filters. |

### Node Kinds & Edge Kinds

- **Node kinds:** `task`, `verification`, `gate`, `fanout`, `join`, `subgraph`
- **Node statuses:** `pending`, `ready`, `in_progress`, `blocked`, `passed`, `failed`, `skipped`
- **Run statuses:** `created`, `running`, `waiting_gate`, `paused`, `completed`, `failed`, `aborted`
- **Edge kinds:** `depends_on`, `on_pass`, `on_fail`, `conditional` (bounded safe expression DSL over `state`, `node`, `result`, `edge`; max AST depth `16`, max evaluation ops `256`)

### Upfront Locked Graphs & Local Code-Check Validators

- **`locked_topology: true`:** When set on `graph_submit`, the run's node/edge topology and validator checks become immutable to agent mutations; `graph_expand` and `graph_patch` return `ERR_TOPOLOGY_LOCKED` (`403`). Human operator actions (`pause`/`resume`, `gate_resolve`, `override`, `rollback`) remain available, and both `in_place` and `fork` rollbacks preserve `locked_topology`.
- **`validators` + `--allow-local-validators`:** Each `NodeSpec` accepts `validators` (`shell`, `command`, `file_exists`, `file_contains`, `work_dir`, `timeout_seconds` up to 300s). When `--allow-local-validators` is enabled on `organon mcp`, `hub`, `serve`, or `cli node_complete`, failing any validator prevents `passed` and automatically routes through `node_fail` (`failure_class: "validator_failed"`, full `validator_results` diagnostics), triggering bounded `on_fail` cycles or gate escalation.

---

## 2. MCP Resources (5 `organon://` URIs)

| # | URI / Template | MIME Type | Purpose |
| --- | --- | --- | --- |
| 1 | `organon://runs` | `application/json` | List active and historical runs in the current SQLite database. |
| 2 | `organon://runs/{run_id}/summary` | `text/markdown` | Concise Markdown status report with embedded JSON digest for agent context re-hydration. |
| 3 | `organon://runs/{run_id}/nodes/{node_id}` | `application/json` | Full node definition, immutable attempt history, artifacts, node events, and `failure_context`. |
| 4 | `organon://runs/{run_id}/state` | `application/json` | Current materialized shared `state`, `strict_state` flag, and `state_schema` reducer table. |
| 5 | `organon://runs/{run_id}/events{?after_seq,limit}` | `application/json` | Cursor-paginated tail of the append-only audit log. |

---

## 3. Canonical Error Codes

Errors use the canonical wire envelope:

```json
{
  "error": {
    "code": "ERR_CLEAN_ROOM_TAINT_VIOLATION",
    "message": "session \"sess-a\" previously accessed compartment \"room_a\" and cannot claim \"room_b\"",
    "details": {}
  }
}
```

| Code | HTTP Status | Meaning |
| --- | --- | --- |
| `ERR_INVALID_SCHEMA` | `400` | Malformed input, unknown state key under `strict_state: true`, type mismatch, or invalid mutation. |
| `ERR_UNBOUNDED_CYCLE` | `400` | Elementary cycle lacks an explicit finite `max_traversals >= 1` or a cycle node lacks `max_retries >= 1`. |
| `ERR_INVALID_CONDITION` | `400` | Syntax error, disallowed identifier/operator, or AST/eval-limit violation in a `conditional` edge expression. |
| `ERR_NOT_FOUND` | `404` | Referenced `run_id`, `node_id`, `edge_id`, `gate_id`, or `checkpoint_id` does not exist. |
| `ERR_REVISION_CONFLICT` | `409` | Optimistic concurrency failure (`expected_revision` != current `run.revision`). |
| `ERR_NODE_NOT_READY` | `409` | Attempted to claim a node whose status is not `ready`. |
| `ERR_LEASE_EXPIRED` | `409` | Node lease TTL elapsed before heartbeat/progress/complete/fail. |
| `ERR_LEASE_MISMATCH` | `409` | Provided `lease_id` does not own the target `in_progress` node. |
| `ERR_STATE_CONFLICT` | `409` | Concurrent `replace` write without causal ancestry, or colliding `merge_map` key under `conflict: "error"`. |
| `ERR_CYCLE_BUDGET_EXHAUSTED` | `409` | Back-edge traversal count reached `max_traversals` (or `max_total_steps` fuse reached). |
| `ERR_GATE_OPEN` | `409` | Gate is already open or operation is blocked by an unresolved gate. |
| `ERR_ISOLATION_VIOLATION` | `403` | Path bypasses `required_cut_sets`, write targets a key outside `writes_state`, or invalid CSRF/Origin header on hub HTTP API. |
| `ERR_CLEAN_ROOM_TAINT_VIOLATION` | `403` | Worker `session_id` attempted to claim a node in a compartment disjoint from one it previously accessed. |
| `ERR_TOPOLOGY_LOCKED` | `403` | Attempted `graph_expand` or `graph_patch` on a run submitted with `locked_topology: true`. |

---

## 4. Built-In State Reducers (8 Reducers)

Runs default to `strict_state: true` (undeclared keys in `state_updates` are rejected with `ERR_INVALID_SCHEMA`).

| Reducer | Value Type | Semantics & Concurrency Safety |
| --- | --- | --- |
| `replace` | any | Overwrites key; rejects unserialized concurrent writes lacking causal DAG ancestry (`ERR_STATE_CONFLICT`). |
| `last_write_versioned` | any | Deterministic Last-Write-Wins ordered strictly by `(event_seq, node_id)`. |
| `append` | `array` | Appends element(s) deterministically in commit order; idempotent under `idempotency_key` retries. |
| `set_union` | `array` | Commutative, associative merge into a deduplicated, canonically sorted JSON array. |
| `merge_map` | `object` | Merges top-level object keys; `conflict: "error"` (default) rejects key collisions, `conflict: "lww"` overwrites, or optional nested `value_reducer` merges colliding values. |
| `counter_add` | `integer` / `number` | Commutative atomic numeric addition (`state[k] += delta`). |
| `max` | `integer` / `number` | Retains monotonic maximum value across branches. |
| `min` | `integer` / `number` | Retains monotonic minimum value across branches. |

---

## 5. Local Hub HTTP, SSE & CSRF Control Plane

The local hub binds strictly to loopback (`127.0.0.1`, preferring port `7742` then ephemeral) and colocates `hub.json`, `hub.lock`, and Unix socket `hub.sock` alongside `state.db`.

### CSRF & Origin Protection

Every `POST` endpoint enforces:
1. **Bearer Token:** `X-Organon-Token: <64-hex-char-256-bit-token>` compared in constant time against the hub's per-process random token (delivered to the browser via `?token=...`, persisted in `sessionStorage`, and scrubbed via `history.replaceState`).
2. **Loopback Origin Check:** If an `Origin` header is present, its scheme must be `http` and its host must be `127.0.0.1`, `localhost`, or `::1`; all cross-origin requests return `403 Forbidden`.

### Endpoints

| Method & Path | Auth | Purpose |
| --- | --- | --- |
| `GET /healthz` | None | Hub liveness, PID, port, DB path, binary version, and `active_sse_clients`. |
| `GET /` & `GET /runs/{run_id}` | None | Embedded live web visualizer SPA HTML. |
| `GET /assets/{file...}` | None | Embedded static JS/CSS assets (`app.js`, `styles.css`). |
| `GET /api/runs` | None | List all runs in the active SQLite database. |
| `GET /api/runs/{run_id}` | None | Full run snapshot (`GraphStatusResponse`). |
| `GET /api/runs/{run_id}/state` | None | Materialized `state`, `strict_state`, and `state_schema`. |
| `GET /api/runs/{run_id}/nodes/{node_id}` | None | Node metadata, attempts, artifacts, node events, and `failure_context`. |
| `GET /api/runs/{run_id}/stream` | None | Resumable `text/event-stream` emitting monotonic `id: <seq>`, `event: <event_type>`, and JSON `EventView` `data`. Supports `Last-Event-ID` header and `?after_seq=<n>` replay. |
| `GET /api/runs/{run_id}/events` | None | Paginated event log (`?after_seq=&limit=&node_id=&event_types=`). |
| `GET /api/runs/{run_id}/checkpoints` | None | List durable checkpoints for the run. |
| `GET /api/runs/{run_id}/checkpoints/{checkpoint_id}` | None | Full decoded snapshot stored inside a checkpoint. |
| `POST /api/runs/{run_id}/checkpoints` | CSRF | Create a manual named checkpoint (`{"label":"..."}`). |
| `POST /api/runs/{run_id}/gates/{gate_id}/resolve` | CSRF | Resolve an open HITL gate (`decision`, `resolved_by`, `comment`, `state_updates`, `extra_cycle_budget`). |
| `POST /api/runs/{run_id}/nodes/{node_id}/override` | CSRF | Manual operator override (`action`: `"retry"`, `"release_lease"`, or `"bump_budget"`). |
| `POST /api/runs/{run_id}/pause` | CSRF | Pause run scheduling (`actor`, `reason`). |
| `POST /api/runs/{run_id}/resume` | CSRF | Resume a paused run (`actor`, `reason`). |
| `POST /api/runs/{run_id}/rollback` | CSRF | Trigger `in_place` or `fork` rollback (`checkpoint_id` or `target_event_seq`, `mode`, `reason`). |
| `POST /internal/notify` | CSRF | Internal poke from direct-WAL CLI/MCP writers to wake SSE subscribers immediately. |
| `/mcp` (optional `--mcp-http`) | Loopback | Streamable HTTP MCP JSON-RPC 2.0 endpoint when started with `organon serve --mcp-http`. |
