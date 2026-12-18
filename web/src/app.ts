// Organon Live Cyclic Work-Graph Visualizer & HITL Control Plane SPA.
// Zero runtime dependencies — compiled to internal/web/dist/app.js.
// Copyright 2026 ExoKomodo (MIT-0).

import {
  ApiError,
  OrganonAPI,
  TOKEN_STORAGE_KEY,
  extractAndScrubStartupAuth,
} from "./api.ts";
import {
  computeCyclicLayout,
  computeHighlightSet,
  type LayoutOrientation,
  type LayoutResult,
  type PositionedNode,
  type RoutedBackEdge,
  type RoutedForwardEdge,
} from "./layout.ts";
import { RunStreamClient, type StreamConnectionState } from "./sse.ts";
import type {
  ArtifactView,
  CheckpointDetailView,
  CheckpointView,
  CriteriaResult,
  EventView,
  GateDecision,
  GateView,
  GraphStatusResponse,
  NodeDetailView,
  NodeKind,
  NodeStatus,
  NodeView,
  RunStateView,
  RunSummaryView,
  ValidatorResult,
  ValidatorSpec,
} from "./types.ts";

type DrawerTab = "node" | "gate" | "state" | "timeline";

interface ToastItem {
  id: number;
  kind: "success" | "error" | "info";
  message: string;
}

interface RollbackModalState {
  checkpoint: CheckpointView;
  mode: "in_place" | "fork";
  reason: string;
  submitting: boolean;
}

interface Viewport {
  x: number;
  y: number;
  scale: number;
}

const ALL_STATUSES: NodeStatus[] = [
  "pending",
  "ready",
  "in_progress",
  "blocked",
  "passed",
  "failed",
  "skipped",
];

const SVG_NS = "http://www.w3.org/2000/svg";

class OrganonApp {
  private readonly root: HTMLElement;
  private readonly api: OrganonAPI;
  private readonly stream: RunStreamClient;

  // Core data state
  private runs: RunSummaryView[] = [];
  private activeRunId: string | null = null;
  private runStatus: GraphStatusResponse | null = null;
  private runState: RunStateView | null = null;
  private events: EventView[] = [];
  private checkpoints: CheckpointView[] = [];
  private selectedNodeDetail: NodeDetailView | null = null;
  private inspectedCheckpoint: CheckpointDetailView | null = null;
  private diffCheckpointA: string = "";
  private diffCheckpointB: string = "";
  private diffDetailA: CheckpointDetailView | null = null;
  private diffDetailB: CheckpointDetailView | null = null;

  // UI & interaction state
  private streamState: StreamConnectionState = "disconnected";
  private orientation: LayoutOrientation = "LR";
  private collapsedSubgraphs = new Set<string>();
  private selectedNodeId: string | null = null;
  private selectedAttempt: number | null = null;
  private selectedGateId: string | null = null;
  private pendingGateIdFromUrl: string | null = null;
  private drawerOpen = true;
  private drawerTab: DrawerTab = "node";
  private sidebarOpen = false;
  private tokenModalOpen = false;
  private rollbackModal: RollbackModalState | null = null;

  // Filters
  private searchQuery = "";
  private statusFilter: NodeStatus | "all" = "all";
  private agentFilter = "";
  private compartmentFilter = "";
  private eventTypeFilter = "";
  private eventNodeFilter = "";
  private eventSearchQuery = "";

  // Form drafts (preserved across live updates)
  private gateOperatorName = "operator";
  private gateComment = "";
  private gateExtraBudget = "0";
  private checkpointLabelDraft = "";
  private budgetBumpAmount = "1";
  private budgetBumpEdgeId = "";

  // Canvas viewport & animations
  private layout: LayoutResult | null = null;
  private viewport: Viewport = { x: 24, y: 24, scale: 1 };
  private hasFittedCurrentRun = false;
  private isPanning = false;
  private panStartX = 0;
  private panStartY = 0;
  private panOrigX = 0;
  private panOrigY = 0;
  private traversingEdges = new Map<string, number>();

  // Timers & toasts
  private refreshTimer: number | null = null;
  private toasts: ToastItem[] = [];
  private nextToastId = 1;
  private busyAction = false;

  constructor(root: HTMLElement) {
    this.root = root;

    const auth = extractAndScrubStartupAuth(
      window.location,
      window.sessionStorage,
      window.history,
    );
    this.activeRunId = auth.initialRunId;
    this.pendingGateIdFromUrl = auth.initialGateId;

    this.api = new OrganonAPI({ token: auth.token });
    this.stream = new RunStreamClient({
      onEvent: (ev) => this.handleStreamEvent(ev),
      onStateChange: (st) => {
        this.streamState = st;
        this.renderHeaderStatusOnly();
      },
    });

    this.bindGlobalTimers();
    this.renderShell();
    void this.bootstrap();
  }

  private bindGlobalTimers(): void {
    // 1-second lightweight DOM ticker for live lease TTL countdowns.
    window.setInterval(() => {
      const nodes = document.querySelectorAll<HTMLElement>("[data-lease-expires]");
      for (const el of nodes) {
        const exp = el.dataset.leaseExpires;
        if (!exp) {
          continue;
        }
        el.textContent = formatLeaseCountdown(exp);
      }
    }, 1000);

    // Expire traversal pulse animations cleanly.
    window.setInterval(() => {
      const now = Date.now();
      let changed = false;
      for (const [edgeId, until] of this.traversingEdges) {
        if (until <= now) {
          this.traversingEdges.delete(edgeId);
          changed = true;
        }
      }
      if (changed) {
        this.renderCanvas();
      }
    }, 600);
  }

  private async bootstrap(): Promise<void> {
    await this.loadRuns();
    if (!this.activeRunId && this.runs.length > 0) {
      this.activeRunId = this.runs[0].run_id;
    }
    if (this.activeRunId) {
      await this.selectRun(this.activeRunId, { pushUrl: false });
    } else {
      this.renderAll();
    }
  }

  private async loadRuns(): Promise<void> {
    try {
      const resp = await this.api.listRuns();
      this.runs = resp.runs ?? [];
    } catch (err) {
      this.showError(err, "Failed to load runs");
    }
  }

  private async selectRun(
    runId: string,
    opts?: { pushUrl?: boolean },
  ): Promise<void> {
    this.activeRunId = runId;
    this.selectedNodeId = null;
    this.selectedNodeDetail = null;
    this.selectedAttempt = null;
    this.inspectedCheckpoint = null;
    this.diffCheckpointA = "";
    this.diffCheckpointB = "";
    this.diffDetailA = null;
    this.diffDetailB = null;
    this.collapsedSubgraphs.clear();
    this.hasFittedCurrentRun = false;
    this.events = [];

    if (opts?.pushUrl !== false) {
      const targetPath = `/runs/${encodeURIComponent(runId)}`;
      if (window.location.pathname !== targetPath) {
        window.history.replaceState(null, "", targetPath);
      }
    }

    this.stream.disconnect();
    await this.refreshActiveRun({ initialLoad: true });

    const maxSeq = this.events.reduce((m, e) => Math.max(m, e.seq), 0);
    this.stream.connect(runId, maxSeq);
  }

  private async refreshActiveRun(opts?: { initialLoad?: boolean }): Promise<void> {
    const runId = this.activeRunId;
    if (!runId) {
      return;
    }
    try {
      const [status, stateView, evResp, chkResp] = await Promise.all([
        this.api.getRun(runId),
        this.api.getRunState(runId).catch(() => null),
        this.api.getEvents(runId, { limit: 300 }),
        this.api.listCheckpoints(runId),
      ]);

      if (this.activeRunId !== runId) {
        return;
      }

      this.runStatus = status;
      this.runState = stateView;
      this.events = evResp.events ?? [];
      this.checkpoints = chkResp.checkpoints ?? [];

      // Keep runs dropdown summary in sync.
      const idx = this.runs.findIndex((r) => r.run_id === runId);
      if (idx >= 0) {
        this.runs[idx] = {
          ...this.runs[idx],
          status: status.status,
          revision: status.revision,
          counts: status.counts,
          open_gate_count: status.open_gates?.length ?? 0,
        };
      } else {
        await this.loadRuns();
      }

      // Auto-open HITL gate drawer if ?gate=<id> was provided on launch URL.
      if (this.pendingGateIdFromUrl) {
        const matchGate = (status.open_gates ?? []).find(
          (g) => g.gate_id === this.pendingGateIdFromUrl,
        );
        if (matchGate) {
          this.selectedGateId = matchGate.gate_id;
          this.drawerOpen = true;
          this.drawerTab = "gate";
        }
        this.pendingGateIdFromUrl = null;
      } else if (
        this.selectedGateId &&
        !(status.open_gates ?? []).some((g) => g.gate_id === this.selectedGateId)
      ) {
        this.selectedGateId = status.open_gates?.[0]?.gate_id ?? null;
      }

      // Refresh selected node detail if currently open.
      if (this.selectedNodeId) {
        const stillExists = (status.nodes ?? []).some(
          (n) => n.id === this.selectedNodeId,
        );
        if (stillExists) {
          this.selectedNodeDetail = await this.api
            .getNodeDetail(runId, this.selectedNodeId)
            .catch(() => null);
        } else {
          this.selectedNodeId = null;
          this.selectedNodeDetail = null;
        }
      }

      this.recomputeLayout();
      if (opts?.initialLoad && !this.hasFittedCurrentRun) {
        this.renderAll();
        this.fitToScreen();
        this.hasFittedCurrentRun = true;
      } else {
        this.renderAll();
      }
    } catch (err) {
      this.showError(err, `Failed to load run ${runId}`);
    }
  }

  private handleStreamEvent(ev: EventView): void {
    // Append deduplicated event immediately for instant timeline updates.
    if (!this.events.some((e) => e.seq === ev.seq)) {
      this.events.push(ev);
      if (this.events.length > 500) {
        this.events = this.events.slice(-500);
      }
    }

    // Trigger animated traversal pulse on cyclic back-edge events.
    if (
      (ev.event_type === "edge.traversed" ||
        ev.event_type === "cycle.reopened" ||
        ev.event_type === "cycle.budget_exhausted") &&
      ev.edge_id
    ) {
      this.traversingEdges.set(ev.edge_id, Date.now() + 3600);
    }

    // Debounce snapshot refresh so bursts of rapid events coalesce smoothly.
    if (this.refreshTimer !== null) {
      window.clearTimeout(this.refreshTimer);
    }
    this.refreshTimer = window.setTimeout(() => {
      this.refreshTimer = null;
      void this.refreshActiveRun();
    }, 120);
  }

  private recomputeLayout(): void {
    if (!this.runStatus) {
      this.layout = null;
      return;
    }
    this.layout = computeCyclicLayout(
      this.runStatus.nodes ?? [],
      this.runStatus.edges ?? [],
      {
        orientation: this.orientation,
        collapsedSubgraphs: this.collapsedSubgraphs,
      },
    );
  }

  private async selectNode(nodeId: string): Promise<void> {
    this.selectedNodeId = nodeId;
    this.selectedAttempt = null;
    this.budgetBumpEdgeId = "";
    this.drawerOpen = true;

    const node = (this.runStatus?.nodes ?? []).find((n) => n.id === nodeId);
    const matchingGate = (this.runStatus?.open_gates ?? []).find(
      (g) => g.node_id === nodeId,
    );
    if (node?.kind === "gate" && matchingGate) {
      this.selectedGateId = matchingGate.gate_id;
      this.drawerTab = "gate";
    } else {
      this.drawerTab = "node";
    }

    this.renderCanvas();
    this.renderDrawer();

    if (this.activeRunId) {
      try {
        const detail = await this.api.getNodeDetail(this.activeRunId, nodeId);
        if (this.selectedNodeId === nodeId) {
          this.selectedNodeDetail = detail;
          if (detail.attempts.length > 0) {
            this.selectedAttempt = detail.attempts[detail.attempts.length - 1].attempt;
          }
          this.renderDrawer();
        }
      } catch (err) {
        this.showError(err, `Failed to load node ${nodeId}`);
      }
    }
  }

  private clearSelection(): void {
    if (!this.selectedNodeId) {
      return;
    }
    this.selectedNodeId = null;
    this.selectedNodeDetail = null;
    this.selectedAttempt = null;
    this.renderCanvas();
    this.renderDrawer();
  }

  // --- Operator Actions ---

  private ensureTokenOrPrompt(): boolean {
    if (this.api.hasToken()) {
      return true;
    }
    this.tokenModalOpen = true;
    this.renderModal();
    this.toast(
      "info",
      "Enter the hub X-Organon-Token (or open via the launch URL ?token=...) to run operator controls.",
    );
    return false;
  }

  private async handleTogglePause(): Promise<void> {
    if (!this.activeRunId || !this.runStatus || this.busyAction) {
      return;
    }
    if (!this.ensureTokenOrPrompt()) {
      return;
    }
    this.busyAction = true;
    try {
      if (this.runStatus.status === "paused") {
        await this.api.resumeRun(this.activeRunId, this.gateOperatorName || "operator");
        this.toast("success", "Run resumed.");
      } else {
        await this.api.pauseRun(this.activeRunId, this.gateOperatorName || "operator", "Paused from live visualizer");
        this.toast("success", "Run paused.");
      }
      await this.refreshActiveRun();
    } catch (err) {
      this.showError(err, "Pause/resume failed");
    } finally {
      this.busyAction = false;
    }
  }

