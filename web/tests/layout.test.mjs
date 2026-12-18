// Unit tests for Organon's 4-stage cyclic layout engine, visual grammar,
// highlight computation, and launch-URL token extraction/scrubbing.
// Runs natively on Node 24+ via `node --test`.
// Copyright 2026 ExoKomodo (MIT-0).

import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  OrganonAPI,
  TOKEN_HEADER,
  TOKEN_STORAGE_KEY,
  extractAndScrubStartupAuth,
} from "../src/api.ts";
import {
  classifyCycleBudget,
  computeCyclicLayout,
  computeHighlightSet,
  getNodeVisualSpec,
  partitionEdgesFAS,
} from "../src/layout.ts";

function makeNode(id, overrides = {}) {
  return {
    id,
    kind: "task",
    title: `Node ${id}`,
    status: "pending",
    revision: 1,
    priority: 0,
    attempt: 0,
    max_retries: 3,
    progress_percent: 0,
    ...overrides,
  };
}

function makeEdge(id, from, to, overrides = {}) {
  return {
    id,
    from,
    to,
    kind: "depends_on",
    max_traversals: 1,
    traversal_count: 0,
    is_back_edge: false,
    ...overrides,
  };
}

describe("Stage 1: Feedback Arc Set (FAS) Partitioning", () => {
  it("separates explicit back-edges from forward DAG edges", () => {
    const nodes = [
      makeNode("impl"),
      makeNode("verify", { kind: "verification" }),
      makeNode("ship"),
    ];
    const edges = [
      makeEdge("e1", "impl", "verify", { kind: "depends_on" }),
      makeEdge("e2", "verify", "ship", { kind: "on_pass" }),
      makeEdge("e_loop", "verify", "impl", {
        kind: "on_fail",
        is_back_edge: true,
        max_traversals: 3,
        traversal_count: 1,
      }),
    ];

    const fas = partitionEdgesFAS(nodes, edges);
    assert.deepEqual(
      fas.forwardEdges.map((e) => e.id),
      ["e1", "e2"],
    );
    assert.deepEqual(
      fas.backEdges.map((e) => e.id),
      ["e_loop"],
    );
  });

  it("defensively breaks unflagged cycles so forward DAG is strictly acyclic", () => {
    const nodes = [makeNode("a"), makeNode("b"), makeNode("c")];
    const edges = [
      makeEdge("e1", "a", "b"),
      makeEdge("e2", "b", "c"),
      makeEdge("e3", "c", "a"), // unflagged cycle
    ];

    const fas = partitionEdgesFAS(nodes, edges);
    assert.equal(fas.forwardEdges.length, 2);
    assert.equal(fas.backEdges.length, 1);
    assert.equal(fas.backEdges[0].id, "e3");
    assert.equal(fas.backEdges[0].is_back_edge, true);
  });
});

describe("Stage 2: Sugiyama Ranking, Crossing Minimization & Orientation", () => {
  it("assigns longest-path ranks strictly from forward edges (excluding back-edges)", () => {
    const nodes = [
      makeNode("a"),
      makeNode("b"),
      makeNode("c"),
      makeNode("d", { kind: "verification" }),
    ];
    const edges = [
      makeEdge("e_ab", "a", "b"),
      makeEdge("e_bc", "b", "c"),
      makeEdge("e_cd", "c", "d"),
      makeEdge("e_ad", "a", "d"), // shortcut edge: d must still be rank 3 via a->b->c->d
      makeEdge("e_back", "d", "a", {
        kind: "on_fail",
        is_back_edge: true,
        max_traversals: 3,
      }),
    ];

    const lr = computeCyclicLayout(nodes, edges, { orientation: "LR" });
    const byId = new Map(lr.nodes.map((n) => [n.id, n]));
    assert.equal(byId.get("a").rank, 0);
    assert.equal(byId.get("b").rank, 1);
    assert.equal(byId.get("c").rank, 2);
    assert.equal(byId.get("d").rank, 3);
    assert.ok(byId.get("a").x < byId.get("b").x);
    assert.ok(byId.get("b").x < byId.get("c").x);
    assert.ok(byId.get("c").x < byId.get("d").x);

    const tb = computeCyclicLayout(nodes, edges, { orientation: "TB" });
    const tbById = new Map(tb.nodes.map((n) => [n.id, n]));
    assert.ok(tbById.get("a").y < tbById.get("b").y);
    assert.ok(tbById.get("b").y < tbById.get("c").y);
    assert.ok(tbById.get("c").y < tbById.get("d").y);
  });

  it("reduces edge crossings via barycenter ordering on parallel lanes", () => {
    // Rank 0: top_src (a0), bot_src (z0)
    // Rank 1: target for z0 is named "a1" (lexicographically first!) and target for a0 is "z1"
    // Barycenter sweeps must flip rank 1 so z1 aligns with a0 (above) and a1 aligns with z0 (below).
    const nodes = [
      makeNode("a0"),
      makeNode("z0"),
      makeNode("a1"),
      makeNode("z1"),
    ];
    const edges = [
      makeEdge("e1", "a0", "z1"),
      makeEdge("e2", "z0", "a1"),
    ];

    const layout = computeCyclicLayout(nodes, edges, { orientation: "LR" });
    const byId = new Map(layout.nodes.map((n) => [n.id, n]));
    const a0AboveZ0 = byId.get("a0").y < byId.get("z0").y;
    const z1AboveA1 = byId.get("z1").y < byId.get("a1").y;
    assert.equal(a0AboveZ0, z1AboveA1, "barycenter sweep must eliminate crossing");
  });
});

