// 4-Stage Deterministic Cyclic Layered Layout Engine (§4.2):
//   Stage 1: Feedback Arc Set (FAS) edge partitioning (forward DAG vs back-edges)
//   Stage 2: Recursive Compound Sugiyama DAG layout (longest-path ranking,
//            barycenter crossing minimization, collapsible compound subgraphs,
//            LR / TB orientation)
//   Stage 3: Dedicated Return-Lane back-edge routing with interval-graph lane
//            packing (zero overlapping lanes or cycle-budget pill badges)
//   Stage 4: Node visual grammar metadata & upstream/cycle highlight computation
//
// Copyright 2026 ExoKomodo (MIT-0).

import type { EdgeKind, EdgeView, NodeKind, NodeStatus, NodeView } from "./types.ts";

export type LayoutOrientation = "LR" | "TB";
export type NodeShape = "rounded-rect" | "hexagon" | "octagon" | "bar" | "compound-card";
export type CycleBudgetSeverity = "muted" | "active" | "warn" | "exhausted";
export type ReturnCorridor = "upper" | "lower";

export interface NodeVisualSpec {
  kind: NodeKind;
  status: NodeStatus;
  shape: NodeShape;
  width: number;
  height: number;
  palette: "slate" | "cyan" | "blue" | "amber" | "emerald" | "crimson" | "dimmed";
  pulse: boolean;
  strikethrough: boolean;
  showProgress: boolean;
}

export interface SubgraphProgress {
  total: number;
  passed: number;
  failed: number;
  inProgress: number;
  blocked: number;
  ready: number;
  pending: number;
  skipped: number;
}

export interface FASPartition {
  forwardEdges: EdgeView[];
  backEdges: EdgeView[];
}

export interface PositionedNode {
  id: string;
  node: NodeView;
  x: number;
  y: number;
  width: number;
  height: number;
  rank: number;
  order: number;
  isContainer: boolean;
  collapsed: boolean;
  depth: number;
  progress?: SubgraphProgress;
  visual: NodeVisualSpec;
}

export interface RoutedForwardEdge {
  id: string;
  edge: EdgeView;
  sourceId: string;
  targetId: string;
  kind: EdgeKind;
  path: string;
  labelX: number;
  labelY: number;
  condition?: string;
}

export interface RoutedBackEdge {
  id: string;
  edge: EdgeView;
  sourceId: string;
  targetId: string;
  corridor: ReturnCorridor;
  laneIndex: number;
  laneCoord: number;
  spanStart: number;
  spanEnd: number;
  path: string;
  badgeX: number;
  badgeY: number;
  badgeText: string;
  severity: CycleBudgetSeverity;
}

export interface LayoutResult {
  orientation: LayoutOrientation;
  width: number;
  height: number;
  bounds: { minX: number; minY: number; maxX: number; maxY: number };
  nodes: PositionedNode[];
  containers: PositionedNode[];
  forwardEdges: RoutedForwardEdge[];
  backEdges: RoutedBackEdge[];
  fas: FASPartition;
}

export interface LayoutOptions {
  orientation?: LayoutOrientation;
  collapsedSubgraphs?: ReadonlySet<string>;
}

export interface HighlightSet {
  selectedNodeId: string | null;
  highlightedNodeIds: Set<string>;
  highlightedEdgeIds: Set<string>;
  cycleNodeIds: Set<string>;
  cycleEdgeIds: Set<string>;
}

const NODE_DIMENSIONS: Record<NodeKind, { width: number; height: number; shape: NodeShape }> = {
  task: { width: 212, height: 78, shape: "rounded-rect" },
  verification: { width: 222, height: 82, shape: "hexagon" },
  gate: { width: 204, height: 82, shape: "octagon" },
  fanout: { width: 112, height: 92, shape: "bar" },
  join: { width: 112, height: 92, shape: "bar" },
  subgraph: { width: 226, height: 86, shape: "compound-card" },
};

const RANK_GAP_LR = 76;
const NODE_GAP_LR = 34;
const RANK_GAP_TB = 68;
const NODE_GAP_TB = 40;
const CONTAINER_PAD_X = 28;
const CONTAINER_PAD_Y = 24;
const CONTAINER_HEADER_H = 44;
const CORRIDOR_BASE_OFFSET = 46;
const CORRIDOR_LANE_STEP = 38;
const CANVAS_PADDING = 48;
const BADGE_CLEARANCE = 44;

// --- Stage 4: Visual Grammar Metadata ---

export function getNodeVisualSpec(kind: NodeKind, status: NodeStatus): NodeVisualSpec {
  const dim = NODE_DIMENSIONS[kind] ?? NODE_DIMENSIONS.task;
  let palette: NodeVisualSpec["palette"] = "slate";
  switch (status) {
    case "pending":
      palette = "slate";
      break;
    case "ready":
      palette = "cyan";
      break;
    case "in_progress":
      palette = "blue";
      break;
    case "blocked":
      palette = "amber";
      break;
    case "passed":
      palette = "emerald";
      break;
    case "failed":
      palette = "crimson";
      break;
    case "skipped":
      palette = "dimmed";
      break;
  }

  return {
    kind,
    status,
    shape: dim.shape,
    width: dim.width,
    height: dim.height,
    palette,
    pulse: status === "in_progress",
    strikethrough: status === "skipped",
    showProgress: status === "in_progress",
  };
}

export function classifyCycleBudget(
  traversalCount: number,
  maxTraversals: number,
): CycleBudgetSeverity {
  const safeMax = Math.max(1, maxTraversals);
  const safeCount = Math.max(0, traversalCount);
  if (safeCount === 0) {
    return "muted";
  }
  if (safeCount >= safeMax) {
    return "exhausted";
  }
  if (safeCount === safeMax - 1 || safeCount / safeMax >= 0.66) {
    return "warn";
  }
  return "active";
}