  private async handleCreateCheckpoint(labelInput?: string): Promise<void> {
    if (!this.activeRunId || this.busyAction) {
      return;
    }
    if (!this.ensureTokenOrPrompt()) {
      return;
    }
    const label =
      (labelInput ?? this.checkpointLabelDraft).trim() ||
      `manual-${new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19)}`;
    this.busyAction = true;
    try {
      const created = await this.api.createCheckpoint(this.activeRunId, label);
      this.checkpointLabelDraft = "";
      this.toast("success", `Checkpoint "${created.label}" created at seq #${created.event_seq}.`);
      await this.refreshActiveRun();
    } catch (err) {
      this.showError(err, "Create checkpoint failed");
    } finally {
      this.busyAction = false;
    }
  }

  private async handleResolveGate(
    gateId: string,
    decision: GateDecision,
  ): Promise<void> {
    if (!this.activeRunId || this.busyAction) {
      return;
    }
    if (!this.ensureTokenOrPrompt()) {
      return;
    }
    const resolvedBy = this.gateOperatorName.trim() || "operator";
    const extraBudget = Math.max(0, Number.parseInt(this.gateExtraBudget, 10) || 0);
    this.busyAction = true;
    try {
      const resp = await this.api.resolveGate(this.activeRunId, gateId, {
        decision,
        resolved_by: resolvedBy,
        comment: this.gateComment.trim() || undefined,
        extra_cycle_budget: extraBudget > 0 ? extraBudget : undefined,
      });
      this.gateComment = "";
      this.gateExtraBudget = "0";
      this.toast("success", `Gate ${resp.gate_id} resolved: ${resp.status}.`);
      await this.refreshActiveRun();
    } catch (err) {
      this.showError(err, "Gate resolution failed");
    } finally {
      this.busyAction = false;
    }
  }

  private async handleNodeOverride(
    nodeId: string,
    action: "retry" | "release_lease" | "bump_budget",
  ): Promise<void> {
    if (!this.activeRunId || this.busyAction) {
      return;
    }
    if (!this.ensureTokenOrPrompt()) {
      return;
    }
    const extraBudget = Math.max(1, Number.parseInt(this.budgetBumpAmount, 10) || 1);
    this.busyAction = true;
    try {
      await this.api.overrideNode(this.activeRunId, nodeId, {
        action,
        actor: this.gateOperatorName.trim() || "operator",
        reason: `Operator ${action} via live visualizer`,
        edge_id: action === "bump_budget" && this.budgetBumpEdgeId ? this.budgetBumpEdgeId : undefined,
        extra_budget: action === "bump_budget" ? extraBudget : undefined,
      });
      const labels: Record<typeof action, string> = {
        retry: `Retried node ${nodeId}.`,
        release_lease: `Force-released lease on ${nodeId}.`,
        bump_budget: `Increased cycle budget by +${extraBudget} on ${nodeId}.`,
      };
      this.toast("success", labels[action]);
      await this.refreshActiveRun();
    } catch (err) {
      this.showError(err, `Override (${action}) failed`);
    } finally {
      this.busyAction = false;
    }
  }

  private async handleConfirmRollback(): Promise<void> {
    if (!this.activeRunId || !this.rollbackModal || this.rollbackModal.submitting) {
      return;
    }
    if (!this.ensureTokenOrPrompt()) {
      return;
    }
    this.rollbackModal.submitting = true;
    this.renderModal();
    try {
      const { checkpoint, mode, reason } = this.rollbackModal;
      const resp = await this.api.rollbackRun(this.activeRunId, {
        checkpoint_id: checkpoint.checkpoint_id,
        mode,
        reason: reason.trim() || `Rollback to ${checkpoint.label} from live visualizer`,
      });
      this.rollbackModal = null;
      this.renderModal();
      if (mode === "fork" && resp.restored_run_id !== this.activeRunId) {
        this.toast("success", `Forked run ${resp.restored_run_id} from ${checkpoint.label}.`);
        await this.loadRuns();
        await this.selectRun(resp.restored_run_id);
      } else {
        this.toast("success", `Rolled back run to seq #${resp.restored_to_seq} (rev ${resp.new_revision}).`);
        await this.refreshActiveRun();
      }
    } catch (err) {
      if (this.rollbackModal) {
        this.rollbackModal.submitting = false;
        this.renderModal();
      }
      this.showError(err, "Rollback failed");
    }
  }

  private async inspectCheckpoint(checkpointId: string): Promise<void> {
    if (!this.activeRunId) {
      return;
    }
    try {
      this.inspectedCheckpoint = await this.api.getCheckpointDetail(
        this.activeRunId,
        checkpointId,
      );
      this.renderDrawer();
    } catch (err) {
      this.showError(err, "Failed to load checkpoint snapshot");
    }
  }

  private async loadCheckpointDiff(): Promise<void> {
    if (!this.activeRunId || !this.diffCheckpointA) {
      this.diffDetailA = null;
      this.diffDetailB = null;
      this.renderDrawer();
      return;
    }
    try {
      this.diffDetailA = await this.api.getCheckpointDetail(
        this.activeRunId,
        this.diffCheckpointA,
      );
      if (this.diffCheckpointB && this.diffCheckpointB !== "__live__") {
        this.diffDetailB = await this.api.getCheckpointDetail(
          this.activeRunId,
          this.diffCheckpointB,
        );
      } else {
        this.diffDetailB = null;
      }
      this.renderDrawer();
    } catch (err) {
      this.showError(err, "Failed to diff checkpoints");
    }
  }

  // --- Viewport Controls ---