describe("Stage 3: Return-Lane Back-Edge Routing & Cycle-Budget Badges", () => {
  it("routes overlapping back-edges onto distinct non-overlapping return lanes", () => {
    const nodes = [
      makeNode("n1"),
      makeNode("n2"),
      makeNode("n3"),
      makeNode("n4", { kind: "verification" }),
    ];
    const edges = [
      makeEdge("f1", "n1", "n2"),
      makeEdge("f2", "n2", "n3"),
      makeEdge("f3", "n3", "n4"),
      // Four overlapping back-edges spanning the same horizontal region
      makeEdge("b1", "n4", "n1", { kind: "on_fail", is_back_edge: true, max_traversals: 3, traversal_count: 0 }),
      makeEdge("b2", "n4", "n2", { kind: "on_fail", is_back_edge: true, max_traversals: 3, traversal_count: 1 }),
      makeEdge("b3", "n3", "n1", { kind: "on_fail", is_back_edge: true, max_traversals: 3, traversal_count: 2 }),
      makeEdge("b4", "n3", "n2", { kind: "on_fail", is_back_edge: true, max_traversals: 3, traversal_count: 3 }),
    ];

    for (const orientation of ["LR", "TB"]) {
      const layout = computeCyclicLayout(nodes, edges, { orientation });
      assert.equal(layout.backEdges.length, 4);

      // Verify zero overlapping spans on any shared (corridor, laneIndex).
      for (let i = 0; i < layout.backEdges.length; i++) {
        for (let j = i + 1; j < layout.backEdges.length; j++) {
          const a = layout.backEdges[i];
          const b = layout.backEdges[j];
          if (a.corridor === b.corridor && a.laneIndex === b.laneIndex) {
            const overlaps = a.spanStart < b.spanEnd && b.spanStart < a.spanEnd;
            assert.equal(
              overlaps,
              false,
              `back-edges ${a.id} and ${b.id} overlap on ${a.corridor} lane ${a.laneIndex} (${orientation})`,
            );
          }
          // Badge coordinates must not collide either.
          const dist = Math.hypot(a.badgeX - b.badgeX, a.badgeY - b.badgeY);
          assert.ok(
            dist >= 20,
            `cycle badges for ${a.id} and ${b.id} collided (dist=${dist}) in ${orientation}`,
          );
        }
      }

      // Check severity pill badges match 0/3 muted, 1/3 active, 2/3 warn, 3/3 exhausted.
      const byId = new Map(layout.backEdges.map((b) => [b.id, b]));
      assert.equal(byId.get("b1").severity, "muted");
      assert.equal(byId.get("b1").badgeText, "0/3");
      assert.equal(byId.get("b2").severity, "active");
      assert.equal(byId.get("b2").badgeText, "1/3");
      assert.equal(byId.get("b3").severity, "warn");
      assert.equal(byId.get("b3").badgeText, "2/3");
      assert.equal(byId.get("b4").severity, "exhausted");
      assert.equal(byId.get("b4").badgeText, "3/3");
    }
  });

  it("classifies cycle budget severities accurately", () => {
    assert.equal(classifyCycleBudget(0, 3), "muted");
    assert.equal(classifyCycleBudget(1, 4), "active");
    assert.equal(classifyCycleBudget(2, 3), "warn");
    assert.equal(classifyCycleBudget(3, 3), "exhausted");
  });
});

