package paths_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/exokomodo/organon/internal/paths"
)

func TestResolveDBPrecedence(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv(paths.EnvDB, filepath.Join(tmp, "env", "custom.db"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "xdg"))

	explicitPath := filepath.Join(tmp, "explicit", "override.db")
	got, err := paths.ResolveDB(explicitPath, tmp)
	if err != nil {
		t.Fatalf("ResolveDB explicit failed: %v", err)
	}
	if got.DBPath != explicitPath {
		t.Fatalf("DBPath = %q, want %q", got.DBPath, explicitPath)
	}
	if got.StateDir != filepath.Dir(explicitPath) {
		t.Fatalf("StateDir = %q, want %q", got.StateDir, filepath.Dir(explicitPath))
	}
	if got.HubJSON != filepath.Join(got.StateDir, "hub.json") {
		t.Fatalf("HubJSON = %q, want colocated hub.json", got.HubJSON)
	}
}

func TestResolveDBEnvOverride(t *testing.T) {
	tmp := t.TempDir()
	envPath := filepath.Join(tmp, "env", "state.db")
	t.Setenv(paths.EnvDB, envPath)
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "xdg"))

	got, err := paths.ResolveDB("", tmp)
	if err != nil {
		t.Fatalf("ResolveDB env failed: %v", err)
	}
	if got.DBPath != envPath {
		t.Fatalf("DBPath = %q, want %q", got.DBPath, envPath)
	}
}

func TestResolveDBXDGUsesGitRoot(t *testing.T) {
	tmp := t.TempDir()
	repoRoot := filepath.Join(tmp, "repo")
	nested := filepath.Join(repoRoot, "sub", "dir")
	if err := os.MkdirAll(filepath.Join(repoRoot, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}

	xdgHome := filepath.Join(tmp, "xdg-state")
	t.Setenv(paths.EnvDB, "")
	t.Setenv("XDG_STATE_HOME", xdgHome)

	fromRoot, err := paths.ResolveDB("", repoRoot)
	if err != nil {
		t.Fatalf("ResolveDB repoRoot failed: %v", err)
	}
	fromNested, err := paths.ResolveDB("", nested)
	if err != nil {
		t.Fatalf("ResolveDB nested failed: %v", err)
	}

	if fromRoot.DBPath != fromNested.DBPath {
		t.Fatalf("expected identical DBPath from root and nested dir: %q vs %q", fromRoot.DBPath, fromNested.DBPath)
	}
	if !strings.HasPrefix(fromRoot.DBPath, filepath.Join(xdgHome, "exokomodo", "organon")) {
		t.Fatalf("expected DBPath inside XDG_STATE_HOME/exokomodo/organon, got %q", fromRoot.DBPath)
	}
	if filepath.Base(fromRoot.DBPath) != "state.db" {
		t.Fatalf("expected filename state.db, got %q", fromRoot.DBPath)
	}
	if fromRoot.RepoHash == "" || len(fromRoot.RepoHash) != 16 {
		t.Fatalf("expected 16-char RepoHash, got %q", fromRoot.RepoHash)
	}
}