// --- Stage 1: Feedback Arc Set (FAS) Partitioning ---

export function partitionEdgesFAS(
  nodes: readonly NodeView[],
  edges: readonly EdgeView[],
): FASPartition {
  const nodeIds = new Set(nodes.map((n) => n.id));
  const sortedEdges = [...edges]
    .filter((e) => nodeIds.has(e.from) && nodeIds.has(e.to))
    .sort((a, b) => a.id.localeCompare(b.id));

  const candidateForward: EdgeView[] = [];
  const backEdges: EdgeView[] = [];

  for (const edge of sortedEdges) {
    if (edge.is_back_edge || edge.from === edge.to) {
      backEdges.push(edge);
    } else {
      candidateForward.push(edge);
    }
  }

  // Defensive DFS acyclicity verification on candidateForward so Stage 2
  // always receives a mathematically strict DAG even if an unflagged cycle appears.
  const adj = new Map<string, EdgeView[]>();
  for (const n of nodes) {
    adj.set(n.id, []);
  }
  for (const e of candidateForward) {
    adj.get(e.from)?.push(e);
  }

  const color = new Map<string, 0 | 1 | 2>(); // 0=unvisited, 1=visiting, 2=done
  const sortedNodeIds = [...nodeIds].sort((a, b) => a.localeCompare(b));
  const extraBackEdgeIds = new Set<string>();

  const dfs = (u: string): void => {
    color.set(u, 1);
    const out = adj.get(u) ?? [];
    for (const edge of out) {
      const c = color.get(edge.to) ?? 0;
      if (c === 1) {
        extraBackEdgeIds.add(edge.id);
      } else if (c === 0) {
        dfs(edge.to);
      }
    }
    color.set(u, 2);
  };

  for (const id of sortedNodeIds) {
    if ((color.get(id) ?? 0) === 0) {
      dfs(id);
    }
  }

  const forwardEdges: EdgeView[] = [];
  for (const edge of candidateForward) {
    if (extraBackEdgeIds.has(edge.id)) {
      backEdges.push({ ...edge, is_back_edge: true });
    } else {
      forwardEdges.push(edge);
    }
  }

  backEdges.sort((a, b) => a.id.localeCompare(b.id));
  return { forwardEdges, backEdges };
}

// --- Stage 2 & 3 Helpers ---

interface LocalPlacement {
  id: string;
  x: number;
  y: number;
  width: number;
  height: number;
  rank: number;
  order: number;
}

interface ScopeLayout {
  width: number;
  height: number;
  placements: Map<string, LocalPlacement>;
  childScopes: Map<string, ScopeLayout>;
}

function computeSubgraphProgress(
  containerId: string,
  childrenByParent: Map<string, NodeView[]>,
): SubgraphProgress {
  const prog: SubgraphProgress = {
    total: 0,
    passed: 0,
    failed: 0,
    inProgress: 0,
    blocked: 0,
    ready: 0,
    pending: 0,
    skipped: 0,
  };

  const visit = (parentId: string): void => {
    const kids = childrenByParent.get(parentId) ?? [];
    for (const child of kids) {
      const grandkids = childrenByParent.get(child.id) ?? [];
      if (grandkids.length > 0) {
        visit(child.id);
        continue;
      }
      prog.total += 1;
      switch (child.status) {
        case "passed":
          prog.passed += 1;
          break;
        case "failed":
          prog.failed += 1;
          break;
        case "in_progress":
          prog.inProgress += 1;
          break;
        case "blocked":
          prog.blocked += 1;
          break;
        case "ready":
          prog.ready += 1;
          break;
        case "pending":
          prog.pending += 1;
          break;
        case "skipped":
          prog.skipped += 1;
          break;
      }
    }
  };

  visit(containerId);
  return prog;
}

