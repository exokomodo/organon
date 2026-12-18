package hub

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/exokomodo/organon/internal/engine"
	"github.com/exokomodo/organon/internal/paths"
)

const (
	defaultSweepInterval   = 5 * time.Second
	defaultSSEPollInterval = 1 * time.Second
	defaultSSEKeepAlive    = 15 * time.Second
)

// ServerOptions configures the local Organon hub HTTP/SSE daemon.
type ServerOptions struct {
	Paths           paths.ResolvedPaths
	Port            int
	Version         string
	IdleTimeout     time.Duration
	SweepInterval   time.Duration
	SSEPollInterval time.Duration
	SSEKeepAlive    time.Duration
	MCPHandler      http.Handler
	Token           string
}

// Server runs the local Organon hub HTTP API, SSE event broker, Unix socket notify listener,
// background lease sweeper, and optional idle auto-shutdown timer.
type Server struct {
	svc    *engine.Service
	opts   ServerOptions
	broker *Broker
	info   Info

	httpLn  net.Listener
	unixLn  net.Listener
	httpSrv *http.Server
	unixSrv *http.Server

	bgCancel     context.CancelFunc
	wg           sync.WaitGroup
	lastActivity atomic.Int64
	stopOnce     sync.Once
	stoppingCh   chan struct{}
	doneCh       chan struct{}
}

// NewServer constructs an unstarted hub Server backed by svc.
func NewServer(svc *engine.Service, opts ServerOptions) (*Server, error) {
	if svc == nil {
		return nil, errors.New("engine service must not be nil")
	}
	if opts.SweepInterval <= 0 {
		opts.SweepInterval = defaultSweepInterval
	}
	if opts.SSEPollInterval <= 0 {
		opts.SSEPollInterval = defaultSSEPollInterval
	}
	if opts.SSEKeepAlive <= 0 {
		opts.SSEKeepAlive = defaultSSEKeepAlive
	}
	if strings.TrimSpace(opts.Version) == "" {
		opts.Version = "0.1.0-dev"
	}

	token := strings.TrimSpace(opts.Token)
	if token == "" {
		var err error
		token, err = GenerateToken()
		if err != nil {
			return nil, err
		}
	}

	s := &Server{
		svc:    svc,
		opts:   opts,
		broker: NewBroker(),
		info: Info{
			PID:     os.Getpid(),
			Token:   token,
			DBPath:  opts.Paths.DBPath,
			Version: opts.Version,
		},
		stoppingCh: make(chan struct{}),
		doneCh:     make(chan struct{}),
	}
	s.touchActivity()
	return s, nil
}

// Info returns the hub's active runtime metadata (populated once Start succeeds).
func (s *Server) Info() Info {
	return s.info
}

// Broker returns the hub's in-memory SSE event broker.
func (s *Server) Broker() *Broker {
	return s.broker
}

// Done is closed when the hub finishes shutting down.
func (s *Server) Done() <-chan struct{} {
	return s.doneCh
}

// Start binds loopback HTTP (and Unix socket when available), writes hub.json atomically,
// and launches the HTTP server, background lease sweeper, and optional idle watcher.
func (s *Server) Start(ctx context.Context) error {
	ln, port, err := listenLoopback(s.opts.Port)
	if err != nil {
		return err
	}
	s.httpLn = ln
	s.info.Port = port
	s.info.BaseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
	s.info.StartedAt = time.Now().UTC().Format(time.RFC3339Nano)

	if canUseUnixSocket(s.opts.Paths.HubSocket) {
		if uln, uErr := listenUnixSocket(s.opts.Paths.HubSocket); uErr == nil {
			s.unixLn = uln
			s.info.SocketPath = s.opts.Paths.HubSocket
		}
	}

	s.svc.SetVisualizer(s.info.BaseURL, s.info.Token)
	s.svc.SetOnEvent(func(runID string, seq int64) {
		s.touchActivity()
		s.broker.Notify(runID, seq)
	})

	handler := s.routes()
	s.httpSrv = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	if s.unixLn != nil {
		s.unixSrv = &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
		}
	}

	bgCtx, cancel := context.WithCancel(ctx)
	s.bgCancel = cancel

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		_ = s.httpSrv.Serve(s.httpLn)
	}()

	if s.unixLn != nil && s.unixSrv != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			_ = s.unixSrv.Serve(s.unixLn)
		}()
	}

	if s.opts.Paths.HubJSON != "" {
		if err := WriteInfoAtomic(s.opts.Paths.HubJSON, s.info); err != nil {
			_ = s.Shutdown(context.Background())
			return err
		}
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runLeaseSweeper(bgCtx)
	}()

	if s.opts.IdleTimeout > 0 {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runIdleWatcher(bgCtx)
		}()
	}

	// Automatically shut down if the parent context is canceled.
	go func() {
		select {
		case <-ctx.Done():
			shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer shutCancel()
			_ = s.Shutdown(shutCtx)
		case <-s.stoppingCh:
		}
	}()

	return nil
}

