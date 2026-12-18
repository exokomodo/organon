package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/exokomodo/organon/internal/engine"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Options configures the Organon MCP server.
type Options struct {
	Version  string
	OnMutate func(runID string, eventSeq int64)
}

// Server exposes Organon's engine service over the Model Context Protocol.
type Server struct {
	svc  *engine.Service
	opts Options
	sdk  *sdkmcp.Server
}

// New constructs an Organon MCP server registering all 15 tools and 5 read-only resources.
func New(svc *engine.Service, opts Options) *Server {
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = "0.1.0-dev"
	}

	s := &Server{
		svc:  svc,
		opts: opts,
		sdk: sdkmcp.NewServer(&sdkmcp.Implementation{
			Name:    "organon",
			Version: ver,
		}, nil),
	}

	s.registerTools()
	s.registerResources()
	return s
}

func (s *Server) registerTools() {
	for _, def := range toolDefinitions() {
		d := def
		s.sdk.AddTool(&sdkmcp.Tool{
			Name:        d.name,
			Description: d.description,
			InputSchema: d.inputSchema,
		}, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			return s.handleToolCall(ctx, d, req)
		})
	}
}

func (s *Server) handleToolCall(ctx context.Context, def toolDefinition, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
	var rawArgs []byte
	if req != nil && req.Params != nil {
		rawArgs = req.Params.Arguments
	}

	result, err := s.svc.DispatchJSON(ctx, def.name, rawArgs)
	if err != nil {
		env := engine.EnvelopeFromError(err)
		raw, _ := json.Marshal(env)
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{
				&sdkmcp.TextContent{Text: string(raw)},
			},
			IsError: true,
		}, nil
	}

	if def.mutating && s.opts.OnMutate != nil {
		s.notifyMutation(ctx, rawArgs, result)
	}

	raw, err := json.Marshal(result)
	if err != nil {
		env := engine.EnvelopeFromError(engine.NewError(engine.ErrInvalidSchema, fmt.Sprintf("encode %s result: %v", def.name, err), nil))
		errRaw, _ := json.Marshal(env)
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{
				&sdkmcp.TextContent{Text: string(errRaw)},
			},
			IsError: true,
		}, nil
	}

	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: string(raw)},
		},
	}, nil
}

func (s *Server) notifyMutation(ctx context.Context, rawArgs []byte, result any) {
	runID, seq := extractRunAndSeq(rawArgs, result)
	if runID == "" {
		return
	}
	if seq <= 0 {
		if latest, err := s.svc.LatestEventSeq(ctx, runID); err == nil {
			seq = latest
		}
	}
	s.opts.OnMutate(runID, seq)
}

func extractRunAndSeq(rawArgs []byte, result any) (string, int64) {
	var runID string
	var seq int64

	switch r := result.(type) {
	case *engine.GraphSubmitResponse:
		runID = r.RunID
	case *engine.GraphMutationResponse:
		runID = r.RunID
	case *engine.NodeClaimResponse:
		runID = r.RunID
	case *engine.NodeProgressResponse:
		seq = r.EventSeq
	case *engine.NodeCompleteResponse:
		runID = r.RunID
		seq = r.EventSeq
	case *engine.NodeFailResponse:
		runID = r.RunID
		seq = r.EventSeq
	case *engine.GateResolveResponse:
		seq = r.EventSeq
	case *engine.GraphCheckpointResponse:
		runID = r.RunID
		seq = r.EventSeq
	case *engine.GraphRollbackResponse:
		runID = r.RestoredRunID
		if runID == "" {
			runID = r.RunID
		}
	}

	if runID == "" && len(rawArgs) > 0 {
		var in struct {
			RunID string `json:"run_id"`
		}
		if err := json.Unmarshal(rawArgs, &in); err == nil {
			runID = in.RunID
		}
	}
	return runID, seq
}

