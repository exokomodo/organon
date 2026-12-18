package mcp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/exokomodo/organon/internal/engine"
	organonmcp "github.com/exokomodo/organon/internal/mcp"
	"github.com/exokomodo/organon/internal/store"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func newTestMCPServer(t *testing.T, onMutate func(runID string, seq int64)) (*organonmcp.Server, *engine.Service) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := engine.New(st, engine.Options{
		VisualizerBaseURL: "http://127.0.0.1:7742",
		VisualizerToken:   "test-token",
	})
	srv := organonmcp.New(svc, organonmcp.Options{
		Version:  "0.1.0-test",
		OnMutate: onMutate,
	})
	return srv, svc
}

func connectStdioClient(t *testing.T, srv *organonmcp.Server) *sdkmcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	srvErrCh := make(chan error, 1)
	go func() {
		srvErrCh <- srv.ServeStdio(ctx, c2sR, s2cW)
	}()

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &sdkmcp.IOTransport{
		Reader: s2cR,
		Writer: c2sW,
	}, nil)
	if err != nil {
		cancel()
		t.Fatalf("connect stdio MCP client: %v", err)
	}

	t.Cleanup(func() {
		_ = session.Close()
		_ = c2sW.Close()
		_ = s2cR.Close()
		cancel()
		<-srvErrCh
	})
	return session
}

func connectStreamableHTTPClient(t *testing.T, srv *organonmcp.Server) *sdkmcp.ClientSession {
	t.Helper()
	ts := httptest.NewServer(srv.StreamableHTTPHandler())
	t.Cleanup(ts.Close)

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-http-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(context.Background(), &sdkmcp.StreamableClientTransport{
		Endpoint: ts.URL,
	}, nil)
	if err != nil {
		t.Fatalf("connect streamable HTTP MCP client: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callToolJSON[T any](t *testing.T, session *sdkmcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("CallTool(%s) protocol error: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("CallTool(%s) returned IsError=true: %s", name, extractTextContent(t, res))
	}
	raw := extractTextContent(t, res)
	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("CallTool(%s) decode %q: %v", name, raw, err)
	}
	return out
}

func callToolExpectError(t *testing.T, session *sdkmcp.ClientSession, name string, args map[string]any, wantCode string) engine.ErrorEnvelope {
	t.Helper()
	res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("CallTool(%s) protocol error (expected tool-level IsError): %v", name, err)
	}
	if !res.IsError {
		t.Fatalf("CallTool(%s) expected IsError=true, got success: %s", name, extractTextContent(t, res))
	}
	raw := extractTextContent(t, res)
	var env engine.ErrorEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("CallTool(%s) invalid ErrorEnvelope JSON %q: %v", name, raw, err)
	}
	if env.Error.Code != wantCode {
		t.Fatalf("CallTool(%s) error code = %q, want %q (msg=%q)", name, env.Error.Code, wantCode, env.Error.Message)
	}
	return env
}

func extractTextContent(t *testing.T, res *sdkmcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatalf("empty CallToolResult.Content")
	}
	tc, ok := res.Content[0].(*sdkmcp.TextContent)
	if !ok {
		t.Fatalf("expected *TextContent, got %T", res.Content[0])
	}
	return tc.Text
}

