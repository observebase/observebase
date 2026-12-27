import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import type { ActivityEvent } from "@/live/activity-match"
import { encodePills } from "@/logs/pills"
import { must } from "@/panels/must"
import type { Dashboard, DataPanel, Variable } from "@/spec"
import { fixture, type Partially } from "@/test/api-fixtures"

import { idle, placements, settle, want } from "./arrange-queue"
import {
  addProblemText,
  applyDraft,
  arrangeBody,
  blockHeight,
  blockRows,
  blockTitle,
  citeLabel,
  dropTarget,
  hasHeight,
  holdsAgentOutput,
  moveBlock,
  newPanelBody,
  nextBlockId,
  orderOf,
  placeBeside,
  snapHeight,
  snapWidth,
  stepBlock,
  stepHeight,
  stepWidth,
} from "./block-rows"
import { foldAnswer } from "./blocks/answer-fold"
import {
  datasourceUidOf,
  frozenCaption,
  isLayoutPanelShape,
  liveHourLabel,
  pageRangeFor,
  panelBlockBody,
  pinnedBody,
  resolveBlockRange,
  runBlockBody,
  snapshotIdOf,
} from "./blocks/block-data"
import { confinedNote } from "./confined"
import { blockSubject, observationChanges } from "./discussion-changes"
import {
  BlockVersionConflict,
  blockWriteProblem,
  observationIsMissing,
  unwrapBlockWrite,
} from "./errors"
import {
  defaultView,
  emptyReason,
  pageCountOf,
  searchOf,
  sortValue,
  validateObservationsSearch,
  viewOf,
} from "./list-view"
import {
  dashboardPanelBody,
  linkLabel,
  logsLinkBody,
  maxNoteLinks,
  noteLinks,
  traceLinkBody,
} from "./note-links"
import {
  blockAskable,
  keyBlockOf,
  ownerGone,
  takesBlockComments,
} from "./observation-canvas"
import {
  bakedSelections,
  blockPanelFrom,
  blockRange,
  blockVariableStates,
  blockVariables,
  variableCaption,
} from "./panel-input"
import type { Block, Observation } from "./queries"
import { summaryProblem } from "./summary"

const now = Date.parse("2026-11-25T12:00:00Z")

function block(patch: Partially<Block> = {}): Block {
  return fixture(componentSchemas.ObservationBlock, {
    id: "b1",
    kind: "text",
    state: "live",
    position: 0,
    width: "full",
    height: null,
    body: { markdown: "Hello" },
    created_by: {
      kind: "user",
      id: "u1",
      name: "Ada",
      origin: "web",
      run_id: null,
    },
    created_at: "2026-11-25T10:00:00Z",
    ...patch,
  })
}

const timeseries: DataPanel = {
  id: "p1",
  type: "timeseries",
  title: "Latency",
  datasource: "prom",
  gridPos: { x: 0, y: 0, w: 12, h: 8 },
  queries: [{ query: 'rate(http_requests_total{job="$job"}[5m])' }],
}

function panelBlock(
  patch: Partially<Block> = {},
  panel: object = timeseries
): Block {
  return block({ kind: "panel", body: { panel }, ...patch })
}

describe("summaryProblem", () => {
  it.each([
    ["  ", "Write a summary"],
    ["one\ntwo", "Keep it to one line"],
    ["x".repeat(501), "Keep it under 500 characters"],
    ["Checkout slowed after the deploy", null],
  ])("judges %j", (text, problem) => {
    expect(summaryProblem(text)).toBe(problem)
  })
})

describe("confinedNote", () => {
  it.each([
    [{ reason: "permanent" as const }, /only Admins can query/],
    [{ reason: "run_in_flight" as const }, /has not finished/],
  ])("explains %j", (confined, text) => {
    expect(confinedNote(confined)).toMatch(text)
  })

  it("says nothing for an observation that can move anywhere", () => {
    expect(confinedNote(undefined)).toBeNull()
  })
})

describe("block write problems", () => {
  it.each([
    [
      new BlockVersionConflict(
        new ApiError(409, "version_conflict", "stale"),
        block()
      ),
      "conflict",
      /Someone changed this block/,
    ],
    [
      new ApiError(409, "invalid_transition", "block is not live"),
      "refused",
      /^Block is not live\.$/,
    ],
    [
      new ApiError(422, "invalid", "panel has no queries"),
      "invalid",
      /^Panel has no queries\.$/,
    ],
    [new ApiError(500, "internal", "boom"), "other", /could not be saved/],
  ])("classifies %o", (error, kind, text) => {
    const found = blockWriteProblem(error)
    expect(found.kind).toBe(kind)
    expect(found.text).toMatch(text)
  })

  it.each([
    [new ApiError(404, "not_found", "gone"), true],
    [new ApiError(400, "invalid", "bad id"), true],
    [new ApiError(403, "forbidden", "no"), false],
    [new Error("offline"), false],
  ])("treats %o as a missing observation: %s", (error, missing) => {
    expect(observationIsMissing(error)).toBe(missing)
  })

  it("turns a version conflict into the server's current block", () => {
    const current = block({ version: 4 })
    const response = new Response(null, { status: 409 })
    const run = () =>
      unwrapBlockWrite({
        error: { error: "stale", code: "version_conflict", current },
        response,
      })
    expect(run).toThrow(BlockVersionConflict)
    try {
      run()
    } catch (error) {
      expect(blockWriteProblem(error)).toMatchObject({
        kind: "conflict",
        current: { version: 4 },
      })
    }
  })

  it("passes a 409 without a current block through as an API error", () => {
    const response = new Response(null, { status: 409 })
    let thrown: unknown
    try {
      unwrapBlockWrite({
        error: { error: "taken", code: "conflict" },
        response,
      })
    } catch (error) {
      thrown = error
    }
    expect(thrown).toBeInstanceOf(ApiError)
    expect(thrown).not.toBeInstanceOf(BlockVersionConflict)
  })

  it("returns the data of a successful write", () => {
    expect(
      unwrapBlockWrite({ data: { ok: 1 }, response: new Response(null) })
    ).toEqual({ ok: 1 })
  })
})

