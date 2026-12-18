# Organon

**Local-first AI work-graph engine, MCP server, and live web visualizer.**

Organon replaces fragile in-context agent prompt loops and flat checklists with an externalized, ACID-persisted Directed Cyclic Graph (DCG) stored in SQLite WAL—featuring bounded `on_fail` verification cycles, deterministic shared-state reducers, native clean-room isolation compartments, 14 MCP tools with 1:1 CLI JSON parity, and an embedded live web visualizer.

## Architecture & Planning

- Proposal: [`exokomodo/workspace` — Proposal 0002](https://github.com/exokomodo/workspace/blob/main/planning/proposals/0002-organon.md)
- Technical Design: [`exokomodo/workspace` — Design 0002](https://github.com/exokomodo/workspace/blob/main/planning/designs/0002-organon.md)

## Quick Start (Phase 0 Foundation)

Install directly with Go:

```sh
go install github.com/exokomodo/organon/cmd/organon@latest
```

Or build and run locally from source:

```sh
make build
make test
./build/organon version --json
./build/organon doctor --json
```

### Default State Resolution

When `--db` and `ORGANON_DB` are unset, Organon stores its SQLite WAL database and colocated hub runtime files (`hub.json`, `hub.lock`, `hub.sock`) outside your repository inside your XDG state directory keyed by canonical workspace root hash:

- Unix/macOS: `$XDG_STATE_HOME/exokomodo/organon/<repo-hash>/state.db` (fallback `~/.local/state/exokomodo/organon/<repo-hash>/state.db`)
- Windows: `%LOCALAPPDATA%\exokomodo\organon\<repo-hash>\state.db`

## License

- All source code and scripts are dedicated to the public domain under [`MIT No Attribution (MIT-0)`](./LICENSE) (`Copyright 2026 ExoKomodo`).
- All documentation and protocol specifications under [`docs/`](./docs/README.md) are dedicated under `CC0-1.0`.