func TestMCPGoldenJSONRPCStdioAndStreamableHTTPAllToolsAndResources(t *testing.T) {
	for _, transportName := range []string{"stdio", "streamable_http"} {
		t.Run(transportName, func(t *testing.T) {
			var mu sync.Mutex
			var mutated []string
			srv, _ := newTestMCPServer(t, func(runID string, _ int64) {
				mu.Lock()
				mutated = append(mutated, runID)
				mu.Unlock()
			})

			var session *sdkmcp.ClientSession
			if transportName == "stdio" {
				session = connectStdioClient(t, srv)
			} else {
				session = connectStreamableHTTPClient(t, srv)
			}
			ctx := context.Background()

			// 1. tools/list returns all 15 canonical tools matching engine.ToolNames().
			toolsRes, err := session.ListTools(ctx, nil)
			if err != nil {
				t.Fatalf("ListTools: %v", err)
			}
			gotNames := make([]string, 0, len(toolsRes.Tools))
			for _, tl := range toolsRes.Tools {
				gotNames = append(gotNames, tl.Name)
			}
			wantNames := append([]string(nil), engine.ToolNames()...)
			slices.Sort(gotNames)
			slices.Sort(wantNames)
			if !reflect.DeepEqual(gotNames, wantNames) {
				t.Fatalf("tools/list = %v, want %v", gotNames, wantNames)
			}

			// 2. resources/list + resources/templates/list verify all 5 organon:// resources.
			resList, err := session.ListResources(ctx, nil)
			if err != nil {
				t.Fatalf("ListResources: %v", err)
			}
			if len(resList.Resources) != 1 || resList.Resources[0].URI != "organon://runs" {
				t.Fatalf("unexpected static resources: %+v", resList.Resources)
			}
			tmplList, err := session.ListResourceTemplates(ctx, nil)
			if err != nil {
				t.Fatalf("ListResourceTemplates: %v", err)
			}
			if len(tmplList.ResourceTemplates) != 4 {
				t.Fatalf("expected 4 resource templates, got %d", len(tmplList.ResourceTemplates))
			}

			// 3. Error envelope formatting check: unbounded cycle returns IsError=true + ERR_UNBOUNDED_CYCLE.
			callToolExpectError(t, session, "graph_submit", map[string]any{
				"graph_id": "bad",
				"title":    "Unbounded",
				"nodes": []map[string]any{
					{"id": "a", "kind": "task", "title": "A"},
					{"id": "b", "kind": "task", "title": "B"},
				},
				"edges": []map[string]any{
					{"from": "a", "to": "b", "kind": "depends_on"},
					{"from": "b", "to": "a", "kind": "on_fail"},
				},
			}, engine.ErrUnboundedCycle)

			// 4. graph_submit (Tool 1)
			sub := callToolJSON[engine.GraphSubmitResponse](t, session, "graph_submit", map[string]any{
				"graph_id": "mcp-e2e",
				"title":    "MCP Full Lifecycle",
				"state_schema": map[string]any{
					"modules": map[string]any{"type": "array", "reducer": "set_union", "default": []string{}},
					"steps":   map[string]any{"type": "integer", "reducer": "counter_add", "default": 0},
				},
				"nodes": []map[string]any{
					{"id": "discover", "kind": "subgraph", "title": "Discover Scope"},
					{"id": "impl", "kind": "task", "title": "Implement", "max_retries": 3},
					{"id": "verify", "kind": "verification", "title": "Verify", "max_retries": 3},
					{"id": "review", "kind": "task", "title": "Review Task", "max_retries": 2},
				},
				"edges": []map[string]any{
					{"id": "e1", "from": "discover", "to": "impl", "kind": "depends_on"},
					{"id": "e2", "from": "impl", "to": "verify", "kind": "depends_on"},
					{"id": "e_loop", "from": "verify", "to": "impl", "kind": "on_fail", "max_traversals": 2},
					{"id": "e3", "from": "verify", "to": "review", "kind": "on_pass"},
				},
			})
			if sub.RunID == "" || !strings.Contains(sub.VisualizerURL, "?token=test-token") {
				t.Fatalf("unexpected submit response: %+v", sub)
			}

			// 5. graph_expand (Tool 2) & graph_patch (Tool 3)
			exp := callToolJSON[engine.GraphMutationResponse](t, session, "graph_expand", map[string]any{
				"run_id":         sub.RunID,
				"parent_node_id": "discover",
				"nodes": []map[string]any{
					{"id": "discover.scan", "kind": "task", "title": "Scan Repository"},
				},
				"edges": []map[string]any{},
			})
			if len(exp.AddedNodes) != 1 || exp.AddedNodes[0] != "discover.scan" {
				t.Fatalf("unexpected expand response: %+v", exp)
			}

			patch := callToolJSON[engine.GraphMutationResponse](t, session, "graph_patch", map[string]any{
				"run_id": sub.RunID,
				"operations": []map[string]any{
					{
						"op": "update_node",
						"payload": map[string]any{
							"id":          "impl",
							"description": "Updated via MCP graph_patch",
						},
					},
				},
			})
			if patch.Revision <= exp.Revision {
				t.Fatalf("expected revision bump from graph_patch, got %+v", patch)
			}

			// 6. graph_next_work (Tool 4) -> node_claim (Tool 5) -> node_heartbeat (Tool 6) -> node_progress (Tool 7) -> node_complete (Tool 8)
			nw := callToolJSON[engine.GraphNextWorkResponse](t, session, "graph_next_work", map[string]any{
				"run_id": sub.RunID,
			})
			if len(nw.ReadyWork) == 0 {
				t.Fatalf("expected ready work, got %+v", nw)
			}

			scanClaim := callToolJSON[engine.NodeClaimResponse](t, session, "node_claim", map[string]any{
				"run_id":   sub.RunID,
				"node_id":  "discover.scan",
				"agent_id": "mcp-agent",
			})
			hb := callToolJSON[engine.NodeHeartbeatResponse](t, session, "node_heartbeat", map[string]any{
				"run_id":         sub.RunID,
				"node_id":        "discover.scan",
				"lease_id":       scanClaim.LeaseID,
				"extend_seconds": 60,
			})
			if hb.LeaseID != scanClaim.LeaseID {
				t.Fatalf("unexpected heartbeat response: %+v", hb)
			}
			prog := callToolJSON[engine.NodeProgressResponse](t, session, "node_progress", map[string]any{
				"run_id":   sub.RunID,
				"node_id":  "discover.scan",
				"lease_id": scanClaim.LeaseID,
				"percent":  50,
				"summary":  "halfway scanned",
				"log_entry": map[string]any{
					"level":   "info",
					"message": "found core module",
				},
				"artifacts": []map[string]any{
					{"kind": "spec", "uri_or_path": "docs/scan.md"},
				},
			})
			if prog.ProgressPercent != 50 || prog.EventSeq <= 0 {
				t.Fatalf("unexpected progress response: %+v", prog)
			}

			// Complete discover.scan -> auto-completes subgraph discover -> unlocks impl.
			compScan := callToolJSON[engine.NodeCompleteResponse](t, session, "node_complete", map[string]any{
				"run_id":        sub.RunID,
				"node_id":       "discover.scan",
				"lease_id":      scanClaim.LeaseID,
				"summary":       "scan done",
				"state_updates": map[string]any{"modules": []string{"core"}, "steps": 1},
			})
			if !slices.Contains(compScan.NewlyReadyNodes, "impl") {
				t.Fatalf("expected impl ready after discover.scan completion, got %+v", compScan)
			}

			// 7. Complete impl, then fail verify with node_fail (Tool 9) to trigger cycle back-edge.
			implClaim := callToolJSON[engine.NodeClaimResponse](t, session, "node_claim", map[string]any{
				"run_id": sub.RunID, "node_id": "impl", "agent_id": "mcp-agent",
			})
			_ = callToolJSON[engine.NodeCompleteResponse](t, session, "node_complete", map[string]any{
				"run_id": sub.RunID, "node_id": "impl", "lease_id": implClaim.LeaseID,
				"state_updates": map[string]any{"steps": 1},
			})

			verifyClaim := callToolJSON[engine.NodeClaimResponse](t, session, "node_claim", map[string]any{
				"run_id": sub.RunID, "node_id": "verify", "agent_id": "mcp-agent",
			})
			failResp := callToolJSON[engine.NodeFailResponse](t, session, "node_fail", map[string]any{
				"run_id":        sub.RunID,
				"node_id":       "verify",
				"lease_id":      verifyClaim.LeaseID,
				"error_summary": "checksum mismatch",
				"failure_class": "diff_mismatch",
			})
			if failResp.CycleTriggered == nil || failResp.CycleTriggered.TargetNode != "impl" {
				t.Fatalf("expected cycle back-edge to impl, got %+v", failResp)
			}

			// 8. Re-run impl -> verify -> pass -> gate_request (Tool 10) -> gate_resolve (Tool 11).
			implClaim2 := callToolJSON[engine.NodeClaimResponse](t, session, "node_claim", map[string]any{
				"run_id": sub.RunID, "node_id": "impl", "agent_id": "mcp-agent",
			})
			if implClaim2.Context.FailureContext == nil {
				t.Fatalf("expected failure_context hydrated on retry attempt")
			}
			_ = callToolJSON[engine.NodeCompleteResponse](t, session, "node_complete", map[string]any{
				"run_id": sub.RunID, "node_id": "impl", "lease_id": implClaim2.LeaseID,
			})
			verifyClaim2 := callToolJSON[engine.NodeClaimResponse](t, session, "node_claim", map[string]any{
				"run_id": sub.RunID, "node_id": "verify", "agent_id": "mcp-agent",
			})
			_ = callToolJSON[engine.NodeCompleteResponse](t, session, "node_complete", map[string]any{
				"run_id": sub.RunID, "node_id": "verify", "lease_id": verifyClaim2.LeaseID,
			})

			gateReq := callToolJSON[engine.GateRequestResponse](t, session, "gate_request", map[string]any{
				"run_id":  sub.RunID,
				"node_id": "review",
				"prompt":  "Approve release?",
			})
			if gateReq.Status != "open" || !strings.Contains(gateReq.VisualizerURL, "gate="+gateReq.GateID) {
				t.Fatalf("unexpected gate_request response: %+v", gateReq)
			}

			// 9. graph_checkpoint (Tool 12)
			chk := callToolJSON[engine.GraphCheckpointResponse](t, session, "graph_checkpoint", map[string]any{
				"run_id": sub.RunID,
				"label":  "before-approval",
			})
			if chk.CheckpointID == "" {
				t.Fatalf("expected checkpoint_id, got %+v", chk)
			}

			gateRes := callToolJSON[engine.GateResolveResponse](t, session, "gate_resolve", map[string]any{
				"run_id":      sub.RunID,
				"gate_id":     gateReq.GateID,
				"decision":    "approved",
				"resolved_by": "human-reviewer",
			})
			if gateRes.Status != "approved" || gateRes.NodeStatus != "ready" {
				t.Fatalf("unexpected gate_resolve response: %+v", gateRes)
			}

			// 10. graph_status (Tool 13) & graph_events (Tool 14) & graph_rollback (Tool 15)
			stResp := callToolJSON[engine.GraphStatusResponse](t, session, "graph_status", map[string]any{
				"run_id": sub.RunID,
			})
			if stResp.RunID != sub.RunID || stResp.State["steps"] != float64(2) {
				t.Fatalf("unexpected graph_status: %+v", stResp)
			}

			evResp := callToolJSON[engine.GraphEventsResponse](t, session, "graph_events", map[string]any{
				"run_id": sub.RunID,
				"limit":  100,
			})
			if len(evResp.Events) < 8 {
				t.Fatalf("expected >= 8 events, got %d", len(evResp.Events))
			}

			rbResp := callToolJSON[engine.GraphRollbackResponse](t, session, "graph_rollback", map[string]any{
				"run_id":        sub.RunID,
				"checkpoint_id": chk.CheckpointID,
				"mode":          "fork",
			})
			if rbResp.RestoredRunID == "" || rbResp.RestoredRunID == sub.RunID {
				t.Fatalf("unexpected graph_rollback fork response: %+v", rbResp)
			}

			// 11. Read all 5 organon:// resources.
			// Resource 1: organon://runs
			rRuns, err := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: "organon://runs"})
			if err != nil {
				t.Fatalf("ReadResource(organon://runs): %v", err)
			}
			var runsPayload struct {
				Runs []engine.RunSummaryView `json:"runs"`
			}
			if err := json.Unmarshal([]byte(rRuns.Contents[0].Text), &runsPayload); err != nil || len(runsPayload.Runs) != 2 {
				t.Fatalf("organon://runs = %q (%v)", rRuns.Contents[0].Text, err)
			}

			// Resource 2: organon://runs/{run_id}/summary
			rSummary, err := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{
				URI: "organon://runs/" + sub.RunID + "/summary",
			})
			if err != nil {
				t.Fatalf("ReadResource(summary): %v", err)
			}
			sumText := rSummary.Contents[0].Text
			if !strings.Contains(sumText, "# Organon Run Summary:") || !strings.Contains(sumText, "```json") {
				t.Fatalf("expected markdown+json summary, got %q", sumText)
			}

			// Resource 3: organon://runs/{run_id}/nodes/{node_id}
			rNode, err := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{
				URI: "organon://runs/" + sub.RunID + "/nodes/discover.scan",
			})
			if err != nil {
				t.Fatalf("ReadResource(node): %v", err)
			}
			var nodeDetail engine.NodeDetailView
			if err := json.Unmarshal([]byte(rNode.Contents[0].Text), &nodeDetail); err != nil {
				t.Fatalf("decode node detail: %v", err)
			}
			if nodeDetail.Node.ID != "discover.scan" || len(nodeDetail.Attempts) != 1 || len(nodeDetail.Artifacts) != 1 {
				t.Fatalf("unexpected node detail resource: %+v", nodeDetail)
			}

			// Resource 4: organon://runs/{run_id}/state
			rState, err := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{
				URI: "organon://runs/" + sub.RunID + "/state",
			})
			if err != nil {
				t.Fatalf("ReadResource(state): %v", err)
			}
			var runState engine.RunStateView
			if err := json.Unmarshal([]byte(rState.Contents[0].Text), &runState); err != nil {
				t.Fatalf("decode run state: %v", err)
			}
			if runState.State["steps"] != float64(2) || runState.StateSchema["steps"].Reducer != "counter_add" {
				t.Fatalf("unexpected run state resource: %+v", runState)
			}

			// Resource 5: organon://runs/{run_id}/events (both full and ?after_seq=)
			rEventsAll, err := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{
				URI: "organon://runs/" + sub.RunID + "/events",
			})
			if err != nil {
				t.Fatalf("ReadResource(events): %v", err)
			}
			var allEv engine.GraphEventsResponse
			if err := json.Unmarshal([]byte(rEventsAll.Contents[0].Text), &allEv); err != nil {
				t.Fatalf("decode events resource: %v", err)
			}
			if len(allEv.Events) < 8 {
				t.Fatalf("expected >= 8 events from resource, got %d", len(allEv.Events))
			}

			cutoff := allEv.Events[len(allEv.Events)-3].Seq
			rEventsAfter, err := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{
				URI: "organon://runs/" + sub.RunID + "/events?after_seq=" + jsonNumber(cutoff),
			})
			if err != nil {
				t.Fatalf("ReadResource(events?after_seq): %v", err)
			}
			var tailEv engine.GraphEventsResponse
			if err := json.Unmarshal([]byte(rEventsAfter.Contents[0].Text), &tailEv); err != nil {
				t.Fatalf("decode tail events resource: %v", err)
			}
			if len(tailEv.Events) != 2 {
				t.Fatalf("expected 2 tail events after seq %d, got %d", cutoff, len(tailEv.Events))
			}
			for _, ev := range tailEv.Events {
				if ev.Seq <= cutoff {
					t.Fatalf("event seq %d <= after_seq %d", ev.Seq, cutoff)
				}
			}

			mu.Lock()
			mutCount := len(mutated)
			mu.Unlock()
			if mutCount < 10 {
				t.Fatalf("expected OnMutate callback >= 10 times, got %d", mutCount)
			}
		})
	}
}

