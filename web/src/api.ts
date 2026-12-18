// HTTP API client + launch-URL token extraction, sessionStorage persistence,
// and history.replaceState URL scrubbing.
// Copyright 2026 ExoKomodo (MIT-0).

import type {
  CheckpointDetailView,
  CheckpointsListResponse,
  ErrorEnvelope,
  GateResolveRequest,
  GateResolveResponse,
  GraphCheckpointResponse,
  GraphEventsResponse,
  GraphRollbackRequest,
  GraphRollbackResponse,
  GraphStatusResponse,
  HealthResponse,
  NodeDetailView,
  OverrideNodeRequest,
  RunsListResponse,
  RunStateView,
} from "./types.ts";

export const TOKEN_STORAGE_KEY = "organon.hub.token";
export const TOKEN_HEADER = "X-Organon-Token";

export interface StorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem?(key: string): void;
}

export interface HistoryLike {
  replaceState(data: unknown, unused: string, url?: string | URL | null): void;
}

export interface LocationLike {
  pathname: string;
  search: string;
  hash: string;
}

export interface StartupAuthContext {
  token: string | null;
  tokenScrubbed: boolean;
  initialRunId: string | null;
  initialGateId: string | null;
  scrubbedUrl: string;
}

/**
 * Extracts ?token= and ?gate= from the launch URL, persists the token into
 * sessionStorage, and scrubs ?token= from the browser address bar via
 * history.replaceState so bearer credentials never linger in URL history or screenshots.
 */
export function extractAndScrubStartupAuth(
  location: LocationLike,
  storage: StorageLike | null,
  history: HistoryLike | null,
): StartupAuthContext {
  const params = new URLSearchParams(location.search);
  const urlToken = params.get("token")?.trim() || null;
  const gateId = params.get("gate")?.trim() || null;

  let token = urlToken;
  let tokenScrubbed = false;

  if (urlToken) {
    if (storage) {
      try {
        storage.setItem(TOKEN_STORAGE_KEY, urlToken);
      } catch {
        // Ignore storage quota/privacy mode failures; keep in memory.
      }
    }
    params.delete("token");
    tokenScrubbed = true;
  } else if (storage) {
    try {
      token = storage.getItem(TOKEN_STORAGE_KEY)?.trim() || null;
    } catch {
      token = null;
    }
  }

  const remaining = params.toString();
  const scrubbedUrl =
    location.pathname +
    (remaining ? `?${remaining}` : "") +
    (location.hash || "");

  if (tokenScrubbed && history) {
    try {
      history.replaceState(null, "", scrubbedUrl);
    } catch {
      // Ignore History API errors in restricted environments.
    }
  }

  const initialRunId = parseRunIdFromPath(location.pathname);

  return {
    token,
    tokenScrubbed,
    initialRunId,
    initialGateId: gateId,
    scrubbedUrl,
  };
}