describe("the observations list address", () => {
  it("keeps only valid choices and drops defaults", () => {
    expect(
      validateObservationsSearch({
        state: "resolved",
        q: "  slow  ",
        mine: "1",
        sort: "title",
        order: "asc",
        page: "3",
        page_size: "100",
        new: "1",
      })
    ).toEqual({
      state: "resolved",
      q: "slow",
      mine: "1",
      sort: "title",
      order: undefined,
      page: 3,
      page_size: 100,
      new: "1",
    })
    expect(
      validateObservationsSearch({
        state: ["open"],
        q: 4,
        sort: "bad",
        order: "asc",
        page: 1.5,
        page_size: 20,
      })
    ).toEqual({
      state: undefined,
      q: undefined,
      mine: undefined,
      sort: undefined,
      order: "asc",
      page: undefined,
      page_size: undefined,
      new: undefined,
    })
    expect(validateObservationsSearch({ page: "5001" }).page).toBeUndefined()
    expect(validateObservationsSearch({ page: 7 }).page).toBe(7)
  })

  it("round-trips a view through the address", () => {
    const view = {
      ...defaultView,
      state: "all" as const,
      q: "db",
      mine: true,
      sort: "created" as const,
      order: "asc" as const,
      page: 2,
      size: 250 as const,
    }
    expect(viewOf(searchOf(view, false))).toEqual(view)
    expect(searchOf(defaultView, true)).toEqual({ new: "1" })
    expect(viewOf({ sort: "title" }).order).toBe("asc")
  })

  it.each([
    [defaultView, "none"],
    [{ ...defaultView, state: "all" as const }, "none"],
    [{ ...defaultView, state: "resolved" as const }, "resolved"],
    [{ ...defaultView, q: "x" }, "search"],
    [{ ...defaultView, mine: true }, "search"],
    [{ ...defaultView, state: "resolved" as const, q: "x" }, "search"],
  ])("names why %o is empty", (view, reason) => {
    expect(emptyReason(view)).toBe(reason)
  })

  it("counts pages", () => {
    expect(pageCountOf(0, 50)).toBe(1)
    expect(pageCountOf(101, 50)).toBe(3)
    expect(sortValue(defaultView)).toBe("updated:desc")
  })
})