function layoutScopeSugiyama(
  scopeNodeIds: string[],
  sizes: Map<string, { width: number; height: number }>,
  forwardPairs: Array<{ from: string; to: string }>,
  orientation: LayoutOrientation,
): { width: number; height: number; placements: Map<string, LocalPlacement> } {
  const placements = new Map<string, LocalPlacement>();
  if (scopeNodeIds.length === 0) {
    return { width: 0, height: 0, placements };
  }

  const scopeSet = new Set(scopeNodeIds);
  const sortedIds = [...scopeNodeIds].sort((a, b) => a.localeCompare(b));
  const outgoing = new Map<string, string[]>();
  const incoming = new Map<string, string[]>();
  for (const id of sortedIds) {
    outgoing.set(id, []);
    incoming.set(id, []);
  }

  // Deduplicate forward edges within this scope.
  const seenPairs = new Set<string>();
  for (const pair of forwardPairs) {
    if (pair.from === pair.to || !scopeSet.has(pair.from) || !scopeSet.has(pair.to)) {
      continue;
    }
    const key = `${pair.from}\0${pair.to}`;
    if (seenPairs.has(key)) {
      continue;
    }
    seenPairs.add(key);
    outgoing.get(pair.from)!.push(pair.to);
    incoming.get(pair.to)!.push(pair.from);
  }

  // Ensure acyclicity on projected scope edges (a compound container could induce a
  // cross-container cycle if edges go A.1 -> B.1 and B.2 -> A.2). Break deterministically.
  const dagOut = new Map<string, string[]>();
  const dagIn = new Map<string, string[]>();
  for (const id of sortedIds) {
    dagOut.set(id, []);
    dagIn.set(id, []);
  }
  const color = new Map<string, 0 | 1 | 2>();
  const cycleEdges = new Set<string>();
  const breakCycles = (u: string): void => {
    color.set(u, 1);
    for (const v of (outgoing.get(u) ?? []).sort((a, b) => a.localeCompare(b))) {
      const c = color.get(v) ?? 0;
      if (c === 1) {
        cycleEdges.add(`${u}\0${v}`);
      } else if (c === 0) {
        breakCycles(v);
      }
    }
    color.set(u, 2);
  };
  for (const id of sortedIds) {
    if ((color.get(id) ?? 0) === 0) {
      breakCycles(id);
    }
  }
  for (const id of sortedIds) {
    for (const v of outgoing.get(id) ?? []) {
      if (!cycleEdges.has(`${id}\0${v}`)) {
        dagOut.get(id)!.push(v);
        dagIn.get(v)!.push(id);
      }
    }
  }

  // Longest-path topological ranking (Kahn's algorithm).
  const inDegree = new Map<string, number>();
  const rank = new Map<string, number>();
  const queue: string[] = [];

  for (const id of sortedIds) {
    const deg = dagIn.get(id)!.length;
    inDegree.set(id, deg);
    rank.set(id, 0);
    if (deg === 0) {
      queue.push(id);
    }
  }

  let head = 0;
  while (head < queue.length) {
    const u = queue[head++];
    const uRank = rank.get(u) ?? 0;
    for (const v of dagOut.get(u) ?? []) {
      const nextRank = uRank + 1;
      if (nextRank > (rank.get(v) ?? 0)) {
        rank.set(v, nextRank);
      }
      const rem = (inDegree.get(v) ?? 1) - 1;
      inDegree.set(v, rem);
      if (rem === 0) {
        queue.push(v);
      }
    }
  }

  // Group into rank layers.
  let maxRank = 0;
  for (const r of rank.values()) {
    if (r > maxRank) {
      maxRank = r;
    }
  }

  const layers: string[][] = Array.from({ length: maxRank + 1 }, () => []);
  for (const id of sortedIds) {
    layers[rank.get(id) ?? 0].push(id);
  }

  // Multi-pass barycenter crossing minimization (4 forward/backward sweeps).
  const orderIndex = new Map<string, number>();
  const refreshOrder = (): void => {
    for (const layer of layers) {
      layer.forEach((id, idx) => orderIndex.set(id, idx));
    }
  };
  refreshOrder();

  const sortLayerByBarycenter = (
    layerIdx: number,
    neighborMap: Map<string, string[]>,
  ): void => {
    const layer = layers[layerIdx];
    const scores = new Map<string, number>();
    for (const id of layer) {
      const neighbors = neighborMap.get(id) ?? [];
      if (neighbors.length === 0) {
        scores.set(id, orderIndex.get(id) ?? 0);
      } else {
        let sum = 0;
        for (const nb of neighbors) {
          sum += orderIndex.get(nb) ?? 0;
        }
        scores.set(id, sum / neighbors.length);
      }
    }
    layer.sort((a, b) => {
      const diff = (scores.get(a) ?? 0) - (scores.get(b) ?? 0);
      if (Math.abs(diff) > 1e-6) {
        return diff;
      }
      return a.localeCompare(b);
    });
    layer.forEach((id, idx) => orderIndex.set(id, idx));
  };

  for (let sweep = 0; sweep < 4; sweep++) {
    for (let r = 1; r < layers.length; r++) {
      sortLayerByBarycenter(r, dagIn);
    }
    for (let r = layers.length - 2; r >= 0; r--) {
      sortLayerByBarycenter(r, dagOut);
    }
  }

  // Coordinate assignment along primary (rank) and secondary (order) axes.
  const rankGap = orientation === "LR" ? RANK_GAP_LR : RANK_GAP_TB;
  const nodeGap = orientation === "LR" ? NODE_GAP_LR : NODE_GAP_TB;

  const layerPrimarySizes: number[] = [];
  const layerSecondaryTotals: number[] = [];

  for (const layer of layers) {
    let maxPrimary = 0;
    let totalSecondary = 0;
    for (let i = 0; i < layer.length; i++) {
      const sz = sizes.get(layer[i]) ?? { width: 200, height: 76 };
      const pSize = orientation === "LR" ? sz.width : sz.height;
      const sSize = orientation === "LR" ? sz.height : sz.width;
      if (pSize > maxPrimary) {
        maxPrimary = pSize;
      }
      totalSecondary += sSize;
      if (i > 0) {
        totalSecondary += nodeGap;
      }
    }
    layerPrimarySizes.push(maxPrimary);
    layerSecondaryTotals.push(totalSecondary);
  }

  const maxSecondary = Math.max(0, ...layerSecondaryTotals);
  let primaryCursor = 0;

  for (let r = 0; r < layers.length; r++) {
    const layer = layers[r];
    const pSpan = layerPrimarySizes[r];
    const sTotal = layerSecondaryTotals[r];
    let secondaryCursor = (maxSecondary - sTotal) / 2;

    for (let idx = 0; idx < layer.length; idx++) {
      const id = layer[idx];
      const sz = sizes.get(id) ?? { width: 200, height: 76 };
      if (orientation === "LR") {
        const x = primaryCursor + (pSpan - sz.width) / 2;
        const y = secondaryCursor;
        placements.set(id, {
          id,
          x,
          y,
          width: sz.width,
          height: sz.height,
          rank: r,
          order: idx,
        });
        secondaryCursor += sz.height + nodeGap;
      } else {
        const x = secondaryCursor;
        const y = primaryCursor + (pSpan - sz.height) / 2;
        placements.set(id, {
          id,
          x,
          y,
          width: sz.width,
          height: sz.height,
          rank: r,
          order: idx,
        });
        secondaryCursor += sz.width + nodeGap;
      }
    }

    primaryCursor += pSpan;
    if (r < layers.length - 1) {
      primaryCursor += rankGap;
    }
  }

  return {
    width: orientation === "LR" ? primaryCursor : maxSecondary,
    height: orientation === "LR" ? maxSecondary : primaryCursor,
    placements,
  };
}

