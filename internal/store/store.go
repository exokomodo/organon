package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a requested entity does not exist in SQLite.
var ErrNotFound = errors.New("not found")

// Store wraps a pure-Go SQLite WAL database connection pool.
type Store struct {
	db     *sql.DB
	dbPath string
}

// Open ensures the parent directory exists (mode 0700), opens the SQLite database with
// WAL mode, foreign keys, and busy_timeout enabled, and runs schema migrations.
func Open(dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("database path must not be empty")
	}

	isMemory := dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:")
	if !isMemory {
		dir := filepath.Dir(dbPath)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create state directory %q: %w", dir, err)
		}
	}

	dsn := buildDSN(dbPath, isMemory)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", dbPath, err)
	}

	// Serialize in-process connections cleanly; multi-process concurrency is handled via WAL + BEGIN IMMEDIATE.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{db: db, dbPath: dbPath}
	if err := s.initPragmasAndMigrate(context.Background(), isMemory); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func buildDSN(dbPath string, isMemory bool) string {
	if isMemory {
		return dbPath
	}
	sep := "?"
	if strings.Contains(dbPath, "?") {
		sep = "&"
	}
	return dbPath + sep + "_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)"
}

func (s *Store) initPragmasAndMigrate(ctx context.Context, isMemory bool) error {
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping sqlite: %w", err)
	}

	pragmas := []string{
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
	}
	if !isMemory {
		pragmas = append([]string{"PRAGMA journal_mode = WAL;"}, pragmas...)
	}
	for _, p := range pragmas {
		if _, err := s.db.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("apply %s: %w", p, err)
		}
	}

	return s.migrate(ctx)
}