describe("block rows", () => {
  it("packs blocks into rows of six columns in position order", () => {
    const rows = blockRows([
      block({ id: "c", position: 2, width: "two_thirds" }),
      block({ id: "a", position: 0, width: "half" }),
      block({ id: "b", position: 1, width: "half" }),
      block({ id: "d", position: 3, width: "third" }),
    ])
    expect(
      rows.map((row) => [row.key, row.blocks.map((entry) => entry.id)])
    ).toEqual([
      ["a", ["a", "b"]],
      ["c", ["c", "d"]],
    ])
  })

  it("sizes, snaps and steps blocks", () => {
    expect(blockHeight({ width: "full" })).toBe(280)
    expect(blockHeight({ width: "half", height: null })).toBe(220)
    expect(blockHeight({ width: "half", height: 400 })).toBe(400)
    expect([snapHeight(10), snapHeight(333), snapHeight(5000)]).toEqual([
      120, 340, 960,
    ])
    expect([
      snapWidth(100, 0),
      snapWidth(330, 1000),
      snapWidth(480, 1000),
      snapWidth(700, 1000),
      snapWidth(990, 1000),
    ]).toEqual(["full", "third", "half", "two_thirds", "full"])
    expect([
      stepWidth("third", -1),
      stepWidth("half", 1),
      stepWidth("full", 1),
    ]).toEqual(["third", "two_thirds", "full"])
    expect([stepHeight(120, -1), stepHeight(200, 1)]).toEqual([120, 240])
    expect([
      hasHeight(block()),
      hasHeight(panelBlock()),
      hasHeight(block({ kind: "snapshot" })),
    ]).toEqual([false, true, true])
  })

  it("reorders blocks by moves, steps and drops", () => {
    const order = ["a", "b", "c"]
    expect(moveBlock(order, "a", 9)).toEqual(["b", "c", "a"])
    expect(moveBlock(order, "x", 0)).toEqual(order)
    expect(stepBlock(order, "b", -1)).toEqual(["b", "a", "c"])
    expect(stepBlock(order, "x", 1)).toEqual(order)
    expect(placeBeside(order, "a", { id: "c", after: true })).toEqual([
      "b",
      "c",
      "a",
    ])
    expect(placeBeside(order, "c", { id: "a", after: false })).toEqual([
      "c",
      "a",
      "b",
    ])
    expect(placeBeside(order, "a", { id: "a", after: true })).toEqual(order)
    expect(placeBeside(order, "a", { id: "x", after: true })).toEqual(order)
  })

  it("finds where a dragged block would land", () => {
    const rects = [
      { id: "a", left: 0, top: 0, width: 1000, height: 100 },
      { id: "b", left: 0, top: 100, width: 500, height: 100 },
    ]
    expect(dropTarget(rects, { x: 10, y: 80 }, "b", 1000)).toEqual({
      id: "a",
      after: true,
      sideBySide: false,
    })
    expect(dropTarget(rects, { x: 400, y: 150 }, "a", 1000)).toEqual({
      id: "b",
      after: true,
      sideBySide: true,
    })
    expect(dropTarget(rects, { x: 10, y: 150 }, "b", 1000)).toBeNull()
    expect(dropTarget(rects, { x: 10, y: 500 }, "b", 1000)).toBeNull()
  })

  it("applies a draft arrangement and sends only what changed", () => {
    const blocks = [
      block({ id: "a", position: 0 }),
      block({ id: "b", position: 1, height: 300 }),
      block({ id: "c", position: 2 }),
    ]
    const draft = {
      order: ["c", "gone", "a"],
      changes: { a: { width: "half" as const }, b: { height: null } },
    }
    expect(
      applyDraft(blocks, draft).map(({ id, position, width, height }) => ({
        id,
        position,
        width,
        height,
      }))
    ).toEqual([
      { id: "c", position: 0, width: "full", height: null },
      { id: "a", position: 1, width: "half", height: null },
      { id: "b", position: 2, width: "full", height: null },
    ])
    expect(orderOf(blocks)).toEqual(["a", "b", "c"])
    expect(
      arrangeBody({ order: ["a", "b"], changes: { a: { width: "third" } } })
    ).toEqual({
      blocks: [{ id: "a", width: "third" }, { id: "b" }],
    })
  })

  it.each([
    ["# Checkout latency", "Checkout latency"],
    ["---\n\n- \n**Bold** words here", "Bold words here"],
    ["one two three four five six seven", "one two three four five six…"],
    ["a".repeat(60), `${"a".repeat(48)}…`],
    ["#\n>", "Text"],
  ])("titles a text block %j", (markdown, title) => {
    expect(blockTitle(block({ body: { markdown } }))).toBe(title)
  })

  it("titles other blocks by kind", () => {
    expect(blockTitle(block({ body: { markdown: 4 } }))).toBe("Text")
    expect(blockTitle(block({ kind: "snapshot" }))).toBe("Snapshot")
    expect(blockTitle(block({ kind: "run" }))).toBe("Run")
    expect(blockTitle(panelBlock())).toBe("Latency")
    expect(blockTitle(panelBlock({}, { ...timeseries, title: " " }))).toBe(
      "Panel"
    )
    expect(blockTitle(block({ kind: "panel", body: { panel: null } }))).toBe(
      "Panel"
    )
  })

  it("labels a cited block", () => {
    const blocks = [
      block({ id: "t1", body: { markdown: "intro\n## Root cause\nmore" } }),
      block({ id: "t2", body: { markdown: "no heading" } }),
      panelBlock({ id: "p1" }),
      panelBlock({ id: "p2" }, { ...timeseries, title: "" }),
    ]
    expect(citeLabel(blocks, "t1", 3)).toBe("Root cause")
    expect(citeLabel(blocks, "t2", 3)).toBe("Conclusion")
    expect(citeLabel(blocks, "p1", 3)).toBe("Latency")
    expect(citeLabel(blocks, "p2", 2)).toBe("Panel 2")
    expect(citeLabel(blocks, "missing", 0)).toBe("Conclusion")
  })

  it("knows which blocks hold agent output and what follows a removal", () => {
    const actor = {
      kind: "user" as const,
      id: "u1",
      name: "Ada",
      origin: "web" as const,
      run_id: null,
    }
    expect(holdsAgentOutput(block({ kind: "run" }))).toBe(true)
    expect(
      holdsAgentOutput(block({ created_by: { ...actor, run_id: "r1" } }))
    ).toBe(true)
    expect(
      holdsAgentOutput(block({ created_by: { ...actor, origin: "mcp" } }))
    ).toBe(true)
    expect(holdsAgentOutput(block({ created_by: actor }))).toBe(false)

    const blocks = [
      panelBlock({ id: "a", position: 0 }),
      block({ id: "b", position: 1 }),
      block({ id: "c", position: 2 }),
    ]
    expect([
      nextBlockId(blocks, "a"),
      nextBlockId(blocks, "c"),
      nextBlockId(blocks, "x"),
    ]).toEqual(["b", null, null])
  })

  it("copies a panel into a block body without its place on the dashboard", () => {
    const variable: Variable = { name: "job", type: "textbox", default: "api" }
    expect(
      newPanelBody(
        timeseries,
        { from: "2026-11-25T10:00:00Z", to: "2026-11-25T11:00:00Z" },
        [variable]
      )
    ).toEqual({
      panel: {
        type: "timeseries",
        title: "Latency",
        datasource: "prom",
        queries: timeseries.queries,
      },
      variables: [variable],
      from: "2026-11-25T10:00:00Z",
      to: "2026-11-25T11:00:00Z",
    })
    expect(
      newPanelBody(timeseries, { from: null, to: null })
    ).not.toHaveProperty("from")
  })

  it.each([
    [
      new ApiError(429, "too_many_requests", "slow down"),
      "Too many requests right now. Try again shortly.",
    ],
    [
      new ApiError(429, "too_many_requests", "slow down", [], undefined, 1000),
      "Too many requests right now. Try again in 1 second.",
    ],
    [
      new ApiError(429, "too_many_requests", "slow down", [], undefined, 2500),
      "Too many requests right now. Try again in 3 seconds.",
    ],
    [new ApiError(502, "bad_gateway", "down"), /datasource is unavailable/],
    [new ApiError(504, "timeout", "slow"), /did not answer in time/],
    [new ApiError(422, "invalid", "bad panel"), "Bad panel."],
  ])("explains a failed add: %o", (error, text) => {
    expect(addProblemText(error)).toMatch(text)
  })
})