// --- Full 4-Stage Layout Entrypoint ---

export function computeCyclicLayout(
  nodes: readonly NodeView[],
  edges: readonly EdgeView[],
  options?: LayoutOptions,
): LayoutResult {
  const orientation: LayoutOrientation = options?.orientation ?? "LR";
  const collapsedSet = options?.collapsedSubgraphs ?? new Set<string>();

  const nodeMap = new Map<string, NodeView>();
  for (const n of nodes) {
    nodeMap.set(n.id, n);
  }

  // Stage 1: FAS partitioning.
  const fas = partitionEdgesFAS(nodes, edges);

  if (nodes.length === 0) {
    return {
      orientation,
      width: 640,
      height: 360,
      bounds: { minX: 0, minY: 0, maxX: 640, maxY: 360 },
      nodes: [],
      containers: [],
      forwardEdges: [],
      backEdges: [],
      fas,
    };
  }

  // Build parent -> direct children hierarchy.
  const childrenByParent = new Map<string, NodeView[]>();
  const rootChildren: NodeView[] = [];
  for (const n of nodes) {
    const pid = n.parent_node_id && nodeMap.has(n.parent_node_id) && n.parent_node_id !== n.id
      ? n.parent_node_id
      : null;
    if (pid) {
      const list = childrenByParent.get(pid) ?? [];
      list.push(n);
      childrenByParent.set(pid, list);
    } else {
      rootChildren.push(n);
    }
  }

  // Identify container nodes and compute aggregate progress.
  const containerIds = new Set<string>();
  const progressByContainer = new Map<string, SubgraphProgress>();
  for (const n of nodes) {
    if (n.kind === "subgraph" || (childrenByParent.get(n.id)?.length ?? 0) > 0) {
      containerIds.add(n.id);
      progressByContainer.set(n.id, computeSubgraphProgress(n.id, childrenByParent));
    }
  }

  // Compute ancestor chain for fast projection during recursive compound layout.
  const parentOf = new Map<string, string | null>();
  for (const n of nodes) {
    const pid = n.parent_node_id && nodeMap.has(n.parent_node_id) && n.parent_node_id !== n.id
      ? n.parent_node_id
      : null;
    parentOf.set(n.id, pid);
  }

  const projectToScope = (nodeId: string, scopeSet: Set<string>): string | null => {
    let cur: string | null = nodeId;
    const guard = new Set<string>();
    while (cur && !guard.has(cur)) {
      if (scopeSet.has(cur)) {
        return cur;
      }
      guard.add(cur);
      cur = parentOf.get(cur) ?? null;
    }
    return null;
  };

  // Determine nearest visible ancestor (respecting collapsedSubgraphs).
  const nearestVisibleNode = (nodeId: string): string => {
    const chain: string[] = [];
    let cur: string | null = nodeId;
    const guard = new Set<string>();
    while (cur && !guard.has(cur)) {
      chain.push(cur);
      guard.add(cur);
      cur = parentOf.get(cur) ?? null;
    }
    // Walk from outermost ancestor down; the first collapsed container swallows descendants.
    for (let i = chain.length - 1; i >= 0; i--) {
      if (collapsedSet.has(chain[i]) && containerIds.has(chain[i])) {
        return chain[i];
      }
    }
    return nodeId;
  };

  // Stage 2: Recursive Compound Sugiyama layout.
  const layoutChildrenRecursive = (directChildren: NodeView[]): ScopeLayout => {
    const scopeIds = directChildren.map((n) => n.id);
    const scopeSet = new Set(scopeIds);
    const sizes = new Map<string, { width: number; height: number }>();
    const childScopes = new Map<string, ScopeLayout>();

    for (const child of directChildren) {
      const grandkids = childrenByParent.get(child.id) ?? [];
      const isExpandedContainer =
        containerIds.has(child.id) && !collapsedSet.has(child.id) && grandkids.length > 0;

      if (isExpandedContainer) {
        const inner = layoutChildrenRecursive(grandkids);
        childScopes.set(child.id, inner);
        const minSpec = getNodeVisualSpec(child.kind, child.status);
        const w = Math.max(minSpec.width, inner.width + CONTAINER_PAD_X * 2);
        const h = Math.max(
          minSpec.height,
          inner.height + CONTAINER_HEADER_H + CONTAINER_PAD_Y * 2,
        );
        sizes.set(child.id, { width: w, height: h });
      } else {
        const spec = getNodeVisualSpec(child.kind, child.status);
        sizes.set(child.id, { width: spec.width, height: spec.height });
      }
    }

    // Project forward edges onto this scope's direct children.
    const scopeForwardPairs: Array<{ from: string; to: string }> = [];
    for (const e of fas.forwardEdges) {
      const u = projectToScope(e.from, scopeSet);
      const v = projectToScope(e.to, scopeSet);
      if (u && v && u !== v) {
        scopeForwardPairs.push({ from: u, to: v });
      }
    }

    const laid = layoutScopeSugiyama(scopeIds, sizes, scopeForwardPairs, orientation);
    return {
      width: laid.width,
      height: laid.height,
      placements: laid.placements,
      childScopes,
    };
  };

  const rootLayout = layoutChildrenRecursive(rootChildren);

  // Flatten absolute positions recursively.
  const positionedMap = new Map<string, PositionedNode>();
  const flatten = (
    scope: ScopeLayout,
    offsetX: number,
    offsetY: number,
    depth: number,
  ): void => {
    for (const [id, pl] of scope.placements) {
      const node = nodeMap.get(id)!;
      const isContainer = containerIds.has(id);
      const collapsed = isContainer && collapsedSet.has(id);
      const absX = offsetX + pl.x;
      const absY = offsetY + pl.y;
      const visual = getNodeVisualSpec(node.kind, node.status);
      const positioned: PositionedNode = {
        id,
        node,
        x: absX,
        y: absY,
        width: pl.width,
        height: pl.height,
        rank: pl.rank,
        order: pl.order,
        isContainer,
        collapsed,
        depth,
        progress: progressByContainer.get(id),
        visual,
      };
      positionedMap.set(id, positioned);

      const inner = scope.childScopes.get(id);
      if (inner) {
        // Center inner scope inside container padding area.
        const innerOffsetX = absX + (pl.width - inner.width) / 2;
        const innerOffsetY =
          absY + CONTAINER_HEADER_H + (pl.height - CONTAINER_HEADER_H - inner.height) / 2;
        flatten(inner, innerOffsetX, innerOffsetY, depth + 1);
      }
    }
  };

  flatten(rootLayout, 0, 0, 0);

  // Compute DAG bounding box before routing back-edge corridors.
  let dagMinX = Number.POSITIVE_INFINITY;
  let dagMinY = Number.POSITIVE_INFINITY;
  let dagMaxX = Number.NEGATIVE_INFINITY;
  let dagMaxY = Number.NEGATIVE_INFINITY;
  for (const pn of positionedMap.values()) {
    dagMinX = Math.min(dagMinX, pn.x);
    dagMinY = Math.min(dagMinY, pn.y);
    dagMaxX = Math.max(dagMaxX, pn.x + pn.width);
    dagMaxY = Math.max(dagMaxY, pn.y + pn.height);
  }
  if (!Number.isFinite(dagMinX)) {
    dagMinX = 0;
    dagMinY = 0;
    dagMaxX = 400;
    dagMaxY = 200;
  }

  // Route visible forward edges.
  const forwardEdges: RoutedForwardEdge[] = [];
  const seenForwardRoute = new Set<string>();

  for (const edge of fas.forwardEdges) {
    const srcId = nearestVisibleNode(edge.from);
    const dstId = nearestVisibleNode(edge.to);
    if (srcId === dstId) {
      continue;
    }
    const src = positionedMap.get(srcId);
    const dst = positionedMap.get(dstId);
    if (!src || !dst) {
      continue;
    }
    // Skip redundant structural parent->child or child->parent edges when parent is expanded.
    if (
      (src.isContainer && !src.collapsed && parentOf.get(dstId) === srcId) ||
      (dst.isContainer && !dst.collapsed && parentOf.get(srcId) === dstId)
    ) {
      continue;
    }
    const routeKey = `${srcId}\0${dstId}\0${edge.kind}\0${edge.condition ?? ""}`;
    if (seenForwardRoute.has(routeKey)) {
      continue;
    }
    seenForwardRoute.add(routeKey);

    const routed = buildForwardEdgePath(edge, src, dst, orientation);
    forwardEdges.push(routed);
  }

  // Stage 3: Dedicated Return-Lane Back-Edge Routing (excluded from Stage 2 ranks).
  const backEdges = routeBackEdges(
    fas.backEdges,
    nearestVisibleNode,
    positionedMap,
    orientation,
    { minX: dagMinX, minY: dagMinY, maxX: dagMaxX, maxY: dagMaxY },
  );

  // Expand total canvas bounds to encompass all return lanes and badges.
  let totalMinX = dagMinX;
  let totalMinY = dagMinY;
  let totalMaxX = dagMaxX;
  let totalMaxY = dagMaxY;
  for (const be of backEdges) {
    if (orientation === "LR") {
      totalMinY = Math.min(totalMinY, be.laneCoord - 24);
      totalMaxY = Math.max(totalMaxY, be.laneCoord + 24);
      totalMinX = Math.min(totalMinX, be.spanStart - 24);
      totalMaxX = Math.max(totalMaxX, be.spanEnd + 24);
    } else {
      totalMinX = Math.min(totalMinX, be.laneCoord - 44);
      totalMaxX = Math.max(totalMaxX, be.laneCoord + 44);
      totalMinY = Math.min(totalMinY, be.spanStart - 24);
      totalMaxY = Math.max(totalMaxY, be.spanEnd + 24);
    }
  }

  // Shift entire coordinate system so content starts cleanly at CANVAS_PADDING.
  const shiftX = CANVAS_PADDING - totalMinX;
  const shiftY = CANVAS_PADDING - totalMinY;

  for (const pn of positionedMap.values()) {
    pn.x += shiftX;
    pn.y += shiftY;
  }

  const shiftedForwardEdges: RoutedForwardEdge[] = [];
  for (const fe of forwardEdges) {
    const src = positionedMap.get(fe.sourceId)!;
    const dst = positionedMap.get(fe.targetId)!;
    shiftedForwardEdges.push(buildForwardEdgePath(fe.edge, src, dst, orientation));
  }

  const shiftedBackEdges = routeBackEdges(
    fas.backEdges,
    nearestVisibleNode,
    positionedMap,
    orientation,
    {
      minX: dagMinX + shiftX,
      minY: dagMinY + shiftY,
      maxX: dagMaxX + shiftX,
      maxY: dagMaxY + shiftY,
    },
  );

  // Separate expanded compound containers (rendered underneath) from leaf/collapsed nodes.
  const containers: PositionedNode[] = [];
  const leafNodes: PositionedNode[] = [];
  for (const pn of positionedMap.values()) {
    if (pn.isContainer && !pn.collapsed && (childrenByParent.get(pn.id)?.length ?? 0) > 0) {
      containers.push(pn);
    } else {
      leafNodes.push(pn);
    }
  }
  containers.sort((a, b) => a.depth - b.depth || a.id.localeCompare(b.id));
  leafNodes.sort((a, b) => a.rank - b.rank || a.order - b.order || a.id.localeCompare(b.id));

  const finalMaxX = totalMaxX + shiftX;
  const finalMaxY = totalMaxY + shiftY;
  const totalWidth = Math.max(480, Math.ceil(finalMaxX + CANVAS_PADDING));
  const totalHeight = Math.max(320, Math.ceil(finalMaxY + CANVAS_PADDING));

  return {
    orientation,
    width: totalWidth,
    height: totalHeight,
    bounds: {
      minX: 0,
      minY: 0,
      maxX: totalWidth,
      maxY: totalHeight,
    },
    nodes: leafNodes,
    containers,
    forwardEdges: shiftedForwardEdges,
    backEdges: shiftedBackEdges,
    fas,
  };
}