  private fitToScreen(): void {
    const stage = this.root.querySelector<HTMLElement>("#canvas-stage");
    if (!stage || !this.layout) {
      return;
    }
    const rect = stage.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) {
      return;
    }
    const scaleX = (rect.width - 48) / Math.max(1, this.layout.width);
    const scaleY = (rect.height - 48) / Math.max(1, this.layout.height);
    const scale = clamp(Math.min(scaleX, scaleY, 1.15), 0.25, 1.5);
    const x = (rect.width - this.layout.width * scale) / 2;
    const y = (rect.height - this.layout.height * scale) / 2;
    this.viewport = { x, y, scale };
    this.applyViewportTransform();
  }

  private zoomBy(factor: number, centerX?: number, centerY?: number): void {
    const stage = this.root.querySelector<HTMLElement>("#canvas-stage");
    if (!stage) {
      return;
    }
    const rect = stage.getBoundingClientRect();
    const cx = centerX ?? rect.width / 2;
    const cy = centerY ?? rect.height / 2;

    const prevScale = this.viewport.scale;
    const nextScale = clamp(prevScale * factor, 0.2, 2.5);
    const ratio = nextScale / prevScale;

    this.viewport = {
      scale: nextScale,
      x: cx - (cx - this.viewport.x) * ratio,
      y: cy - (cy - this.viewport.y) * ratio,
    };
    this.applyViewportTransform();
  }

  private applyViewportTransform(): void {
    const g = this.root.querySelector<SVGGElement>("#graph-viewport-group");
    if (g) {
      g.setAttribute(
        "transform",
        `translate(${this.viewport.x.toFixed(1)}, ${this.viewport.y.toFixed(1)}) scale(${this.viewport.scale.toFixed(3)})`,
      );
    }
    const zoomLabel = this.root.querySelector<HTMLElement>("#zoom-level-label");
    if (zoomLabel) {
      zoomLabel.textContent = `${Math.round(this.viewport.scale * 100)}%`;
    }
    this.renderMinimap();
  }

  // --- Shell & Targeted Rendering ---

  private renderShell(): void {
    this.root.innerHTML = `
      <header id="topbar" class="topbar"></header>
      <div id="gate-banner-slot"></div>
      <div id="toolbar" class="toolbar"></div>
      <div class="workspace-body">
        <aside id="runs-sidebar" class="runs-sidebar hidden"></aside>
        <main id="canvas-stage" class="canvas-stage"></main>
        <aside id="inspector-drawer" class="drawer"></aside>
      </div>
      <div id="modal-slot"></div>
      <div id="toast-stack" class="toast-stack"></div>
    `;

    this.bindCanvasInteractions();
  }

  private renderAll(): void {
    this.renderHeader();
    this.renderGateBanner();
    this.renderToolbar();
    this.renderRunsSidebar();
    this.renderCanvas();
    this.renderDrawer();
    this.renderModal();
    this.renderToasts();
  }

  private renderHeaderStatusOnly(): void {
    const pill = this.root.querySelector<HTMLElement>("#sse-status-pill");
    if (!pill) {
      return;
    }
    const { cls, label } = ssePillInfo(this.streamState);
    pill.className = `pill ${cls}`;
    pill.innerHTML = `<span class="pill-dot"></span>${esc(label)}`;
  }

  private renderHeader(): void {
    const el = this.root.querySelector<HTMLElement>("#topbar");
    if (!el) {
      return;
    }
    const status = this.runStatus;
    const sse = ssePillInfo(this.streamState);
    const paused = status?.status === "paused";
    const terminal =
      status?.status === "completed" ||
      status?.status === "failed" ||
      status?.status === "aborted";

    const runOptions = this.runs
      .map((r) => {
        const sel = r.run_id === this.activeRunId ? "selected" : "";
        const passed = r.counts?.passed ?? 0;
        const total = Object.values(r.counts ?? {}).reduce((a, b) => a + b, 0);
        return `<option value="${esc(r.run_id)}" ${sel}>${esc(r.title)} (${esc(r.status)} · ${passed}/${total})</option>`;
      })
      .join("");

    el.innerHTML = `
      <div class="topbar-left">
        <button id="btn-toggle-sidebar" class="btn btn-sm ${this.sidebarOpen ? "btn-active" : ""}" title="Toggle Runs Sidebar">☰ Runs</button>
        <div class="brand">
          <span class="brand-mark">Ω</span>
          <span>Organon</span>
        </div>
        <select id="run-selector" class="run-select" aria-label="Select work-graph run">
          ${this.runs.length > 0 ? runOptions : `<option value="">No runs yet</option>`}
        </select>
        ${status ? `<span class="pill ${runStatusPillClass(status.status)}"><span class="pill-dot"></span>${esc(status.status)}</span>` : ""}
        ${status ? `<span class="pill pill-slate mono">rev ${status.revision}</span>` : ""}
        ${status?.locked_topology ? `<span class="pill pill-amber mono" title="Topology locked: graph_expand and graph_patch are forbidden">🔒 Locked</span>` : ""}
      </div>

      <div class="topbar-right">
        <span id="sse-status-pill" class="pill ${sse.cls}"><span class="pill-dot"></span>${esc(sse.label)}</span>
        <button id="btn-token-auth" class="btn btn-sm ${this.api.hasToken() ? "" : "btn-warn"}" title="Operator CSRF Token">
          ${this.api.hasToken() ? "🔑 Auth OK" : "⚠ Set Token"}
        </button>
        ${
          status
            ? `
          <button id="btn-pause-resume" class="btn btn-sm ${paused ? "btn-success" : "btn-warn"}" ${terminal ? "disabled" : ""}>
            ${paused ? "▶ Resume Run" : "⏸ Pause Run"}
          </button>
          <button id="btn-quick-checkpoint" class="btn btn-sm btn-primary" title="Create manual checkpoint">
            ◉ Checkpoint
          </button>
        `
            : ""
        }
        <button id="btn-open-state" class="btn btn-sm ${this.drawerOpen && this.drawerTab === "state" ? "btn-active" : ""}">State</button>
        <button id="btn-open-timeline" class="btn btn-sm ${this.drawerOpen && this.drawerTab === "timeline" ? "btn-active" : ""}">Timeline</button>
        <button id="btn-refresh-runs" class="btn btn-sm" title="Refresh runs & snapshot">↻</button>
      </div>
    `;

    el.querySelector("#btn-toggle-sidebar")?.addEventListener("click", () => {
      this.sidebarOpen = !this.sidebarOpen;
      this.renderRunsSidebar();
      this.renderHeader();
    });

    el.querySelector<HTMLSelectElement>("#run-selector")?.addEventListener("change", (e) => {
      const val = (e.target as HTMLSelectElement).value;
      if (val) {
        void this.selectRun(val);
      }
    });

    el.querySelector("#btn-token-auth")?.addEventListener("click", () => {
      this.tokenModalOpen = true;
      this.renderModal();
    });

    el.querySelector("#btn-pause-resume")?.addEventListener("click", () => {
      void this.handleTogglePause();
    });

    el.querySelector("#btn-quick-checkpoint")?.addEventListener("click", () => {
      void this.handleCreateCheckpoint();
    });

    el.querySelector("#btn-open-state")?.addEventListener("click", () => {
      this.drawerOpen = true;
      this.drawerTab = "state";
      this.renderHeader();
      this.renderDrawer();
    });

    el.querySelector("#btn-open-timeline")?.addEventListener("click", () => {
      this.drawerOpen = true;
      this.drawerTab = "timeline";
      this.renderHeader();
      this.renderDrawer();
    });

    el.querySelector("#btn-refresh-runs")?.addEventListener("click", () => {
      void this.loadRuns().then(() => this.refreshActiveRun());
    });
  }

  private renderGateBanner(): void {
    const slot = this.root.querySelector<HTMLElement>("#gate-banner-slot");
    if (!slot) {
      return;
    }
    const openGates = this.runStatus?.open_gates ?? [];
    if (openGates.length === 0) {
      slot.innerHTML = "";
      return;
    }
    const first = openGates[0];
    slot.innerHTML = `
      <div class="gate-banner" role="alert">
        <div class="gate-banner-info">
          <span class="pill pill-amber">⬡ ${openGates.length} OPEN HITL GATE${openGates.length > 1 ? "S" : ""}</span>
          <strong class="mono">${esc(first.node_id)}</strong>
          <span class="gate-banner-prompt">${esc(first.prompt)}</span>
        </div>
        <div class="toolbar-group">
          <button id="btn-banner-open-gate" class="btn btn-sm btn-warn">Review &amp; Resolve Gate →</button>
        </div>
      </div>
    `;

    slot.querySelector("#btn-banner-open-gate")?.addEventListener("click", () => {
      this.selectedGateId = first.gate_id;
      this.drawerOpen = true;
      this.drawerTab = "gate";
      this.renderDrawer();
    });
  }

  private renderToolbar(): void {
    const el = this.root.querySelector<HTMLElement>("#toolbar");
    if (!el) {
      return;
    }
    const nodes = this.runStatus?.nodes ?? [];
    const agents = Array.from(
      new Set(nodes.map((n) => n.assigned_agent).filter((a): a is string => Boolean(a))),
    ).sort();
    const compartments = Array.from(
      new Set(nodes.map((n) => n.compartment).filter((c): c is string => Boolean(c))),
    ).sort();
    const subgraphIds = nodes
      .filter((n) => n.kind === "subgraph" || nodes.some((c) => c.parent_node_id === n.id))
      .map((n) => n.id);

    const activeCycles = this.runStatus?.active_cycles ?? [];

    const statusChips = [
      `<button class="chip ${this.statusFilter === "all" ? "active" : ""}" data-status-chip="all">All (${nodes.length})</button>`,
      ...ALL_STATUSES.map((st) => {
        const count = this.runStatus?.counts?.[st] ?? 0;
        return `<button class="chip ${this.statusFilter === st ? "active" : ""}" data-status-chip="${st}">${st} (${count})</button>`;
      }),
    ].join("");

    el.innerHTML = `
      <div class="toolbar-group">
        <input id="filter-search" class="input" type="search" placeholder="Search node, agent, compartment…" value="${esc(this.searchQuery)}" style="width: 210px;" />
        <div class="filter-chips">${statusChips}</div>
      </div>
      <div class="toolbar-group">
        <select id="filter-agent" class="select" aria-label="Filter by agent">
          <option value="">All agents</option>
          ${agents.map((a) => `<option value="${esc(a)}" ${this.agentFilter === a ? "selected" : ""}>Agent: ${esc(a)}</option>`).join("")}
        </select>
        <select id="filter-compartment" class="select" aria-label="Filter by compartment">
          <option value="">All compartments</option>
          ${compartments.map((c) => `<option value="${esc(c)}" ${this.compartmentFilter === c ? "selected" : ""}>Comp: ${esc(c)}</option>`).join("")}
        </select>
        <button id="btn-orientation" class="btn btn-sm" title="Toggle graph orientation">
          Layout: ${this.orientation === "LR" ? "LR →" : "TB ↓"}
        </button>
        ${
          subgraphIds.length > 0
            ? `
          <button id="btn-collapse-all" class="btn btn-sm">Collapse Subgraphs</button>
          <button id="btn-expand-all" class="btn btn-sm">Expand All</button>
        `
            : ""
        }
        ${
          activeCycles.length > 0
            ? `<span class="pill pill-blue mono" title="Bounded cyclic back-edges">↻ ${activeCycles.length} cycle${activeCycles.length > 1 ? "s" : ""}</span>`
            : ""
        }
      </div>
    `;

    const searchInput = el.querySelector<HTMLInputElement>("#filter-search");
    searchInput?.addEventListener("input", () => {
      this.searchQuery = searchInput.value;
      this.renderCanvas();
    });

    el.querySelectorAll<HTMLButtonElement>("[data-status-chip]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const val = btn.dataset.statusChip as NodeStatus | "all";
        this.statusFilter = val;
        this.renderToolbar();
        this.renderCanvas();
      });
    });

    el.querySelector<HTMLSelectElement>("#filter-agent")?.addEventListener("change", (e) => {
      this.agentFilter = (e.target as HTMLSelectElement).value;
      this.renderCanvas();
    });

    el.querySelector<HTMLSelectElement>("#filter-compartment")?.addEventListener("change", (e) => {
      this.compartmentFilter = (e.target as HTMLSelectElement).value;
      this.renderCanvas();
    });

    el.querySelector("#btn-orientation")?.addEventListener("click", () => {
      this.orientation = this.orientation === "LR" ? "TB" : "LR";
      this.recomputeLayout();
      this.renderToolbar();
      this.renderCanvas();
      this.fitToScreen();
    });

    el.querySelector("#btn-collapse-all")?.addEventListener("click", () => {
      for (const id of subgraphIds) {
        this.collapsedSubgraphs.add(id);
      }
      this.recomputeLayout();
      this.renderCanvas();
      this.fitToScreen();
    });

    el.querySelector("#btn-expand-all")?.addEventListener("click", () => {
      this.collapsedSubgraphs.clear();
      this.recomputeLayout();
      this.renderCanvas();
      this.fitToScreen();
    });
  }

  private renderRunsSidebar(): void {
    const el = this.root.querySelector<HTMLElement>("#runs-sidebar");
    if (!el) {
      return;
    }
    el.classList.toggle("hidden", !this.sidebarOpen);
    if (!this.sidebarOpen) {
      return;
    }

    const cards = this.runs
      .map((r) => {
        const active = r.run_id === this.activeRunId ? "active" : "";
        const passed = r.counts?.passed ?? 0;
        const total = Object.values(r.counts ?? {}).reduce((a, b) => a + b, 0);
        return `
          <button class="run-card ${active}" data-run-card="${esc(r.run_id)}">
            <div class="run-card-title">${esc(r.title)}</div>
            <div class="run-card-meta">
              <span class="pill ${runStatusPillClass(r.status)}">${esc(r.status)}</span>
              <span class="mono">${passed}/${total}</span>
            </div>
            <div class="run-card-meta" style="margin-top:4px;">
              <span class="mono">${esc(r.run_id)}</span>
              ${r.open_gate_count > 0 ? `<span class="pill pill-amber">${r.open_gate_count} gate</span>` : ""}
            </div>
          </button>
        `;
      })
      .join("");

    el.innerHTML = `
      <div class="sidebar-header">
        <span>Work-Graph Runs (${this.runs.length})</span>
        <button id="btn-close-sidebar" class="btn btn-sm">✕</button>
      </div>
      <div class="runs-list">
        ${cards || `<div style="padding:12px;color:var(--text-muted);">No runs recorded yet.</div>`}
      </div>
    `;

    el.querySelector("#btn-close-sidebar")?.addEventListener("click", () => {
      this.sidebarOpen = false;
      this.renderRunsSidebar();
      this.renderHeader();
    });

    el.querySelectorAll<HTMLButtonElement>("[data-run-card]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const id = btn.dataset.runCard;
        if (id) {
          void this.selectRun(id);
        }
      });
    });
  }

  // --- SVG Graph Canvas + Minimap ---

  private bindCanvasInteractions(): void {
    const stage = this.root.querySelector<HTMLElement>("#canvas-stage");
    if (!stage) {
      return;
    }

    stage.addEventListener("pointerdown", (e) => {
      const target = e.target as Element | null;
      if (
        !target ||
        target.closest(".node-group") ||
        target.closest(".subgraph-toggle-btn") ||
        target.closest(".cycle-badge") ||
        target.closest(".canvas-controls") ||
        target.closest(".minimap-card") ||
        target.closest(".canvas-hud-top")
      ) {
        return;
      }
      this.isPanning = true;
      this.panStartX = e.clientX;
      this.panStartY = e.clientY;
      this.panOrigX = this.viewport.x;
      this.panOrigY = this.viewport.y;
      stage.classList.add("panning");
      stage.setPointerCapture(e.pointerId);
    });

    stage.addEventListener("pointermove", (e) => {
      if (!this.isPanning) {
        return;
      }
      this.viewport.x = this.panOrigX + (e.clientX - this.panStartX);
      this.viewport.y = this.panOrigY + (e.clientY - this.panStartY);
      this.applyViewportTransform();
    });

    const endPan = (): void => {
      if (!this.isPanning) {
        return;
      }
      this.isPanning = false;
      stage.classList.remove("panning");
    };
    stage.addEventListener("pointerup", endPan);
    stage.addEventListener("pointercancel", endPan);

    stage.addEventListener(
      "wheel",
      (e) => {
        e.preventDefault();
        const rect = stage.getBoundingClientRect();
        const factor = e.deltaY < 0 ? 1.12 : 1 / 1.12;
        this.zoomBy(factor, e.clientX - rect.left, e.clientY - rect.top);
      },
      { passive: false },
    );

    stage.addEventListener("dblclick", (e) => {
      const target = e.target as Element | null;
      if (!target || target.closest(".node-group") || target.closest(".canvas-controls")) {
        return;
      }
      this.clearSelection();
    });
  }

  private nodeMatchesFilters(node: NodeView): boolean {
    if (this.statusFilter !== "all" && node.status !== this.statusFilter) {
      return false;
    }
    if (this.agentFilter && node.assigned_agent !== this.agentFilter) {
      return false;
    }
    if (this.compartmentFilter && node.compartment !== this.compartmentFilter) {
      return false;
    }
    const q = this.searchQuery.trim().toLowerCase();
    if (q) {
      const hay = [
        node.id,
        node.title,
        node.kind,
        node.status,
        node.assigned_agent ?? "",
        node.compartment ?? "",
      ]
        .join(" ")
        .toLowerCase();
      if (!hay.includes(q)) {
        return false;
      }
    }
    return true;
  }

  private renderCanvas(): void {
    const stage = this.root.querySelector<HTMLElement>("#canvas-stage");
    if (!stage) {
      return;
    }

    if (!this.runStatus || !this.layout) {
      stage.innerHTML = `
        <div class="empty-stage">
          <h2>No Active Work-Graph Run</h2>
          <p>Submit a graph with <code>organon cli graph_submit</code> or MCP <code>graph_submit</code> to watch it execute live here.</p>
        </div>
      `;
      return;
    }

    const layout = this.layout;
    const nodes = this.runStatus.nodes ?? [];
    const edges = this.runStatus.edges ?? [];
    const highlight = computeHighlightSet(this.selectedNodeId, nodes, edges);
    const hasSelection = Boolean(highlight.selectedNodeId);

    const anyFilterActive =
      this.statusFilter !== "all" ||
      Boolean(this.agentFilter) ||
      Boolean(this.compartmentFilter) ||
      Boolean(this.searchQuery.trim());

    const containersSvg = layout.containers
      .map((c) => this.renderSubgraphContainerSvg(c, hasSelection, highlight.highlightedNodeIds))
      .join("");

    const forwardEdgesSvg = layout.forwardEdges
      .map((fe) => this.renderForwardEdgeSvg(fe, hasSelection, highlight))
      .join("");

    const backEdgesSvg = layout.backEdges
      .map((be) => this.renderBackEdgeSvg(be, hasSelection, highlight))
      .join("");

    const nodesSvg = layout.nodes
      .map((pn) =>
        this.renderNodeSvg(
          pn,
          hasSelection,
          highlight,
          anyFilterActive && !this.nodeMatchesFilters(pn.node),
        ),
      )
      .join("");

    const passedCount = this.runStatus.counts?.passed ?? 0;
    const totalCount = nodes.length;

    stage.innerHTML = `
      <svg id="graph-svg" class="graph-svg" role="img" aria-label="Organon cyclic work graph">
        <defs>
          <marker id="arrow-forward" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#64748b" />
          </marker>
          <marker id="arrow-pass" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#10b981" />
          </marker>
          <marker id="arrow-cond" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#38bdf8" />
          </marker>
          <marker id="arrow-back-muted" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#64748b" />
          </marker>
          <marker id="arrow-back-active" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#3b82f6" />
          </marker>
          <marker id="arrow-back-warn" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#f59e0b" />
          </marker>
          <marker id="arrow-back-exhausted" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#ef4444" />
          </marker>
        </defs>
        <g id="graph-viewport-group" transform="translate(${this.viewport.x.toFixed(1)}, ${this.viewport.y.toFixed(1)}) scale(${this.viewport.scale.toFixed(3)})">
          <g class="layer-containers">${containersSvg}</g>
          <g class="layer-forward-edges">${forwardEdgesSvg}</g>
          <g class="layer-back-edges">${backEdgesSvg}</g>
          <g class="layer-nodes">${nodesSvg}</g>
        </g>
      </svg>

      <div class="canvas-hud-top">
        <div class="hud-badge">
          <strong>${esc(this.runStatus.title)}</strong>
          <span class="mono">${passedCount}/${totalCount} passed</span>
          <span class="mono">steps ${this.runStatus.total_steps}/${this.runStatus.max_total_steps}</span>
        </div>
        ${
          hasSelection
            ? `<button id="btn-clear-highlight" class="btn btn-sm">Clear Selection (${esc(this.selectedNodeId ?? "")}) ✕</button>`
            : ""
        }
      </div>

      <div class="canvas-controls">
        <button id="btn-zoom-out" class="btn btn-sm" title="Zoom Out">−</button>
        <span id="zoom-level-label" class="mono" style="padding:0 6px;font-size:11.5px;color:var(--text-secondary);">${Math.round(this.viewport.scale * 100)}%</span>
        <button id="btn-zoom-in" class="btn btn-sm" title="Zoom In">+</button>
        <button id="btn-fit-screen" class="btn btn-sm" title="Fit Graph to Screen">Fit</button>
      </div>

      <div class="minimap-card" title="Click to pan">
        <svg id="minimap-svg" class="minimap-svg"></svg>
      </div>
    `;

    // Bind SVG node, container toggle, cycle badge, and HUD listeners.
    stage.querySelectorAll<SVGGElement>("[data-node-id]").forEach((g) => {
      g.addEventListener("click", (e) => {
        e.stopPropagation();
        const id = g.dataset.nodeId;
        if (id) {
          void this.selectNode(id);
        }
      });
    });

    stage.querySelectorAll<SVGGElement>("[data-toggle-subgraph]").forEach((g) => {
      g.addEventListener("click", (e) => {
        e.stopPropagation();
        const id = g.dataset.toggleSubgraph;
        if (!id) {
          return;
        }
        if (this.collapsedSubgraphs.has(id)) {
          this.collapsedSubgraphs.delete(id);
        } else {
          this.collapsedSubgraphs.add(id);
        }
        this.recomputeLayout();
        this.renderCanvas();
      });
    });

    stage.querySelectorAll<SVGGElement>("[data-back-edge-source]").forEach((g) => {
      g.addEventListener("click", (e) => {
        e.stopPropagation();
        const src = g.dataset.backEdgeSource;
        if (src) {
          void this.selectNode(src);
        }
      });
    });

    stage.querySelector("#btn-zoom-in")?.addEventListener("click", () => this.zoomBy(1.2));
    stage.querySelector("#btn-zoom-out")?.addEventListener("click", () => this.zoomBy(1 / 1.2));
    stage.querySelector("#btn-fit-screen")?.addEventListener("click", () => this.fitToScreen());
    stage.querySelector("#btn-clear-highlight")?.addEventListener("click", () => this.clearSelection());

    this.renderMinimap();
  }

  private renderSubgraphContainerSvg(
    c: PositionedNode,
    hasSelection: boolean,
    highlightedNodeIds: Set<string>,
  ): string {
    const selected = this.selectedNodeId === c.id;
    const dimmed = hasSelection && !highlightedNodeIds.has(c.id) && !selected;
    const progText = c.progress ? `${c.progress.passed}/${c.progress.total} passed` : c.node.status;

    return `
      <g class="subgraph-container ${selected ? "selected" : ""} ${dimmed ? "dimmed" : ""}" data-node-id="${esc(c.id)}">
        <rect class="subgraph-rect" x="${c.x}" y="${c.y}" width="${c.width}" height="${c.height}" rx="12" ry="12" />
        <rect class="subgraph-header-bg" x="${c.x + 1}" y="${c.y + 1}" width="${c.width - 2}" height="34" rx="11" ry="11" />
        <text class="node-title" x="${c.x + 14}" y="${c.y + 22}">${esc(truncate(c.node.title, 34))}</text>
        <text class="node-sub" x="${c.x + c.width - 102}" y="${c.y + 22}" text-anchor="end">${esc(progText)}</text>
        <g class="subgraph-toggle-btn" data-toggle-subgraph="${esc(c.id)}" transform="translate(${c.x + c.width - 88}, ${c.y + 7})">
          <rect x="0" y="0" width="76" height="22" rx="5" ry="5" />
          <text x="38" y="14.5" text-anchor="middle" fill="#cbd5e1" font-size="10.5" font-weight="600">− Collapse</text>
        </g>
      </g>
    `;
  }

  private renderForwardEdgeSvg(
    fe: RoutedForwardEdge,
    hasSelection: boolean,
    highlight: ReturnType<typeof computeHighlightSet>,
  ): string {
    const isCycle = highlight.cycleEdgeIds.has(fe.id);
    const isHighlighted = highlight.highlightedEdgeIds.has(fe.id);
    const dimmed = hasSelection && !isHighlighted;
    const marker =
      fe.kind === "on_pass"
        ? "url(#arrow-pass)"
        : fe.kind === "conditional"
          ? "url(#arrow-cond)"
          : "url(#arrow-forward)";

    return `
      <g>
        <path
          class="edge-forward edge-${esc(fe.kind)} ${isCycle ? "cycle-highlighted" : isHighlighted ? "highlighted" : ""} ${dimmed ? "dimmed" : ""}"
          d="${fe.path}"
          marker-end="${marker}"
        />
        ${
          fe.condition
            ? `<text class="edge-cond-label" x="${fe.labelX}" y="${fe.labelY}" text-anchor="middle">${esc(truncate(fe.condition, 24))}</text>`
            : ""
        }
      </g>
    `;
  }

  private renderBackEdgeSvg(
    be: RoutedBackEdge,
    hasSelection: boolean,
    highlight: ReturnType<typeof computeHighlightSet>,
  ): string {
    const isCycle = highlight.cycleEdgeIds.has(be.id);
    const isHighlighted = highlight.highlightedEdgeIds.has(be.id);
    const dimmed = hasSelection && !isHighlighted;
    const traversing = this.traversingEdges.has(be.id);

    const badgeW = Math.max(46, be.badgeText.length * 7.5 + 16);
    const badgeH = 20;

    return `
      <g class="back-edge-group">
        <path
          class="edge-back severity-${be.severity} ${isCycle ? "cycle-highlighted" : isHighlighted ? "highlighted" : ""} ${dimmed ? "dimmed" : ""} ${traversing ? "traversing" : ""}"
          d="${be.path}"
          marker-end="url(#arrow-back-${be.severity})"
        />
        <g
          class="cycle-badge severity-${be.severity}"
          data-back-edge-source="${esc(be.sourceId)}"
          transform="translate(${be.badgeX - badgeW / 2}, ${be.badgeY - badgeH / 2})"
        >
          <title>Back-edge ${esc(be.id)}: ${esc(be.sourceId)} → ${esc(be.targetId)} (${esc(be.badgeText)})</title>
          <rect x="0" y="0" width="${badgeW}" height="${badgeH}" rx="10" ry="10" />
          <text x="${badgeW / 2}" y="13.5" text-anchor="middle">↻ ${esc(be.badgeText)}</text>
        </g>
      </g>
    `;
  }

  private renderNodeSvg(
    pn: PositionedNode,
    hasSelection: boolean,
    highlight: ReturnType<typeof computeHighlightSet>,
    filteredOut: boolean,
  ): string {
    const n = pn.node;
    const v = pn.visual;
    const selected = this.selectedNodeId === pn.id;
    const isCycle = highlight.cycleNodeIds.has(pn.id);
    const isHighlighted = highlight.highlightedNodeIds.has(pn.id);
    const dimmed = hasSelection && !isHighlighted;

    const classes = [
      "node-group",
      `node-palette-${v.palette}`,
      v.pulse ? "node-pulse" : "",
      selected ? "selected" : "",
      isCycle && !selected ? "cycle-highlighted" : "",
      dimmed ? "dimmed" : "",
      filteredOut ? "filtered-out" : "",
    ]
      .filter(Boolean)
      .join(" ");

    const shapeSvg = renderNodeShape(v.shape, pn.x, pn.y, pn.width, pn.height);

    const isBar = v.shape === "bar";
    const textStartX = isBar ? pn.x + pn.width / 2 : pn.x + 14;
    const textAnchor = isBar ? "middle" : "start";
    const maxChars = isBar ? 13 : 24;

    const kindBadge = n.kind.toUpperCase();
    const attemptLabel = n.attempt > 0 ? `#${n.attempt}/${n.max_retries}` : "";
    const progPill =
      pn.isContainer && pn.collapsed && pn.progress
        ? `${pn.progress.passed}/${pn.progress.total} passed`
        : "";

    const progressBarSvg =
      v.showProgress && !isBar
        ? `
        <rect x="${pn.x + 14}" y="${pn.y + pn.height - 14}" width="${pn.width - 28}" height="5" rx="2.5" fill="rgba(15,23,42,0.85)" />
        <rect x="${pn.x + 14}" y="${pn.y + pn.height - 14}" width="${Math.round(((pn.width - 28) * clamp(n.progress_percent, 0, 100)) / 100)}" height="5" rx="2.5" fill="#38bdf8" />
        <text class="node-sub" x="${pn.x + pn.width - 14}" y="${pn.y + pn.height - 19}" text-anchor="end">${n.progress_percent}%</text>
      `
        : "";

    const agentBadgeSvg =
      n.assigned_agent && !isBar
        ? (() => {
            const label = truncate(n.assigned_agent, 14);
            const w = Math.max(54, label.length * 6.2 + 14);
            return `
              <g transform="translate(${pn.x + 12}, ${pn.y + pn.height - 32})">
                <rect class="node-agent-badge" x="0" y="0" width="${w}" height="16" rx="4" />
                <text class="node-agent-text" x="7" y="11">${esc(label)}</text>
              </g>
            `;
          })()
        : "";

    const expandButtonSvg =
      pn.isContainer && pn.collapsed
        ? `
        <g class="subgraph-toggle-btn" data-toggle-subgraph="${esc(pn.id)}" transform="translate(${pn.x + pn.width - 76}, ${pn.y + pn.height - 26})">
          <rect x="0" y="0" width="66" height="19" rx="4" />
          <text x="33" y="12.5" text-anchor="middle" fill="#67e8f9" font-size="10" font-weight="600">+ Expand</text>
        </g>
      `
        : "";

    return `
      <g class="${classes}" data-node-id="${esc(pn.id)}">
        <title>${esc(n.title)} (${esc(n.id)}) — ${esc(n.kind)} / ${esc(n.status)}</title>
        ${shapeSvg}
        <text class="node-kind-tag" x="${textStartX}" y="${pn.y + 18}" text-anchor="${textAnchor}">
          ${esc(kindBadge)}${n.compartment && !isBar ? ` · ${esc(truncate(n.compartment, 10))}` : ""}
        </text>
        ${
          !isBar && attemptLabel
            ? `<text class="node-sub" x="${pn.x + pn.width - 14}" y="${pn.y + 18}" text-anchor="end">${esc(attemptLabel)}</text>`
            : ""
        }
        <text class="node-title ${v.strikethrough ? "strikethrough" : ""}" x="${textStartX}" y="${pn.y + 38}" text-anchor="${textAnchor}">
          ${esc(truncate(n.title, maxChars))}
        </text>
        <text class="node-sub" x="${textStartX}" y="${pn.y + 54}" text-anchor="${textAnchor}">
          ${esc(progPill || truncate(n.id, maxChars))}
        </text>
        ${agentBadgeSvg}
        ${progressBarSvg}
        ${expandButtonSvg}
      </g>
    `;
  }

  private renderMinimap(): void {
    const svg = this.root.querySelector<SVGSVGElement>("#minimap-svg");
    const stage = this.root.querySelector<HTMLElement>("#canvas-stage");
    if (!svg || !stage || !this.layout) {
      return;
    }

    const layout = this.layout;
    const mmW = 196;
    const mmH = 126;
    const scale = Math.min((mmW - 12) / Math.max(1, layout.width), (mmH - 12) / Math.max(1, layout.height));
    const offsetX = (mmW - layout.width * scale) / 2;
    const offsetY = (mmH - layout.height * scale) / 2;

    const rects = [...layout.containers, ...layout.nodes]
      .map((pn) => {
        const fill = minimapColor(pn.node.status);
        return `<rect x="${(offsetX + pn.x * scale).toFixed(1)}" y="${(offsetY + pn.y * scale).toFixed(1)}" width="${Math.max(3, pn.width * scale).toFixed(1)}" height="${Math.max(2, pn.height * scale).toFixed(1)}" rx="1.5" fill="${fill}" opacity="${pn.isContainer && !pn.collapsed ? "0.3" : "0.9"}" />`;
      })
      .join("");

    const stageRect = stage.getBoundingClientRect();
    const vx = (-this.viewport.x / this.viewport.scale) * scale + offsetX;
    const vy = (-this.viewport.y / this.viewport.scale) * scale + offsetY;
    const vw = (stageRect.width / this.viewport.scale) * scale;
    const vh = (stageRect.height / this.viewport.scale) * scale;

    svg.setAttribute("viewBox", `0 0 ${mmW} ${mmH}`);
    svg.innerHTML = `
      ${rects}
      <rect class="minimap-viewport" x="${vx.toFixed(1)}" y="${vy.toFixed(1)}" width="${Math.max(10, vw).toFixed(1)}" height="${Math.max(8, vh).toFixed(1)}" />
    `;

    svg.onclick = (e) => {
      const box = svg.getBoundingClientRect();
      const clickX = e.clientX - box.left;
      const clickY = e.clientY - box.top;
      const graphX = (clickX - offsetX) / scale;
      const graphY = (clickY - offsetY) / scale;
      this.viewport.x = stageRect.width / 2 - graphX * this.viewport.scale;
      this.viewport.y = stageRect.height / 2 - graphY * this.viewport.scale;
      this.applyViewportTransform();
    };
  }

  // --- Right Slide-Over Drawer ---

  private renderDrawer(): void {
    const drawer = this.root.querySelector<HTMLElement>("#inspector-drawer");
    if (!drawer) {
      return;
    }
    drawer.classList.toggle("collapsed", !this.drawerOpen);
    if (!this.drawerOpen) {
      return;
    }

    const openGateCount = this.runStatus?.open_gates?.length ?? 0;

    drawer.innerHTML = `
      <div class="drawer-tabs">
        <button class="drawer-tab ${this.drawerTab === "node" ? "active" : ""}" data-drawer-tab="node">Inspector</button>
        <button class="drawer-tab ${this.drawerTab === "gate" ? "active" : ""}" data-drawer-tab="gate">
          Gates ${openGateCount > 0 ? `<span class="pill pill-amber">${openGateCount}</span>` : ""}
        </button>
        <button class="drawer-tab ${this.drawerTab === "state" ? "active" : ""}" data-drawer-tab="state">State &amp; Diff</button>
        <button class="drawer-tab ${this.drawerTab === "timeline" ? "active" : ""}" data-drawer-tab="timeline">Events &amp; Chk</button>
        <button id="btn-close-drawer" class="drawer-close" title="Close drawer">✕</button>
      </div>
      <div id="drawer-body" class="drawer-body"></div>
    `;

    drawer.querySelectorAll<HTMLButtonElement>("[data-drawer-tab]").forEach((btn) => {
      btn.addEventListener("click", () => {
        this.drawerTab = btn.dataset.drawerTab as DrawerTab;
        this.renderHeader();
        this.renderDrawer();
      });
    });

    drawer.querySelector("#btn-close-drawer")?.addEventListener("click", () => {
      this.drawerOpen = false;
      this.renderHeader();
      this.renderDrawer();
    });

    const body = drawer.querySelector<HTMLElement>("#drawer-body")!;
    switch (this.drawerTab) {
      case "node":
        this.renderNodeInspector(body);
        break;
      case "gate":
        this.renderGateDrawer(body);
        break;
      case "state":
        this.renderStateDrawer(body);
        break;
      case "timeline":
        this.renderTimelineDrawer(body);
        break;
    }
  }

  private renderNodeInspector(container: HTMLElement): void {
    const node =
      this.selectedNodeDetail?.node ??
      (this.runStatus?.nodes ?? []).find((n) => n.id === this.selectedNodeId);

    if (!node) {
      container.innerHTML = `
        <div class="section-card">
          <h3 class="section-title">Node Inspector</h3>
          <p style="margin:0;color:var(--text-secondary);">
            Click any node on the canvas to inspect its status, live lease countdown, acceptance criteria, attempt history, artifacts, and operator override controls.
          </p>
        </div>
      `;
      return;
    }

    const detail = this.selectedNodeDetail;
    const attempts = detail?.attempts ?? [];
    const artifacts = detail?.artifacts ?? [];
    const nodeEvents = detail?.events ?? [];
    const failureContext = detail?.failure_context ?? node.last_error;

    const backEdgesForNode = (this.runStatus?.edges ?? []).filter(
      (e) => e.is_back_edge && (e.from === node.id || e.to === node.id),
    );

    const activeAttempt =
      attempts.find((a) => a.attempt === this.selectedAttempt) ??
      attempts[attempts.length - 1] ??
      null;

    // Combine declared acceptance criteria with attested criteria_results and failing_criteria.
    const latestResults = extractCriteriaResults(attempts);
    const failingCriteria = extractFailingCriteria(attempts, failureContext);
    const criteriaRows = buildCriteriaView(
      node.acceptance_criteria ?? [],
      latestResults,
      failingCriteria,
    );
    const validatorResults = extractValidatorResults(attempts, failureContext);
    const validatorRows = buildValidatorRows(node.validators ?? [], validatorResults);

    const canRetry = node.status === "failed" || node.status === "blocked";
    const canRelease = node.status === "in_progress";

    container.innerHTML = `
      <div class="section-card">
        <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
          <div>
            <div style="font-size:15px;font-weight:700;">${esc(node.title)}</div>
            <div class="mono" style="font-size:11.5px;color:var(--text-muted);">${esc(node.id)}</div>
          </div>
          <span class="pill ${statusPillClass(node.status)}"><span class="pill-dot"></span>${esc(node.status)}</span>
        </div>
        ${node.description ? `<p style="margin:2px 0 0;color:var(--text-secondary);">${esc(node.description)}</p>` : ""}
        <div class="kv-grid" style="margin-top:4px;">
          <span class="kv-label">Kind</span>
          <span class="kv-value mono">${esc(node.kind)}</span>
          <span class="kv-label">Attempt</span>
          <span class="kv-value mono">Attempt ${node.attempt} / ${node.max_retries}</span>
          ${
            node.compartment
              ? `<span class="kv-label">Compartment</span><span class="kv-value"><span class="pill pill-cyan mono">${esc(node.compartment)}</span></span>`
              : ""
          }
          <span class="kv-label">Assigned Agent</span>
          <span class="kv-value mono">${esc(node.assigned_agent || "—")}</span>
          <span class="kv-label">Lease TTL</span>
          <span class="kv-value mono">
            ${
              node.lease_expires_at
                ? `<span data-lease-expires="${esc(node.lease_expires_at)}">${esc(formatLeaseCountdown(node.lease_expires_at))}</span>`
                : "No active lease"
            }
          </span>
          <span class="kv-label">Progress</span>
          <span class="kv-value mono">${node.progress_percent}% ${node.progress_summary ? `— ${esc(node.progress_summary)}` : ""}</span>
        </div>
      </div>

      <div class="section-card">
        <h3 class="section-title">Manual Operator Overrides</h3>
        <div class="override-bar">
          <button id="btn-override-retry" class="btn btn-sm btn-warn" ${canRetry ? "" : "disabled"}>
            ↻ Retry Node
          </button>
          <button id="btn-override-release" class="btn btn-sm btn-danger" ${canRelease ? "" : "disabled"}>
            ⊘ Force-Release Lease
          </button>
        </div>
        <div style="display:flex;align-items:center;gap:6px;flex-wrap:wrap;margin-top:4px;">
          ${
            backEdgesForNode.length > 0
              ? `
            <select id="sel-bump-edge" class="select" style="flex:1;min-width:120px;">
              <option value="">All node back-edges</option>
              ${backEdgesForNode
                .map(
                  (e) =>
                    `<option value="${esc(e.id)}" ${this.budgetBumpEdgeId === e.id ? "selected" : ""}>${esc(e.id)} (${e.traversal_count}/${e.max_traversals})</option>`,
                )
                .join("")}
            </select>
          `
              : ""
          }
          <input id="inp-bump-amount" class="input mono" type="number" min="1" max="50" value="${esc(this.budgetBumpAmount)}" style="width:62px;" aria-label="Extra cycle budget" />
          <button id="btn-override-budget" class="btn btn-sm btn-primary">+ Increase Cycle Budget</button>
        </div>
      </div>

      ${
        failureContext
          ? `
        <div class="section-card" style="border-color:var(--crimson-stroke);">
          <h3 class="section-title" style="color:var(--crimson-text);">Failure Diagnostics / Back-Edge Context</h3>
          <pre class="code-block">${esc(JSON.stringify(failureContext, null, 2))}</pre>
        </div>
      `
          : ""
      }

      ${
        validatorRows.length > 0
          ? `
        <div class="section-card">
          <h3 class="section-title">Code-Check Validators (${validatorRows.length})</h3>
          <ul class="criteria-list">
            ${validatorRows
              .map(
                (v) => `
              <li class="criteria-item">
                <span class="pill ${v.state === "passed" ? "pill-emerald" : v.state === "failed" ? "pill-crimson" : "pill-slate"}">
                  ${v.state === "passed" ? "✓ PASS" : v.state === "failed" ? "✕ FAIL" : "○ PENDING"}
                </span>
                <div style="min-width:0;flex:1;">
                  <div>
                    <span class="mono" style="font-weight:600;">${esc(v.name)}</span>
                    <span class="pill pill-slate mono" style="margin-left:6px;">${esc(v.kind)}</span>
                    ${v.durationMS !== undefined ? `<span class="mono" style="font-size:11px;color:var(--text-muted);margin-left:6px;">${v.durationMS}ms</span>` : ""}
                  </div>
                  ${v.target ? `<div class="mono" style="font-size:11px;color:var(--text-secondary);margin-top:2px;word-break:break-all;">${esc(v.target)}</div>` : ""}
                  ${v.detail ? `<div class="mono" style="font-size:11px;color:var(--crimson-text);margin-top:2px;word-break:break-word;">${esc(v.detail)}</div>` : ""}
                </div>
              </li>
            `,
              )
              .join("")}
          </ul>
        </div>
      `
          : ""
      }

      <div class="section-card">
        <h3 class="section-title">Acceptance Criteria (${criteriaRows.length})</h3>
        ${
          criteriaRows.length === 0
            ? `<div style="color:var(--text-muted);">No acceptance criteria declared on this node.</div>`
            : `
          <ul class="criteria-list">
            ${criteriaRows
              .map(
                (c) => `
              <li class="criteria-item">
                <span class="pill ${c.state === "passed" ? "pill-emerald" : c.state === "failed" ? "pill-crimson" : "pill-slate"}">
                  ${c.state === "passed" ? "✓ PASS" : c.state === "failed" ? "✕ FAIL" : "○ PENDING"}
                </span>
                <div style="min-width:0;flex:1;">
                  <div>${esc(c.criterion)}</div>
                  ${c.evidence ? `<div class="mono" style="font-size:11px;color:var(--text-secondary);margin-top:2px;">${esc(c.evidence)}</div>` : ""}
                </div>
              </li>
            `,
              )
              .join("")}
          </ul>
        `
        }
      </div>

      <div class="section-card">
        <h3 class="section-title">Attempt History (${attempts.length})</h3>
        ${
          attempts.length === 0
            ? `<div style="color:var(--text-muted);">No execution attempts recorded yet.</div>`
            : `
          <div class="attempt-tabs">
            ${attempts
              .map(
                (a) => `
              <button class="attempt-tab ${activeAttempt?.attempt === a.attempt ? "active" : ""}" data-attempt-num="${a.attempt}">
                Attempt ${a.attempt} [${esc(a.status)}]
              </button>
            `,
              )
              .join("")}
          </div>
          ${activeAttempt ? renderAttemptDetail(activeAttempt, nodeEvents) : ""}
        `
        }
      </div>

      <div class="section-card">
        <h3 class="section-title">Artifacts (${artifacts.length})</h3>
        ${
          artifacts.length === 0
            ? `<div style="color:var(--text-muted);">No artifacts attached to this node yet.</div>`
            : artifacts.map((art) => renderArtifactCard(art)).join("")
        }
      </div>
    `;

    container.querySelector("#btn-override-retry")?.addEventListener("click", () => {
      void this.handleNodeOverride(node.id, "retry");
    });
    container.querySelector("#btn-override-release")?.addEventListener("click", () => {
      void this.handleNodeOverride(node.id, "release_lease");
    });
    container.querySelector<HTMLSelectElement>("#sel-bump-edge")?.addEventListener("change", (e) => {
      this.budgetBumpEdgeId = (e.target as HTMLSelectElement).value;
    });
    container.querySelector<HTMLInputElement>("#inp-bump-amount")?.addEventListener("input", (e) => {
      this.budgetBumpAmount = (e.target as HTMLInputElement).value;
    });
    container.querySelector("#btn-override-budget")?.addEventListener("click", () => {
      void this.handleNodeOverride(node.id, "bump_budget");
    });

    container.querySelectorAll<HTMLButtonElement>("[data-attempt-num]").forEach((btn) => {
      btn.addEventListener("click", () => {
        this.selectedAttempt = Number.parseInt(btn.dataset.attemptNum ?? "1", 10);
        this.renderDrawer();
      });
    });

    this.bindCopyButtons(container);
  }

  private renderGateDrawer(container: HTMLElement): void {
    const openGates = this.runStatus?.open_gates ?? [];
    if (openGates.length === 0) {
      container.innerHTML = `
        <div class="section-card">
          <h3 class="section-title">Human-in-the-Loop Gates</h3>
          <p style="margin:0;color:var(--text-secondary);">No gates are currently open for this run.</p>
        </div>
      `;
      return;
    }

    const activeGate: GateView =
      openGates.find((g) => g.gate_id === this.selectedGateId) ?? openGates[0];
    this.selectedGateId = activeGate.gate_id;

    const gateContext = activeGate.context ?? {};
    const artifactIds = Array.isArray(gateContext.artifact_ids)
      ? (gateContext.artifact_ids as string[])
      : [];

    container.innerHTML = `
      ${
        openGates.length > 1
          ? `
        <div class="section-card">
          <h3 class="section-title">Open Gates (${openGates.length})</h3>
          <div class="attempt-tabs">
            ${openGates
              .map(
                (g) => `
              <button class="attempt-tab ${g.gate_id === activeGate.gate_id ? "active" : ""}" data-select-gate="${esc(g.gate_id)}">
                ${esc(g.node_id)} (${esc(g.gate_id.slice(0, 10))})
              </button>
            `,
              )
              .join("")}
          </div>
        </div>
      `
          : ""
      }

      <div class="section-card" style="border-color:var(--amber-stroke);">
        <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
          <strong class="mono">${esc(activeGate.node_id)}</strong>
          <span class="pill pill-amber">${esc(activeGate.status)}</span>
        </div>
        <div class="mono" style="font-size:11px;color:var(--text-muted);">
          Gate ID: ${esc(activeGate.gate_id)} · Opened ${esc(formatTimestamp(activeGate.created_at))}
        </div>
        <div style="padding:10px;border-radius:6px;background:rgba(15,23,42,0.85);border:1px solid var(--border-subtle);white-space:pre-wrap;">
          ${esc(activeGate.prompt)}
        </div>
        ${
          artifactIds.length > 0
            ? `
          <div>
            <div class="kv-label" style="margin-bottom:4px;">Referenced Artifacts</div>
            <div style="display:flex;flex-wrap:wrap;gap:4px;">
              ${artifactIds.map((id) => `<span class="pill pill-slate mono">${esc(id)}</span>`).join("")}
            </div>
          </div>
        `
            : ""
        }
        ${
          Object.keys(gateContext).length > 0
            ? `
          <div>
            <div class="kv-label" style="margin-bottom:4px;">Gate Context</div>
            <pre class="code-block">${esc(JSON.stringify(gateContext, null, 2))}</pre>
          </div>
        `
            : ""
        }
      </div>

      <div class="section-card">
        <h3 class="section-title">Resolve Gate</h3>
        <div class="form-field">
          <label for="gate-operator">Resolved By</label>
          <input id="gate-operator" class="input" value="${esc(this.gateOperatorName)}" placeholder="operator" />
        </div>
        <div class="form-field">
          <label for="gate-comment">Decision Comment / Revision Feedback</label>
          <textarea id="gate-comment" class="textarea" placeholder="Optional approval note or revision instructions…">${esc(this.gateComment)}</textarea>
        </div>
        <div class="form-field">
          <label for="gate-extra-budget">Extra Cycle Budget (optional, on revision)</label>
          <input id="gate-extra-budget" class="input mono" type="number" min="0" max="50" value="${esc(this.gateExtraBudget)}" />
        </div>
        <div style="display:flex;flex-wrap:wrap;gap:8px;margin-top:4px;">
          <button id="btn-gate-approve" class="btn btn-success">✓ Approve</button>
          <button id="btn-gate-revision" class="btn btn-warn">↻ Request Revision</button>
          <button id="btn-gate-reject" class="btn btn-danger">✕ Reject</button>
        </div>
      </div>
    `;

    container.querySelectorAll<HTMLButtonElement>("[data-select-gate]").forEach((btn) => {
      btn.addEventListener("click", () => {
        this.selectedGateId = btn.dataset.selectGate ?? null;
        this.renderDrawer();
      });
    });

    container.querySelector<HTMLInputElement>("#gate-operator")?.addEventListener("input", (e) => {
      this.gateOperatorName = (e.target as HTMLInputElement).value;
    });
    container.querySelector<HTMLTextAreaElement>("#gate-comment")?.addEventListener("input", (e) => {
      this.gateComment = (e.target as HTMLTextAreaElement).value;
    });
    container.querySelector<HTMLInputElement>("#gate-extra-budget")?.addEventListener("input", (e) => {
      this.gateExtraBudget = (e.target as HTMLInputElement).value;
    });

    container.querySelector("#btn-gate-approve")?.addEventListener("click", () => {
      void this.handleResolveGate(activeGate.gate_id, "approved");
    });
    container.querySelector("#btn-gate-revision")?.addEventListener("click", () => {
      void this.handleResolveGate(activeGate.gate_id, "revision_requested");
    });
    container.querySelector("#btn-gate-reject")?.addEventListener("click", () => {
      void this.handleResolveGate(activeGate.gate_id, "rejected");
    });
  }

  private renderStateDrawer(container: HTMLElement): void {
    const stateObj = this.runState?.state ?? this.runStatus?.state ?? {};
    const schema = this.runState?.state_schema ?? {};
    const keys = Array.from(new Set([...Object.keys(schema), ...Object.keys(stateObj)])).sort();

    const deltaEvents = [...this.events]
      .filter((e) => e.state_delta && Object.keys(e.state_delta).length > 0)
      .reverse();

    container.innerHTML = `
      <div class="section-card">
        <h3 class="section-title">
          <span>Shared Run State (${keys.length} key${keys.length === 1 ? "" : "s"})</span>
          <span class="pill pill-slate mono">${this.runState?.strict_state ? "strict_state" : "open_state"}</span>
        </h3>
        ${
          keys.length === 0
            ? `<div style="color:var(--text-muted);">No shared state keys recorded for this run.</div>`
            : keys
                .map((k) => {
                  const spec = schema[k];
                  const reducerLabel = spec
                    ? spec.conflict
                      ? `${spec.reducer} (${spec.conflict})`
                      : spec.reducer
                    : "untyped";
                  const val = stateObj[k];
                  return `
                    <div class="state-entry">
                      <div class="state-entry-header">
                        <span class="state-key">${esc(k)}</span>
                        <span class="reducer-badge">${esc(reducerLabel)}</span>
                      </div>
                      ${renderJsonTree(val)}
                    </div>
                  `;
                })
                .join("")
        }
      </div>

      <div class="section-card">
        <h3 class="section-title">Event-by-Event State Delta Diffs (${deltaEvents.length})</h3>
        ${
          deltaEvents.length === 0
            ? `<div style="color:var(--text-muted);">No state delta events emitted yet.</div>`
            : deltaEvents
                .map(
                  (ev) => `
              <div class="event-item">
                <div class="event-header">
                  <span>
                    <span class="event-seq">#${ev.seq}</span>
                    <span class="event-type">${esc(ev.event_type)}</span>
                    ${ev.node_id ? `<span class="mono" style="color:var(--text-secondary);">(${esc(ev.node_id)})</span>` : ""}
                  </span>
                  <span class="mono" style="color:var(--text-muted);font-size:11px;">${esc(formatTimestamp(ev.ts))}</span>
                </div>
                <pre class="code-block">${esc(JSON.stringify(ev.state_delta, null, 2))}</pre>
              </div>
            `,
                )
                .join("")
        }
      </div>
    `;
  }

  private renderTimelineDrawer(container: HTMLElement): void {
    const eventTypes = Array.from(new Set(this.events.map((e) => e.event_type))).sort();
    const nodeIds = Array.from(
      new Set(this.events.map((e) => e.node_id).filter((n): n is string => Boolean(n))),
    ).sort();

    const filteredEvents = [...this.events]
      .reverse()
      .filter((ev) => {
        if (this.eventTypeFilter && ev.event_type !== this.eventTypeFilter) {
          return false;
        }
        if (this.eventNodeFilter && ev.node_id !== this.eventNodeFilter) {
          return false;
        }
        const q = this.eventSearchQuery.trim().toLowerCase();
        if (q) {
          const raw = `${ev.seq} ${ev.event_type} ${ev.actor_id} ${ev.node_id ?? ""} ${JSON.stringify(ev.payload)}`.toLowerCase();
          if (!raw.includes(q)) {
            return false;
          }
        }
        return true;
      });

    const chkOptions = this.checkpoints
      .map(
        (c) =>
          `<option value="${esc(c.checkpoint_id)}">#${c.event_seq} — ${esc(c.label)} (${esc(c.reason)})</option>`,
      )
      .join("");

    container.innerHTML = `
      <div class="section-card">
        <h3 class="section-title">Checkpoints (${this.checkpoints.length})</h3>
        <div style="display:flex;gap:6px;">
          <input id="inp-chk-label" class="input" style="flex:1;" placeholder="Checkpoint label (e.g. pre-refactor)" value="${esc(this.checkpointLabelDraft)}" />
          <button id="btn-create-chk" class="btn btn-sm btn-primary">Create Checkpoint</button>
        </div>
        ${
          this.checkpoints.length === 0
            ? `<div style="color:var(--text-muted);">No checkpoints saved yet.</div>`
            : [...this.checkpoints]
                .reverse()
                .map(
                  (c) => `
              <div class="checkpoint-item">
                <div class="event-header">
                  <strong>${esc(c.label)}</strong>
                  <span class="pill pill-slate mono">seq #${c.event_seq} · ${esc(c.reason)}</span>
                </div>
                <div class="mono" style="font-size:11px;color:var(--text-muted);">
                  ${esc(c.checkpoint_id)} · ${esc(formatTimestamp(c.created_at))}
                </div>
                <div class="checkpoint-actions">
                  <button class="btn btn-sm" data-inspect-chk="${esc(c.checkpoint_id)}">Inspect Snapshot</button>
                  <button class="btn btn-sm btn-warn" data-rollback-chk="${esc(c.checkpoint_id)}">Rollback / Fork…</button>
                </div>
              </div>
            `,
                )
                .join("")
        }
        ${
          this.inspectedCheckpoint
            ? `
          <div style="border-top:1px solid var(--border-subtle);padding-top:8px;">
            <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:6px;">
              <strong>Snapshot: ${esc(this.inspectedCheckpoint.checkpoint.label)} (seq #${this.inspectedCheckpoint.snapshot.event_seq})</strong>
              <button id="btn-close-snapshot" class="btn btn-sm">✕</button>
            </div>
            <div class="kv-grid" style="margin-bottom:6px;">
              <span class="kv-label">Run Status</span>
              <span class="kv-value mono">${esc(this.inspectedCheckpoint.snapshot.status)} (rev ${this.inspectedCheckpoint.snapshot.revision})</span>
              <span class="kv-label">Node Counts</span>
              <span class="kv-value mono">${esc(formatCountsSummary(this.inspectedCheckpoint.snapshot.counts))}</span>
            </div>
            <pre class="code-block">${esc(JSON.stringify(this.inspectedCheckpoint.snapshot.state, null, 2))}</pre>
          </div>
        `
            : ""
        }
      </div>

      ${
        this.checkpoints.length > 0
          ? `
        <div class="section-card">
          <h3 class="section-title">Diff Checkpoints</h3>
          <div style="display:flex;gap:6px;flex-wrap:wrap;">
            <select id="sel-diff-a" class="select" style="flex:1;min-width:140px;">
              <option value="">Base checkpoint…</option>
              ${chkOptions}
            </select>
            <select id="sel-diff-b" class="select" style="flex:1;min-width:140px;">
              <option value="__live__">Compare vs Live Run</option>
              ${chkOptions}
            </select>
          </div>
          ${this.renderCheckpointDiffView()}
        </div>
      `
          : ""
      }

      <div class="section-card">
        <h3 class="section-title">Audit Event Stream (${filteredEvents.length}/${this.events.length})</h3>
        <div style="display:flex;gap:6px;flex-wrap:wrap;">
          <input id="ev-search" class="input" style="flex:1;min-width:120px;" placeholder="Filter payload/actor…" value="${esc(this.eventSearchQuery)}" />
          <select id="ev-type-filter" class="select">
            <option value="">All types</option>
            ${eventTypes.map((t) => `<option value="${esc(t)}" ${this.eventTypeFilter === t ? "selected" : ""}>${esc(t)}</option>`).join("")}
          </select>
          <select id="ev-node-filter" class="select">
            <option value="">All nodes</option>
            ${nodeIds.map((nid) => `<option value="${esc(nid)}" ${this.eventNodeFilter === nid ? "selected" : ""}>${esc(nid)}</option>`).join("")}
          </select>
        </div>
        ${
          filteredEvents.length === 0
            ? `<div style="color:var(--text-muted);">No matching events.</div>`
            : filteredEvents
                .slice(0, 120)
                .map(
                  (ev) => `
              <div class="event-item">
                <div class="event-header">
                  <span>
                    <span class="event-seq">#${ev.seq}</span>
                    <span class="event-type">${esc(ev.event_type)}</span>
                  </span>
                  <span class="mono" style="font-size:10.5px;color:var(--text-muted);">${esc(formatTimestamp(ev.ts))}</span>
                </div>
                <div class="mono" style="font-size:11px;color:var(--text-secondary);">
                  ${esc(ev.actor_type)}:${esc(ev.actor_id)}
                  ${ev.node_id ? ` · node=${esc(ev.node_id)}` : ""}
                  ${ev.edge_id ? ` · edge=${esc(ev.edge_id)}` : ""}
                </div>
                ${
                  ev.payload && Object.keys(ev.payload).length > 0
                    ? `<details class="json-details"><summary>payload</summary><pre class="code-block">${esc(JSON.stringify(ev.payload, null, 2))}</pre></details>`
                    : ""
                }
              </div>
            `,
                )
                .join("")
        }
      </div>
    `;

    // Bind checkpoint & event controls.
    const chkInput = container.querySelector<HTMLInputElement>("#inp-chk-label");
    chkInput?.addEventListener("input", () => {
      this.checkpointLabelDraft = chkInput.value;
    });
    container.querySelector("#btn-create-chk")?.addEventListener("click", () => {
      void this.handleCreateCheckpoint();
    });

    container.querySelectorAll<HTMLButtonElement>("[data-inspect-chk]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const cid = btn.dataset.inspectChk;
        if (cid) {
          void this.inspectCheckpoint(cid);
        }
      });
    });

    container.querySelector("#btn-close-snapshot")?.addEventListener("click", () => {
      this.inspectedCheckpoint = null;
      this.renderDrawer();
    });

    container.querySelectorAll<HTMLButtonElement>("[data-rollback-chk]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const cid = btn.dataset.rollbackChk;
        const chk = this.checkpoints.find((c) => c.checkpoint_id === cid);
        if (chk) {
          this.rollbackModal = {
            checkpoint: chk,
            mode: "in_place",
            reason: "",
            submitting: false,
          };
          this.renderModal();
        }
      });
    });

    const selA = container.querySelector<HTMLSelectElement>("#sel-diff-a");
    const selB = container.querySelector<HTMLSelectElement>("#sel-diff-b");
    if (selA) {
      selA.value = this.diffCheckpointA;
      selA.addEventListener("change", () => {
        this.diffCheckpointA = selA.value;
        void this.loadCheckpointDiff();
      });
    }
    if (selB) {
      selB.value = this.diffCheckpointB || "__live__";
      selB.addEventListener("change", () => {
        this.diffCheckpointB = selB.value;
        void this.loadCheckpointDiff();
      });
    }

    container.querySelector<HTMLInputElement>("#ev-search")?.addEventListener("input", (e) => {
      this.eventSearchQuery = (e.target as HTMLInputElement).value;
      this.renderDrawer();
    });
    container.querySelector<HTMLSelectElement>("#ev-type-filter")?.addEventListener("change", (e) => {
      this.eventTypeFilter = (e.target as HTMLSelectElement).value;
      this.renderDrawer();
    });
    container.querySelector<HTMLSelectElement>("#ev-node-filter")?.addEventListener("change", (e) => {
      this.eventNodeFilter = (e.target as HTMLSelectElement).value;
      this.renderDrawer();
    });
  }

  private renderCheckpointDiffView(): string {
    if (!this.diffDetailA) {
      return `<div style="color:var(--text-muted);font-size:11.5px;">Select a base checkpoint to compare node statuses and shared state.</div>`;
    }
    const baseSnap = this.diffDetailA.snapshot;
    const targetNodes = this.diffDetailB
      ? this.diffDetailB.snapshot.nodes
      : (this.runStatus?.nodes ?? []);
    const targetState = this.diffDetailB
      ? this.diffDetailB.snapshot.state
      : (this.runState?.state ?? this.runStatus?.state ?? {});

    const baseNodeMap = new Map(baseSnap.nodes.map((n) => [n.id, n]));
    const targetNodeMap = new Map(targetNodes.map((n) => [n.id, n]));
    const allNodeIds = Array.from(new Set([...baseNodeMap.keys(), ...targetNodeMap.keys()])).sort();

    const nodeDiffs: string[] = [];
    for (const id of allNodeIds) {
      const a = baseNodeMap.get(id);
      const b = targetNodeMap.get(id);
      if (!a && b) {
        nodeDiffs.push(`<div class="diff-added mono">+ ${esc(id)}: ${esc(b.status)}</div>`);
      } else if (a && !b) {
        nodeDiffs.push(`<div class="diff-removed mono">- ${esc(id)}: ${esc(a.status)}</div>`);
      } else if (a && b && (a.status !== b.status || a.attempt !== b.attempt)) {
        nodeDiffs.push(
          `<div class="diff-changed mono">~ ${esc(id)}: ${esc(a.status)} (att ${a.attempt}) → ${esc(b.status)} (att ${b.attempt})</div>`,
        );
      }
    }

    const stateKeys = Array.from(
      new Set([...Object.keys(baseSnap.state ?? {}), ...Object.keys(targetState ?? {})]),
    ).sort();
    const stateDiffs: string[] = [];
    for (const k of stateKeys) {
      const aVal = JSON.stringify(baseSnap.state?.[k]);
      const bVal = JSON.stringify(targetState?.[k]);
      if (aVal !== bVal) {
        stateDiffs.push(
          `<div class="diff-changed mono">~ state.${esc(k)}: ${esc(aVal ?? "undefined")} → ${esc(bVal ?? "undefined")}</div>`,
        );
      }
    }

    if (nodeDiffs.length === 0 && stateDiffs.length === 0) {
      return `<div style="color:var(--emerald-text);font-size:12px;">Snapshots are identical.</div>`;
    }
    return `
      <div class="code-block" style="display:flex;flex-direction:column;gap:3px;">
        ${nodeDiffs.join("")}
        ${stateDiffs.join("")}
      </div>
    `;
  }

  // --- Modals & Toasts ---

  private renderModal(): void {
    const slot = this.root.querySelector<HTMLElement>("#modal-slot");
    if (!slot) {
      return;
    }

    if (this.rollbackModal) {
      const m = this.rollbackModal;
      slot.innerHTML = `
        <div class="modal-backdrop" role="dialog" aria-modal="true">
          <div class="modal-card">
            <div class="modal-header">
              <span>Rollback / Fork from Checkpoint</span>
              <button id="btn-modal-cancel" class="btn btn-sm">✕</button>
            </div>
            <div style="color:var(--text-secondary);">
              Target checkpoint: <strong class="mono">${esc(m.checkpoint.label)}</strong> (seq #${m.checkpoint.event_seq}).
              Event history is preserved in both modes.
            </div>
            <div class="form-field">
              <label for="rb-mode">Mode</label>
              <select id="rb-mode" class="select">
                <option value="in_place" ${m.mode === "in_place" ? "selected" : ""}>in_place — Rewind active run &amp; revoke active leases</option>
                <option value="fork" ${m.mode === "fork" ? "selected" : ""}>fork — Create new branched run without modifying original</option>
              </select>
            </div>
            <div class="form-field">
              <label for="rb-reason">Reason</label>
              <input id="rb-reason" class="input" value="${esc(m.reason)}" placeholder="Optional audit reason…" />
            </div>
            <div class="modal-footer">
              <button id="btn-rb-cancel" class="btn">Cancel</button>
              <button id="btn-rb-confirm" class="btn ${m.mode === "fork" ? "btn-primary" : "btn-danger"}" ${m.submitting ? "disabled" : ""}>
                ${m.submitting ? "Applying…" : m.mode === "fork" ? "Confirm Fork" : "Confirm Rollback"}
              </button>
            </div>
          </div>
        </div>
      `;

      const close = (): void => {
        this.rollbackModal = null;
        this.renderModal();
      };
      slot.querySelector("#btn-modal-cancel")?.addEventListener("click", close);
      slot.querySelector("#btn-rb-cancel")?.addEventListener("click", close);
      slot.querySelector<HTMLSelectElement>("#rb-mode")?.addEventListener("change", (e) => {
        if (this.rollbackModal) {
          this.rollbackModal.mode = (e.target as HTMLSelectElement).value as "in_place" | "fork";
          this.renderModal();
        }
      });
      slot.querySelector<HTMLInputElement>("#rb-reason")?.addEventListener("input", (e) => {
        if (this.rollbackModal) {
          this.rollbackModal.reason = (e.target as HTMLInputElement).value;
        }
      });
      slot.querySelector("#btn-rb-confirm")?.addEventListener("click", () => {
        void this.handleConfirmRollback();
      });
      return;
    }

    if (this.tokenModalOpen) {
      slot.innerHTML = `
        <div class="modal-backdrop" role="dialog" aria-modal="true">
          <div class="modal-card">
            <div class="modal-header">
              <span>Hub Operator Token (X-Organon-Token)</span>
              <button id="btn-tok-close" class="btn btn-sm">✕</button>
            </div>
            <div style="color:var(--text-secondary);">
              Mutating operator controls (gate resolution, pause/resume, node overrides, checkpoints, rollback) require the per-hub 256-bit CSRF token stored in <code>sessionStorage</code>.
            </div>
            <div class="form-field">
              <label for="inp-hub-token">Token</label>
              <input id="inp-hub-token" class="input mono" type="password" value="${esc(this.api.getToken() ?? "")}" placeholder="Paste 64-char hex token from visualizer_url" />
            </div>
            <div class="modal-footer">
              <button id="btn-tok-cancel" class="btn">Cancel</button>
              <button id="btn-tok-save" class="btn btn-primary">Save to Session</button>
            </div>
          </div>
        </div>
      `;
      const close = (): void => {
        this.tokenModalOpen = false;
        this.renderModal();
      };
      slot.querySelector("#btn-tok-close")?.addEventListener("click", close);
      slot.querySelector("#btn-tok-cancel")?.addEventListener("click", close);
      slot.querySelector("#btn-tok-save")?.addEventListener("click", () => {
        const val = slot.querySelector<HTMLInputElement>("#inp-hub-token")?.value.trim() ?? "";
        this.api.setToken(val || null);
        try {
          if (val) {
            window.sessionStorage.setItem(TOKEN_STORAGE_KEY, val);
          } else {
            window.sessionStorage.removeItem(TOKEN_STORAGE_KEY);
          }
        } catch {
          // Ignore storage restrictions.
        }
        this.tokenModalOpen = false;
        this.renderHeader();
        this.renderModal();
        this.toast("success", val ? "Operator token saved in sessionStorage." : "Operator token cleared.");
      });
      return;
    }

    slot.innerHTML = "";
  }

  private bindCopyButtons(container: HTMLElement): void {
    container.querySelectorAll<HTMLButtonElement>("[data-copy-text]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const text = btn.dataset.copyText ?? "";
        if (!text) {
          return;
        }
        if (navigator.clipboard?.writeText) {
          void navigator.clipboard.writeText(text).then(
            () => this.toast("info", "Copied to clipboard."),
            () => this.toast("error", "Clipboard write denied."),
          );
        }
      });
    });
  }

  private toast(kind: ToastItem["kind"], message: string): void {
    const id = this.nextToastId++;
    this.toasts.push({ id, kind, message });
    this.renderToasts();
    window.setTimeout(() => {
      this.toasts = this.toasts.filter((t) => t.id !== id);
      this.renderToasts();
    }, 4200);
  }

  private showError(err: unknown, fallback: string): void {
    if (err instanceof ApiError) {
      this.toast("error", `${err.code}: ${err.message}`);
    } else if (err instanceof Error) {
      this.toast("error", `${fallback}: ${err.message}`);
    } else {
      this.toast("error", fallback);
    }
  }

  private renderToasts(): void {
    const el = this.root.querySelector<HTMLElement>("#toast-stack");
    if (!el) {
      return;
    }
    el.innerHTML = this.toasts
      .map((t) => `<div class="toast toast-${t.kind}">${esc(t.message)}</div>`)
      .join("");
  }
}