// Shutdown gracefully stops HTTP/Unix listeners, background workers, and cleans up hub.json/hub.sock.
func (s *Server) Shutdown(ctx context.Context) error {
	var shutErr error
	s.stopOnce.Do(func() {
		defer close(s.doneCh)
		if s.bgCancel != nil {
			s.bgCancel()
		}
		// Close stoppingCh before httpSrv.Shutdown so active SSE streams exit promptly.
		close(s.stoppingCh)

		if s.httpSrv != nil {
			if err := s.httpSrv.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
				shutErr = err
			}
		}
		if s.unixSrv != nil {
			if err := s.unixSrv.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) && shutErr == nil {
				shutErr = err
			}
		}
		s.wg.Wait()

		s.cleanupFiles()
	})
	return shutErr
}

func (s *Server) cleanupFiles() {
	if s.opts.Paths.HubJSON != "" {
		if existing, err := ReadInfo(s.opts.Paths.HubJSON); err == nil && existing.PID == s.info.PID {
			_ = os.Remove(s.opts.Paths.HubJSON)
		}
	}
	if s.info.SocketPath != "" {
		_ = os.Remove(s.info.SocketPath)
	}
}

func (s *Server) touchActivity() {
	s.lastActivity.Store(time.Now().UTC().UnixNano())
}

func (s *Server) runLeaseSweeper(ctx context.Context) {
	ticker := time.NewTicker(s.opts.SweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			swept, err := s.svc.SweepAllExpiredLeases(ctx)
			if err != nil || len(swept) == 0 {
				continue
			}
			s.touchActivity()
			for _, ev := range swept {
				s.broker.Notify(ev.RunID, ev.EventSeq)
			}
		}
	}
}