func TestMCPRawJSONRPCStdioGoldenFrames(t *testing.T) {
	srv, _ := newTestMCPServer(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ServeStdio(ctx, inR, outW)
	}()

	reader := bufio.NewReader(outR)
	send := func(msg map[string]any) {
		raw, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("marshal frame: %v", err)
		}
		if _, err := inW.Write(append(raw, '\n')); err != nil {
			t.Fatalf("write frame: %v", err)
		}
	}
	recv := func() map[string]any {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read frame: %v", err)
		}
		var out map[string]any
		if err := json.Unmarshal(line, &out); err != nil {
			t.Fatalf("unmarshal response %q: %v", string(line), err)
		}
		return out
	}

	send(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "golden-harness", "version": "1.0.0"},
		},
	})
	initResp := recv()
	if initResp["jsonrpc"] != "2.0" || initResp["id"] != float64(1) {
		t.Fatalf("unexpected initialize frame: %+v", initResp)
	}
	send(map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})

	send(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	})
	listResp := recv()
	resMap, _ := listResp["result"].(map[string]any)
	tools, _ := resMap["tools"].([]any)
	if len(tools) != len(engine.ToolNames()) {
		t.Fatalf("golden tools/list count = %d, want %d", len(tools), len(engine.ToolNames()))
	}

	_ = inW.Close()
	cancel()
	<-errCh
}

