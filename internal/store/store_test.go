package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestOpenCreatesDirWALAndSnapshots(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "nested", "organon_state")
	dbPath := filepath.Join(stateDir, "state.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open(%q): %v", dbPath, err)
	}
	defer func() { _ = st.Close() }()

	info, err := os.Stat(stateDir)
	if err != nil {
		t.Fatalf("stat stateDir: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("stateDir mode = %o, want 0700", info.Mode().Perm())
	}

	ctx := context.Background()
	mode, err := st.JournalMode(ctx)
	if err != nil {
		t.Fatalf("JournalMode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	err = st.WithTx(ctx, func(tx *Tx) error {
		if err := tx.InsertRun(ctx, &RunRow{
			RunID:              "run_1",
			GraphID:            "g1",
			Title:              "Test Run",
			SchemaVersion:      1,
			Revision:           1,
			Status:             "running",
			MetadataJSON:       "{}",
			StateSchemaJSON:    "{}",
			StateJSON:          `{"x":1}`,
			DefaultCycleBudget: 3,
			MaxTotalSteps:      500,
			StrictState:        true,
			CreatedAt:          now,
			UpdatedAt:          now,
		}); err != nil {
			return err
		}

		seq1, err := tx.AppendEvent(ctx, &EventRow{
			RunID:         "run_1",
			TS:            now,
			ActorType:     "system",
			ActorID:       "organon",
			EventType:     "run.created",
			GraphRevision: 1,
			PayloadJSON:   "{}",
		})
		if err != nil {
			return err
		}
		seq2, err := tx.AppendEvent(ctx, &EventRow{
			RunID:         "run_1",
			TS:            now,
			ActorType:     "system",
			ActorID:       "organon",
			EventType:     "step.two",
			GraphRevision: 1,
			PayloadJSON:   "{}",
		})
		if err != nil {
			return err
		}
		if seq2 <= seq1 {
			t.Fatalf("expected monotonic event seq, got seq1=%d seq2=%d", seq1, seq2)
		}

		chk, err := tx.SaveCheckpoint(ctx, "chk_1", "run_1", "snap1", "manual", now)
		if err != nil {
			return err
		}
		if chk.EventSeq != seq2 {
			t.Fatalf("checkpoint seq = %d, want %d", chk.EventSeq, seq2)
		}
		snap, err := DecodeSnapshot(chk)
		if err != nil {
			return err
		}
		if snap.Run.StateJSON != `{"x":1}` {
			t.Fatalf("snapshot state = %q, want {\"x\":1}", snap.Run.StateJSON)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithTx: %v", err)
	}

	// Verify transaction rollback on error leaves DB unchanged.
	sentinel := errors.New("abort tx")
	err = st.WithTx(ctx, func(tx *Tx) error {
		if _, err := tx.AppendEvent(ctx, &EventRow{
			RunID:         "run_1",
			TS:            now,
			ActorType:     "system",
			ActorID:       "organon",
			EventType:     "should.rollback",
			GraphRevision: 1,
			PayloadJSON:   "{}",
		}); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}

	// Reopen DB to verify migration idempotency and durability.
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = st2.Close() }()

	if err := st2.WithTx(ctx, func(tx *Tx) error {
		events, hasMore, err := tx.ListEvents(ctx, EventFilter{RunID: "run_1", Limit: 10})
		if err != nil {
			return err
		}
		if hasMore || len(events) != 2 {
			t.Fatalf("expected 2 persisted events after rollback, got %d (hasMore=%v)", len(events), hasMore)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify reopened DB: %v", err)
	}
}

func TestLockedTopologyPersistenceAndV1ToV2Migration(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339Nano)

	// Part 1: New DB persists LockedTopology=true across RunRow CRUD, ListRuns, and CheckpointSnapshot.
	freshPath := filepath.Join(t.TempDir(), "fresh.db")
	st, err := Open(freshPath)
	if err != nil {
		t.Fatalf("Open(fresh): %v", err)
	}
	err = st.WithTx(ctx, func(tx *Tx) error {
		if err := tx.InsertRun(ctx, &RunRow{
			RunID:              "run_locked",
			GraphID:            "g_locked",
			Title:              "Locked Run",
			SchemaVersion:      1,
			Revision:           1,
			Status:             "running",
			MetadataJSON:       "{}",
			StateSchemaJSON:    "{}",
			StateJSON:          "{}",
			DefaultCycleBudget: 3,
			MaxTotalSteps:      100,
			StrictState:        true,
			LockedTopology:     true,
			CreatedAt:          now,
			UpdatedAt:          now,
		}); err != nil {
			return err
		}
		got, err := tx.GetRun(ctx, "run_locked")
		if err != nil {
			return err
		}
		if !got.LockedTopology {
			t.Fatalf("GetRun.LockedTopology = false, want true")
		}
		runs, err := tx.ListRuns(ctx)
		if err != nil {
			return err
		}
		if len(runs) != 1 || !runs[0].LockedTopology {
			t.Fatalf("ListRuns LockedTopology mismatch: %+v", runs)
		}
		chk, err := tx.SaveCheckpoint(ctx, "chk_locked", "run_locked", "init", "auto", now)
		if err != nil {
			return err
		}
		snap, err := DecodeSnapshot(chk)
		if err != nil {
			return err
		}
		if !snap.Run.LockedTopology {
			t.Fatalf("DecodeSnapshot.Run.LockedTopology = false, want true")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithTx fresh: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close fresh: %v", err)
	}

	// Part 2: Legacy v1 SQLite database (no locked_topology column) upgrades cleanly to v2.
	legacyPath := filepath.Join(t.TempDir(), "legacy_v1.db")
	rawDB, err := sql.Open("sqlite", buildDSN(legacyPath, false))
	if err != nil {
		t.Fatalf("sql.Open legacy: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `
CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);
`+migrationV1+`
INSERT INTO schema_migrations (version, applied_at) VALUES (1, ?);
INSERT INTO runs (run_id, graph_id, title, schema_version, revision, status, metadata_json, state_schema_json, state_json, default_cycle_budget, max_total_steps, total_steps, strict_state, created_at, updated_at)
VALUES ('run_legacy', 'g_legacy', 'Legacy V1 Run', 1, 1, 'running', '{}', '{}', '{}', 3, 500, 0, 1, ?, ?);
`, now, now, now); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy v1 schema: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close rawDB: %v", err)
	}

	migrated, err := Open(legacyPath)
	if err != nil {
		t.Fatalf("Open(legacy_v1): %v", err)
	}
	defer func() { _ = migrated.Close() }()

	if err := migrated.WithTx(ctx, func(tx *Tx) error {
		var ver int
		if err := tx.queryRow(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&ver); err != nil {
			return err
		}
		if ver != 2 {
			t.Fatalf("schema version = %d, want 2", ver)
		}
		got, err := tx.GetRun(ctx, "run_legacy")
		if err != nil {
			return err
		}
		if got.LockedTopology {
			t.Fatalf("legacy row LockedTopology = true, want false default")
		}
		return nil
	}); err != nil {
		t.Fatalf("verify migrated legacy DB: %v", err)
	}
}
