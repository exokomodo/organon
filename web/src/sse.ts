// Resumable Server-Sent Events (SSE) stream client for /api/runs/{run_id}/stream.
// Handles Last-Event-ID / after_seq cursor tracking, event deduplication, and
// bounded exponential backoff reconnection without page reloads.
// Copyright 2026 ExoKomodo (MIT-0).

import type { EventView } from "./types.ts";

export type StreamConnectionState =
  | "disconnected"
  | "connecting"
  | "connected"
  | "reconnecting";

const ORGANON_EVENT_TYPES = [
  "run.created",
  "run.status_changed",
  "run.paused",
  "run.resumed",
  "run.completed",
  "run.failed",
  "run.aborted",
  "run.rolled_back",
  "graph.expanded",
  "graph.patched",
  "node.ready",
  "node.claimed",
  "node.progress",
  "node.completed",
  "node.failed",
  "node.blocked",
  "node.skipped",
  "node.overridden",
  "lease.expired",
  "edge.traversed",
  "cycle.reopened",
  "cycle.budget_exhausted",
  "gate.opened",
  "gate.resolved",
  "checkpoint.created",
] as const;

export interface RunStreamCallbacks {
  onEvent: (event: EventView) => void;
  onStateChange: (state: StreamConnectionState) => void;
}

export class RunStreamClient {
  private runId: string | null = null;
  private lastSeq = 0;
  private source: EventSource | null = null;
  private reconnectTimer: number | null = null;
  private attempt = 0;
  private disposed = false;
  private readonly callbacks: RunStreamCallbacks;

  constructor(callbacks: RunStreamCallbacks) {
    this.callbacks = callbacks;
  }

  connect(runId: string, afterSeq = 0): void {
    this.disconnect();
    this.disposed = false;
    this.runId = runId;
    this.lastSeq = Math.max(0, afterSeq);
    this.attempt = 0;
    this.openStream("connecting");
  }

  getLastSeq(): number {
    return this.lastSeq;
  }

  disconnect(): void {
    this.disposed = true;
    this.clearReconnectTimer();
    if (this.source) {
      this.source.close();
      this.source = null;
    }
    this.runId = null;
    this.callbacks.onStateChange("disconnected");
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer !== null) {
      window.clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }

  private openStream(initialState: StreamConnectionState): void {
    if (this.disposed || !this.runId) {
      return;
    }
    this.clearReconnectTimer();
    if (this.source) {
      this.source.close();
      this.source = null;
    }

    this.callbacks.onStateChange(initialState);

    const qs = this.lastSeq > 0 ? `?after_seq=${this.lastSeq}` : "";
    const url = `/api/runs/${encodeURIComponent(this.runId)}/stream${qs}`;
    const es = new EventSource(url);
    this.source = es;

    const handleRawEvent = (msg: MessageEvent<string>): void => {
      if (this.disposed || this.source !== es) {
        return;
      }
      if (!msg.data) {
        return;
      }
      let ev: EventView;
      try {
        ev = JSON.parse(msg.data) as EventView;
      } catch {
        return;
      }
      const seqFromId = Number.parseInt(msg.lastEventId, 10);
      const effectiveSeq = Number.isFinite(ev.seq)
        ? ev.seq
        : Number.isFinite(seqFromId)
          ? seqFromId
          : 0;
      if (effectiveSeq > 0 && effectiveSeq <= this.lastSeq) {
        return;
      }
      if (effectiveSeq > this.lastSeq) {
        this.lastSeq = effectiveSeq;
      }
      this.callbacks.onEvent(ev);
    };

    es.onopen = () => {
      if (this.disposed || this.source !== es) {
        return;
      }
      this.attempt = 0;
      this.callbacks.onStateChange("connected");
    };

    es.onmessage = handleRawEvent;
    for (const eventType of ORGANON_EVENT_TYPES) {
      es.addEventListener(eventType, handleRawEvent as EventListener);
    }

    es.onerror = () => {
      if (this.disposed || this.source !== es) {
        return;
      }
      // Close and manually reconnect with explicit after_seq + bounded backoff
      // so we recover deterministically even if the hub restarted.
      es.close();
      this.source = null;
      this.callbacks.onStateChange("reconnecting");

      const delayMs = Math.min(1000 * 2 ** Math.min(this.attempt, 4), 10000);
      this.attempt += 1;
      this.reconnectTimer = window.setTimeout(() => {
        this.reconnectTimer = null;
        this.openStream("reconnecting");
      }, delayMs);
    };
  }
}
