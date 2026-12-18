// Command organon provides the CLI, MCP server, and local visualizer hub for Organon work graphs.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"

	"github.com/exokomodo/organon/internal/paths"
)

var (
	version = "0.1.0-dev"
	commit  = "none"
)

type versionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	GoVersion string `json:"go_version"`
}

type doctorReport struct {
	Status    string              `json:"status"`
	Version   string              `json:"version"`
	GoVersion string              `json:"go_version"`
	Paths     paths.ResolvedPaths `json:"paths"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}

	switch args[0] {
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	case "version":
		return runVersion(args[1:], stdout, stderr)
	case "doctor":
		return runDoctor(args[1:], stdout, stderr)
	case "mcp", "hub", "serve", "cli":
		_, _ = fmt.Fprintf(stderr, "organon %q is scheduled for Phases 1-3 (see exokomodo/workspace Design 0002)\n", args[0])
		return 2
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "emit version metadata as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	info := versionInfo{
		Version:   version,
		Commit:    commit,
		GoVersion: runtime.Version(),
	}
	if *asJSON {
		return writeJSON(stdout, stderr, info)
	}

	_, _ = fmt.Fprintf(stdout, "organon %s (%s, %s)\n", info.Version, info.Commit, info.GoVersion)
	return 0
}

func runDoctor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbFlag := fs.String("db", "", "override SQLite database path")
	asJSON := fs.Bool("json", false, "emit diagnostics as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	resolved, err := paths.ResolveDB(*dbFlag, "")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "doctor error: %v\n", err)
		return 1
	}

	report := doctorReport{
		Status:    "ok",
		Version:   version,
		GoVersion: runtime.Version(),
		Paths:     resolved,
	}
	if *asJSON {
		return writeJSON(stdout, stderr, report)
	}

	_, _ = fmt.Fprintf(stdout, "status:         %s\n", report.Status)
	_, _ = fmt.Fprintf(stdout, "version:        %s (%s)\n", report.Version, report.GoVersion)
	_, _ = fmt.Fprintf(stdout, "db_path:        %s\n", report.Paths.DBPath)
	_, _ = fmt.Fprintf(stdout, "state_dir:      %s\n", report.Paths.StateDir)
	_, _ = fmt.Fprintf(stdout, "hub_json:       %s\n", report.Paths.HubJSON)
	_, _ = fmt.Fprintf(stdout, "hub_lock:       %s\n", report.Paths.HubLock)
	if report.Paths.HubSocket != "" {
		_, _ = fmt.Fprintf(stdout, "hub_socket:     %s\n", report.Paths.HubSocket)
	}
	if report.Paths.WorkspaceRoot != "" {
		_, _ = fmt.Fprintf(stdout, "workspace_root: %s\n", report.Paths.WorkspaceRoot)
	}
	return 0
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		_, _ = fmt.Fprintf(stderr, "encode json: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Organon — Local-first AI work-graph engine, MCP server, and live web visualizer.")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Usage:")
	_, _ = fmt.Fprintln(w, "  organon <command> [flags]")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Commands (Phase 0):")
	_, _ = fmt.Fprintln(w, "  version   Print binary version and Go runtime metadata (--json)")
	_, _ = fmt.Fprintln(w, "  doctor    Inspect resolved XDG state and SQLite database paths (--db, --json)")
	_, _ = fmt.Fprintln(w, "  help      Show this help message")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Planned Commands (Phases 1-3):")
	_, _ = fmt.Fprintln(w, "  cli       Direct 1:1 JSON CLI parity for MCP graph tools")
	_, _ = fmt.Fprintln(w, "  mcp       Start stdio MCP server")
	_, _ = fmt.Fprintln(w, "  hub       Start or attach to the auto-elected local visualizer hub")
	_, _ = fmt.Fprintln(w, "  serve     Start foreground HTTP/SSE visualizer and Streamable HTTP MCP endpoint")
}
