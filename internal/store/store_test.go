package store

import (
	"context"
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
