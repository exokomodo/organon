// Package paths resolves Organon's SQLite database and local hub state paths.
package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// EnvDB overrides the default XDG SQLite database location.
	EnvDB = "ORGANON_DB"

	defaultDBFilename = "state.db"
	hubJSONFilename   = "hub.json"
	hubLockFilename   = "hub.lock"
	hubSockFilename   = "hub.sock"
)

// ResolvedPaths contains the canonical filesystem paths for an Organon runtime instance.
type ResolvedPaths struct {
	DBPath        string `json:"db_path"`
	StateDir      string `json:"state_dir"`
	HubJSON       string `json:"hub_json"`
	HubLock       string `json:"hub_lock"`
	HubSocket     string `json:"hub_socket,omitempty"`
	WorkspaceRoot string `json:"workspace_root,omitempty"`
	RepoHash      string `json:"repo_hash,omitempty"`
}

// ResolveDB resolves the SQLite database path and colocated hub files using the order:
// explicit --db flag -> ORGANON_DB env var -> XDG state dir keyed by repo/cwd hash.
func ResolveDB(explicit, cwd string) (ResolvedPaths, error) {
	if cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return ResolvedPaths{}, fmt.Errorf("resolve working directory: %w", err)
		}
		cwd = wd
	}

	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return fromDBPath(trimmed, cwd, "", "")
	}

	if envPath := strings.TrimSpace(os.Getenv(EnvDB)); envPath != "" {
		return fromDBPath(envPath, cwd, "", "")
	}

	workspaceRoot, err := findWorkspaceRoot(cwd)
	if err != nil {
		return ResolvedPaths{}, fmt.Errorf("resolve workspace root: %w", err)
	}

	repoHash := hashWorkspaceRoot(workspaceRoot)
	stateBase, err := resolveStateBaseDir()
	if err != nil {
		return ResolvedPaths{}, fmt.Errorf("resolve xdg state base: %w", err)
	}

	stateDir := filepath.Join(stateBase, "exokomodo", "organon", repoHash)
	dbPath := filepath.Join(stateDir, defaultDBFilename)

	return fromDBPath(dbPath, cwd, workspaceRoot, repoHash)
}

func fromDBPath(rawPath, cwd, workspaceRoot, repoHash string) (ResolvedPaths, error) {
	dbPath := rawPath
	if !filepath.IsAbs(dbPath) {
		dbPath = filepath.Join(cwd, dbPath)
	}
	dbPath = filepath.Clean(dbPath)
	stateDir := filepath.Dir(dbPath)

	hubSock := ""
	if runtime.GOOS != "windows" {
		hubSock = filepath.Join(stateDir, hubSockFilename)
	}

	return ResolvedPaths{
		DBPath:        dbPath,
		StateDir:      stateDir,
		HubJSON:       filepath.Join(stateDir, hubJSONFilename),
		HubLock:       filepath.Join(stateDir, hubLockFilename),
		HubSocket:     hubSock,
		WorkspaceRoot: workspaceRoot,
		RepoHash:      repoHash,
	}, nil
}

func findWorkspaceRoot(cwd string) (string, error) {
	absCWD, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	if resolved, evalErr := filepath.EvalSymlinks(absCWD); evalErr == nil {
		absCWD = resolved
	}

	dir := absCWD
	for {
		gitMarker := filepath.Join(dir, ".git")
		if _, statErr := os.Stat(gitMarker); statErr == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	return absCWD, nil
}

func hashWorkspaceRoot(root string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	return hex.EncodeToString(sum[:8])
}

func resolveStateBaseDir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); xdg != "" {
		return filepath.Clean(xdg), nil
	}

	if runtime.GOOS == "windows" {
		if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
			return filepath.Clean(localAppData), nil
		}
		if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
			return filepath.Clean(cfgDir), nil
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, ".local", "state"), nil
}