func (s *Store) migrate(ctx context.Context) error {
	return s.WithTx(ctx, func(tx *Tx) error {
		if _, err := tx.exec(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version    INTEGER PRIMARY KEY,
    applied_at TEXT NOT NULL
);`); err != nil {
			return fmt.Errorf("create schema_migrations: %w", err)
		}

		var current int
		err := tx.queryRow(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current)
		if err != nil {
			return fmt.Errorf("read schema_migrations: %w", err)
		}
		if current >= schemaVersion {
			return nil
		}

		nowStr := time.Now().UTC().Format(time.RFC3339Nano)
		if current < 1 {
			if _, err := tx.exec(ctx, migrationV1); err != nil {
				return fmt.Errorf("apply migration v1: %w", err)
			}
			if _, err := tx.exec(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
				1, nowStr); err != nil {
				return fmt.Errorf("record migration v1: %w", err)
			}
		}
		if current < 2 {
			if _, err := tx.exec(ctx, migrationV2); err != nil {
				return fmt.Errorf("apply migration v2: %w", err)
			}
			if _, err := tx.exec(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
				2, nowStr); err != nil {
				return fmt.Errorf("record migration v2: %w", err)
			}
		}
		return nil
	})
}

// Close closes the underlying SQLite database handle.
func (s *Store) Close() error {
	return s.db.Close()
}

// DBPath returns the configured SQLite database path.
func (s *Store) DBPath() string {
	return s.dbPath
}

// JournalMode returns the active SQLite journal_mode pragma value.
func (s *Store) JournalMode(ctx context.Context) (string, error) {
	var mode string
	if err := s.db.QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&mode); err != nil {
		return "", err
	}
	return mode, nil
}

// WithTx executes fn inside an atomic SQLite BEGIN IMMEDIATE transaction.
func (s *Store) WithTx(ctx context.Context, fn func(*Tx) error) error {
	const maxRetries = 8
	var lastErr error

	for attempt := range maxRetries {
		err := s.runImmediateTx(ctx, fn)
		if err == nil {
			return nil
		}
		if !isBusyError(err) {
			return err
		}
		lastErr = err
		backoff := time.Duration(attempt+1) * 25 * time.Millisecond
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
	}
	return lastErr
}

func (s *Store) runImmediateTx(ctx context.Context, fn func(*Tx) error) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire sqlite conn: %w", err)
	}
	defer func() {
		_ = conn.Close()
	}()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("begin immediate: %w", err)
	}

	tx := &Tx{conn: conn}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	if err := fn(tx); err != nil {
		return err
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	committed = true
	return nil
}

func isBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_busy") || strings.Contains(msg, "database is locked")
}

// Tx represents an active BEGIN IMMEDIATE SQLite transaction.
type Tx struct {
	conn *sql.Conn
}

func (t *Tx) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return t.conn.ExecContext(ctx, query, args...)
}

func (t *Tx) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.conn.QueryContext(ctx, query, args...)
}

func (t *Tx) queryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return t.conn.QueryRowContext(ctx, query, args...)
}

// --- Runs ---

// InsertRun inserts a new run record.
func (t *Tx) InsertRun(ctx context.Context, r *RunRow) error {
	strict := 0
	if r.StrictState {
		strict = 1
	}
	locked := 0
	if r.LockedTopology {
		locked = 1
	}
	_, err := t.exec(ctx, `
INSERT INTO runs (
    run_id, graph_id, title, schema_version, revision, status,
    metadata_json, state_schema_json, state_json, isolation_policy_json,
    default_cycle_budget, max_total_steps, total_steps, strict_state, locked_topology, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.RunID, r.GraphID, r.Title, r.SchemaVersion, r.Revision, r.Status,
		r.MetadataJSON, r.StateSchemaJSON, r.StateJSON, nullStr(r.IsolationPolicyJSON),
		r.DefaultCycleBudget, r.MaxTotalSteps, r.TotalSteps, strict, locked, r.CreatedAt, r.UpdatedAt,
	)
	return err
}

// GetRun retrieves a run by ID.
func (t *Tx) GetRun(ctx context.Context, runID string) (*RunRow, error) {
	var r RunRow
	var iso sql.NullString
	var strict int
	var locked int
	err := t.queryRow(ctx, `
SELECT run_id, graph_id, title, schema_version, revision, status,
       metadata_json, state_schema_json, state_json, isolation_policy_json,
       default_cycle_budget, max_total_steps, total_steps, strict_state, locked_topology, created_at, updated_at
FROM runs WHERE run_id = ?`, runID).Scan(
		&r.RunID, &r.GraphID, &r.Title, &r.SchemaVersion, &r.Revision, &r.Status,
		&r.MetadataJSON, &r.StateSchemaJSON, &r.StateJSON, &iso,
		&r.DefaultCycleBudget, &r.MaxTotalSteps, &r.TotalSteps, &strict, &locked, &r.CreatedAt, &r.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("run %q: %w", runID, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	r.IsolationPolicyJSON = fromNullStr(iso)
	r.StrictState = strict != 0
	r.LockedTopology = locked != 0
	return &r, nil
}

// UpdateRun updates mutable fields on a run record.
func (t *Tx) UpdateRun(ctx context.Context, r *RunRow) error {
	strict := 0
	if r.StrictState {
		strict = 1
	}
	locked := 0
	if r.LockedTopology {
		locked = 1
	}
	res, err := t.exec(ctx, `
UPDATE runs SET
    title = ?, revision = ?, status = ?, metadata_json = ?,
    state_schema_json = ?, state_json = ?, isolation_policy_json = ?,
    default_cycle_budget = ?, max_total_steps = ?, total_steps = ?, strict_state = ?, locked_topology = ?, updated_at = ?
WHERE run_id = ?`,
		r.Title, r.Revision, r.Status, r.MetadataJSON,
		r.StateSchemaJSON, r.StateJSON, nullStr(r.IsolationPolicyJSON),
		r.DefaultCycleBudget, r.MaxTotalSteps, r.TotalSteps, strict, locked, r.UpdatedAt, r.RunID,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("run %q: %w", r.RunID, ErrNotFound)
	}
	return nil
}

// ListRuns returns all runs ordered by creation time descending.
func (t *Tx) ListRuns(ctx context.Context) ([]RunRow, error) {
	rows, err := t.query(ctx, `
SELECT run_id, graph_id, title, schema_version, revision, status,
       metadata_json, state_schema_json, state_json, isolation_policy_json,
       default_cycle_budget, max_total_steps, total_steps, strict_state, locked_topology, created_at, updated_at
FROM runs ORDER BY created_at DESC, run_id DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []RunRow
	for rows.Next() {
		var r RunRow
		var iso sql.NullString
		var strict int
		var locked int
		if err := rows.Scan(
			&r.RunID, &r.GraphID, &r.Title, &r.SchemaVersion, &r.Revision, &r.Status,
			&r.MetadataJSON, &r.StateSchemaJSON, &r.StateJSON, &iso,
			&r.DefaultCycleBudget, &r.MaxTotalSteps, &r.TotalSteps, &strict, &locked, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		r.IsolationPolicyJSON = fromNullStr(iso)
		r.StrictState = strict != 0
		r.LockedTopology = locked != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- Nodes ---

// InsertNode inserts a node record.
func (t *Tx) InsertNode(ctx context.Context, n *NodeRow) error {
	_, err := t.exec(ctx, `
INSERT INTO nodes (
    run_id, id, parent_node_id, kind, title, description, status, revision, priority,
    capabilities_json, compartment, reads_state_json, writes_state_json,
    inputs_json, outputs_json, acceptance_criteria_json, validators_json,
    assigned_agent, assigned_session_id, lease_id, lease_expires_at, last_heartbeat_at,
    attempt, max_retries, progress_percent, progress_summary, last_error_json,
    created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.RunID, n.ID, nullStr(n.ParentNodeID), n.Kind, n.Title, n.Description, n.Status, n.Revision, n.Priority,
		n.CapabilitiesJSON, nullStr(n.Compartment), nullStr(n.ReadsStateJSON), nullStr(n.WritesStateJSON),
		n.InputsJSON, n.OutputsJSON, n.AcceptanceCriteriaJSON, n.ValidatorsJSON,
		nullStr(n.AssignedAgent), nullStr(n.AssignedSessionID), nullStr(n.LeaseID),
		nullStr(n.LeaseExpiresAt), nullStr(n.LastHeartbeatAt),
		n.Attempt, n.MaxRetries, n.ProgressPercent, n.ProgressSummary, nullStr(n.LastErrorJSON),
		n.CreatedAt, n.UpdatedAt,
	)
	return err
}

// GetNode retrieves a single node by (run_id, id).
func (t *Tx) GetNode(ctx context.Context, runID, nodeID string) (*NodeRow, error) {
	row := t.queryRow(ctx, `
SELECT run_id, id, parent_node_id, kind, title, description, status, revision, priority,
       capabilities_json, compartment, reads_state_json, writes_state_json,
       inputs_json, outputs_json, acceptance_criteria_json, validators_json,
       assigned_agent, assigned_session_id, lease_id, lease_expires_at, last_heartbeat_at,
       attempt, max_retries, progress_percent, progress_summary, last_error_json,
       created_at, updated_at
FROM nodes WHERE run_id = ? AND id = ?`, runID, nodeID)
	n, err := scanNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("node %q in run %q: %w", nodeID, runID, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// ListNodes returns all nodes for a run ordered deterministically by id.
func (t *Tx) ListNodes(ctx context.Context, runID string) ([]NodeRow, error) {
	rows, err := t.query(ctx, `
SELECT run_id, id, parent_node_id, kind, title, description, status, revision, priority,
       capabilities_json, compartment, reads_state_json, writes_state_json,
       inputs_json, outputs_json, acceptance_criteria_json, validators_json,
       assigned_agent, assigned_session_id, lease_id, lease_expires_at, last_heartbeat_at,
       attempt, max_retries, progress_percent, progress_summary, last_error_json,
       created_at, updated_at
FROM nodes WHERE run_id = ? ORDER BY id ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []NodeRow
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// UpdateNode updates a node record.
func (t *Tx) UpdateNode(ctx context.Context, n *NodeRow) error {
	res, err := t.exec(ctx, `
UPDATE nodes SET
    parent_node_id = ?, kind = ?, title = ?, description = ?, status = ?, revision = ?, priority = ?,
    capabilities_json = ?, compartment = ?, reads_state_json = ?, writes_state_json = ?,
    inputs_json = ?, outputs_json = ?, acceptance_criteria_json = ?, validators_json = ?,
    assigned_agent = ?, assigned_session_id = ?, lease_id = ?, lease_expires_at = ?, last_heartbeat_at = ?,
    attempt = ?, max_retries = ?, progress_percent = ?, progress_summary = ?, last_error_json = ?,
    updated_at = ?
WHERE run_id = ? AND id = ?`,
		nullStr(n.ParentNodeID), n.Kind, n.Title, n.Description, n.Status, n.Revision, n.Priority,
		n.CapabilitiesJSON, nullStr(n.Compartment), nullStr(n.ReadsStateJSON), nullStr(n.WritesStateJSON),
		n.InputsJSON, n.OutputsJSON, n.AcceptanceCriteriaJSON, n.ValidatorsJSON,
		nullStr(n.AssignedAgent), nullStr(n.AssignedSessionID), nullStr(n.LeaseID),
		nullStr(n.LeaseExpiresAt), nullStr(n.LastHeartbeatAt),
		n.Attempt, n.MaxRetries, n.ProgressPercent, n.ProgressSummary, nullStr(n.LastErrorJSON),
		n.UpdatedAt, n.RunID, n.ID,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("node %q in run %q: %w", n.ID, n.RunID, ErrNotFound)
	}
	return nil
}

// ClaimNodeCAS atomically transitions a ready node to in_progress with a new lease.
// Returns true if the CAS succeeded, false if the node was no longer ready.
func (t *Tx) ClaimNodeCAS(ctx context.Context, n *NodeRow) (bool, error) {
	res, err := t.exec(ctx, `
UPDATE nodes SET
    status = 'in_progress',
    revision = ?,
    assigned_agent = ?,
    assigned_session_id = ?,
    lease_id = ?,
    lease_expires_at = ?,
    last_heartbeat_at = ?,
    attempt = ?,
    progress_percent = 0,
    progress_summary = '',
    updated_at = ?
WHERE run_id = ? AND id = ? AND status = 'ready'`,
		n.Revision,
		nullStr(n.AssignedAgent),
		nullStr(n.AssignedSessionID),
		nullStr(n.LeaseID),
		nullStr(n.LeaseExpiresAt),
		nullStr(n.LastHeartbeatAt),
		n.Attempt,
		n.UpdatedAt,
		n.RunID,
		n.ID,
	)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

// DeleteNode removes a single node (and cascading edges).
func (t *Tx) DeleteNode(ctx context.Context, runID, nodeID string) error {
	_, err := t.exec(ctx, `DELETE FROM nodes WHERE run_id = ? AND id = ?`, runID, nodeID)
	return err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanNode(sc scanner) (NodeRow, error) {
	var n NodeRow
	var parentID, comp, reads, writes, agent, sess, lease, leaseExp, hb, lastErr sql.NullString
	err := sc.Scan(
		&n.RunID, &n.ID, &parentID, &n.Kind, &n.Title, &n.Description, &n.Status, &n.Revision, &n.Priority,
		&n.CapabilitiesJSON, &comp, &reads, &writes,
		&n.InputsJSON, &n.OutputsJSON, &n.AcceptanceCriteriaJSON, &n.ValidatorsJSON,
		&agent, &sess, &lease, &leaseExp, &hb,
		&n.Attempt, &n.MaxRetries, &n.ProgressPercent, &n.ProgressSummary, &lastErr,
		&n.CreatedAt, &n.UpdatedAt,
	)
	if err != nil {
		return NodeRow{}, err
	}
	n.ParentNodeID = fromNullStr(parentID)
	n.Compartment = fromNullStr(comp)
	n.ReadsStateJSON = fromNullStr(reads)
	n.WritesStateJSON = fromNullStr(writes)
	n.AssignedAgent = fromNullStr(agent)
	n.AssignedSessionID = fromNullStr(sess)
	n.LeaseID = fromNullStr(lease)
	n.LeaseExpiresAt = fromNullStr(leaseExp)
	n.LastHeartbeatAt = fromNullStr(hb)
	n.LastErrorJSON = fromNullStr(lastErr)
	return n, nil
}

// --- Edges ---

// InsertEdge inserts an edge record.
func (t *Tx) InsertEdge(ctx context.Context, e *EdgeRow) error {
	back := 0
	if e.IsBackEdge {
		back = 1
	}
	_, err := t.exec(ctx, `
INSERT INTO edges (
    run_id, id, from_node, to_node, kind, condition_expr,
    max_traversals, traversal_count, is_back_edge
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.RunID, e.ID, e.FromNode, e.ToNode, e.Kind, nullStr(e.ConditionExpr),
		e.MaxTraversals, e.TraversalCount, back,
	)
	return err
}

// ListEdges returns all edges for a run ordered deterministically by id.
func (t *Tx) ListEdges(ctx context.Context, runID string) ([]EdgeRow, error) {
	rows, err := t.query(ctx, `
SELECT run_id, id, from_node, to_node, kind, condition_expr,
       max_traversals, traversal_count, is_back_edge
FROM edges WHERE run_id = ? ORDER BY id ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []EdgeRow
	for rows.Next() {
		var e EdgeRow
		var cond sql.NullString
		var back int
		if err := rows.Scan(
			&e.RunID, &e.ID, &e.FromNode, &e.ToNode, &e.Kind, &cond,
			&e.MaxTraversals, &e.TraversalCount, &back,
		); err != nil {
			return nil, err
		}
		e.ConditionExpr = fromNullStr(cond)
		e.IsBackEdge = back != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// UpdateEdge updates an edge's mutable fields.
func (t *Tx) UpdateEdge(ctx context.Context, e *EdgeRow) error {
	back := 0
	if e.IsBackEdge {
		back = 1
	}
	res, err := t.exec(ctx, `
UPDATE edges SET
    from_node = ?, to_node = ?, kind = ?, condition_expr = ?,
    max_traversals = ?, traversal_count = ?, is_back_edge = ?
WHERE run_id = ? AND id = ?`,
		e.FromNode, e.ToNode, e.Kind, nullStr(e.ConditionExpr),
		e.MaxTraversals, e.TraversalCount, back, e.RunID, e.ID,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("edge %q in run %q: %w", e.ID, e.RunID, ErrNotFound)
	}
	return nil
}

// DeleteEdge deletes an edge by (run_id, id).
func (t *Tx) DeleteEdge(ctx context.Context, runID, edgeID string) error {
	res, err := t.exec(ctx, `DELETE FROM edges WHERE run_id = ? AND id = ?`, runID, edgeID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("edge %q in run %q: %w", edgeID, runID, ErrNotFound)
	}
	return nil
}

// DeleteEdgesForRun deletes all edges belonging to a run.
func (t *Tx) DeleteEdgesForRun(ctx context.Context, runID string) error {
	_, err := t.exec(ctx, `DELETE FROM edges WHERE run_id = ?`, runID)
	return err
}

// --- Node Attempts ---

// InsertNodeAttempt inserts an immutable attempt record when a node is claimed.
func (t *Tx) InsertNodeAttempt(ctx context.Context, a *NodeAttemptRow) error {
	_, err := t.exec(ctx, `
INSERT INTO node_attempts (
    run_id, node_id, attempt, agent_id, lease_id, status,
    started_at, finished_at, summary, diagnostics_json, state_delta_json
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.RunID, a.NodeID, a.Attempt, nullStr(a.AgentID), nullStr(a.LeaseID), a.Status,
		a.StartedAt, nullStr(a.FinishedAt), nullStr(a.Summary),
		nullStr(a.DiagnosticsJSON), nullStr(a.StateDeltaJSON),
	)
	return err
}

// UpdateNodeAttempt finalizes an attempt record on completion, failure, or expiration.
func (t *Tx) UpdateNodeAttempt(ctx context.Context, a *NodeAttemptRow) error {
	_, err := t.exec(ctx, `
UPDATE node_attempts SET
    status = ?, finished_at = ?, summary = ?, diagnostics_json = ?, state_delta_json = ?
WHERE run_id = ? AND node_id = ? AND attempt = ?`,
		a.Status, nullStr(a.FinishedAt), nullStr(a.Summary),
		nullStr(a.DiagnosticsJSON), nullStr(a.StateDeltaJSON),
		a.RunID, a.NodeID, a.Attempt,
	)
	return err
}

// ListNodeAttempts returns all attempts for a node ordered by attempt ascending.
func (t *Tx) ListNodeAttempts(ctx context.Context, runID, nodeID string) ([]NodeAttemptRow, error) {
	rows, err := t.query(ctx, `
SELECT run_id, node_id, attempt, agent_id, lease_id, status,
       started_at, finished_at, summary, diagnostics_json, state_delta_json
FROM node_attempts WHERE run_id = ? AND node_id = ? ORDER BY attempt ASC`, runID, nodeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []NodeAttemptRow
	for rows.Next() {
		var a NodeAttemptRow
		var agent, lease, fin, summary, diag, delta sql.NullString
		if err := rows.Scan(
			&a.RunID, &a.NodeID, &a.Attempt, &agent, &lease, &a.Status,
			&a.StartedAt, &fin, &summary, &diag, &delta,
		); err != nil {
			return nil, err
		}
		a.AgentID = fromNullStr(agent)
		a.LeaseID = fromNullStr(lease)
		a.FinishedAt = fromNullStr(fin)
		a.Summary = fromNullStr(summary)
		a.DiagnosticsJSON = fromNullStr(diag)
		a.StateDeltaJSON = fromNullStr(delta)
		out = append(out, a)
	}
	return out, rows.Err()
}

// --- Artifacts ---

// InsertArtifact inserts an artifact record.
func (t *Tx) InsertArtifact(ctx context.Context, a *ArtifactRow) error {
	_, err := t.exec(ctx, `
INSERT INTO artifacts (
    artifact_id, run_id, node_id, attempt, kind, uri_or_path,
    sha256, mime_type, metadata_json, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ArtifactID, a.RunID, a.NodeID, a.Attempt, a.Kind, a.URIOrPath,
		nullStr(a.SHA256), nullStr(a.MIMEType), a.MetadataJSON, a.CreatedAt,
	)
	return err
}

// ListArtifactsForNodes retrieves artifacts created by any of nodeIDs in runID.
func (t *Tx) ListArtifactsForNodes(ctx context.Context, runID string, nodeIDs []string) ([]ArtifactRow, error) {
	if len(nodeIDs) == 0 {
		return nil, nil
	}
	placeholders := strings.Repeat("?,", len(nodeIDs))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(nodeIDs)+1)
	args = append(args, runID)
	for _, id := range nodeIDs {
		args = append(args, id)
	}

	rows, err := t.query(ctx, fmt.Sprintf(`
SELECT artifact_id, run_id, node_id, attempt, kind, uri_or_path,
       sha256, mime_type, metadata_json, created_at
FROM artifacts WHERE run_id = ? AND node_id IN (%s)
ORDER BY created_at ASC, artifact_id ASC`, placeholders), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []ArtifactRow
	for rows.Next() {
		var a ArtifactRow
		var sha, mime sql.NullString
		if err := rows.Scan(
			&a.ArtifactID, &a.RunID, &a.NodeID, &a.Attempt, &a.Kind, &a.URIOrPath,
			&sha, &mime, &a.MetadataJSON, &a.CreatedAt,
		); err != nil {
			return nil, err
		}
		a.SHA256 = fromNullStr(sha)
		a.MIMEType = fromNullStr(mime)
		out = append(out, a)
	}
	return out, rows.Err()
}

// --- Gates ---

// InsertGate inserts a gate record.
func (t *Tx) InsertGate(ctx context.Context, g *GateRow) error {
	_, err := t.exec(ctx, `
INSERT INTO gates (
    gate_id, run_id, node_id, status, prompt, context_json,
    resolution_json, resolved_by, created_at, resolved_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.GateID, g.RunID, g.NodeID, g.Status, g.Prompt, g.ContextJSON,
		nullStr(g.ResolutionJSON), nullStr(g.ResolvedBy), g.CreatedAt, nullStr(g.ResolvedAt),
	)
	return err
}

// GetGate retrieves a gate by ID.
func (t *Tx) GetGate(ctx context.Context, runID, gateID string) (*GateRow, error) {
	var g GateRow
	var res, resBy, resAt sql.NullString
	err := t.queryRow(ctx, `
SELECT gate_id, run_id, node_id, status, prompt, context_json,
       resolution_json, resolved_by, created_at, resolved_at
FROM gates WHERE run_id = ? AND gate_id = ?`, runID, gateID).Scan(
		&g.GateID, &g.RunID, &g.NodeID, &g.Status, &g.Prompt, &g.ContextJSON,
		&res, &resBy, &g.CreatedAt, &resAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("gate %q in run %q: %w", gateID, runID, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	g.ResolutionJSON = fromNullStr(res)
	g.ResolvedBy = fromNullStr(resBy)
	g.ResolvedAt = fromNullStr(resAt)
	return &g, nil
}

// UpdateGate updates a gate record.
func (t *Tx) UpdateGate(ctx context.Context, g *GateRow) error {
	res, err := t.exec(ctx, `
UPDATE gates SET
    status = ?, prompt = ?, context_json = ?, resolution_json = ?,
    resolved_by = ?, resolved_at = ?
WHERE run_id = ? AND gate_id = ?`,
		g.Status, g.Prompt, g.ContextJSON, nullStr(g.ResolutionJSON),
		nullStr(g.ResolvedBy), nullStr(g.ResolvedAt), g.RunID, g.GateID,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("gate %q in run %q: %w", g.GateID, g.RunID, ErrNotFound)
	}
	return nil
}

// ListGates returns all gates for a run ordered by creation time ascending.
func (t *Tx) ListGates(ctx context.Context, runID string) ([]GateRow, error) {
	return t.listGatesQuery(ctx, `
SELECT gate_id, run_id, node_id, status, prompt, context_json,
       resolution_json, resolved_by, created_at, resolved_at
FROM gates WHERE run_id = ? ORDER BY created_at ASC, gate_id ASC`, runID)
}

// ListOpenGates returns all currently open gates for a run.
func (t *Tx) ListOpenGates(ctx context.Context, runID string) ([]GateRow, error) {
	return t.listGatesQuery(ctx, `
SELECT gate_id, run_id, node_id, status, prompt, context_json,
       resolution_json, resolved_by, created_at, resolved_at
FROM gates WHERE run_id = ? AND status = 'open' ORDER BY created_at ASC, gate_id ASC`, runID)
}

func (t *Tx) listGatesQuery(ctx context.Context, query string, args ...any) ([]GateRow, error) {
	rows, err := t.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []GateRow
	for rows.Next() {
		var g GateRow
		var res, resBy, resAt sql.NullString
		if err := rows.Scan(
			&g.GateID, &g.RunID, &g.NodeID, &g.Status, &g.Prompt, &g.ContextJSON,
			&res, &resBy, &g.CreatedAt, &resAt,
		); err != nil {
			return nil, err
		}
		g.ResolutionJSON = fromNullStr(res)
		g.ResolvedBy = fromNullStr(resBy)
		g.ResolvedAt = fromNullStr(resAt)
		out = append(out, g)
	}
	return out, rows.Err()
}

// DeleteGatesForRun deletes all gates for a run (used during rollback restoration).
func (t *Tx) DeleteGatesForRun(ctx context.Context, runID string) error {
	_, err := t.exec(ctx, `DELETE FROM gates WHERE run_id = ?`, runID)
	return err
}

// --- Events ---

// AppendEvent appends an immutable event and returns the assigned monotonic sequence number.
func (t *Tx) AppendEvent(ctx context.Context, e *EventRow) (int64, error) {
	res, err := t.exec(ctx, `
INSERT INTO events (
    run_id, ts, actor_type, actor_id, event_type,
    node_id, edge_id, graph_revision, payload_json, state_delta_json
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.RunID, e.TS, e.ActorType, e.ActorID, e.EventType,
		nullStr(e.NodeID), nullStr(e.EdgeID), e.GraphRevision, e.PayloadJSON, nullStr(e.StateDeltaJSON),
	)
	if err != nil {
		return 0, err
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	e.Seq = seq
	return seq, nil
}

// LatestEventSeq returns the highest event seq for runID, or 0 if no events exist.
func (t *Tx) LatestEventSeq(ctx context.Context, runID string) (int64, error) {
	var seq int64
	err := t.queryRow(ctx, `SELECT COALESCE(MAX(seq), 0) FROM events WHERE run_id = ?`, runID).Scan(&seq)
	return seq, err
}

// ListEvents returns filtered, paginated events for a run.
func (t *Tx) ListEvents(ctx context.Context, f EventFilter) ([]EventRow, bool, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}

	var conds []string
	var args []any
	conds = append(conds, "run_id = ?", "seq > ?")
	args = append(args, f.RunID, f.AfterSeq)

	if f.NodeID != "" {
		conds = append(conds, "node_id = ?")
		args = append(args, f.NodeID)
	}
	if len(f.EventTypes) > 0 {
		ph := strings.Repeat("?,", len(f.EventTypes))
		ph = ph[:len(ph)-1]
		conds = append(conds, fmt.Sprintf("event_type IN (%s)", ph))
		for _, et := range f.EventTypes {
			args = append(args, et)
		}
	}

	args = append(args, limit+1)
	query := fmt.Sprintf(`
SELECT seq, run_id, ts, actor_type, actor_id, event_type,
       node_id, edge_id, graph_revision, payload_json, state_delta_json
FROM events WHERE %s ORDER BY seq ASC LIMIT ?`, strings.Join(conds, " AND "))

	rows, err := t.query(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]EventRow, 0, limit)
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}

	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

// ListEventsRange returns all events for runID with afterSeq < seq <= upToSeq in ascending order.
func (t *Tx) ListEventsRange(ctx context.Context, runID string, afterSeq, upToSeq int64) ([]EventRow, error) {
	rows, err := t.query(ctx, `
SELECT seq, run_id, ts, actor_type, actor_id, event_type,
       node_id, edge_id, graph_revision, payload_json, state_delta_json
FROM events WHERE run_id = ? AND seq > ? AND seq <= ? ORDER BY seq ASC`, runID, afterSeq, upToSeq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []EventRow
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// ListStateDeltaEvents returns all events with non-null state_delta_json for a run in ascending seq order.
func (t *Tx) ListStateDeltaEvents(ctx context.Context, runID string) ([]EventRow, error) {
	rows, err := t.query(ctx, `
SELECT seq, run_id, ts, actor_type, actor_id, event_type,
       node_id, edge_id, graph_revision, payload_json, state_delta_json
FROM events WHERE run_id = ? AND state_delta_json IS NOT NULL ORDER BY seq ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []EventRow
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func scanEvent(sc scanner) (EventRow, error) {
	var e EventRow
	var nodeID, edgeID, delta sql.NullString
	err := sc.Scan(
		&e.Seq, &e.RunID, &e.TS, &e.ActorType, &e.ActorID, &e.EventType,
		&nodeID, &edgeID, &e.GraphRevision, &e.PayloadJSON, &delta,
	)
	if err != nil {
		return EventRow{}, err
	}
	e.NodeID = fromNullStr(nodeID)
	e.EdgeID = fromNullStr(edgeID)
	e.StateDeltaJSON = fromNullStr(delta)
	return e, nil
}

// --- Checkpoints ---

// SaveCheckpoint captures a full JSON snapshot of runID at its current event_seq.
func (t *Tx) SaveCheckpoint(ctx context.Context, checkpointID, runID, label, reason, createdAt string) (*CheckpointRow, error) {
	run, err := t.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	nodes, err := t.ListNodes(ctx, runID)
	if err != nil {
		return nil, err
	}
	edges, err := t.ListEdges(ctx, runID)
	if err != nil {
		return nil, err
	}
	gates, err := t.ListGates(ctx, runID)
	if err != nil {
		return nil, err
	}
	sessions, err := t.ListAllSessionCompartments(ctx, runID)
	if err != nil {
		return nil, err
	}
	seq, err := t.LatestEventSeq(ctx, runID)
	if err != nil {
		return nil, err
	}

	snap := CheckpointSnapshot{
		EventSeq:            seq,
		Run:                 *run,
		Nodes:               nodes,
		Edges:               edges,
		Gates:               gates,
		SessionCompartments: sessions,
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("marshal checkpoint snapshot: %w", err)
	}

	row := &CheckpointRow{
		CheckpointID: checkpointID,
		RunID:        runID,
		EventSeq:     seq,
		Label:        label,
		Reason:       reason,
		SnapshotJSON: string(raw),
		CreatedAt:    createdAt,
	}
	if err := t.InsertCheckpoint(ctx, row); err != nil {
		return nil, err
	}
	return row, nil
}

// InsertCheckpoint inserts a checkpoint record.
func (t *Tx) InsertCheckpoint(ctx context.Context, c *CheckpointRow) error {
	_, err := t.exec(ctx, `
INSERT INTO checkpoints (
    checkpoint_id, run_id, event_seq, label, reason, snapshot_json, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.CheckpointID, c.RunID, c.EventSeq, c.Label, c.Reason, c.SnapshotJSON, c.CreatedAt,
	)
	return err
}

// GetCheckpoint retrieves a checkpoint by ID and run ID.
func (t *Tx) GetCheckpoint(ctx context.Context, runID, checkpointID string) (*CheckpointRow, error) {
	var c CheckpointRow
	err := t.queryRow(ctx, `
SELECT checkpoint_id, run_id, event_seq, label, reason, snapshot_json, created_at
FROM checkpoints WHERE run_id = ? AND checkpoint_id = ?`, runID, checkpointID).Scan(
		&c.CheckpointID, &c.RunID, &c.EventSeq, &c.Label, &c.Reason, &c.SnapshotJSON, &c.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("checkpoint %q in run %q: %w", checkpointID, runID, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// GetLatestCheckpointAtOrBefore finds the most recent checkpoint with event_seq <= targetSeq.
func (t *Tx) GetLatestCheckpointAtOrBefore(ctx context.Context, runID string, targetSeq int64) (*CheckpointRow, error) {
	var c CheckpointRow
	err := t.queryRow(ctx, `
SELECT checkpoint_id, run_id, event_seq, label, reason, snapshot_json, created_at
FROM checkpoints WHERE run_id = ? AND event_seq <= ?
ORDER BY event_seq DESC, created_at DESC LIMIT 1`, runID, targetSeq).Scan(
		&c.CheckpointID, &c.RunID, &c.EventSeq, &c.Label, &c.Reason, &c.SnapshotJSON, &c.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("checkpoint at or before seq %d in run %q: %w", targetSeq, runID, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ListCheckpoints returns all checkpoints for a run ordered by event_seq ascending.
func (t *Tx) ListCheckpoints(ctx context.Context, runID string) ([]CheckpointRow, error) {
	rows, err := t.query(ctx, `
SELECT checkpoint_id, run_id, event_seq, label, reason, snapshot_json, created_at
FROM checkpoints WHERE run_id = ?
ORDER BY event_seq ASC, created_at ASC, checkpoint_id ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []CheckpointRow
	for rows.Next() {
		var c CheckpointRow
		if err := rows.Scan(
			&c.CheckpointID, &c.RunID, &c.EventSeq, &c.Label, &c.Reason, &c.SnapshotJSON, &c.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// HasInProgressNodes reports whether any run currently has an in_progress node.
func (t *Tx) HasInProgressNodes(ctx context.Context) (bool, error) {
	var count int
	if err := t.queryRow(ctx, `SELECT COUNT(1) FROM nodes WHERE status = 'in_progress'`).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// DecodeSnapshot parses a checkpoint's snapshot_json payload.
func DecodeSnapshot(c *CheckpointRow) (*CheckpointSnapshot, error) {
	var snap CheckpointSnapshot
	if err := json.Unmarshal([]byte(c.SnapshotJSON), &snap); err != nil {
		return nil, fmt.Errorf("decode checkpoint snapshot %q: %w", c.CheckpointID, err)
	}
	return &snap, nil
}

// --- Idempotency Keys ---

// GetIdempotencyKey looks up a cached tool response for (run_id, key).
func (t *Tx) GetIdempotencyKey(ctx context.Context, runID, key string) (*IdempotencyRow, error) {
	var r IdempotencyRow
	err := t.queryRow(ctx, `
SELECT run_id, key, tool_name, response_json, created_at
FROM idempotency_keys WHERE run_id = ? AND key = ?`, runID, key).Scan(
		&r.RunID, &r.Key, &r.ToolName, &r.ResponseJSON, &r.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// InsertIdempotencyKey stores a cached tool response for (run_id, key).
func (t *Tx) InsertIdempotencyKey(ctx context.Context, r *IdempotencyRow) error {
	_, err := t.exec(ctx, `
INSERT OR REPLACE INTO idempotency_keys (run_id, key, tool_name, response_json, created_at)
VALUES (?, ?, ?, ?, ?)`,
		r.RunID, r.Key, r.ToolName, r.ResponseJSON, r.CreatedAt,
	)
	return err
}

// --- Session Compartments ---

// RecordSessionCompartment records that sessionID has accessed compartment in runID.
func (t *Tx) RecordSessionCompartment(ctx context.Context, row *SessionCompartmentRow) error {
	_, err := t.exec(ctx, `
INSERT OR IGNORE INTO session_compartments (run_id, session_id, compartment, first_seen_at)
VALUES (?, ?, ?, ?)`,
		row.RunID, row.SessionID, row.Compartment, row.FirstSeenAt,
	)
	return err
}

// ListSessionCompartments returns all compartments previously accessed by sessionID in runID.
func (t *Tx) ListSessionCompartments(ctx context.Context, runID, sessionID string) ([]string, error) {
	rows, err := t.query(ctx, `
SELECT compartment FROM session_compartments
WHERE run_id = ? AND session_id = ? ORDER BY compartment ASC`, runID, sessionID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []string
	for rows.Next() {
		var comp string
		if err := rows.Scan(&comp); err != nil {
			return nil, err
		}
		out = append(out, comp)
	}
	return out, rows.Err()
}

// ListAllSessionCompartments returns all session-compartment records for a run.
func (t *Tx) ListAllSessionCompartments(ctx context.Context, runID string) ([]SessionCompartmentRow, error) {
	rows, err := t.query(ctx, `
SELECT run_id, session_id, compartment, first_seen_at
FROM session_compartments WHERE run_id = ? ORDER BY session_id ASC, compartment ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []SessionCompartmentRow
	for rows.Next() {
		var sc SessionCompartmentRow
		if err := rows.Scan(&sc.RunID, &sc.SessionID, &sc.Compartment, &sc.FirstSeenAt); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// DeleteSessionCompartmentsForRun removes all session compartment records for a run.
func (t *Tx) DeleteSessionCompartmentsForRun(ctx context.Context, runID string) error {
	_, err := t.exec(ctx, `DELETE FROM session_compartments WHERE run_id = ?`, runID)
	return err
}

func nullStr(s *string) sql.NullString {
	if s == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}

func fromNullStr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}
