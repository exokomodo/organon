// Package store provides SQLite WAL persistence, migrations, atomic transactions, and snapshots for Organon.
package store

const schemaVersion = 2

const migrationV1 = `
CREATE TABLE IF NOT EXISTS runs (
    run_id                TEXT PRIMARY KEY,
    graph_id              TEXT NOT NULL,
    title                 TEXT NOT NULL,
    schema_version        INTEGER NOT NULL DEFAULT 1,
    revision              INTEGER NOT NULL DEFAULT 1,
    status                TEXT NOT NULL CHECK (status IN (
                              'created','running','waiting_gate','paused','completed','failed','aborted'
                          )),
    metadata_json         TEXT NOT NULL DEFAULT '{}',
    state_schema_json     TEXT NOT NULL DEFAULT '{}',
    state_json            TEXT NOT NULL DEFAULT '{}',
    isolation_policy_json TEXT,
    default_cycle_budget  INTEGER NOT NULL DEFAULT 3,
    max_total_steps       INTEGER NOT NULL DEFAULT 500,
    total_steps           INTEGER NOT NULL DEFAULT 0,
    strict_state          INTEGER NOT NULL DEFAULT 1,
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS nodes (
    run_id                   TEXT NOT NULL REFERENCES runs(run_id) ON DELETE CASCADE,
    id                       TEXT NOT NULL,
    parent_node_id           TEXT,
    kind                     TEXT NOT NULL CHECK (kind IN (
                                 'task','verification','gate','fanout','join','subgraph'
                             )),
    title                    TEXT NOT NULL,
    description              TEXT NOT NULL DEFAULT '',
    status                   TEXT NOT NULL CHECK (status IN (
                                 'pending','ready','in_progress','blocked','passed','failed','skipped'
                             )),
    revision                 INTEGER NOT NULL DEFAULT 1,
    priority                 INTEGER NOT NULL DEFAULT 0,
    capabilities_json        TEXT NOT NULL DEFAULT '[]',
    compartment              TEXT,
    reads_state_json         TEXT,
    writes_state_json        TEXT,
    inputs_json              TEXT NOT NULL DEFAULT '{}',
    outputs_json             TEXT NOT NULL DEFAULT '{}',
    acceptance_criteria_json TEXT NOT NULL DEFAULT '[]',
    validators_json          TEXT NOT NULL DEFAULT '[]',
    assigned_agent           TEXT,
    assigned_session_id      TEXT,
    lease_id                 TEXT,
    lease_expires_at         TEXT,
    last_heartbeat_at        TEXT,
    attempt                  INTEGER NOT NULL DEFAULT 0,
    max_retries              INTEGER NOT NULL DEFAULT 3,
    progress_percent         INTEGER NOT NULL DEFAULT 0 CHECK (progress_percent BETWEEN 0 AND 100),
    progress_summary         TEXT NOT NULL DEFAULT '',
    last_error_json          TEXT,
    created_at               TEXT NOT NULL,
    updated_at               TEXT NOT NULL,
    PRIMARY KEY (run_id, id)
);

CREATE TABLE IF NOT EXISTS edges (
    run_id          TEXT NOT NULL REFERENCES runs(run_id) ON DELETE CASCADE,
    id              TEXT NOT NULL,
    from_node       TEXT NOT NULL,
    to_node         TEXT NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN (
                        'depends_on','on_pass','on_fail','conditional'
                    )),
    condition_expr  TEXT,
    max_traversals  INTEGER NOT NULL DEFAULT 1 CHECK (max_traversals >= 1),
    traversal_count INTEGER NOT NULL DEFAULT 0,
    is_back_edge    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (run_id, id),
    FOREIGN KEY (run_id, from_node) REFERENCES nodes(run_id, id) ON DELETE CASCADE,
    FOREIGN KEY (run_id, to_node)   REFERENCES nodes(run_id, id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS node_attempts (
    run_id            TEXT NOT NULL,
    node_id           TEXT NOT NULL,
    attempt           INTEGER NOT NULL,
    agent_id          TEXT,
    lease_id          TEXT,
    status            TEXT NOT NULL,
    started_at        TEXT NOT NULL,
    finished_at       TEXT,
    summary           TEXT,
    diagnostics_json  TEXT,
    state_delta_json  TEXT,
    PRIMARY KEY (run_id, node_id, attempt),
    FOREIGN KEY (run_id, node_id) REFERENCES nodes(run_id, id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS artifacts (
    artifact_id   TEXT PRIMARY KEY,
    run_id        TEXT NOT NULL REFERENCES runs(run_id) ON DELETE CASCADE,
    node_id       TEXT NOT NULL,
    attempt       INTEGER NOT NULL,
    kind          TEXT NOT NULL,
    uri_or_path   TEXT NOT NULL,
    sha256        TEXT,
    mime_type     TEXT,
    metadata_json TEXT NOT NULL DEFAULT '{}',
    created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS gates (
    gate_id          TEXT PRIMARY KEY,
    run_id           TEXT NOT NULL REFERENCES runs(run_id) ON DELETE CASCADE,
    node_id          TEXT NOT NULL,
    status           TEXT NOT NULL CHECK (status IN ('open','approved','rejected','revision_requested','cancelled')),
    prompt           TEXT NOT NULL,
    context_json     TEXT NOT NULL DEFAULT '{}',
    resolution_json  TEXT,
    resolved_by      TEXT,
    created_at       TEXT NOT NULL,
    resolved_at      TEXT
);

CREATE TABLE IF NOT EXISTS events (
    seq              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id           TEXT NOT NULL REFERENCES runs(run_id) ON DELETE CASCADE,
    ts               TEXT NOT NULL,
    actor_type       TEXT NOT NULL CHECK (actor_type IN ('agent','human','system')),
    actor_id         TEXT NOT NULL,
    event_type       TEXT NOT NULL,
    node_id          TEXT,
    edge_id          TEXT,
    graph_revision   INTEGER NOT NULL,
    payload_json     TEXT NOT NULL DEFAULT '{}',
    state_delta_json TEXT
);

CREATE TABLE IF NOT EXISTS checkpoints (
    checkpoint_id   TEXT PRIMARY KEY,
    run_id          TEXT NOT NULL REFERENCES runs(run_id) ON DELETE CASCADE,
    event_seq       INTEGER NOT NULL,
    label           TEXT NOT NULL,
    reason          TEXT NOT NULL CHECK (reason IN ('manual','pre_expand','pre_gate','cycle_boundary','auto')),
    snapshot_json   TEXT NOT NULL,
    created_at      TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS idempotency_keys (
    run_id        TEXT NOT NULL,
    key           TEXT NOT NULL,
    tool_name     TEXT NOT NULL,
    response_json TEXT NOT NULL,
    created_at    TEXT NOT NULL,
    PRIMARY KEY (run_id, key)
);

CREATE TABLE IF NOT EXISTS session_compartments (
    run_id        TEXT NOT NULL REFERENCES runs(run_id) ON DELETE CASCADE,
    session_id    TEXT NOT NULL,
    compartment   TEXT NOT NULL,
    first_seen_at TEXT NOT NULL,
    PRIMARY KEY (run_id, session_id, compartment)
);

CREATE INDEX IF NOT EXISTS idx_nodes_run_status ON nodes(run_id, status);
CREATE INDEX IF NOT EXISTS idx_edges_run_from   ON edges(run_id, from_node);
CREATE INDEX IF NOT EXISTS idx_edges_run_to     ON edges(run_id, to_node);
CREATE INDEX IF NOT EXISTS idx_events_run_seq   ON events(run_id, seq);
CREATE INDEX IF NOT EXISTS idx_artifacts_node   ON artifacts(run_id, node_id);
`

const migrationV2 = `
ALTER TABLE runs ADD COLUMN locked_topology INTEGER NOT NULL DEFAULT 0;
`