describe("the arrange queue", () => {
  const blocks = [
    block({ id: "a", position: 1 }),
    block({ id: "b", position: 0, height: 300 }),
  ]
  const current = placements(blocks)
  const moved = [...current].reverse()

  it("reads placements in position order", () => {
    expect(current).toEqual([
      { id: "b", width: "full", height: 300 },
      { id: "a", width: "full", height: null },
    ])
  })

  it("sends nothing for the layout already saved", () => {
    expect(want(idle(), { layout: current, body: 1 }, current).send).toBeNull()
  })

  it("sends one layout at a time and keeps only the latest wanted", () => {
    const first = want(idle<number>(), { layout: moved, body: 1 }, current)
    expect(first.send?.body).toBe(1)
    const same = want(first.queue, { layout: moved, body: 2 }, current)
    expect(same).toEqual({ queue: first.queue, send: null })
    const later = want(first.queue, { layout: current, body: 3 }, current)
    expect(later.send).toBeNull()
    expect(later.queue.wanted?.body).toBe(3)
    expect(settle(later.queue, true)).toEqual({
      queue: { inFlight: later.queue.wanted, wanted: null },
      send: later.queue.wanted,
    })
    expect(settle(later.queue, false)).toEqual({ queue: idle(), send: null })
    expect(settle(first.queue, true)).toEqual({ queue: idle(), send: null })
  })
})

describe("foldAnswer", () => {
  const paragraph = "Checkout latency rose after the deploy. ".repeat(16)

  it("leaves a short answer whole", () => {
    expect(foldAnswer("Short.")).toBeNull()
  })

  it("opens with the headings and first part, keeping link definitions on both sides", () => {
    const markdown = [
      "# Answer",
      "## Summary",
      paragraph,
      "- one\n- two",
      "- three",
      paragraph,
      "[ref]: https://example.com",
    ].join("\n\n")
    const fold = must(foldAnswer(markdown) ?? undefined)
    expect(fold.opening).toBe(
      ["# Answer", "## Summary", paragraph, "[ref]: https://example.com"].join(
        "\n\n"
      )
    )
    expect(fold.rest).toBe(
      ["- one\n- two\n\n- three", paragraph, "[ref]: https://example.com"].join(
        "\n\n"
      )
    )
  })

  it("keeps a fenced block with blank lines in one part", () => {
    const fence = "```\nline\n\nline\n```"
    expect(foldAnswer([paragraph, fence].join("\n\n"))?.rest).toBe(fence)
    expect(foldAnswer(`# Only\n\n${paragraph}`)).toBeNull()
  })
})