describe("Compound Subgraph Collapse / Expand Geometry", () => {
  const nodes = [
    makeNode("fanout", { kind: "fanout", status: "passed" }),
    makeNode("sg_a", { kind: "subgraph", title: "Module A", status: "in_progress" }),
    makeNode("a_spec", { parent_node_id: "sg_a", kind: "task", status: "passed" }),
    makeNode("a_impl", { parent_node_id: "sg_a", kind: "task", status: "in_progress", progress_percent: 60 }),
    makeNode("a_verify", { parent_node_id: "sg_a", kind: "verification", status: "pending" }),
    makeNode("sg_b", { kind: "subgraph", title: "Module B", status: "passed" }),
    makeNode("b_impl", { parent_node_id: "sg_b", kind: "task", status: "passed" }),
    makeNode("join", { kind: "join", status: "pending" }),
  ];

  const edges = [
    makeEdge("e1", "fanout", "a_spec"),
    makeEdge("e2", "a_spec", "a_impl"),
    makeEdge("e3", "a_impl", "a_verify"),
    makeEdge("e4", "a_verify", "a_impl", { kind: "on_fail", is_back_edge: true, max_traversals: 3, traversal_count: 1 }),
    makeEdge("e5", "a_verify", "join", { kind: "on_pass" }),
    makeEdge("e6", "fanout", "b_impl"),
    makeEdge("e7", "b_impl", "join", { kind: "on_pass" }),
  ];

  it("encloses children inside expanded subgraph containers without overlapping sibling containers", () => {
    const expanded = computeCyclicLayout(nodes, edges, {
      orientation: "LR",
      collapsedSubgraphs: new Set(),
    });

    const containerA = expanded.containers.find((c) => c.id === "sg_a");
    const containerB = expanded.containers.find((c) => c.id === "sg_b");
    assert.ok(containerA, "sg_a should be rendered as expanded container");
    assert.ok(containerB, "sg_b should be rendered as expanded container");

    // Aggregate progress must reflect leaf children.
    assert.equal(containerA.progress.passed, 1);
    assert.equal(containerA.progress.total, 3);
    assert.equal(containerB.progress.passed, 1);
    assert.equal(containerB.progress.total, 1);

    // Every child of sg_a must lie strictly inside sg_a's bounding box.
    for (const childId of ["a_spec", "a_impl", "a_verify"]) {
      const child = expanded.nodes.find((n) => n.id === childId);
      assert.ok(child, `expected visible child ${childId}`);
      assert.ok(child.x >= containerA.x, `${childId}.x inside sg_a`);
      assert.ok(child.y >= containerA.y, `${childId}.y inside sg_a`);
      assert.ok(child.x + child.width <= containerA.x + containerA.width, `${childId}.right inside sg_a`);
      assert.ok(child.y + child.height <= containerA.y + containerA.height, `${childId}.bottom inside sg_a`);
    }

    // Sibling containers sg_a and sg_b must NOT overlap.
    const boxesOverlap =
      containerA.x < containerB.x + containerB.width &&
      containerB.x < containerA.x + containerA.width &&
      containerA.y < containerB.y + containerB.height &&
      containerB.y < containerA.y + containerA.height;
    assert.equal(boxesOverlap, false, "sibling expanded containers must not overlap");
  });

  it("collapses subgraph into compact summary card, hides children, and re-routes boundary edges", () => {
    const collapsed = computeCyclicLayout(nodes, edges, {
      orientation: "LR",
      collapsedSubgraphs: new Set(["sg_a"]),
    });

    // sg_a is now a compact leaf card (not in expanded containers), and its children are hidden.
    assert.equal(collapsed.containers.some((c) => c.id === "sg_a"), false);
    const cardA = collapsed.nodes.find((n) => n.id === "sg_a");
    assert.ok(cardA, "collapsed sg_a should appear in nodes");
    assert.equal(cardA.collapsed, true);
    assert.equal(cardA.progress.passed, 1);
    assert.equal(cardA.progress.total, 3);
    assert.equal(collapsed.nodes.some((n) => n.id === "a_impl"), false);

    // Boundary edges fanout -> sg_a and sg_a -> join must exist.
    assert.ok(
      collapsed.forwardEdges.some((e) => e.sourceId === "fanout" && e.targetId === "sg_a"),
      "projected edge fanout -> sg_a",
    );
    assert.ok(
      collapsed.forwardEdges.some((e) => e.sourceId === "sg_a" && e.targetId === "join"),
      "projected edge sg_a -> join",
    );
    // Internal back-edge inside collapsed sg_a is hidden cleanly (not drawn as dangling arc).
    assert.equal(collapsed.backEdges.length, 0);
  });
});