// --- Pure Formatting & SVG Shape Helpers ---

function renderNodeShape(
  shape: PositionedNode["visual"]["shape"],
  x: number,
  y: number,
  w: number,
  h: number,
): string {
  switch (shape) {
    case "rounded-rect":
      return `<rect class="node-shape" x="${x}" y="${y}" width="${w}" height="${h}" rx="10" ry="10" />`;
    case "compound-card":
      return `<rect class="node-shape" x="${x}" y="${y}" width="${w}" height="${h}" rx="10" ry="10" stroke-dasharray="6 4" />`;
    case "hexagon": {
      const inset = 16;
      const pts = [
        `${x + inset},${y}`,
        `${x + w - inset},${y}`,
        `${x + w},${y + h / 2}`,
        `${x + w - inset},${y + h}`,
        `${x + inset},${y + h}`,
        `${x},${y + h / 2}`,
      ].join(" ");
      return `<polygon class="node-shape" points="${pts}" />`;
    }
    case "octagon": {
      const c = 15;
      const pts = [
        `${x + c},${y}`,
        `${x + w - c},${y}`,
        `${x + w},${y + c}`,
        `${x + w},${y + h - c}`,
        `${x + w - c},${y + h}`,
        `${x + c},${y + h}`,
        `${x},${y + h - c}`,
        `${x},${y + c}`,
      ].join(" ");
      return `<polygon class="node-shape" points="${pts}" />`;
    }
    case "bar":
      return `
        <rect class="node-shape" x="${x}" y="${y}" width="${w}" height="${h}" rx="6" ry="6" />
        <line x1="${x + 8}" y1="${y + 8}" x2="${x + 8}" y2="${y + h - 8}" stroke="currentColor" stroke-opacity="0.25" stroke-width="2" />
        <line x1="${x + w - 8}" y1="${y + 8}" x2="${x + w - 8}" y2="${y + h - 8}" stroke="currentColor" stroke-opacity="0.25" stroke-width="2" />
      `;
  }
}