function buildForwardEdgePath(
  edge: EdgeView,
  src: PositionedNode,
  dst: PositionedNode,
  orientation: LayoutOrientation,
): RoutedForwardEdge {
  if (orientation === "LR") {
    const x1 = src.x + src.width;
    const y1 = src.y + src.height / 2;
    const x2 = dst.x;
    const y2 = dst.y + dst.height / 2;
    const dx = Math.max(32, Math.abs(x2 - x1) * 0.45);
    const path = `M ${round(x1)} ${round(y1)} C ${round(x1 + dx)} ${round(y1)}, ${round(x2 - dx)} ${round(y2)}, ${round(x2)} ${round(y2)}`;
    return {
      id: edge.id,
      edge,
      sourceId: src.id,
      targetId: dst.id,
      kind: edge.kind,
      path,
      labelX: round((x1 + x2) / 2),
      labelY: round((y1 + y2) / 2 - 8),
      condition: edge.condition,
    };
  }

  const x1 = src.x + src.width / 2;
  const y1 = src.y + src.height;
  const x2 = dst.x + dst.width / 2;
  const y2 = dst.y;
  const dy = Math.max(28, Math.abs(y2 - y1) * 0.45);
  const path = `M ${round(x1)} ${round(y1)} C ${round(x1)} ${round(y1 + dy)}, ${round(x2)} ${round(y2 - dy)}, ${round(x2)} ${round(y2)}`;
  return {
    id: edge.id,
    edge,
    sourceId: src.id,
    targetId: dst.id,
    kind: edge.kind,
    path,
    labelX: round((x1 + x2) / 2 + 8),
    labelY: round((y1 + y2) / 2),
    condition: edge.condition,
  };
}