describe("block data", () => {
  it("reads a panel block's body with the block's own panel id", () => {
    expect(
      panelBlockBody(
        panelBlock({
          body: {
            panel: timeseries,
            from: "a",
            to: "b",
            variables: [{ name: "job" }],
          },
        })
      )
    ).toEqual({
      panel: { ...timeseries, id: "block" },
      variables: [{ name: "job" }],
      from: "a",
      to: "b",
    })
    expect(panelBlockBody(block({ body: { panel: "x" } }))).toBeNull()
    expect(
      panelBlockBody(block({ body: { panel: { title: "no type" } } }))
    ).toBeNull()
    expect(
      panelBlockBody(block({ body: { panel: timeseries, from: 3 } }))
    ).toBeNull()
    expect(
      panelBlockBody(block({ body: { panel: timeseries, variables: "x" } }))
    ).toEqual({ panel: { ...timeseries, id: "block" } })
    expect([
      isLayoutPanelShape(timeseries),
      isLayoutPanelShape({ type: "row" }),
    ]).toEqual([true, false])
  })

  it("picks a block's time range from the block, then the page, then the last hour", () => {
    expect(
      resolveBlockRange({ from: null, to: null }, { from: "now-6h", to: "now" })
    ).toMatchObject({ pinned: true, refreshMs: null, caption: /^Pinned to / })
    expect(resolveBlockRange({ from: "now-2h", to: "now" }, {})).toMatchObject({
      from: "now-2h",
      pinned: false,
      refreshMs: null,
    })
    const live = resolveBlockRange({ from: null, to: null }, {})
    expect(live).toMatchObject({
      from: "now-1h",
      to: "now",
      caption: liveHourLabel,
    })
    expect(live.refreshMs).toBeGreaterThan(0)
  })

  it("pins page and block ranges to absolute times", () => {
    expect(pageRangeFor({ from: "now-1h", to: "now" }, now)).toEqual({
      from: null,
      to: null,
    })
    expect(pageRangeFor({ from: "now-2h", to: "now" }, now)).toEqual({
      from: "2026-11-25T10:00:00.000Z",
      to: "2026-11-25T12:00:00.000Z",
    })
    expect(pinnedBody({ panel: {} }, "now-1h", "now", now)).toEqual({
      panel: {},
      from: "2026-11-25T11:00:00.000Z",
      to: "2026-11-25T12:00:00.000Z",
    })
    expect(pinnedBody({ panel: {} }, "now", "now-1h", now)).toBeNull()
  })

  it("reads snapshot and run block bodies", () => {
    expect(snapshotIdOf(block({ body: { snapshot_id: "s1" } }))).toBe("s1")
    expect(snapshotIdOf(block({ body: { snapshot_id: "" } }))).toBeNull()
    expect(
      runBlockBody(block({ body: { run_id: "r1", cites: ["b1"] } }))
    ).toEqual({ runId: "r1", cites: ["b1"] })
    expect(runBlockBody(block({ body: { run_id: "" } }))).toBeNull()
    expect(runBlockBody(block({ body: { run_id: "r1" } }))).toBeNull()
    expect(
      runBlockBody(block({ body: { run_id: "r1", cites: [1] } }))
    ).toBeNull()
  })

  it("finds a panel's datasource on the panel or its queries", () => {
    const bare: DataPanel = {
      id: "p2",
      type: "timeseries",
      title: "Bare",
      gridPos: timeseries.gridPos,
      queries: [{ query: "up" }],
    }
    expect(datasourceUidOf(timeseries)).toBe("prom")
    expect(
      datasourceUidOf({
        ...bare,
        queries: [{ query: "up" }, { query: "up", datasource: "loki" }],
      })
    ).toBe("loki")
    expect(datasourceUidOf(bare)).toBeUndefined()
  })

  it("captions a frozen snapshot", () => {
    expect(
      frozenCaption("2026-11-25T10:00:00Z", "2026-11-25T11:00:00Z")
    ).toMatch(/^Frozen, 2026-11-25 \d\d:00 to 2026-11-25 \d\d:00 /)
  })
})