function renderAttemptDetail(
  attempt: NodeDetailView["attempts"][number],
  nodeEvents: EventView[],
): string {
  const attemptEvents = nodeEvents.filter((ev) => {
    const pAtt = ev.payload?.attempt;
    return pAtt === attempt.attempt || (!pAtt && ev.ts >= attempt.started_at && (!attempt.finished_at || ev.ts <= attempt.finished_at));
  });

  return `
    <div style="display:flex;flex-direction:column;gap:8px;margin-top:4px;">
      <div class="kv-grid">
        <span class="kv-label">Status</span>
        <span class="kv-value mono">${esc(attempt.status)}</span>
        <span class="kv-label">Agent</span>
        <span class="kv-value mono">${esc(attempt.agent_id || "—")}</span>
        <span class="kv-label">Started</span>
        <span class="kv-value mono">${esc(formatTimestamp(attempt.started_at))}</span>
        ${
          attempt.finished_at
            ? `<span class="kv-label">Finished</span><span class="kv-value mono">${esc(formatTimestamp(attempt.finished_at))}</span>`
            : ""
        }
        ${
          attempt.summary
            ? `<span class="kv-label">Summary</span><span class="kv-value">${esc(attempt.summary)}</span>`
            : ""
        }
      </div>
      ${
        attempt.diagnostics && Object.keys(attempt.diagnostics).length > 0
          ? `
        <div>
          <div class="kv-label" style="margin-bottom:3px;">Diagnostics</div>
          <pre class="code-block">${esc(JSON.stringify(attempt.diagnostics, null, 2))}</pre>
        </div>
      `
          : ""
      }
      ${
        attempt.state_delta && Object.keys(attempt.state_delta).length > 0
          ? `
        <div>
          <div class="kv-label" style="margin-bottom:3px;">State Delta</div>
          <pre class="code-block">${esc(JSON.stringify(attempt.state_delta, null, 2))}</pre>
        </div>
      `
          : ""
      }
      ${
        attemptEvents.length > 0
          ? `
        <div>
          <div class="kv-label" style="margin-bottom:4px;">Progress &amp; Logs (${attemptEvents.length})</div>
          <div style="display:flex;flex-direction:column;gap:4px;">
            ${attemptEvents
              .map(
                (ev) => `
              <div class="event-item">
                <div class="event-header">
                  <span><span class="event-seq">#${ev.seq}</span> <span class="event-type">${esc(ev.event_type)}</span></span>
                  <span class="mono" style="font-size:10.5px;color:var(--text-muted);">${esc(formatTimestamp(ev.ts))}</span>
                </div>
                ${
                  ev.payload?.summary
                    ? `<div>${esc(String(ev.payload.summary))}</div>`
                    : ev.payload?.log_entry
                      ? `<div class="mono" style="font-size:11px;">${esc(JSON.stringify(ev.payload.log_entry))}</div>`
                      : ""
                }
              </div>
            `,
              )
              .join("")}
          </div>
        </div>
      `
          : ""
      }
    </div>
  `;
}