interface BackEdgeCandidate {
  edge: EdgeView;
  src: PositionedNode;
  dst: PositionedNode;
  spanStart: number;
  spanEnd: number;
  spanLen: number;
  perpMid: number;
}

function routeBackEdges(
  rawBackEdges: readonly EdgeView[],
  nearestVisibleNode: (id: string) => string,
  positionedMap: Map<string, PositionedNode>,
  orientation: LayoutOrientation,
  dagBounds: { minX: number; minY: number; maxX: number; maxY: number },
): RoutedBackEdge[] {
  // Project back-edges through collapsed subgraphs and deduplicate.
  const dedup = new Map<string, { edge: EdgeView; src: PositionedNode; dst: PositionedNode }>();

  for (const edge of rawBackEdges) {
    const srcId = nearestVisibleNode(edge.from);
    const dstId = nearestVisibleNode(edge.to);
    const src = positionedMap.get(srcId);
    const dst = positionedMap.get(dstId);
    if (!src || !dst) {
      continue;
    }
    // If both endpoints collapsed into the same container, drop internal cycle unless it was originally a self-loop on that container.
    if (srcId === dstId && edge.from !== edge.to) {
      continue;
    }
    const key = `${srcId}\0${dstId}\0${edge.id}`;
    if (!dedup.has(key)) {
      dedup.set(key, { edge, src, dst });
    }
  }

  const candidates: BackEdgeCandidate[] = [];
  for (const { edge, src, dst } of dedup.values()) {
    const srcCx = src.x + src.width / 2;
    const srcCy = src.y + src.height / 2;
    const dstCx = dst.x + dst.width / 2;
    const dstCy = dst.y + dst.height / 2;

    if (orientation === "LR") {
      const sStart = Math.min(srcCx, dstCx);
      const sEnd = Math.max(srcCx, dstCx);
      candidates.push({
        edge,
        src,
        dst,
        spanStart: sStart,
        spanEnd: sEnd,
        spanLen: sEnd - sStart,
        perpMid: (srcCy + dstCy) / 2,
      });
    } else {
      const sStart = Math.min(srcCy, dstCy);
      const sEnd = Math.max(srcCy, dstCy);
      candidates.push({
        edge,
        src,
        dst,
        spanStart: sStart,
        spanEnd: sEnd,
        spanLen: sEnd - sStart,
        perpMid: (srcCx + dstCx) / 2,
      });
    }
  }

  // Sort shortest spans first so inner cycles stay close to the graph and outer
  // cycles arch cleanly above/below without crossings.
  candidates.sort((a, b) => {
    if (Math.abs(a.spanLen - b.spanLen) > 1e-3) {
      return a.spanLen - b.spanLen;
    }
    if (Math.abs(a.spanStart - b.spanStart) > 1e-3) {
      return a.spanStart - b.spanStart;
    }
    return a.edge.id.localeCompare(b.edge.id);
  });

  const graphPerpCenter =
    orientation === "LR"
      ? (dagBounds.minY + dagBounds.maxY) / 2
      : (dagBounds.minX + dagBounds.maxX) / 2;

  // Interval lists per (corridor, laneIndex) ensuring zero overlapping arcs or badges.
  const lanes: Record<ReturnCorridor, Array<Array<[number, number]>>> = {
    upper: [],
    lower: [],
  };

  const intervalsOverlap = (
    aStart: number,
    aEnd: number,
    bStart: number,
    bEnd: number,
  ): boolean => aStart < bEnd && bStart < aEnd;

  const findLane = (corridor: ReturnCorridor, start: number, end: number): number => {
    const paddedStart = start - BADGE_CLEARANCE;
    const paddedEnd = end + BADGE_CLEARANCE;
    const corridorLanes = lanes[corridor];
    for (let i = 0; i < corridorLanes.length; i++) {
      const conflict = corridorLanes[i].some(([s, e]) =>
        intervalsOverlap(paddedStart, paddedEnd, s, e),
      );
      if (!conflict) {
        return i;
      }
    }
    return corridorLanes.length;
  };

  const reserveLane = (
    corridor: ReturnCorridor,
    laneIndex: number,
    start: number,
    end: number,
  ): void => {
    const paddedStart = start - BADGE_CLEARANCE;
    const paddedEnd = end + BADGE_CLEARANCE;
    while (lanes[corridor].length <= laneIndex) {
      lanes[corridor].push([]);
    }
    lanes[corridor][laneIndex].push([paddedStart, paddedEnd]);
  };

  const routed: RoutedBackEdge[] = [];

  for (const cand of candidates) {
    // Prefer the corridor closest to the nodes' perpendicular midpoint,
    // or switch to the opposite corridor if it yields a strictly tighter lane.
    const preferred: ReturnCorridor =
      cand.perpMid <= graphPerpCenter ? "upper" : "lower";
    const alternate: ReturnCorridor = preferred === "upper" ? "lower" : "upper";

    const prefLane = findLane(preferred, cand.spanStart, cand.spanEnd);
    const altLane = findLane(alternate, cand.spanStart, cand.spanEnd);

    const chosenCorridor = altLane < prefLane ? alternate : preferred;
    const chosenLane = chosenCorridor === preferred ? prefLane : altLane;

    reserveLane(chosenCorridor, chosenLane, cand.spanStart, cand.spanEnd);

    const offset = CORRIDOR_BASE_OFFSET + chosenLane * CORRIDOR_LANE_STEP;
    const maxTrav = Math.max(1, cand.edge.max_traversals);
    const badgeText = `${cand.edge.traversal_count}/${maxTrav}`;
    const severity = classifyCycleBudget(cand.edge.traversal_count, maxTrav);

    if (orientation === "LR") {
      const laneY =
        chosenCorridor === "upper"
          ? dagBounds.minY - offset
          : dagBounds.maxY + offset;
      const sx = cand.src.x + cand.src.width * 0.52;
      const sy = chosenCorridor === "upper" ? cand.src.y : cand.src.y + cand.src.height;
      const dx = cand.dst.x + cand.dst.width * 0.48;
      const dy = chosenCorridor === "upper" ? cand.dst.y : cand.dst.y + cand.dst.height;

      const isSelf = cand.src.id === cand.dst.id;
      const xStart = isSelf ? cand.src.x + cand.src.width * 0.72 : sx;
      const xEnd = isSelf ? cand.dst.x + cand.dst.width * 0.28 : dx;
      const dir = xEnd >= xStart ? 1 : -1;
      const cornerR = Math.min(18, Math.abs(xEnd - xStart) / 3, Math.abs(laneY - sy) / 2);
      const vDirStart = laneY < sy ? -1 : 1;
      const vDirEnd = dy > laneY ? 1 : -1;

      const path = [
        `M ${round(xStart)} ${round(sy)}`,
        `L ${round(xStart)} ${round(laneY - vDirStart * cornerR)}`,
        `Q ${round(xStart)} ${round(laneY)} ${round(xStart + dir * cornerR)} ${round(laneY)}`,
        `L ${round(xEnd - dir * cornerR)} ${round(laneY)}`,
        `Q ${round(xEnd)} ${round(laneY)} ${round(xEnd)} ${round(laneY + vDirEnd * cornerR)}`,
        `L ${round(xEnd)} ${round(dy)}`,
      ].join(" ");

      routed.push({
        id: cand.edge.id,
        edge: cand.edge,
        sourceId: cand.src.id,
        targetId: cand.dst.id,
        corridor: chosenCorridor,
        laneIndex: chosenLane,
        laneCoord: round(laneY),
        spanStart: round(Math.min(xStart, xEnd)),
        spanEnd: round(Math.max(xStart, xEnd)),
        path,
        badgeX: round((xStart + xEnd) / 2),
        badgeY: round(laneY),
        badgeText,
        severity,
      });
    } else {
      // TB orientation: upper = right corridor, lower = left corridor.
      const laneX =
        chosenCorridor === "upper"
          ? dagBounds.maxX + offset
          : dagBounds.minX - offset;
      const sx = chosenCorridor === "upper" ? cand.src.x + cand.src.width : cand.src.x;
      const sy = cand.src.y + cand.src.height * 0.52;
      const dx = chosenCorridor === "upper" ? cand.dst.x + cand.dst.width : cand.dst.x;
      const dy = cand.dst.y + cand.dst.height * 0.48;

      const isSelf = cand.src.id === cand.dst.id;
      const yStart = isSelf ? cand.src.y + cand.src.height * 0.72 : sy;
      const yEnd = isSelf ? cand.dst.y + cand.dst.height * 0.28 : dy;
      const vDir = yEnd >= yStart ? 1 : -1;
      const hDirStart = laneX > sx ? 1 : -1;
      const hDirEnd = dx > laneX ? 1 : -1;
      const cornerR = Math.min(18, Math.abs(yEnd - yStart) / 3, Math.abs(laneX - sx) / 2);

      const path = [
        `M ${round(sx)} ${round(yStart)}`,
        `L ${round(laneX - hDirStart * cornerR)} ${round(yStart)}`,
        `Q ${round(laneX)} ${round(yStart)} ${round(laneX)} ${round(yStart + vDir * cornerR)}`,
        `L ${round(laneX)} ${round(yEnd - vDir * cornerR)}`,
        `Q ${round(laneX)} ${round(yEnd)} ${round(laneX + hDirEnd * cornerR)} ${round(yEnd)}`,
        `L ${round(dx)} ${round(yEnd)}`,
      ].join(" ");

      routed.push({
        id: cand.edge.id,
        edge: cand.edge,
        sourceId: cand.src.id,
        targetId: cand.dst.id,
        corridor: chosenCorridor,
        laneIndex: chosenLane,
        laneCoord: round(laneX),
        spanStart: round(Math.min(yStart, yEnd)),
        spanEnd: round(Math.max(yStart, yEnd)),
        path,
        badgeX: round(laneX),
        badgeY: round((yStart + yEnd) / 2),
        badgeText,
        severity,
      });
    }
  }

  return routed;
}

