package mcp

type toolDefinition struct {
	name        string
	description string
	mutating    bool
	inputSchema map[string]any
}

func toolDefinitions() []toolDefinition {
	validatorSpecSchema := map[string]any{
		"type":     "object",
		"required": []string{"name", "kind"},
		"properties": map[string]any{
			"name":            map[string]any{"type": "string"},
			"kind":            map[string]any{"type": "string", "enum": []string{"shell", "command", "file_exists", "file_contains"}},
			"command":         map[string]any{"type": "string"},
			"args":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"path":            map[string]any{"type": "string"},
			"contains":        map[string]any{"type": "string"},
			"work_dir":        map[string]any{"type": "string"},
			"timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 300},
		},
	}

	nodeSpecSchema := map[string]any{
		"type":     "object",
		"required": []string{"id", "kind", "title"},
		"properties": map[string]any{
			"id":                  map[string]any{"type": "string"},
			"parent_node_id":      map[string]any{"type": "string"},
			"kind":                map[string]any{"type": "string", "enum": []string{"task", "verification", "gate", "fanout", "join", "subgraph"}},
			"title":               map[string]any{"type": "string"},
			"description":         map[string]any{"type": "string"},
			"priority":            map[string]any{"type": "integer"},
			"capabilities":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"compartment":         map[string]any{"type": "string"},
			"reads_state":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"writes_state":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"inputs":              map[string]any{"type": "object"},
			"outputs":             map[string]any{"type": "object"},
			"acceptance_criteria": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"validators":          map[string]any{"type": "array", "items": validatorSpecSchema},
			"max_retries":         map[string]any{"type": "integer", "minimum": 1},
		},
	}

	edgeSpecSchema := map[string]any{
		"type":     "object",
		"required": []string{"from", "to", "kind"},
		"properties": map[string]any{
			"id":             map[string]any{"type": "string"},
			"from":           map[string]any{"type": "string"},
			"to":             map[string]any{"type": "string"},
			"kind":           map[string]any{"type": "string", "enum": []string{"depends_on", "on_pass", "on_fail", "conditional"}},
			"condition":      map[string]any{"type": "string"},
			"max_traversals": map[string]any{"type": "integer", "minimum": 1},
		},
	}

	artifactInputSchema := map[string]any{
		"type":     "object",
		"required": []string{"kind", "uri_or_path"},
		"properties": map[string]any{
			"artifact_id": map[string]any{"type": "string"},
			"kind":        map[string]any{"type": "string"},
			"uri_or_path": map[string]any{"type": "string"},
			"sha256":      map[string]any{"type": "string"},
			"mime_type":   map[string]any{"type": "string"},
			"metadata":    map[string]any{"type": "object"},
		},
	}

	return []toolDefinition{
		{
			name:        "graph_submit",
			description: "Create a new work-graph run from a declarative graph specification (with optional locked_topology immutability and node validators), validate cycles and isolation rules, activate initial root nodes, and return run_id and visualizer_url.",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"graph_id", "title", "nodes", "edges"},
				"properties": map[string]any{
					"graph_id":             map[string]any{"type": "string"},
					"title":                map[string]any{"type": "string"},
					"metadata":             map[string]any{"type": "object"},
					"state_schema":         map[string]any{"type": "object"},
					"initial_state":        map[string]any{"type": "object"},
					"strict_state":         map[string]any{"type": "boolean"},
					"locked_topology":      map[string]any{"type": "boolean"},
					"isolation_policy":     map[string]any{"type": "object"},
					"default_cycle_budget": map[string]any{"type": "integer", "minimum": 1},
					"max_total_steps":      map[string]any{"type": "integer", "minimum": 1},
					"nodes":                map[string]any{"type": "array", "items": nodeSpecSchema},
					"edges":                map[string]any{"type": "array", "items": edgeSpecSchema},
					"idempotency_key":      map[string]any{"type": "string"},
				},
			},
		},
		{
			name:        "graph_expand",
			description: "Dynamically insert a validated child subgraph beneath an existing node after capturing an automatic pre_expand checkpoint (rejected with ERR_TOPOLOGY_LOCKED when locked_topology is enabled).",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id", "parent_node_id", "nodes", "edges"},
				"properties": map[string]any{
					"run_id":                 map[string]any{"type": "string"},
					"parent_node_id":         map[string]any{"type": "string"},
					"expected_revision":      map[string]any{"type": "integer"},
					"nodes":                  map[string]any{"type": "array", "items": nodeSpecSchema},
					"edges":                  map[string]any{"type": "array", "items": edgeSpecSchema},
					"wire_exit_to":           map[string]any{"type": "array", "items": edgeSpecSchema},
					"state_schema_additions": map[string]any{"type": "object"},
					"idempotency_key":        map[string]any{"type": "string"},
				},
			},
		},
		{
			name:        "graph_patch",
			description: "Apply validated surgical operations (add_node, update_node, add_edge, remove_edge, update_edge_budget) to non-completed portions of a run graph (rejected with ERR_TOPOLOGY_LOCKED when locked_topology is enabled).",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id", "operations"},
				"properties": map[string]any{
					"run_id":            map[string]any{"type": "string"},
					"expected_revision": map[string]any{"type": "integer"},
					"operations": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type":     "object",
							"required": []string{"op", "payload"},
							"properties": map[string]any{
								"op":      map[string]any{"type": "string", "enum": []string{"add_node", "update_node", "add_edge", "remove_edge", "update_edge_budget"}},
								"payload": map[string]any{"type": "object"},
							},
						},
					},
					"idempotency_key": map[string]any{"type": "string"},
				},
			},
		},
		{
			name:        "graph_status",
			description: "Return the authoritative snapshot of a work-graph run including status counts, open gates, active cycles, shared state, nodes, and edges.",
			mutating:    false,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id"},
				"properties": map[string]any{
					"run_id":        map[string]any{"type": "string"},
					"include_nodes": map[string]any{"type": "boolean"},
					"include_edges": map[string]any{"type": "boolean"},
					"include_state": map[string]any{"type": "boolean"},
					"status_filter": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
		{
			name:        "graph_next_work",
			description: "Query ranked runnable ready nodes (sweeping expired leases first) with compartment taint filtering, redacted state slices, failure context, and upstream artifacts.",
			mutating:    false,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id"},
				"properties": map[string]any{
					"run_id":       map[string]any{"type": "string"},
					"agent_id":     map[string]any{"type": "string"},
					"session_id":   map[string]any{"type": "string"},
					"compartment":  map[string]any{"type": "string"},
					"capabilities": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"limit":        map[string]any{"type": "integer", "minimum": 1, "maximum": 20},
				},
			},
		},
		{
			name:        "node_claim",
			description: "Atomically claim a ready node via SQLite CAS, enforcing compartment isolation rules and obtaining a fenced lease_id and TTL.",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id", "node_id", "agent_id"},
				"properties": map[string]any{
					"run_id":            map[string]any{"type": "string"},
					"node_id":           map[string]any{"type": "string"},
					"agent_id":          map[string]any{"type": "string"},
					"session_id":        map[string]any{"type": "string"},
					"lease_ttl_seconds": map[string]any{"type": "integer", "minimum": 15, "maximum": 3600},
					"idempotency_key":   map[string]any{"type": "string"},
				},
			},
		},
		{
			name:        "node_heartbeat",
			description: "Extend an active lease on an in_progress node.",
			mutating:    false,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id", "node_id", "lease_id"},
				"properties": map[string]any{
					"run_id":         map[string]any{"type": "string"},
					"node_id":        map[string]any{"type": "string"},
					"lease_id":       map[string]any{"type": "string"},
					"extend_seconds": map[string]any{"type": "integer", "minimum": 15, "maximum": 3600},
				},
			},
		},
		{
			name:        "node_progress",
			description: "Report incremental node progress (0..100), structured log entries, and intermediate artifacts while refreshing the active lease.",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id", "node_id", "lease_id"},
				"properties": map[string]any{
					"run_id":   map[string]any{"type": "string"},
					"node_id":  map[string]any{"type": "string"},
					"lease_id": map[string]any{"type": "string"},
					"percent":  map[string]any{"type": "integer", "minimum": 0, "maximum": 100},
					"summary":  map[string]any{"type": "string"},
					"log_entry": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"level":   map[string]any{"type": "string", "enum": []string{"info", "warn", "error", "debug"}},
							"message": map[string]any{"type": "string"},
							"data":    map[string]any{"type": "object"},
						},
					},
					"artifacts": map[string]any{"type": "array", "items": artifactInputSchema},
				},
			},
		},
		{
			name:        "node_complete",
			description: "Mark a leased node passed, apply state_updates through declared reducers, attach artifacts, evaluate outgoing edges, and unlock newly ready nodes.",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id", "node_id", "lease_id"},
				"properties": map[string]any{
					"run_id":            map[string]any{"type": "string"},
					"node_id":           map[string]any{"type": "string"},
					"lease_id":          map[string]any{"type": "string"},
					"expected_revision": map[string]any{"type": "integer"},
					"summary":           map[string]any{"type": "string"},
					"outputs":           map[string]any{"type": "object"},
					"state_updates":     map[string]any{"type": "object"},
					"artifacts":         map[string]any{"type": "array", "items": artifactInputSchema},
					"criteria_results": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type":     "object",
							"required": []string{"criterion", "passed"},
							"properties": map[string]any{
								"criterion": map[string]any{"type": "string"},
								"passed":    map[string]any{"type": "boolean"},
								"evidence":  map[string]any{"type": "string"},
							},
						},
					},
					"idempotency_key": map[string]any{"type": "string"},
				},
			},
		},
		{
			name:        "node_fail",
			description: "Mark a leased node failed with structured diagnostics, evaluating bounded on_fail and conditional back-edges or escalating when cycle budgets are exhausted.",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id", "node_id", "lease_id", "error_summary"},
				"properties": map[string]any{
					"run_id":            map[string]any{"type": "string"},
					"node_id":           map[string]any{"type": "string"},
					"lease_id":          map[string]any{"type": "string"},
					"expected_revision": map[string]any{"type": "integer"},
					"error_summary":     map[string]any{"type": "string"},
					"failure_class":     map[string]any{"type": "string"},
					"diagnostics":       map[string]any{"type": "object"},
					"failing_criteria":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"artifacts":         map[string]any{"type": "array", "items": artifactInputSchema},
					"state_updates":     map[string]any{"type": "object"},
					"idempotency_key":   map[string]any{"type": "string"},
				},
			},
		},
		{
			name:        "gate_request",
			description: "Explicitly open a human-in-the-loop approval gate on a node, capturing an automatic pre_gate checkpoint and transitioning to blocked/waiting_gate.",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id", "node_id", "prompt"},
				"properties": map[string]any{
					"run_id":          map[string]any{"type": "string"},
					"node_id":         map[string]any{"type": "string"},
					"lease_id":        map[string]any{"type": "string"},
					"prompt":          map[string]any{"type": "string"},
					"options":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"context":         map[string]any{"type": "object"},
					"artifact_ids":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"idempotency_key": map[string]any{"type": "string"},
				},
			},
		},
		{
			name:        "gate_resolve",
			description: "Resolve an open human-in-the-loop gate with approved, rejected, or revision_requested.",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id", "gate_id", "decision", "resolved_by"},
				"properties": map[string]any{
					"run_id":             map[string]any{"type": "string"},
					"gate_id":            map[string]any{"type": "string"},
					"decision":           map[string]any{"type": "string", "enum": []string{"approved", "rejected", "revision_requested"}},
					"resolved_by":        map[string]any{"type": "string"},
					"comment":            map[string]any{"type": "string"},
					"state_updates":      map[string]any{"type": "object"},
					"extra_cycle_budget": map[string]any{"type": "integer", "minimum": 0},
					"idempotency_key":    map[string]any{"type": "string"},
				},
			},
		},
		{
			name:        "graph_checkpoint",
			description: "Create a named durable snapshot of the run at the current event sequence.",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id", "label"},
				"properties": map[string]any{
					"run_id":          map[string]any{"type": "string"},
					"label":           map[string]any{"type": "string"},
					"idempotency_key": map[string]any{"type": "string"},
				},
			},
		},
		{
			name:        "graph_rollback",
			description: "Rewind a run to a prior checkpoint or target_event_seq in either in_place or fork mode while preserving append-only audit history.",
			mutating:    true,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id"},
				"properties": map[string]any{
					"run_id":           map[string]any{"type": "string"},
					"checkpoint_id":    map[string]any{"type": "string"},
					"target_event_seq": map[string]any{"type": "integer", "minimum": 0},
					"mode":             map[string]any{"type": "string", "enum": []string{"in_place", "fork"}},
					"reason":           map[string]any{"type": "string"},
					"idempotency_key":  map[string]any{"type": "string"},
				},
			},
		},
		{
			name:        "graph_events",
			description: "Page through the append-only audit event log for a run with optional after_seq cursor, limit, node_id, and event_types filters.",
			mutating:    false,
			inputSchema: map[string]any{
				"type":     "object",
				"required": []string{"run_id"},
				"properties": map[string]any{
					"run_id":      map[string]any{"type": "string"},
					"after_seq":   map[string]any{"type": "integer", "minimum": 0},
					"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
					"node_id":     map[string]any{"type": "string"},
					"event_types": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
		},
	}
}