function renderArtifactCard(art: ArtifactView): string {
  const isUrl = /^https?:\/\//i.test(art.uri_or_path);
  return `
    <div class="artifact-item">
      <div class="artifact-row">
        <span class="pill pill-cyan mono">${esc(art.kind)}</span>
        <span class="mono" style="font-size:10.5px;color:var(--text-muted);">att #${art.attempt} · ${esc(formatTimestamp(art.created_at))}</span>
      </div>
      <div class="artifact-row">
        ${
          isUrl
            ? `<a class="artifact-link mono" href="${esc(art.uri_or_path)}" target="_blank" rel="noopener noreferrer">${esc(art.uri_or_path)}</a>`
            : `<code style="word-break:break-all;">${esc(art.uri_or_path)}</code>`
        }
        <button class="btn btn-sm" data-copy-text="${esc(art.uri_or_path)}" title="Copy URI/path">Copy</button>
      </div>
      ${
        art.sha256
          ? `
        <div class="artifact-row" style="font-size:11px;color:var(--text-secondary);">
          <span class="mono">sha256: ${esc(art.sha256.slice(0, 16))}…</span>
          <button class="btn btn-sm" data-copy-text="${esc(art.sha256)}" title="Copy full SHA-256">Copy SHA</button>
        </div>
      `
          : ""
      }
    </div>
  `;
}