// --- Upstream Dependencies & Active Cycle Loop Highlighter ---

export function computeHighlightSet(
  selectedNodeId: string | null,
  nodes: readonly NodeView[],
  edges: readonly EdgeView[],
): HighlightSet {
  const highlightedNodeIds = new Set<string>();
  const highlightedEdgeIds = new Set<string>();
  const cycleNodeIds = new Set<string>();
  const cycleEdgeIds = new Set<string>();

  if (!selectedNodeId) {
    return {
      selectedNodeId: null,
      highlightedNodeIds,
      highlightedEdgeIds,
      cycleNodeIds,
      cycleEdgeIds,
    };
  }

  const fas = partitionEdgesFAS(nodes, edges);
  highlightedNodeIds.add(selectedNodeId);

  // 1. Walk upstream forward dependencies (ancestors).
  const incomingForward = new Map<string, EdgeView[]>();
  const outgoingForward = new Map<string, EdgeView[]>();
  for (const e of fas.forwardEdges) {
    const inList = incomingForward.get(e.to) ?? [];
    inList.push(e);
    incomingForward.set(e.to, inList);

    const outList = outgoingForward.get(e.from) ?? [];
    outList.push(e);
    outgoingForward.set(e.from, outList);
  }

  const queue: string[] = [selectedNodeId];
  const visitedUp = new Set<string>([selectedNodeId]);
  while (queue.length > 0) {
    const cur = queue.shift()!;
    for (const e of incomingForward.get(cur) ?? []) {
      highlightedEdgeIds.add(e.id);
      if (!visitedUp.has(e.from)) {
        visitedUp.add(e.from);
        highlightedNodeIds.add(e.from);
        queue.push(e.from);
      }
    }
  }

  // 2. Highlight any cycle loop involving selectedNodeId (all nodes/edges on forward
  // paths from backEdge.to -> backEdge.from whenever selectedNodeId lies on that loop).
  for (const be of fas.backEdges) {
    const forwardReachFromTarget = reachableNodes(be.to, outgoingForward);
    const backwardReachToSource = reachableNodes(be.from, incomingForward);
    const loopNodes = new Set<string>();
    for (const id of forwardReachFromTarget) {
      if (backwardReachToSource.has(id)) {
        loopNodes.add(id);
      }
    }
    loopNodes.add(be.from);
    loopNodes.add(be.to);

    if (loopNodes.has(selectedNodeId)) {
      cycleEdgeIds.add(be.id);
      highlightedEdgeIds.add(be.id);
      for (const nid of loopNodes) {
        cycleNodeIds.add(nid);
        highlightedNodeIds.add(nid);
      }
      for (const fe of fas.forwardEdges) {
        if (loopNodes.has(fe.from) && loopNodes.has(fe.to)) {
          cycleEdgeIds.add(fe.id);
          highlightedEdgeIds.add(fe.id);
        }
      }
    }
  }

  return {
    selectedNodeId,
    highlightedNodeIds,
    highlightedEdgeIds,
    cycleNodeIds,
    cycleEdgeIds,
  };
}

function reachableNodes(
  startId: string,
  adj: Map<string, EdgeView[]>,
): Set<string> {
  const seen = new Set<string>([startId]);
  const q: string[] = [startId];
  while (q.length > 0) {
    const cur = q.shift()!;
    for (const e of adj.get(cur) ?? []) {
      const next = e.from === cur ? e.to : e.from;
      if (!seen.has(next)) {
        seen.add(next);
        q.push(next);
      }
    }
  }
  return seen;
}

function round(n: number): number {
  return Math.round(n * 100) / 100;
}
