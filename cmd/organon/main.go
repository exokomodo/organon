// Command organon provides the CLI, MCP server, and local visualizer hub for Organon work graphs.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/exokomodo/organon/internal/engine"
	"github.com/exokomodo/organon/internal/hub"
	organonmcp "github.com/exokomodo/organon/internal/mcp"
	"github.com/exokomodo/organon/internal/paths"
	"github.com/exokomodo/organon/internal/store"
)

const defaultHubIdleTimeout = 30 * time.Minute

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
	Hub       *hub.DoctorStatus   `json:"hub,omitempty"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := runWithContext(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(args []string, stdout, stderr io.Writer) int {
	return runWithIO(args, strings.NewReader(""), stdout, stderr)
}

func runWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runWithContext(context.Background(), args, stdin, stdout, stderr)
}

func runWithContext(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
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
		return runDoctor(ctx, args[1:], stdout, stderr)
	case "cli":
		return runCLI(ctx, args[1:], stdin, stdout, stderr)
	case "mcp":
		return runMCP(ctx, args[1:], stdin, stdout, stderr)
	case "hub":
		return runHub(ctx, args[1:], stdout, stderr)
	case "serve":
		return runServe(ctx, args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func runCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printCLIUsage(stdout)
		return 0
	}

	// Support both `organon cli <tool> [flags]` and `organon cli [flags] <tool> [flags]`.
	var (
		toolName             string
		dbFlag               string
		jsonFlag             string
		jsonSet              bool
		fileFlag             string
		fileSet              bool
		allowLocalValidators bool
	)

	fs := flag.NewFlagSet("cli", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&dbFlag, "db", "", "override SQLite database path")
	fs.StringVar(&jsonFlag, "json", "", "JSON request payload (reads stdin when omitted)")
	fs.StringVar(&fileFlag, "file", "", "read JSON request payload from file path")
	fs.StringVar(&fileFlag, "f", "", "read JSON request payload from file path")
	fs.BoolVar(&allowLocalValidators, "allow-local-validators", false, "execute declared local shell/file validators during node_complete")

	// Extract positional tool name regardless of whether flags appear before or after it.
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			if toolName == "" {
				toolName = arg
				continue
			}
			_, _ = fmt.Fprintf(stderr, "unexpected positional argument %q\n", arg)
			return 2
		}
		flagArgs = append(flagArgs, arg)
		if arg == "--json" || arg == "-json" || strings.HasPrefix(arg, "--json=") || strings.HasPrefix(arg, "-json=") {
			jsonSet = true
		}
		if arg == "--file" || arg == "-file" || arg == "-f" ||
			strings.HasPrefix(arg, "--file=") || strings.HasPrefix(arg, "-file=") || strings.HasPrefix(arg, "-f=") {
			fileSet = true
		}
		if (arg == "--db" || arg == "-db" ||
			arg == "--json" || arg == "-json" ||
			arg == "--file" || arg == "-file" || arg == "-f") && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}

	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if toolName == "" {
		_, _ = fmt.Fprintln(stderr, "missing tool name")
		printCLIUsage(stderr)
		return 2
	}
	if jsonSet && fileSet {
		_, _ = fmt.Fprintln(stderr, "cannot specify both --json and --file/-f")
		return 2
	}

	var payload []byte
	switch {
	case jsonSet:
		payload = []byte(jsonFlag)
	case fileSet:
		var err error
		payload, err = os.ReadFile(fileFlag)
		if err != nil {
			writeJSON(stdout, stderr, engine.EnvelopeFromError(engine.NewError(engine.ErrInvalidSchema, fmt.Sprintf("read file %q: %v", fileFlag, err), nil)))
			return 1
		}
	default:
		var err error
		payload, err = io.ReadAll(stdin)
		if err != nil {
			writeJSON(stdout, stderr, engine.EnvelopeFromError(engine.NewError(engine.ErrInvalidSchema, fmt.Sprintf("read stdin: %v", err), nil)))
			return 1
		}
	}

	resolved, err := paths.ResolveDB(dbFlag, "")
	if err != nil {
		writeJSON(stdout, stderr, engine.EnvelopeFromError(engine.NewError(engine.ErrInvalidSchema, fmt.Sprintf("resolve db path: %v", err), nil)))
		return 1
	}

	st, err := store.Open(resolved.DBPath)
	if err != nil {
		writeJSON(stdout, stderr, engine.EnvelopeFromError(engine.NewError(engine.ErrInvalidSchema, fmt.Sprintf("open store: %v", err), nil)))
		return 1
	}
	defer func() {
		_ = st.Close()
	}()

	engOpts := engine.Options{
		AllowLocalValidators: allowLocalValidators,
	}
	// Best-effort discovery of a live hub so visualizer_url is populated and mutations wake SSE clients.
	if info, _, discErr := hub.DiscoverHub(ctx, resolved); discErr == nil {
		engOpts.VisualizerBaseURL = info.BaseURL
		engOpts.VisualizerToken = info.Token
		engOpts.OnEvent = func(runID string, seq int64) {
			_ = hub.NotifyHub(context.Background(), resolved, runID, seq)
		}
	}

	svc := engine.New(st, engOpts)

	result, err := svc.DispatchJSON(ctx, toolName, payload)
	if err != nil {
		writeJSON(stdout, stderr, engine.EnvelopeFromError(err))
		return 1
	}

	return writeJSON(stdout, stderr, result)
}

func runMCP(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbFlag := fs.String("db", "", "override SQLite database path")
	withUI := fs.Bool("ui", false, "auto-elect or attach to the local visualizer hub")
	allowLocalValidators := fs.Bool("allow-local-validators", false, "execute declared local shell/file validators during node_complete")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	resolved, err := paths.ResolveDB(*dbFlag, "")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "mcp error: resolve db path: %v\n", err)
		return 1
	}

	st, err := store.Open(resolved.DBPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "mcp error: open store: %v\n", err)
		return 1
	}
	defer func() {
		_ = st.Close()
	}()

	engOpts := engine.Options{
		AllowLocalValidators: *allowLocalValidators,
	}

	var notifyHub func(runID string, seq int64)
	if *withUI {
		ensured, ensureErr := hub.EnsureHub(ctx, resolved, hub.EnsureOptions{
			IdleTimeout:          defaultHubIdleTimeout,
			AllowLocalValidators: *allowLocalValidators,
			Version:              version,
		})
		if ensureErr != nil {
			// Degrade gracefully: never block MCP stdio serving if local hub startup fails.
			_, _ = fmt.Fprintf(stderr, "organon mcp: warning: failed to attach local hub (continuing in direct WAL mode): %v\n", ensureErr)
		} else {
			engOpts.VisualizerBaseURL = ensured.BaseURL
			engOpts.VisualizerToken = ensured.Token
			notifyHub = func(runID string, seq int64) {
				_ = hub.NotifyHub(context.Background(), resolved, runID, seq)
			}
		}
	} else if info, _, discErr := hub.DiscoverHub(ctx, resolved); discErr == nil {
		engOpts.VisualizerBaseURL = info.BaseURL
		engOpts.VisualizerToken = info.Token
		notifyHub = func(runID string, seq int64) {
			_ = hub.NotifyHub(context.Background(), resolved, runID, seq)
		}
	}

	svc := engine.New(st, engOpts)
	mcpSrv := organonmcp.New(svc, organonmcp.Options{
		Version:  version,
		OnMutate: notifyHub,
	})

	if err := mcpSrv.ServeStdio(ctx, stdin, stdout); err != nil && ctx.Err() == nil {
		_, _ = fmt.Fprintf(stderr, "mcp server error: %v\n", err)
		return 1
	}
	return 0
}

func runHub(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "ensure" {
		return runHubEnsure(ctx, args[1:], stdout, stderr)
	}

	fs := flag.NewFlagSet("hub", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbFlag := fs.String("db", "", "override SQLite database path")
	port := fs.Int("port", 0, "loopback TCP port (0 prefers 7742 then ephemeral)")
	idleTimeout := fs.Duration("idle-timeout", defaultHubIdleTimeout, "auto-shutdown timeout when idle (0 disables)")
	allowLocalValidators := fs.Bool("allow-local-validators", false, "execute declared local shell/file validators")
	asJSON := fs.Bool("json", false, "emit startup hub metadata as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	return runHubDaemon(ctx, *dbFlag, *port, *idleTimeout, false, *allowLocalValidators, *asJSON, stdout, stderr)
}

func runHubEnsure(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hub ensure", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbFlag := fs.String("db", "", "override SQLite database path")
	port := fs.Int("port", 0, "preferred loopback TCP port when spawning a new hub")
	idleTimeout := fs.Duration("idle-timeout", defaultHubIdleTimeout, "auto-shutdown timeout for a newly spawned hub")
	allowLocalValidators := fs.Bool("allow-local-validators", false, "enable local validators on a newly spawned hub")
	asJSON := fs.Bool("json", false, "emit hub details as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	resolved, err := paths.ResolveDB(*dbFlag, "")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "hub ensure error: %v\n", err)
		return 1
	}

	res, err := hub.EnsureHub(ctx, resolved, hub.EnsureOptions{
		Port:                 *port,
		IdleTimeout:          *idleTimeout,
		AllowLocalValidators: *allowLocalValidators,
		Version:              version,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "hub ensure error: %v\n", err)
		return 1
	}

	if *asJSON {
		return writeJSON(stdout, stderr, res)
	}

	_, _ = fmt.Fprintf(stdout, "pid:            %d\n", res.PID)
	_, _ = fmt.Fprintf(stdout, "port:           %d\n", res.Port)
	_, _ = fmt.Fprintf(stdout, "base_url:       %s\n", res.BaseURL)
	_, _ = fmt.Fprintf(stdout, "visualizer_url: %s\n", res.VisualizerURL)
	_, _ = fmt.Fprintf(stdout, "db_path:        %s\n", res.DBPath)
	_, _ = fmt.Fprintf(stdout, "reused:         %t\n", res.Reused)
	return 0
}

func runServe(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbFlag := fs.String("db", "", "override SQLite database path")
	port := fs.Int("port", 0, "loopback TCP port (0 prefers 7742 then ephemeral)")
	mcpHTTP := fs.Bool("mcp-http", false, "mount MCP Streamable HTTP endpoint at /mcp")
	allowLocalValidators := fs.Bool("allow-local-validators", false, "execute declared local shell/file validators")
	asJSON := fs.Bool("json", false, "emit startup hub metadata as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	return runHubDaemon(ctx, *dbFlag, *port, 0, *mcpHTTP, *allowLocalValidators, *asJSON, stdout, stderr)
}

func runHubDaemon(
	ctx context.Context,
	dbFlag string,
	port int,
	idleTimeout time.Duration,
	mcpHTTP bool,
	allowLocalValidators bool,
	asJSON bool,
	stdout, stderr io.Writer,
) int {
	resolved, err := paths.ResolveDB(dbFlag, "")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "hub error: resolve db path: %v\n", err)
		return 1
	}

	st, err := store.Open(resolved.DBPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "hub error: open store: %v\n", err)
		return 1
	}
	defer func() {
		_ = st.Close()
	}()

	svc := engine.New(st, engine.Options{
		AllowLocalValidators: allowLocalValidators,
	})

	var mcpHandler http.Handler
	if mcpHTTP {
		mcpSrv := organonmcp.New(svc, organonmcp.Options{
			Version: version,
		})
		mcpHandler = mcpSrv.StreamableHTTPHandler()
	}

	srv, err := hub.NewServer(svc, hub.ServerOptions{
		Paths:       resolved,
		Port:        port,
		Version:     version,
		IdleTimeout: idleTimeout,
		MCPHandler:  mcpHandler,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "hub error: %v\n", err)
		return 1
	}

	if err := srv.Start(ctx); err != nil {
		_, _ = fmt.Fprintf(stderr, "hub start error: %v\n", err)
		return 1
	}

	info := srv.Info()
	if asJSON {
		out := map[string]any{
			"pid":            info.PID,
			"port":           info.Port,
			"base_url":       info.BaseURL,
			"visualizer_url": info.VisualizerURL(),
			"socket_path":    info.SocketPath,
			"token":          info.Token,
			"db_path":        info.DBPath,
			"version":        info.Version,
			"started_at":     info.StartedAt,
			"mcp_http":       mcpHTTP,
		}
		if mcpHTTP {
			out["mcp_url"] = info.BaseURL + "/mcp"
		}
		_ = writeJSON(stdout, stderr, out)
	} else {
		_, _ = fmt.Fprintf(stdout, "organon hub listening on %s\n", info.BaseURL)
		_, _ = fmt.Fprintf(stdout, "visualizer_url: %s\n", info.VisualizerURL())
		if mcpHTTP {
			_, _ = fmt.Fprintf(stdout, "mcp_url:        %s/mcp\n", info.BaseURL)
		}
		_, _ = fmt.Fprintf(stdout, "db_path:        %s\n", info.DBPath)
	}

	<-srv.Done()
	return 0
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

func runDoctor(ctx context.Context, args []string, stdout, stderr io.Writer) int {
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
	if info, health, discErr := hub.DiscoverHub(ctx, resolved); discErr == nil {
		report.Hub = hub.NewDoctorStatus(info, health)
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
	if report.Hub != nil {
		_, _ = fmt.Fprintf(stdout, "hub_status:     %s (pid=%d, url=%s, sse_clients=%d)\n",
			report.Hub.Status, report.Hub.PID, report.Hub.BaseURL, report.Hub.ActiveSSEClients)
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

func printCLIUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage:")
	_, _ = fmt.Fprintln(w, "  organon cli <tool> [--db <path>] [--allow-local-validators] [--json '<payload>' | --file <path>]")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Tools:")
	for _, name := range engine.ToolNames() {
		_, _ = fmt.Fprintf(w, "  %s\n", name)
	}
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Organon — Local-first AI work-graph engine, MCP server, and live web visualizer.")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Usage:")
	_, _ = fmt.Fprintln(w, "  organon <command> [flags]")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Commands:")
	_, _ = fmt.Fprintln(w, "  mcp       Start stdio MCP server (--db, --ui, --allow-local-validators)")
	_, _ = fmt.Fprintln(w, "  hub       Start foreground hub daemon or run `hub ensure` (--db, --port, --idle-timeout, --allow-local-validators, --json)")
	_, _ = fmt.Fprintln(w, "  serve     Start foreground HTTP/SSE visualizer and optional `/mcp` Streamable HTTP endpoint (--mcp-http, --allow-local-validators)")
	_, _ = fmt.Fprintln(w, "  cli       Direct 1:1 JSON CLI parity for Organon graph tools (--db, --json, --file/-f, --allow-local-validators)")
	_, _ = fmt.Fprintln(w, "  version   Print binary version and Go runtime metadata (--json)")
	_, _ = fmt.Fprintln(w, "  doctor    Inspect resolved XDG state, SQLite database paths, and live hub status (--db, --json)")
	_, _ = fmt.Fprintln(w, "  help      Show this help message")
}