function renderJsonTree(value: unknown, depth = 0): string {
  if (value === null || value === undefined) {
    return `<span class="json-leaf-null mono">null</span>`;
  }
  if (typeof value === "string") {
    return `<span class="json-leaf-string mono">"${esc(value)}"</span>`;
  }
  if (typeof value === "number") {
    return `<span class="json-leaf-number mono">${value}</span>`;
  }
  if (typeof value === "boolean") {
    return `<span class="json-leaf-bool mono">${String(value)}</span>`;
  }
  if (Array.isArray(value)) {
    if (value.length === 0) {
      return `<span class="mono" style="color:var(--text-muted);">[]</span>`;
    }
    return `
      <details class="json-details" ${depth < 1 ? "open" : ""}>
        <summary>Array(${value.length})</summary>
        <div style="padding-left:12px;border-left:1px solid var(--border-subtle);margin-top:3px;display:flex;flex-direction:column;gap:2px;">
          ${value.map((item, i) => `<div><span style="color:var(--text-muted);">${i}:</span> ${renderJsonTree(item, depth + 1)}</div>`).join("")}
        </div>
      </details>
    `;
  }
  if (typeof value === "object") {
    const entries = Object.entries(value as Record<string, unknown>);
    if (entries.length === 0) {
      return `<span class="mono" style="color:var(--text-muted);">{}</span>`;
    }
    return `
      <details class="json-details" ${depth < 1 ? "open" : ""}>
        <summary>Object(${entries.length} keys)</summary>
        <div style="padding-left:12px;border-left:1px solid var(--border-subtle);margin-top:3px;display:flex;flex-direction:column;gap:2px;">
          ${entries.map(([k, v]) => `<div><span style="color:#93c5fd;">${esc(k)}:</span> ${renderJsonTree(v, depth + 1)}</div>`).join("")}
        </div>
      </details>
    `;
  }
  return `<span class="mono">${esc(String(value))}</span>`;
}