describe("Stage 4: Visual Grammar & Upstream/Cycle Highlighting", () => {
  it("maps every node kind and status to expected shapes and palettes", () => {
    assert.equal(getNodeVisualSpec("task", "pending").shape, "rounded-rect");
    assert.equal(getNodeVisualSpec("verification", "ready").shape, "hexagon");
    assert.equal(getNodeVisualSpec("gate", "blocked").shape, "octagon");
    assert.equal(getNodeVisualSpec("fanout", "passed").shape, "bar");
    assert.equal(getNodeVisualSpec("join", "failed").shape, "bar");
    assert.equal(getNodeVisualSpec("subgraph", "skipped").shape, "compound-card");

    const inProg = getNodeVisualSpec("task", "in_progress");
    assert.equal(inProg.palette, "blue");
    assert.equal(inProg.pulse, true);
    assert.equal(inProg.showProgress, true);

    const skipped = getNodeVisualSpec("task", "skipped");
    assert.equal(skipped.palette, "dimmed");
    assert.equal(skipped.strikethrough, true);
  });

  it("highlights upstream dependencies and active cycle loop for a selected node", () => {
    const nodes = [
      makeNode("discover"),
      makeNode("impl"),
      makeNode("verify", { kind: "verification" }),
      makeNode("unrelated"),
    ];
    const edges = [
      makeEdge("e1", "discover", "impl"),
      makeEdge("e2", "impl", "verify"),
      makeEdge("e_loop", "verify", "impl", { kind: "on_fail", is_back_edge: true, max_traversals: 3 }),
    ];

    const hl = computeHighlightSet("verify", nodes, edges);
    assert.equal(hl.highlightedNodeIds.has("discover"), true);
    assert.equal(hl.highlightedNodeIds.has("impl"), true);
    assert.equal(hl.highlightedNodeIds.has("verify"), true);
    assert.equal(hl.highlightedNodeIds.has("unrelated"), false);
    assert.equal(hl.cycleEdgeIds.has("e_loop"), true);
    assert.equal(hl.cycleEdgeIds.has("e2"), true);
    assert.equal(hl.cycleNodeIds.has("impl"), true);
    assert.equal(hl.cycleNodeIds.has("verify"), true);
  });
});

describe("Startup Auth Token Extraction, Scrubbing & X-Organon-Token Attachment", () => {
  it("extracts ?token= and ?gate=, persists token in sessionStorage, and scrubs token via replaceState", () => {
    const storeMap = new Map();
    const storage = {
      getItem: (k) => storeMap.get(k) ?? null,
      setItem: (k, v) => storeMap.set(k, v),
    };
    const replacedUrls = [];
    const history = {
      replaceState: (_data, _unused, url) => replacedUrls.push(String(url)),
    };

    const res = extractAndScrubStartupAuth(
      {
        pathname: "/runs/run_abc123",
        search: "?token=secret256bit&gate=gate_42",
        hash: "#top",
      },
      storage,
      history,
    );

    assert.equal(res.token, "secret256bit");
    assert.equal(res.tokenScrubbed, true);
    assert.equal(res.initialRunId, "run_abc123");
    assert.equal(res.initialGateId, "gate_42");
    assert.equal(res.scrubbedUrl, "/runs/run_abc123?gate=gate_42#top");
    assert.equal(storeMap.get(TOKEN_STORAGE_KEY), "secret256bit");
    assert.deepEqual(replacedUrls, ["/runs/run_abc123?gate=gate_42#top"]);

    // Subsequent reload without ?token= restores token from sessionStorage without replaceState.
    const reloadRes = extractAndScrubStartupAuth(
      {
        pathname: "/runs/run_abc123",
        search: "",
        hash: "",
      },
      storage,
      history,
    );
    assert.equal(reloadRes.token, "secret256bit");
    assert.equal(reloadRes.tokenScrubbed, false);
    assert.equal(replacedUrls.length, 1);
  });

  it("attaches X-Organon-Token header on POST requests and omits it on GET requests", async () => {
    const calls = [];
    const mockFetch = async (url, init) => {
      calls.push({ url, init });
      return new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    };

    const api = new OrganonAPI({
      token: "hub-token-xyz",
      fetchImpl: mockFetch,
    });

    await api.listRuns();
    await api.createCheckpoint("run_1", "snap-1");

    assert.equal(calls.length, 2);
    assert.equal(calls[0].init.method, "GET");
    assert.equal(calls[0].init.headers[TOKEN_HEADER], undefined);

    assert.equal(calls[1].init.method, "POST");
    assert.equal(calls[1].url, "/api/runs/run_1/checkpoints");
    assert.equal(calls[1].init.headers[TOKEN_HEADER], "hub-token-xyz");
  });
});