describe("discussion changes", () => {
  const actor = {
    kind: "user" as const,
    id: "u2",
    name: "Grace",
    origin: "web" as const,
    run_id: null,
    client: null,
    label: "Grace",
  }

  function event(
    seq: number,
    type: ActivityEvent["type"],
    data: Record<string, unknown> = {}
  ): ActivityEvent {
    return fixture(componentSchemas.ActivityEvent, {
      seq,
      type,
      data,
      actor,
      created_at: `2026-11-25T10:0${seq}:00Z`,
    })
  }

  const observation: Observation = fixture(componentSchemas.Observation, {
    title: "Now",
    created_at: "2026-11-25T09:00:00Z",
    blocks: [
      panelBlock({ id: "p1" }),
      panelBlock(
        { id: "p2", state: "requested" },
        {
          ...timeseries,
          title: "",
          datasource: undefined,
          queries: [{ query: "up" }],
        }
      ),
      panelBlock({ id: "p3" }, { ...timeseries, datasource: "unknown" }),
      block({
        id: "p4",
        kind: "panel",
        body: {
          panel: timeseries,
          from: "2026-11-25T09:00:00Z",
          to: "2026-11-25T10:00:00Z",
        },
      }),
      block({ id: "s1", kind: "snapshot", body: { snapshot_id: "snap" } }),
    ],
  })

  it("tells the story of an observation from its blocks and events", () => {
    const changes = observationChanges(observation, {
      folderTitle: "Payments",
      datasources: [{ uid: "prom", name: "Prometheus" }],
      snapshotTitles: new Map([["snap", "Errors at noon"]]),
      events: [
        event(2, "observation.updated", {
          title: "Middle",
          from_title: "First",
        }),
        event(1, "observation.created", { title: "First" }),
        event(3, "observation.updated", { title: "Now" }),
        event(4, "observation.updated", { title: "Now" }),
        event(5, "observation.published", { revision: 2 }),
        event(6, "observation.rca_withdrawn"),
        event(7, "observation.block_updated", { block_id: "p1" }),
        event(8, "observation.block_updated", { block_id: "gone" }),
        event(9, "observation.resolved"),
        event(10, "observation.block_added", {
          block_id: "p1",
          block_kind: "panel",
          state: "live",
        }),
        event(11, "observation.block_added", {
          block_id: "gone",
          block_kind: "panel",
          state: "live",
        }),
        event(12, "observation.block_added", {
          block_id: "asked",
          block_kind: "text",
          state: "requested",
        }),
        event(13, "observation.block_removed", {
          block_id: "gone",
          block_kind: "panel",
        }),
        event(14, "observation.block_added", {
          block_id: "named",
          block_kind: "snapshot",
          block_title: "Errors at noon",
          state: "live",
        }),
        event(15, "observation.block_removed", {
          block_id: "named",
          block_kind: "snapshot",
          block_title: "Errors at noon",
        }),
        event(16, "observation.block_removed", {
          block_id: "words",
          block_kind: "text",
        }),
      ],
    })
    expect(
      changes.map((change) => [
        change.verb,
        change.subject?.title ?? null,
        change.detail,
      ])
    ).toEqual([
      ["started this observation", null, "First · In Payments"],
      ["added a block", "Panel: Latency", "Prometheus, live"],
      ["suggested a block", "Panel", "live"],
      ["added a block", "Panel: Latency", "unknown, live"],
      ["added a block", "Panel: Latency", "Prometheus, pinned"],
      ["added a block", "Snapshot: Errors at noon", null],
      ["renamed this observation from First to Middle", null, null],
      ["renamed this observation to Now", null, null],
      ["published revision 2 as an RCA", null, null],
      ["withdrew a revision of the RCA", null, null],
      ["changed a block", "Panel: Latency", null],
      ["changed a block", null, null],
      ["resolved this observation", null, null],
      ["added a panel block", null, null],
      ["suggested a text block", null, null],
      ["removed a panel block", null, null],
      ["added a snapshot block", null, "Errors at noon"],
      ["removed a snapshot block", null, "Errors at noon"],
      ["removed a text block", null, null],
    ])
  })

  it("says when a block or the whole page went back to an earlier version", () => {
    const restored = (data: ActivityEvent["data"]) =>
      observationChanges(observation, {
        folderTitle: "F",
        datasources: [],
        events: [event(1, "observation.version_restored", data)],
      }).at(-1)
    expect(restored({ title: "Now" })).toMatchObject({
      verb: "restored an earlier version of this observation",
      subject: null,
    })
    expect(restored({ block_id: "p1", block_kind: "panel" })).toMatchObject({
      verb: "restored an earlier version of a block",
      subject: { id: "p1", title: "Panel: Latency" },
    })
    expect(restored({ block_id: "gone", block_kind: "text" })).toMatchObject({
      verb: "restored an earlier version of a text block",
      subject: null,
    })
  })

  it("falls back to the first earlier title, then the current one", () => {
    const ctx = { folderTitle: "F", datasources: [] }
    expect(
      observationChanges(observation, {
        ...ctx,
        events: [
          event(1, "observation.updated", { title: "B", from_title: "A" }),
        ],
      })[0]?.detail
    ).toBe("A · In F")
    expect(
      observationChanges(
        fixture(componentSchemas.Observation, { title: "Now" }),
        { ...ctx, events: [] }
      )
    ).toHaveLength(1)
    expect(
      observationChanges(observation, { ...ctx, events: [] })[0]?.detail
    ).toBe("Now · In F")
    expect(blockSubject(block({ kind: "snapshot", body: {} }))).toBe("Snapshot")
  })

  it("keeps the folder the observation was started in after it moves", () => {
    const moved = fixture(componentSchemas.Observation, {
      title: "Now",
      folder_id: "f2",
    })
    const ctx = {
      folderTitle: "Demo",
      folderTitles: new Map([
        ["f1", "General"],
        ["f2", "Demo"],
      ]),
      datasources: [],
    }
    const started = (events: ActivityEvent[]) =>
      observationChanges(moved, { ...ctx, events })[0]?.detail
    const move = (seq: number, from: string, to: string) =>
      event(seq, "observation.moved", {
        from_folder_id: from,
        to_folder_id: to,
      })
    expect(started([move(2, "f1", "f2")])).toBe("Now · In General")
    expect(started([move(3, "f2", "f1"), move(2, "f1", "f2")])).toBe(
      "Now · In General"
    )
    expect(started([move(2, "gone", "f2")])).toBe("Now")
    expect(started([])).toBe("Now · In Demo")
  })
})