func (s *Server) registerResources() {
	// 1. organon://runs
	s.sdk.AddResource(&sdkmcp.Resource{
		URI:         "organon://runs",
		Name:        "runs",
		Title:       "Organon Runs",
		Description: "List active and historical work-graph runs in the current SQLite database.",
		MIMEType:    "application/json",
	}, s.handleRunsResource)

	// 2. organon://runs/{run_id}/summary
	s.sdk.AddResourceTemplate(&sdkmcp.ResourceTemplate{
		URITemplate: "organon://runs/{run_id}/summary",
		Name:        "run_summary",
		Title:       "Run Summary Digest",
		Description: "Concise Markdown and JSON status digest ideal for re-hydrating agent context.",
		MIMEType:    "text/markdown",
	}, s.handleRunSummaryResource)

	// 3. organon://runs/{run_id}/nodes/{node_id}
	s.sdk.AddResourceTemplate(&sdkmcp.ResourceTemplate{
		URITemplate: "organon://runs/{run_id}/nodes/{node_id}",
		Name:        "node_detail",
		Title:       "Node Detail",
		Description: "Full node definition, attempt history, progress logs, artifacts, and failure context.",
		MIMEType:    "application/json",
	}, s.handleNodeDetailResource)

	// 4. organon://runs/{run_id}/state
	s.sdk.AddResourceTemplate(&sdkmcp.ResourceTemplate{
		URITemplate: "organon://runs/{run_id}/state",
		Name:        "run_state",
		Title:       "Run Shared State",
		Description: "Current materialized shared state and state_schema reducer definitions.",
		MIMEType:    "application/json",
	}, s.handleRunStateResource)

	// 5. organon://runs/{run_id}/events (with optional ?after_seq={n}&limit={m})
	s.sdk.AddResourceTemplate(&sdkmcp.ResourceTemplate{
		URITemplate: "organon://runs/{run_id}/events{?after_seq,limit}",
		Name:        "run_events",
		Title:       "Run Event Log",
		Description: "Append-only audit event log for a run, supporting optional ?after_seq={n} cursor pagination.",
		MIMEType:    "application/json",
	}, s.handleRunEventsResource)
}

func (s *Server) handleRunsResource(ctx context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	runs, err := s.svc.ListRuns(ctx)
	if err != nil {
		return nil, mapResourceError(req.Params.URI, err)
	}
	return jsonResourceResult(req.Params.URI, map[string]any{"runs": runs})
}

func (s *Server) handleRunSummaryResource(ctx context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	segs, _, err := parseRunResourceURI(req.Params.URI)
	if err != nil || len(segs) != 2 || segs[1] != "summary" {
		return nil, sdkmcp.ResourceNotFoundError(req.Params.URI)
	}
	runID := segs[0]

	status, err := s.svc.GraphStatus(ctx, engine.GraphStatusRequest{RunID: runID})
	if err != nil {
		return nil, mapResourceError(req.Params.URI, err)
	}

	md := renderRunSummaryMarkdown(status)
	return &sdkmcp.ReadResourceResult{
		Contents: []*sdkmcp.ResourceContents{
			{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     md,
			},
		},
	}, nil
}

func (s *Server) handleNodeDetailResource(ctx context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	segs, _, err := parseRunResourceURI(req.Params.URI)
	if err != nil || len(segs) != 3 || segs[1] != "nodes" {
		return nil, sdkmcp.ResourceNotFoundError(req.Params.URI)
	}
	runID, nodeID := segs[0], segs[2]

	detail, err := s.svc.GetNodeDetail(ctx, runID, nodeID)
	if err != nil {
		return nil, mapResourceError(req.Params.URI, err)
	}
	return jsonResourceResult(req.Params.URI, detail)
}

func (s *Server) handleRunStateResource(ctx context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	segs, _, err := parseRunResourceURI(req.Params.URI)
	if err != nil || len(segs) != 2 || segs[1] != "state" {
		return nil, sdkmcp.ResourceNotFoundError(req.Params.URI)
	}
	runID := segs[0]

	st, err := s.svc.GetRunState(ctx, runID)
	if err != nil {
		return nil, mapResourceError(req.Params.URI, err)
	}
	return jsonResourceResult(req.Params.URI, st)
}

func (s *Server) handleRunEventsResource(ctx context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	segs, query, err := parseRunResourceURI(req.Params.URI)
	if err != nil || len(segs) != 2 || segs[1] != "events" {
		return nil, sdkmcp.ResourceNotFoundError(req.Params.URI)
	}
	runID := segs[0]

	var afterSeq int64
	if raw := strings.TrimSpace(query.Get("after_seq")); raw != "" {
		parsed, pErr := strconv.ParseInt(raw, 10, 64)
		if pErr != nil || parsed < 0 {
			return nil, fmt.Errorf("invalid after_seq %q", raw)
		}
		afterSeq = parsed
	}
	limit := 100
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		parsed, pErr := strconv.Atoi(raw)
		if pErr != nil || parsed < 1 {
			return nil, fmt.Errorf("invalid limit %q", raw)
		}
		limit = parsed
	}

	evResp, err := s.svc.GraphEvents(ctx, engine.GraphEventsRequest{
		RunID:    runID,
		AfterSeq: afterSeq,
		Limit:    limit,
	})
	if err != nil {
		return nil, mapResourceError(req.Params.URI, err)
	}
	return jsonResourceResult(req.Params.URI, evResp)
}