func TestMCPvsCLIDifferentialParity(t *testing.T) {
	// Run identical workflow via direct engine.DispatchJSON (CLI path) and via MCP stdio,
	// asserting identical response structure, final status, counts, state, and event types.
	srvMCP, svcMCP := newTestMCPServer(t, nil)
	session := connectStdioClient(t, srvMCP)

	stCLI, err := store.Open(filepath.Join(t.TempDir(), "cli.db"))
	if err != nil {
		t.Fatalf("open cli store: %v", err)
	}
	t.Cleanup(func() { _ = stCLI.Close() })
	svcCLI := engine.New(stCLI, engine.Options{
		VisualizerBaseURL: "http://127.0.0.1:7742",
		VisualizerToken:   "test-token",
	})

	callCLI := func(tool string, args map[string]any) []byte {
		t.Helper()
		rawIn, _ := json.Marshal(args)
		res, dErr := svcCLI.DispatchJSON(context.Background(), tool, rawIn)
		if dErr != nil {
			t.Fatalf("CLI DispatchJSON(%s): %v", tool, dErr)
		}
		out, _ := json.Marshal(res)
		return out
	}

	submitSpec := map[string]any{
		"graph_id": "parity-graph",
		"title":    "Parity Test",
		"state_schema": map[string]any{
			"items": map[string]any{"type": "array", "reducer": "set_union", "default": []string{}},
			"count": map[string]any{"type": "integer", "reducer": "counter_add", "default": 0},
		},
		"nodes": []map[string]any{
			{"id": "step1", "kind": "task", "title": "Step 1"},
			{"id": "step2", "kind": "verification", "title": "Step 2"},
		},
		"edges": []map[string]any{
			{"id": "e_12", "from": "step1", "to": "step2", "kind": "depends_on"},
			{"id": "e_loop", "from": "step2", "to": "step1", "kind": "on_fail", "max_traversals": 2},
		},
	}

	var cliSub engine.GraphSubmitResponse
	_ = json.Unmarshal(callCLI("graph_submit", submitSpec), &cliSub)
	mcpSub := callToolJSON[engine.GraphSubmitResponse](t, session, "graph_submit", submitSpec)

	if cliSub.Status != mcpSub.Status || !reflect.DeepEqual(cliSub.ReadyNodes, mcpSub.ReadyNodes) || !reflect.DeepEqual(cliSub.CyclesDetected, mcpSub.CyclesDetected) {
		t.Fatalf("graph_submit parity mismatch:\nCLI: %+v\nMCP: %+v", cliSub, mcpSub)
	}

	// Claim & complete step1 on both.
	var cliC1 engine.NodeClaimResponse
	_ = json.Unmarshal(callCLI("node_claim", map[string]any{"run_id": cliSub.RunID, "node_id": "step1", "agent_id": "a1"}), &cliC1)
	mcpC1 := callToolJSON[engine.NodeClaimResponse](t, session, "node_claim", map[string]any{"run_id": mcpSub.RunID, "node_id": "step1", "agent_id": "a1"})

	var cliDone1 engine.NodeCompleteResponse
	_ = json.Unmarshal(callCLI("node_complete", map[string]any{
		"run_id": cliSub.RunID, "node_id": "step1", "lease_id": cliC1.LeaseID,
		"state_updates": map[string]any{"items": []string{"alpha"}, "count": 1},
	}), &cliDone1)
	mcpDone1 := callToolJSON[engine.NodeCompleteResponse](t, session, "node_complete", map[string]any{
		"run_id": mcpSub.RunID, "node_id": "step1", "lease_id": mcpC1.LeaseID,
		"state_updates": map[string]any{"items": []string{"alpha"}, "count": 1},
	})
	if !reflect.DeepEqual(cliDone1.NewlyReadyNodes, mcpDone1.NewlyReadyNodes) || cliDone1.RunStatus != mcpDone1.RunStatus {
		t.Fatalf("node_complete parity mismatch:\nCLI: %+v\nMCP: %+v", cliDone1, mcpDone1)
	}

	// Claim & complete step2 on both.
	var cliC2 engine.NodeClaimResponse
	_ = json.Unmarshal(callCLI("node_claim", map[string]any{"run_id": cliSub.RunID, "node_id": "step2", "agent_id": "a1"}), &cliC2)
	mcpC2 := callToolJSON[engine.NodeClaimResponse](t, session, "node_claim", map[string]any{"run_id": mcpSub.RunID, "node_id": "step2", "agent_id": "a1"})

	_ = callCLI("node_complete", map[string]any{
		"run_id": cliSub.RunID, "node_id": "step2", "lease_id": cliC2.LeaseID,
		"state_updates": map[string]any{"items": []string{"beta"}, "count": 2},
	})
	_ = callToolJSON[engine.NodeCompleteResponse](t, session, "node_complete", map[string]any{
		"run_id": mcpSub.RunID, "node_id": "step2", "lease_id": mcpC2.LeaseID,
		"state_updates": map[string]any{"items": []string{"beta"}, "count": 2},
	})

	cliStatus, _ := svcCLI.GraphStatus(context.Background(), engine.GraphStatusRequest{RunID: cliSub.RunID})
	mcpStatus, _ := svcMCP.GraphStatus(context.Background(), engine.GraphStatusRequest{RunID: mcpSub.RunID})

	if cliStatus.Status != mcpStatus.Status ||
		!reflect.DeepEqual(cliStatus.Counts, mcpStatus.Counts) ||
		!reflect.DeepEqual(cliStatus.State, mcpStatus.State) ||
		cliStatus.Revision != mcpStatus.Revision ||
		cliStatus.TotalSteps != mcpStatus.TotalSteps {
		t.Fatalf("final status parity mismatch:\nCLI: %+v\nMCP: %+v", cliStatus, mcpStatus)
	}

	cliEv, _ := svcCLI.GraphEvents(context.Background(), engine.GraphEventsRequest{RunID: cliSub.RunID})
	mcpEv, _ := svcMCP.GraphEvents(context.Background(), engine.GraphEventsRequest{RunID: mcpSub.RunID})
	if len(cliEv.Events) != len(mcpEv.Events) {
		t.Fatalf("event count mismatch: CLI=%d MCP=%d", len(cliEv.Events), len(mcpEv.Events))
	}
	for i := range cliEv.Events {
		if cliEv.Events[i].EventType != mcpEv.Events[i].EventType || cliEv.Events[i].NodeID != mcpEv.Events[i].NodeID {
			t.Fatalf("event[%d] mismatch: CLI=%+v MCP=%+v", i, cliEv.Events[i], mcpEv.Events[i])
		}
	}
}