func (s *Server) runIdleWatcher(ctx context.Context) {
	checkEvery := min(s.opts.IdleTimeout/4, 5*time.Second)
	if checkEvery < 50*time.Millisecond {
		checkEvery = 50 * time.Millisecond
	}
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			last := time.Unix(0, s.lastActivity.Load())
			if time.Since(last) < s.opts.IdleTimeout {
				continue
			}
			if s.broker.ClientCount() > 0 {
				continue
			}
			active, err := s.svc.HasInProgressNodes(ctx)
			if err != nil || active {
				continue
			}
			go func() {
				shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = s.Shutdown(shutCtx)
			}()
			return
		}
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /{$}", s.handleLandingPage)
	mux.HandleFunc("GET /runs/{run_id}", s.handleLandingPage)

	mux.HandleFunc("GET /api/runs", s.handleListRuns)
	mux.HandleFunc("GET /api/runs/{run_id}", s.handleGetRun)
	mux.HandleFunc("GET /api/runs/{run_id}/nodes/{node_id}", s.handleGetNodeDetail)
	mux.HandleFunc("GET /api/runs/{run_id}/stream", s.handleRunStream)
	mux.HandleFunc("GET /api/runs/{run_id}/events", s.handleRunEvents)
	mux.HandleFunc("GET /api/runs/{run_id}/checkpoints", s.handleListCheckpoints)

	mux.Handle("POST /api/runs/{run_id}/gates/{gate_id}/resolve", s.requireCSRF(http.HandlerFunc(s.handleGateResolve)))
	mux.Handle("POST /api/runs/{run_id}/nodes/{node_id}/override", s.requireCSRF(http.HandlerFunc(s.handleNodeOverride)))
	mux.Handle("POST /api/runs/{run_id}/pause", s.requireCSRF(http.HandlerFunc(s.handleRunPause)))
	mux.Handle("POST /api/runs/{run_id}/resume", s.requireCSRF(http.HandlerFunc(s.handleRunResume)))
	mux.Handle("POST /api/runs/{run_id}/rollback", s.requireCSRF(http.HandlerFunc(s.handleRunRollback)))
	mux.Handle("POST /internal/notify", s.requireCSRF(http.HandlerFunc(s.handleInternalNotify)))

	if s.opts.MCPHandler != nil {
		mux.Handle("/mcp", s.opts.MCPHandler)
		mux.Handle("/mcp/", s.opts.MCPHandler)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			s.touchActivity()
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if !isLoopbackOrigin(origin) {
				writeJSONError(w, http.StatusForbidden, engine.NewError(
					engine.ErrIsolationViolation,
					fmt.Sprintf("cross-origin request from %q rejected", origin),
					map[string]any{"origin": origin},
				))
				return
			}
		}

		got := r.Header.Get(TokenHeader)
		if len(got) != len(s.info.Token) || subtle.ConstantTimeCompare([]byte(got), []byte(s.info.Token)) != 1 {
			writeJSONError(w, http.StatusForbidden, engine.NewError(
				engine.ErrIsolationViolation,
				"missing or invalid X-Organon-Token header",
				nil,
			))
			return
		}

		next.ServeHTTP(w, r)
	})
}

func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, HealthResponse{
		Status:           "ok",
		PID:              s.info.PID,
		Port:             s.info.Port,
		DBPath:           s.info.DBPath,
		Version:          s.info.Version,
		StartedAt:        s.info.StartedAt,
		ActiveSSEClients: s.broker.ClientCount(),
	})
}