func parseRunResourceURI(rawURI string) ([]string, url.Values, error) {
	u, err := url.Parse(rawURI)
	if err != nil {
		return nil, nil, err
	}
	if u.Scheme != "organon" || u.Host != "runs" {
		return nil, nil, fmt.Errorf("unexpected resource uri %q", rawURI)
	}
	trimmed := strings.TrimPrefix(u.Path, "/")
	if trimmed == "" {
		return nil, u.Query(), nil
	}
	parts := strings.Split(trimmed, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		decoded, decErr := url.PathUnescape(p)
		if decErr != nil {
			decoded = p
		}
		out = append(out, decoded)
	}
	return out, u.Query(), nil
}

func jsonResourceResult(uri string, payload any) (*sdkmcp.ReadResourceResult, error) {
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return &sdkmcp.ReadResourceResult{
		Contents: []*sdkmcp.ResourceContents{
			{
				URI:      uri,
				MIMEType: "application/json",
				Text:     string(raw),
			},
		},
	}, nil
}

func mapResourceError(uri string, err error) error {
	if engErr, ok := engine.AsError(err); ok && engErr.Code == engine.ErrNotFound {
		return sdkmcp.ResourceNotFoundError(uri)
	}
	return err
}

func renderRunSummaryMarkdown(st *engine.GraphStatusResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Organon Run Summary: %s (`%s`)\n\n", st.Title, st.RunID)
	fmt.Fprintf(&b, "- **Graph ID:** `%s`\n", st.GraphID)
	fmt.Fprintf(&b, "- **Status:** `%s` (revision `%d`, steps `%d/%d`)\n", st.Status, st.Revision, st.TotalSteps, st.MaxTotalSteps)
	if st.VisualizerURL != "" {
		fmt.Fprintf(&b, "- **Visualizer URL:** %s\n", st.VisualizerURL)
	}
	fmt.Fprintf(&b, "- **Node Counts:** pending=%d, ready=%d, in_progress=%d, blocked=%d, passed=%d, failed=%d, skipped=%d\n",
		st.Counts["pending"], st.Counts["ready"], st.Counts["in_progress"],
		st.Counts["blocked"], st.Counts["passed"], st.Counts["failed"], st.Counts["skipped"])

	if len(st.OpenGates) > 0 {
		b.WriteString("\n## Open Gates\n")
		for _, g := range st.OpenGates {
			fmt.Fprintf(&b, "- `%s` (node `%s`): %s\n", g.GateID, g.NodeID, g.Prompt)
		}
	}

	if len(st.ActiveCycles) > 0 {
		b.WriteString("\n## Cyclic Back-Edges\n")
		for _, c := range st.ActiveCycles {
			fmt.Fprintf(&b, "- `%s`: `%s` -> `%s` (%d/%d)\n", c.EdgeID, c.From, c.To, c.TraversalCount, c.MaxTraversals)
		}
	}

	if len(st.Nodes) > 0 {
		b.WriteString("\n## Active & Notable Nodes\n")
		for _, n := range st.Nodes {
			if n.Status == "ready" || n.Status == "in_progress" || n.Status == "blocked" || n.Status == "failed" {
				fmt.Fprintf(&b, "- `%s` [%s/%s]: %s (attempt %d/%d, %d%%)\n",
					n.ID, n.Kind, n.Status, n.Title, n.Attempt, n.MaxRetries, n.ProgressPercent)
			}
		}
	}

	digest := map[string]any{
		"run_id":          st.RunID,
		"graph_id":        st.GraphID,
		"title":           st.Title,
		"status":          st.Status,
		"revision":        st.Revision,
		"total_steps":     st.TotalSteps,
		"max_total_steps": st.MaxTotalSteps,
		"counts":          st.Counts,
		"open_gates":      st.OpenGates,
		"active_cycles":   st.ActiveCycles,
		"state":           st.State,
		"visualizer_url":  st.VisualizerURL,
	}
	raw, _ := json.MarshalIndent(digest, "", "  ")
	b.WriteString("\n## Structured Digest\n\n```json\n")
	b.Write(raw)
	b.WriteString("\n```\n")
	return b.String()
}