func TestMCPIsolationPolicyTaintAndStateRedaction(t *testing.T) {
	srv, _ := newTestMCPServer(t, nil)
	session := connectStdioClient(t, srv)

	// Bypassing required_cut_sets rejected over MCP with ERR_ISOLATION_VIOLATION.
	callToolExpectError(t, session, "graph_submit", map[string]any{
		"graph_id": "bad-cut",
		"title":    "Bypass Firewall",
		"isolation_policy": map[string]any{
			"disjoint_session_compartments": [][]string{{"room_a", "room_b"}},
			"required_cut_sets":             []map[string]any{{"from": "room_a", "to": "room_b", "via": "firewall"}},
		},
		"nodes": []map[string]any{
			{"id": "a", "kind": "task", "title": "A", "compartment": "room_a"},
			{"id": "b", "kind": "task", "title": "B", "compartment": "room_b"},
		},
		"edges": []map[string]any{
			{"from": "a", "to": "b", "kind": "depends_on"},
		},
	}, engine.ErrIsolationViolation)

	// Valid clean-room graph: room_a -> firewall -> room_b with reads_state / writes_state.
	sub := callToolJSON[engine.GraphSubmitResponse](t, session, "graph_submit", map[string]any{
		"graph_id": "clean-room",
		"title":    "Clean Room Isolation",
		"state_schema": map[string]any{
			"room_a_raw":   map[string]any{"type": "string", "reducer": "replace", "default": "raw-secret"},
			"room_b_clean": map[string]any{"type": "string", "reducer": "replace", "default": "clean-spec"},
		},
		"isolation_policy": map[string]any{
			"disjoint_session_compartments": [][]string{{"room_a", "room_b"}},
			"required_cut_sets":             []map[string]any{{"from": "room_a", "to": "room_b", "via": "firewall"}},
		},
		"nodes": []map[string]any{
			{
				"id":           "analyze",
				"kind":         "task",
				"title":        "Room A Analyze",
				"compartment":  "room_a",
				"reads_state":  []string{"room_a_raw"},
				"writes_state": []string{"room_a_raw"},
			},
			{
				"id":           "sanitize",
				"kind":         "task",
				"title":        "Firewall Sanitize",
				"compartment":  "firewall",
				"reads_state":  []string{"room_a_raw", "room_b_clean"},
				"writes_state": []string{"room_b_clean"},
			},
			{
				"id":           "implement",
				"kind":         "task",
				"title":        "Room B Implement",
				"compartment":  "room_b",
				"reads_state":  []string{"room_b_clean"},
				"writes_state": []string{"room_b_clean"},
			},
		},
		"edges": []map[string]any{
			{"from": "analyze", "to": "sanitize", "kind": "depends_on"},
			{"from": "sanitize", "to": "implement", "kind": "depends_on"},
		},
	})

	// Claim and complete room_a with session_a.
	cA := callToolJSON[engine.NodeClaimResponse](t, session, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "analyze",
		"agent_id":   "worker-a",
		"session_id": "sess-alpha",
	})
	if _, leaked := cA.Context.StateSlice["room_b_clean"]; leaked {
		t.Fatalf("expected room_b_clean redacted from room_a state_slice: %+v", cA.Context.StateSlice)
	}
	// Attempting to write disallowed key rejected with ERR_ISOLATION_VIOLATION.
	callToolExpectError(t, session, "node_complete", map[string]any{
		"run_id":        sub.RunID,
		"node_id":       "analyze",
		"lease_id":      cA.LeaseID,
		"state_updates": map[string]any{"room_b_clean": "illegal-write"},
	}, engine.ErrIsolationViolation)

	_ = callToolJSON[engine.NodeCompleteResponse](t, session, "node_complete", map[string]any{
		"run_id":        sub.RunID,
		"node_id":       "analyze",
		"lease_id":      cA.LeaseID,
		"state_updates": map[string]any{"room_a_raw": "disassembly-notes"},
	})

	// Firewall node runs cleanly.
	cFW := callToolJSON[engine.NodeClaimResponse](t, session, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "sanitize",
		"agent_id":   "worker-fw",
		"session_id": "sess-fw",
	})
	_ = callToolJSON[engine.NodeCompleteResponse](t, session, "node_complete", map[string]any{
		"run_id":        sub.RunID,
		"node_id":       "sanitize",
		"lease_id":      cFW.LeaseID,
		"state_updates": map[string]any{"room_b_clean": "sanitized-behavior-spec"},
	})

	// Tainted session_alpha from room_a MUST be hard-rejected from claiming room_b!
	callToolExpectError(t, session, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "implement",
		"agent_id":   "worker-a",
		"session_id": "sess-alpha",
	}, engine.ErrCleanRoomTaintViolation)

	// Fresh session_beta claims room_b and receives ONLY room_b_clean (room_a_raw redacted).
	cB := callToolJSON[engine.NodeClaimResponse](t, session, "node_claim", map[string]any{
		"run_id":     sub.RunID,
		"node_id":    "implement",
		"agent_id":   "worker-b",
		"session_id": "sess-beta",
	})
	if _, leaked := cB.Context.StateSlice["room_a_raw"]; leaked {
		t.Fatalf("room_a_raw leaked into room_b state_slice: %+v", cB.Context.StateSlice)
	}
	if cB.Context.StateSlice["room_b_clean"] != "sanitized-behavior-spec" {
		t.Fatalf("unexpected room_b state_slice: %+v", cB.Context.StateSlice)
	}
}

