# Organon

**Local-first AI work-graph engine, MCP server, and live web visualizer.**

Organon replaces fragile in-context agent loops and flat checklists with an externalized, ACID-persisted **Directed Cyclic Graph (DCG)** stored in SQLite WAL—featuring Tarjan SCC-validated bounded `on_fail` verification cycles, deterministic shared-state reducers, native clean-room `isolation_policy` compartments, **15 MCP tools** + **5 `organon://` resources** with 1:1 CLI JSON parity, an auto-electing multi-agent local hub, and an embedded live web visualizer compiled into a single zero-CGO Go binary.

## Installation

### 1. Install with Go (Recommended)

```sh
go install github.com/exokomodo/organon/cmd/organon@latest
```

### 2. Install the Companion AI Agent Skill (Auto-Bootstraps Binary)

Install the `organon` skill from [`exokomodo/skills`](https://github.com/exokomodo/skills) to enable on-the-spot binary detection/installation (via `go install` or SHA-256-verified GitHub Release archives), hub management, and agent graph playbooks:

```sh
npx skills add https://github.com/exokomodo/skills -s organon -g
```

### 3. Prebuilt Static Binaries

Every tagged release publishes `CGO_ENABLED=0` static archives + `checksums.txt` on GitHub Releases for:

- `darwin/arm64`, `darwin/amd64` (`.tar.gz`)
- `linux/arm64`, `linux/amd64` (`.tar.gz`)
- `windows/amd64` (`.zip`)

### 4. Build From Source

```sh
CGO_ENABLED=0 make build
./build/organon version --json
./build/organon doctor --json
```

## Quick Start & Operating Modes

### Stdio MCP Server with Auto-Elected Live UI (`organon mcp --ui`)

Primary mode for MCP coding agents (Claude Code, Antigravity, Codex, Cursor). Each agent spawns its own stdio MCP process while sharing a single SQLite WAL database and auto-electing one local hub daemon for zero-polling SSE updates:

```sh
organon mcp --ui
# Optional flags: --db <path> --allow-local-validators
```

### Foreground Visualizer + Streamable HTTP MCP (`organon serve --mcp-http`)

Run a foreground HTTP/SSE visualizer hub (with idle auto-shutdown disabled) and mount the Streamable HTTP MCP transport at `/mcp`:

```sh
organon serve --mcp-http
# Listening on http://127.0.0.1:7742 (or ephemeral loopback port)
# Visualizer:  http://127.0.0.1:7742/?token=<256-bit-token>
# MCP HTTP:    http://127.0.0.1:7742/mcp
```

### Ensure Local Hub Daemon (`organon hub ensure`)

Idempotently start or attach to the background local hub daemon for the resolved workspace DB and emit its connection metadata and tokenized `visualizer_url`:

```sh
organon hub ensure --json
```

### 1:1 CLI JSON Parity (`organon cli <tool>`)

Every one of Organon's 15 MCP tools is directly callable from the CLI with identical JSON input/output envelopes and live SSE notification into any running hub:

```sh
organon cli graph_submit --json '{
  "graph_id": "demo",
  "title": "Build and Verify",
  "nodes": [
    {"id": "impl", "kind": "task", "title": "Implement feature", "max_retries": 3},
    {"id": "verify", "kind": "verification", "title": "Run tests", "max_retries": 3}
  ],
  "edges": [
    {"from": "impl", "to": "verify", "kind": "depends_on"},
    {"from": "verify", "to": "impl", "kind": "on_fail", "max_traversals": 3}
  ]
}'

organon cli graph_next_work --json '{"run_id":"<run_id>"}'
organon cli graph_status --json '{"run_id":"<run_id>"}'
```

Or pipe payloads via `stdin` or pass `--file <path>` (`-f <path>`) cleanly from disk. Run `organon cli --help` to list all 15 tools.

## Upfront Locked Graphs & Code-Check Validators

Pre-author a deterministic workflow JSON with `"locked_topology": true` (forbidding agent `graph_expand` and `graph_patch` via `ERR_TOPOLOGY_LOCKED`) and per-node `"validators"` (`shell`, `command`, `file_exists`, `file_contains`):

```sh
organon hub ensure --allow-local-validators --json
organon cli graph_submit --file ./workflow.json
```

When `--allow-local-validators` is passed to `organon mcp`, `hub`, `serve`, or `cli node_complete`, failing any validator rejects `passed` and routes automatically through `node_fail` (`failure_class: "validator_failed"`), triggering bounded `on_fail` back-edges or human gate escalation.

## MCP Client Configuration

### Stdio Transport (Claude Code, Antigravity, Codex, Cursor)

```json
{
  "mcpServers": {
    "organon": {
      "command": "organon",
      "args": ["mcp", "--ui"]
    }
  }
}
```

Pin an explicit database path when sharing a graph across directories:

```json
{
  "mcpServers": {
    "organon": {
      "command": "organon",
      "args": ["mcp", "--db", "/path/to/state.db", "--ui"]
    }
  }
}
```

### Streamable HTTP Transport

Start `organon serve --mcp-http --port 7742`, then point HTTP-capable MCP clients at:

```json
{
  "mcpServers": {
    "organon": {
      "url": "http://127.0.0.1:7742/mcp"
    }
  }
}
```

## Live Web Visualizer

The embedded TypeScript visualizer (`//go:embed` compiled into `internal/web/dist/`, requiring zero runtime Node.js) opens at the tokenized `visualizer_url` printed by `graph_submit`, `organon hub ensure`, or `organon serve`:

- **4-Stage Cyclic Layout:** Feedback Arc Set (FAS) separation, Sugiyama forward-DAG ranking with crossing minimization, collapsible compound subgraph containers, and non-overlapping return lanes for `on_fail` back-edges with live cycle-budget badges (`0/3` -> `3/3`).
- **Real-Time SSE Streaming:** Connects to `GET /api/runs/{run_id}/stream` using monotonic `id: <seq>` and `Last-Event-ID` / `?after_seq=` replay so browser sleep/wake or reconnects never miss a transition.
- **Inspectors & HITL Controls:** Node attempt history, failure context, artifacts, shared-state reducer tree, event log, checkpoint diffing, and CSRF-protected (`X-Organon-Token`, loopback-only) human gate approval, pause/resume, manual node overrides (`retry`, `release_lease`, `bump_budget`), and `in_place` / `fork` rollback.

## Native Clean-Room Isolation (`isolation_policy`)

For clean-room multi-agent workflows (such as [`exokomodo/lysis`](https://github.com/exokomodo/lysis)), graphs may declare an optional `isolation_policy` alongside per-node `compartment`, `reads_state`, and `writes_state`:

```json
{
  "isolation_policy": {
    "disjoint_session_compartments": [["room_a", "room_b"]],
    "required_cut_sets": [
      { "from": "room_a", "to": "room_b", "via": ["firewall"] }
    ]
  }
}
```

Engine-level guarantees enforced across MCP, CLI, and HTTP:

1. **Session Taint Tracking:** Any worker `session_id` that claims a `room_a` node is permanently recorded in SQLite `session_compartments` and hard-rejected from claiming any `room_b` node with `ERR_CLEAN_ROOM_TAINT_VIOLATION`.
2. **Mandatory Cut-Set Validation:** At `graph_submit`, `graph_expand`, and `graph_patch`, every directed path from `room_a` to `room_b` must traverse at least one `firewall` node; bypassing edges are rejected with `ERR_ISOLATION_VIOLATION`.
3. **State-Slice Redaction & Write Guards:** `graph_next_work` and `node_claim` hydrate only keys listed in `reads_state`, and `node_complete` / `node_fail` reject writes outside `writes_state` with `ERR_ISOLATION_VIOLATION`.

## Default State Resolution

When `--db` and `ORGANON_DB` are unset, Organon stores its SQLite WAL database and colocated hub runtime files (`hub.json`, `hub.lock`, `hub.sock`) outside your Git repository in your XDG state directory keyed by the canonical workspace root hash:

- **Unix/macOS:** `$XDG_STATE_HOME/exokomodo/organon/<repo-hash>/state.db` (fallback `~/.local/state/exokomodo/organon/<repo-hash>/state.db`)
- **Windows:** `%LOCALAPPDATA%\exokomodo\organon\<repo-hash>\state.db`

## Documentation & Specifications

- Protocol Reference (`CC0-1.0`): [`docs/protocol.md`](./docs/protocol.md)
- Documentation Index (`CC0-1.0`): [`docs/README.md`](./docs/README.md)
- Proposal: [`exokomodo/workspace` — Proposal 0002](https://github.com/exokomodo/workspace/blob/main/planning/proposals/0002-organon.md)
- Technical Design: [`exokomodo/workspace` — Design 0002](https://github.com/exokomodo/workspace/blob/main/planning/designs/0002-organon.md)

## Development & Verification

```sh
make format        # Format Go files via golangci-lint fmt
CGO_ENABLED=0 make build
make test          # Go unit, concurrency, and E2E tests (-race)
make test/web      # Node 24 frontend layout & auth unit tests
make check         # golangci-lint static analysis (0 issues)
```

## License

- All source code and scripts are dedicated to the public domain under [`MIT No Attribution (MIT-0)`](./LICENSE) (`Copyright 2026 ExoKomodo`).
- All documentation and protocol specifications under [`docs/`](./docs/README.md) are dedicated under `CC0-1.0`.