describe("note links", () => {
  const origin = "https://observebase.test"

  it("finds this server's logs, trace and panel links in a note", () => {
    const text = [
      `See ${origin}/logs/loki?q=%7Bjob%3D%22api%22%7D&from=now-1h&to=now.`,
      `and ${origin}/t/0AF7651916CD43DD8448EB211C80319C?ds=tempo,`,
      `and (${origin}/d/d1/checkout?panel=p1&from=now-6h&to=now&var-job=api)`,
      `twice ${origin}/d/d1/checkout?panel=p1&from=now-6h&to=now&var-job=api`,
      `but not https://elsewhere.test/logs/loki?q=x or ${origin}/d/d1/versions?panel=p1`,
      `or ${origin}/logs/loki or ${origin}/t/nothex?ds=tempo or ${origin}/d/d1 or ${origin}/logs or ${origin}/x/y`,
    ].join(" ")
    const links = noteLinks(text, origin)
    expect(links.map(linkLabel)).toEqual([
      "Logs search",
      "Trace 0af76519",
      "Dashboard panel",
    ])
    expect(links[2]).toEqual({
      kind: "panel",
      dashboardId: "d1",
      panelId: "p1",
      from: "now-6h",
      to: "now",
      vars: { job: ["api"] },
    })
  })

  it("reads only this workspace's links under its base", () => {
    const root = `${origin}/w/payments`
    const text = [
      `${root}/d/d1?panel=p1`,
      `${origin}/w/other/d/d2?panel=p1`,
      `${origin}/d/d3?panel=p1`,
      `${origin}/w/paymentsx/d/d4?panel=p1`,
    ].join(" ")
    expect(
      noteLinks(text, root).map((link) =>
        link.kind === "panel" ? link.dashboardId : link.kind
      )
    ).toEqual(["d1"])
  })

  it("stops at the most links a note may hold", () => {
    const text = Array.from(
      { length: 12 },
      (_, index) => `${origin}/d/d${index}?panel=p1`
    ).join(" ")
    expect(noteLinks(text, origin)).toHaveLength(maxNoteLinks)
  })

  it("builds a logs panel body, applying filters for a known datasource", () => {
    const [link] = noteLinks(
      `${origin}/logs/loki?q=%7Bjob%3D%22api%22%7D&from=now-1h&to=now`,
      origin
    )
    if (link?.kind !== "logs") throw new Error("expected a logs link")
    const body = logsLinkBody(link, undefined, now)
    expect(body.panel).toMatchObject({
      type: "logs",
      datasource: "loki",
      queries: [{ query: '{job="api"}' }],
    })
    expect(body).toMatchObject({
      from: "2026-11-25T11:00:00.000Z",
      to: "2026-11-25T12:00:00.000Z",
    })
    expect(logsLinkBody(link, { type: "loki" }, now).panel).toMatchObject({
      type: "logs",
    })
  })

  it("writes the filters of a link in KQL for a source that reads Lucene", () => {
    const level = {
      id: "0",
      kind: "is" as const,
      field: "level",
      value: "error",
      negate: true,
      pinned: false,
      paused: false,
    }
    const [link] = noteLinks(
      `${origin}/logs/os?q=*&f=${encodePills([level]) ?? ""}`,
      origin
    )
    if (link?.kind !== "logs") throw new Error("expected a logs link")
    const source = { type: "opensearch", query_language: "lucene" } as const
    expect(logsLinkBody(link, source, now).panel).toMatchObject({
      queries: [{ query: 'kql: not level:"error"' }],
    })
  })

  it.each([
    ["clickhouse", /^SELECT TraceId .* WHERE TraceId = 'abc123' /],
    ["tempo", /^abc123$/],
  ])("builds a %s trace panel body", (type, query) => {
    const body = traceLinkBody(
      { kind: "trace", uid: "ds", traceId: "abc123" },
      type,
      now
    )
    expect(body.panel).toMatchObject({ type: "traces", title: "Trace" })
    expect(JSON.stringify(body.panel)).toMatch(/"query":"/)
    const queries = must(body.panel.queries as { query: string }[] | undefined)
    expect(must(queries[0]).query).toMatch(query)
    expect(body).not.toHaveProperty("from")
  })

  it("copies a linked dashboard panel with the variables it uses", () => {
    const spec = {
      title: "Checkout",
      variables: [
        { name: "job", type: "custom", options: ["api", "web"], multi: false },
        { name: "unused", type: "textbox" },
      ],
      panels: [
        timeseries,
        {
          id: "t1",
          type: "text",
          title: "Notes",
          gridPos: { x: 0, y: 0, w: 4, h: 4 },
          content: "",
        },
      ],
    } as unknown as Dashboard
    const link = {
      kind: "panel" as const,
      dashboardId: "d1",
      panelId: "p1",
      vars: { job: ["web"] },
    }
    expect(dashboardPanelBody(link, spec, now)).toEqual({
      body: {
        panel: {
          type: "timeseries",
          title: "Latency",
          datasource: "prom",
          queries: timeseries.queries,
        },
        variables: [
          {
            name: "job",
            type: "custom",
            options: ["api", "web"],
            multi: false,
            default: "web",
          },
        ],
      },
    })
    expect(dashboardPanelBody({ ...link, panelId: "nope" }, spec, now)).toEqual(
      { reason: "The panel is no longer on that dashboard." }
    )
    expect(dashboardPanelBody({ ...link, panelId: "t1" }, spec, now)).toEqual({
      reason: "That panel holds no data to copy.",
    })
  })
})

describe("panel input", () => {
  const variables = [
    { name: "env", type: "constant", value: "prod" },
    {
      name: "job",
      type: "query",
      query: 'label_values(up{env="$env"}, job)',
      multi: true,
    },
    { name: "zone", type: "custom", options: ["a", "b"] },
    { name: "text", type: "textbox", default: "x" },
    { name: "step", type: "interval", options: ["1m", "5m"] },
  ] as unknown as Variable[]

  it("keeps the variables a panel uses, with their chosen values", () => {
    const panel = {
      ...timeseries,
      datasource: "${ds}",
      queries: [
        {
          query:
            'up{job=~"$job", zone="${zone}", s="$text", i="$step", b="$__interval"}',
        },
      ],
    }
    const kept = blockVariables(panel, variables, {
      job: ["api", "web"],
      zone: ["$__all"],
      text: [],
      step: ["5m"],
    })
    expect(
      kept.map((variable) => [
        variable.name,
        "default" in variable ? variable.default : undefined,
      ])
    ).toEqual([
      ["env", undefined],
      ["job", ["api", "web"]],
      ["zone", ["$__all"]],
      ["text", "x"],
      ["step", "5m"],
    ])
  })

  it("reads back the values baked into variables", () => {
    expect(
      bakedSelections([
        { name: "a", type: "textbox", default: "x" },
        { name: "b", type: "custom", options: [], default: ["1", "2"] },
        { name: "c", type: "constant", value: "k" },
        { name: "d", type: "custom", options: [] },
      ] as unknown as Variable[])
    ).toEqual({ a: ["x"], b: ["1", "2"], c: ["k"] })
    expect(bakedSelections(undefined)).toEqual({})
  })

  it("splits pickable variables from free-entry ones", () => {
    const { states, fixed, selections } = blockVariableStates(
      [
        {
          name: "zone",
          type: "custom",
          options: ["a", "b"],
          default: ["a", "b"],
          multi: true,
        },
        { name: "text", type: "textbox", default: "x" },
      ] as unknown as Variable[],
      { zone: ["b"], text: ["y"] }
    )
    expect(states.map((state) => state.variable.name)).toEqual(["zone"])
    expect(fixed.map((state) => state.variable.name)).toEqual(["text"])
    expect(selections.zone).toEqual(["b"])
    expect(() => must(states[0]).retry()).not.toThrow()
  })

  it("captions variable choices", () => {
    expect(variableCaption({})).toBe("")
    expect(variableCaption({ job: ["api", "web"], zone: ["$__all"] })).toBe(
      "with job=api,web, zone=All"
    )
  })

  it.each([
    [undefined, "now", { from: null, to: null }],
    ["garbage", "now", { from: null, to: null }],
    ["now", "now-1h", { from: null, to: null }],
    [
      "now-1h",
      "now",
      { from: "2026-11-25T11:00:00.000Z", to: "2026-11-25T12:00:00.000Z" },
    ],
  ])("resolves a block range from %s to %s", (from, to, range) => {
    expect(blockRange(from, to, now)).toEqual(range)
  })

  it("drops a panel's repeat when it becomes a block", () => {
    expect(blockPanelFrom({ ...timeseries, repeat: "job" })).not.toHaveProperty(
      "repeat"
    )
  })
})

describe("observation canvas rules", () => {
  it("lets comments land only on live blocks someone may comment on", () => {
    expect(takesBlockComments({ state: "live" }, true)).toBe(true)
    expect(takesBlockComments({ state: "requested" }, true)).toBe(false)
    expect(takesBlockComments({ state: "live" }, false)).toBe(false)
  })

  it("picks the first candidate block that takes the key", () => {
    const blocks = [block({ id: "a", state: "requested" }), block({ id: "b" })]
    const live = (entry: Block) => entry.state === "live"
    expect(keyBlockOf(blocks, [undefined, "a", "b"], live)?.id).toBe("b")
    expect(keyBlockOf(blocks, [null, "a"], live)).toBeUndefined()
  })

  it.each([
    ["no block", undefined, true, true, false],
    ["a text block", block(), true, true, true],
    ["a text block with no agent", block(), true, false, false],
    ["a data panel", panelBlock(), true, true, true],
    ["a row", panelBlock({}, { type: "row", title: "Row" }), true, true, false],
    ["a broken panel", block({ kind: "panel", body: {} }), true, true, false],
  ])(
    "decides whether %s can be asked about",
    (_, entry, canComment, agent, askable) => {
      expect(blockAskable(entry, canComment, agent)).toBe(askable)
    }
  )

  it("knows when the block a draft was on has gone", () => {
    const blocks = [block({ id: "a" }), block({ id: "b", state: "requested" })]
    expect([
      ownerGone(blocks, "a", true),
      ownerGone(blocks, "b", true),
      ownerGone(blocks, "c", true),
      ownerGone(blocks, "a", false),
    ]).toEqual([false, true, true, true])
  })
})

describe("the observations page limit", () => {
  it("keeps only pages whose offset the API accepts for the page size", () => {
    expect(validateObservationsSearch({ page: "2001" }).page).toBe(2001)
    expect(validateObservationsSearch({ page: "2002" }).page).toBeUndefined()
    expect(
      validateObservationsSearch({ page: "401", page_size: "250" }).page
    ).toBe(401)
    expect(
      validateObservationsSearch({ page: "402", page_size: "250" }).page
    ).toBeUndefined()
  })
})