func (s *Server) handleLandingPage(w http.ResponseWriter, r *http.Request) {
	runs, err := s.svc.ListRuns(r.Context())
	if err != nil {
		writeEngineError(w, err)
		return
	}

	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\">")
	b.WriteString("<title>Organon Local Hub</title>")
	b.WriteString("<style>body{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;max-width:900px;margin:2rem auto;padding:0 1rem;background:#0f172a;color:#e2e8f0}a{color:#38bdf8}code{background:#1e293b;padding:.15rem .35rem;border-radius:4px}table{width:100%;border-collapse:collapse;margin-top:1rem}th,td{border-bottom:1px solid #334155;text-align:left;padding:.5rem}</style>")
	b.WriteString("</head><body>")
	b.WriteString("<h1>Organon Local Hub</h1>")
	fmt.Fprintf(&b, "<p>PID <code>%d</code> &middot; Version <code>%s</code> &middot; DB <code>%s</code> &middot; <a href=\"/healthz\">/healthz</a> &middot; <a href=\"/api/runs\">/api/runs</a></p>",
		s.info.PID, html.EscapeString(s.info.Version), html.EscapeString(s.info.DBPath))
	b.WriteString("<p>Status placeholder page until Phase 3 embeds the interactive TypeScript graph visualizer.</p>")

	if len(runs) == 0 {
		b.WriteString("<p>No runs recorded yet.</p>")
	} else {
		b.WriteString("<table><thead><tr><th>Run ID</th><th>Title</th><th>Status</th><th>Rev</th><th>API</th><th>SSE</th></tr></thead><tbody>")
		for _, run := range runs {
			escID := html.EscapeString(run.RunID)
			pathID := url.PathEscape(run.RunID)
			fmt.Fprintf(&b, "<tr><td><code>%s</code></td><td>%s</td><td><code>%s</code></td><td>%d</td><td><a href=\"/api/runs/%s\">JSON</a></td><td><a href=\"/api/runs/%s/stream\">Stream</a></td></tr>",
				escID, html.EscapeString(run.Title), html.EscapeString(run.Status), run.Revision, pathID, pathID)
		}
		b.WriteString("</tbody></table>")
	}
	b.WriteString("</body></html>\n")

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, b.String())
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.svc.ListRuns(r.Context())
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("run_id")
	status, err := s.svc.GraphStatus(r.Context(), engine.GraphStatusRequest{RunID: runID})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleGetNodeDetail(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("run_id")
	nodeID := r.PathValue("node_id")
	detail, err := s.svc.GetNodeDetail(r.Context(), runID, nodeID)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleRunEvents(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("run_id")
	q := r.URL.Query()

	var afterSeq int64
	if raw := strings.TrimSpace(q.Get("after_seq")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			writeJSONError(w, http.StatusBadRequest, engine.NewError(engine.ErrInvalidSchema, fmt.Sprintf("invalid after_seq %q", raw), nil))
			return
		}
		afterSeq = v
	}

	limit := 100
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			writeJSONError(w, http.StatusBadRequest, engine.NewError(engine.ErrInvalidSchema, fmt.Sprintf("invalid limit %q", raw), nil))
			return
		}
		limit = v
	}

	var eventTypes []string
	for _, raw := range q["event_types"] {
		for _, part := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				eventTypes = append(eventTypes, trimmed)
			}
		}
	}

	resp, err := s.svc.GraphEvents(r.Context(), engine.GraphEventsRequest{
		RunID:      runID,
		AfterSeq:   afterSeq,
		Limit:      limit,
		NodeID:     strings.TrimSpace(q.Get("node_id")),
		EventTypes: eventTypes,
	})
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListCheckpoints(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("run_id")
	checkpoints, err := s.svc.ListCheckpoints(r.Context(), runID)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":      runID,
		"checkpoints": checkpoints,
	})
}