func TestMCPToolSchemasExposeLockedTopologyAndValidatorsAndEnforceLock(t *testing.T) {
	srv, _ := newTestMCPServer(t, nil)
	session := connectStdioClient(t, srv)

	toolsResp, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var submitTool *sdkmcp.Tool
	for _, tool := range toolsResp.Tools {
		if tool.Name == "graph_submit" {
			submitTool = tool
			break
		}
	}
	if submitTool == nil {
		t.Fatalf("graph_submit not found in tools/list")
	}
	schemaBytes, err := json.Marshal(submitTool.InputSchema)
	if err != nil {
		t.Fatalf("marshal InputSchema: %v", err)
	}
	schemaStr := string(schemaBytes)
	for _, token := range []string{"locked_topology", "validators", "file_contains", "timeout_seconds"} {
		if !strings.Contains(schemaStr, token) {
			t.Fatalf("graph_submit InputSchema missing %q: %s", token, schemaStr)
		}
	}

	sub := callToolJSON[engine.GraphSubmitResponse](t, session, "graph_submit", map[string]any{
		"graph_id":        "mcp-locked",
		"title":           "MCP Locked Topology",
		"locked_topology": true,
		"nodes": []map[string]any{
			{"id": "t1", "kind": "task", "title": "Task 1"},
		},
		"edges": []map[string]any{},
	})
	if !sub.LockedTopology {
		t.Fatalf("LockedTopology = false, want true")
	}

	callToolExpectError(t, session, "graph_patch", map[string]any{
		"run_id": sub.RunID,
		"operations": []map[string]any{
			{"op": "add_node", "payload": map[string]any{"id": "t2", "kind": "task", "title": "T2"}},
		},
	}, engine.ErrTopologyLocked)
}

func jsonNumber(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