function extractValidatorResults(
  attempts: NodeDetailView["attempts"],
  failureContext?: Record<string, unknown>,
): ValidatorResult[] {
  const fromDiag = (obj?: Record<string, unknown>): ValidatorResult[] | null => {
    if (!obj) {
      return null;
    }
    if (Array.isArray(obj.validator_results)) {
      return obj.validator_results as ValidatorResult[];
    }
    const nested = obj.diagnostics as Record<string, unknown> | undefined;
    if (nested && Array.isArray(nested.validator_results)) {
      return nested.validator_results as ValidatorResult[];
    }
    return null;
  };
  for (let i = attempts.length - 1; i >= 0; i--) {
    const found = fromDiag(attempts[i].diagnostics);
    if (found) {
      return found;
    }
  }
  return fromDiag(failureContext) ?? [];
}

function formatValidatorTarget(spec?: ValidatorSpec): string {
  if (!spec) {
    return "";
  }
  if (spec.kind === "command") {
    return [spec.command ?? "", ...(spec.args ?? [])].filter(Boolean).join(" ");
  }
  if (spec.kind === "shell") {
    return spec.command ?? "";
  }
  if (spec.kind === "file_contains") {
    return spec.path ? `${spec.path} (contains ${JSON.stringify(spec.contains ?? "")})` : "";
  }
  if (spec.kind === "file_exists") {
    return spec.path ?? "";
  }
  return spec.command ?? spec.path ?? "";
}

function buildValidatorRows(
  declared: ValidatorSpec[],
  results: ValidatorResult[],
): Array<{
  name: string;
  kind: string;
  state: "passed" | "failed" | "pending";
  target: string;
  durationMS?: number;
  detail?: string;
}> {
  const byName = new Map<string, ValidatorResult>();
  for (const r of results) {
    byName.set(r.name, r);
  }
  return declared.map((spec, idx) => {
    const name = spec.name || `validator_${idx + 1}`;
    const res = byName.get(name);
    const kind = spec.kind || res?.kind || "shell";
    const target = formatValidatorTarget(spec);
    if (!res) {
      return { name, kind, state: "pending", target };
    }
    const detail = !res.passed
      ? [res.error, res.stderr?.trim()].filter(Boolean).join(" — ")
      : undefined;
    return {
      name,
      kind,
      state: res.passed ? "passed" : "failed",
      target,
      durationMS: res.duration_ms,
      detail: detail ? truncate(detail, 240) : undefined,
    };
  });
}

function extractCriteriaResults(
  attempts: NodeDetailView["attempts"],
): CriteriaResult[] {
  for (let i = attempts.length - 1; i >= 0; i--) {
    const diag = attempts[i].diagnostics;
    const raw = diag?.criteria_results;
    if (Array.isArray(raw)) {
      return raw as CriteriaResult[];
    }
  }
  return [];
}

function extractFailingCriteria(
  attempts: NodeDetailView["attempts"],
  failureContext?: Record<string, unknown>,
): Set<string> {
  const out = new Set<string>();
  const addFrom = (obj?: Record<string, unknown>): void => {
    const raw = obj?.failing_criteria;
    if (Array.isArray(raw)) {
      for (const item of raw) {
        if (typeof item === "string") {
          out.add(item);
        }
      }
    }
  };
  addFrom(failureContext);
  if (attempts.length > 0) {
    addFrom(attempts[attempts.length - 1].diagnostics);
  }
  return out;
}

function buildCriteriaView(
  declared: string[],
  attested: CriteriaResult[],
  failing: Set<string>,
): Array<{ criterion: string; state: "passed" | "failed" | "pending"; evidence?: string }> {
  const byText = new Map<string, CriteriaResult>();
  for (const r of attested) {
    byText.set(r.criterion, r);
  }
  const seen = new Set<string>();
  const rows: Array<{
    criterion: string;
    state: "passed" | "failed" | "pending";
    evidence?: string;
  }> = [];

  for (const text of declared) {
    seen.add(text);
    const res = byText.get(text);
    if (res) {
      rows.push({
        criterion: text,
        state: res.passed ? "passed" : "failed",
        evidence: res.evidence,
      });
    } else if (failing.has(text)) {
      rows.push({ criterion: text, state: "failed" });
    } else {
      rows.push({ criterion: text, state: "pending" });
    }
  }
  for (const r of attested) {
    if (!seen.has(r.criterion)) {
      rows.push({
        criterion: r.criterion,
        state: r.passed ? "passed" : "failed",
        evidence: r.evidence,
      });
    }
  }
  return rows;
}

function formatLeaseCountdown(iso: string): string {
  const ms = Date.parse(iso) - Date.now();
  if (!Number.isFinite(ms)) {
    return iso;
  }
  if (ms <= 0) {
    return "Expired";
  }
  const totalSec = Math.ceil(ms / 1000);
  const mins = Math.floor(totalSec / 60);
  const secs = totalSec % 60;
  return mins > 0 ? `${mins}m ${String(secs).padStart(2, "0")}s remaining` : `${secs}s remaining`;
}

function formatTimestamp(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) {
    return iso;
  }
  return d.toISOString().replace("T", " ").slice(0, 19) + "Z";
}

function formatCountsSummary(counts: Record<string, number>): string {
  return Object.entries(counts)
    .filter(([, v]) => v > 0)
    .map(([k, v]) => `${k}:${v}`)
    .join(" · ");
}

function ssePillInfo(state: StreamConnectionState): { cls: string; label: string } {
  switch (state) {
    case "connected":
      return { cls: "pill-emerald", label: "SSE Live" };
    case "connecting":
      return { cls: "pill-cyan", label: "SSE Connecting" };
    case "reconnecting":
      return { cls: "pill-amber", label: "SSE Reconnecting" };
    default:
      return { cls: "pill-slate", label: "SSE Idle" };
  }
}

function statusPillClass(status: NodeStatus): string {
  switch (status) {
    case "pending":
      return "pill-slate";
    case "ready":
      return "pill-cyan";
    case "in_progress":
      return "pill-blue";
    case "blocked":
      return "pill-amber";
    case "passed":
      return "pill-emerald";
    case "failed":
      return "pill-crimson";
    case "skipped":
      return "pill-dimmed";
  }
}

function runStatusPillClass(status: string): string {
  switch (status) {
    case "running":
      return "pill-blue";
    case "waiting_gate":
    case "paused":
      return "pill-amber";
    case "completed":
      return "pill-emerald";
    case "failed":
    case "aborted":
      return "pill-crimson";
    default:
      return "pill-slate";
  }
}

function minimapColor(status: NodeStatus): string {
  switch (status) {
    case "ready":
      return "#22d3ee";
    case "in_progress":
      return "#3b82f6";
    case "blocked":
      return "#f59e0b";
    case "passed":
      return "#10b981";
    case "failed":
      return "#ef4444";
    case "skipped":
      return "#334155";
    default:
      return "#64748b";
  }
}

function truncate(s: string, max: number): string {
  return s.length <= max ? s : `${s.slice(0, Math.max(1, max - 1))}…`;
}

function clamp(v: number, lo: number, hi: number): number {
  return Math.max(lo, Math.min(hi, v));
}

function esc(s: string): string {
  return s
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

// Keep SVG_NS referenced cleanly for any future DOM-based SVG extensions.
void SVG_NS;
export type { NodeKind };

// Boot SPA when DOM is ready.
const mountRoot = document.getElementById("app");
if (mountRoot) {
  new OrganonApp(mountRoot);
}