func (s *Server) handleRunStream(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("run_id")

	// Validate the run exists before committing SSE headers.
	if _, err := s.svc.GetRunState(r.Context(), runID); err != nil {
		writeEngineError(w, err)
		return
	}

	var cursor int64
	if raw := strings.TrimSpace(r.URL.Query().Get("after_seq")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			writeJSONError(w, http.StatusBadRequest, engine.NewError(engine.ErrInvalidSchema, fmt.Sprintf("invalid after_seq %q", raw), nil))
			return
		}
		cursor = v
	}
	if raw := strings.TrimSpace(r.Header.Get("Last-Event-ID")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v >= 0 {
			cursor = v
		}
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, engine.NewError(engine.ErrInvalidSchema, "streaming unsupported by response writer", nil))
		return
	}

	// Subscribe BEFORE initial replay so no transition can be missed between replay and live stream.
	subCh, unsub := s.broker.Subscribe(runID)
	defer unsub()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	flushEvents := func() bool {
		for {
			evResp, err := s.svc.GraphEvents(r.Context(), engine.GraphEventsRequest{
				RunID:    runID,
				AfterSeq: cursor,
				Limit:    500,
			})
			if err != nil {
				return false
			}
			for _, ev := range evResp.Events {
				raw, mErr := json.Marshal(ev)
				if mErr != nil {
					continue
				}
				if _, wErr := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.EventType, raw); wErr != nil {
					return false
				}
				if ev.Seq > cursor {
					cursor = ev.Seq
				}
			}
			if len(evResp.Events) > 0 {
				flusher.Flush()
			}
			if !evResp.HasMore {
				return true
			}
		}
	}

	if !flushEvents() {
		return
	}

	pollTicker := time.NewTicker(s.opts.SSEPollInterval)
	defer pollTicker.Stop()
	keepAliveTicker := time.NewTicker(s.opts.SSEKeepAlive)
	defer keepAliveTicker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.stoppingCh:
			return
		case <-subCh:
			if !flushEvents() {
				return
			}
		case <-pollTicker.C:
			if !flushEvents() {
				return
			}
		case <-keepAliveTicker.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handleGateResolve(w http.ResponseWriter, r *http.Request) {
	var req engine.GateResolveRequest
	if err := decodeJSONBody(r, &req, false); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	req.RunID = r.PathValue("run_id")
	req.GateID = r.PathValue("gate_id")

	resp, err := s.svc.GateResolve(r.Context(), req)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleNodeOverride(w http.ResponseWriter, r *http.Request) {
	var req engine.OverrideNodeRequest
	if err := decodeJSONBody(r, &req, false); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	req.RunID = r.PathValue("run_id")
	req.NodeID = r.PathValue("node_id")

	resp, err := s.svc.OverrideNode(r.Context(), req)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRunPause(w http.ResponseWriter, r *http.Request) {
	var req engine.SetRunPausedRequest
	if err := decodeJSONBody(r, &req, true); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	req.RunID = r.PathValue("run_id")
	req.Paused = true

	resp, err := s.svc.SetRunPaused(r.Context(), req)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRunResume(w http.ResponseWriter, r *http.Request) {
	var req engine.SetRunPausedRequest
	if err := decodeJSONBody(r, &req, true); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	req.RunID = r.PathValue("run_id")
	req.Paused = false

	resp, err := s.svc.SetRunPaused(r.Context(), req)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRunRollback(w http.ResponseWriter, r *http.Request) {
	var req engine.GraphRollbackRequest
	if err := decodeJSONBody(r, &req, false); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	req.RunID = r.PathValue("run_id")

	resp, err := s.svc.GraphRollback(r.Context(), req)
	if err != nil {
		writeEngineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleInternalNotify(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		RunID    string `json:"run_id"`
		EventSeq int64  `json:"event_seq"`
	}
	if err := decodeJSONBody(r, &payload, false); err != nil {
		writeJSONError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(payload.RunID) == "" {
		writeJSONError(w, http.StatusBadRequest, engine.NewError(engine.ErrInvalidSchema, "run_id is required", nil))
		return
	}
	s.broker.Notify(payload.RunID, payload.EventSeq)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func listenLoopback(port int) (net.Listener, int, error) {
	if port < 0 || port > 65535 {
		return nil, 0, fmt.Errorf("invalid port %d", port)
	}
	var (
		ln  net.Listener
		err error
	)
	if port == 0 {
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", DefaultPort))
		if err != nil {
			ln, err = net.Listen("tcp", "127.0.0.1:0")
		}
	} else {
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	}
	if err != nil {
		return nil, 0, fmt.Errorf("listen loopback tcp: %w", err)
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return nil, 0, errors.New("unexpected non-TCP loopback listener address")
	}
	return ln, tcpAddr.Port, nil
}

func decodeJSONBody(r *http.Request, dst any, allowEmpty bool) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return engine.NewError(engine.ErrInvalidSchema, fmt.Sprintf("read request body: %v", err), nil)
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		if allowEmpty {
			return nil
		}
		return engine.NewError(engine.ErrInvalidSchema, "request body is required", nil)
	}
	if err := json.Unmarshal([]byte(trimmed), dst); err != nil {
		return engine.NewError(engine.ErrInvalidSchema, fmt.Sprintf("decode JSON body: %v", err), nil)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, engine.EnvelopeFromError(err))
}

func writeEngineError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if engErr, ok := engine.AsError(err); ok {
		switch engErr.Code {
		case engine.ErrNotFound:
			status = http.StatusNotFound
		case engine.ErrIsolationViolation, engine.ErrCleanRoomTaintViolation:
			status = http.StatusForbidden
		case engine.ErrRevisionConflict,
			engine.ErrNodeNotReady,
			engine.ErrLeaseExpired,
			engine.ErrLeaseMismatch,
			engine.ErrStateConflict,
			engine.ErrCycleBudgetExhausted,
			engine.ErrGateOpen:
			status = http.StatusConflict
		default:
			status = http.StatusBadRequest
		}
	}
	writeJSONError(w, status, err)
}