export function parseRunIdFromPath(pathname: string): string | null {
  const match = /^\/runs\/([^/?#]+)\/?$/.exec(pathname);
  if (!match) {
    return null;
  }
  try {
    return decodeURIComponent(match[1]);
  } catch {
    return match[1];
  }
}

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details?: Record<string, unknown>;

  constructor(
    status: number,
    code: string,
    message: string,
    details?: Record<string, unknown>,
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

export class OrganonAPI {
  private token: string | null;
  private readonly baseUrl: string;
  private readonly fetchImpl: typeof fetch;

  constructor(options?: {
    token?: string | null;
    baseUrl?: string;
    fetchImpl?: typeof fetch;
  }) {
    this.token = options?.token ?? null;
    this.baseUrl = (options?.baseUrl ?? "").replace(/\/+$/, "");
    this.fetchImpl = options?.fetchImpl ?? ((...args) => fetch(...args));
  }

  setToken(token: string | null): void {
    this.token = token?.trim() || null;
  }

  getToken(): string | null {
    return this.token;
  }

  hasToken(): boolean {
    return Boolean(this.token && this.token.length > 0);
  }

  private async request<T>(
    method: "GET" | "POST",
    path: string,
    body?: unknown,
  ): Promise<T> {
    const headers: Record<string, string> = {
      Accept: "application/json",
    };

    if (method === "POST") {
      headers["Content-Type"] = "application/json";
      if (this.token) {
        headers[TOKEN_HEADER] = this.token;
      }
    }

    const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
      method,
      headers,
      body: method === "POST" ? JSON.stringify(body ?? {}) : undefined,
      credentials: "same-origin",
    });

    const text = await res.text();
    let parsed: unknown = null;
    if (text.trim().length > 0) {
      try {
        parsed = JSON.parse(text);
      } catch {
        parsed = null;
      }
    }

    if (!res.ok) {
      const env = parsed as ErrorEnvelope | null;
      const code = env?.error?.code ?? `HTTP_${res.status}`;
      const message =
        env?.error?.message ??
        (text.trim() || `Request failed with HTTP ${res.status}`);
      throw new ApiError(res.status, code, message, env?.error?.details);
    }

    return parsed as T;
  }

  getHealth(): Promise<HealthResponse> {
    return this.request<HealthResponse>("GET", "/healthz");
  }

  listRuns(): Promise<RunsListResponse> {
    return this.request<RunsListResponse>("GET", "/api/runs");
  }

  getRun(runId: string): Promise<GraphStatusResponse> {
    return this.request<GraphStatusResponse>(
      "GET",
      `/api/runs/${encodeURIComponent(runId)}`,
    );
  }

  getRunState(runId: string): Promise<RunStateView> {
    return this.request<RunStateView>(
      "GET",
      `/api/runs/${encodeURIComponent(runId)}/state`,
    );
  }

  getNodeDetail(runId: string, nodeId: string): Promise<NodeDetailView> {
    return this.request<NodeDetailView>(
      "GET",
      `/api/runs/${encodeURIComponent(runId)}/nodes/${encodeURIComponent(nodeId)}`,
    );
  }

  getEvents(
    runId: string,
    opts?: {
      afterSeq?: number;
      limit?: number;
      nodeId?: string;
      eventTypes?: string[];
    },
  ): Promise<GraphEventsResponse> {
    const params = new URLSearchParams();
    if (opts?.afterSeq !== undefined && opts.afterSeq > 0) {
      params.set("after_seq", String(opts.afterSeq));
    }
    if (opts?.limit !== undefined && opts.limit > 0) {
      params.set("limit", String(opts.limit));
    }
    if (opts?.nodeId) {
      params.set("node_id", opts.nodeId);
    }
    if (opts?.eventTypes && opts.eventTypes.length > 0) {
      params.set("event_types", opts.eventTypes.join(","));
    }
    const qs = params.toString();
    return this.request<GraphEventsResponse>(
      "GET",
      `/api/runs/${encodeURIComponent(runId)}/events${qs ? `?${qs}` : ""}`,
    );
  }

  listCheckpoints(runId: string): Promise<CheckpointsListResponse> {
    return this.request<CheckpointsListResponse>(
      "GET",
      `/api/runs/${encodeURIComponent(runId)}/checkpoints`,
    );
  }

  getCheckpointDetail(
    runId: string,
    checkpointId: string,
  ): Promise<CheckpointDetailView> {
    return this.request<CheckpointDetailView>(
      "GET",
      `/api/runs/${encodeURIComponent(runId)}/checkpoints/${encodeURIComponent(checkpointId)}`,
    );
  }

  createCheckpoint(
    runId: string,
    label: string,
  ): Promise<GraphCheckpointResponse> {
    return this.request<GraphCheckpointResponse>(
      "POST",
      `/api/runs/${encodeURIComponent(runId)}/checkpoints`,
      { label },
    );
  }

  resolveGate(
    runId: string,
    gateId: string,
    req: GateResolveRequest,
  ): Promise<GateResolveResponse> {
    return this.request<GateResolveResponse>(
      "POST",
      `/api/runs/${encodeURIComponent(runId)}/gates/${encodeURIComponent(gateId)}/resolve`,
      req,
    );
  }

  overrideNode(
    runId: string,
    nodeId: string,
    req: OverrideNodeRequest,
  ): Promise<GraphStatusResponse> {
    return this.request<GraphStatusResponse>(
      "POST",
      `/api/runs/${encodeURIComponent(runId)}/nodes/${encodeURIComponent(nodeId)}/override`,
      req,
    );
  }

  pauseRun(
    runId: string,
    actor = "operator",
    reason?: string,
  ): Promise<GraphStatusResponse> {
    return this.request<GraphStatusResponse>(
      "POST",
      `/api/runs/${encodeURIComponent(runId)}/pause`,
      { actor, reason },
    );
  }

  resumeRun(
    runId: string,
    actor = "operator",
    reason?: string,
  ): Promise<GraphStatusResponse> {
    return this.request<GraphStatusResponse>(
      "POST",
      `/api/runs/${encodeURIComponent(runId)}/resume`,
      { actor, reason },
    );
  }

  rollbackRun(
    runId: string,
    req: GraphRollbackRequest,
  ): Promise<GraphRollbackResponse> {
    return this.request<GraphRollbackResponse>(
      "POST",
      `/api/runs/${encodeURIComponent(runId)}/rollback`,
      req,
    );
  }
}
