import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import type { Folder } from "@/folders/queries"
import { fixture, type Partially } from "@/test/api-fixtures"

import { auditFolderOf } from "./audit-folder"
import {
  actorText,
  eventData,
  eventFields,
  originText,
  targetPath,
  targetText,
} from "./event-text"
import { auditExportUrl, downloadStartedText, exportLimitText } from "./export"
import { appliedOf, frameOf, needsCheck, syncFrame } from "./frame"
import {
  barHeight,
  bucketRange,
  eventCountText,
  stepText,
  tickAlign,
} from "./histogram"
import { facetRemainder, liveFacetValues } from "./live-counts"
import { auditInLogsLink } from "./open-in-logs"
import {
  AuditQueryError,
  auditError,
  markedQuery,
  queryProblemOf,
  rejectionOf,
  unwrapAudit,
} from "./query-problem"
import {
  actorQuery,
  canEditTerms,
  requestQuery,
  runQuery,
  suggestedNames,
  targetQuery,
  termState,
  toggleTerm,
  toggleTermRemembering,
} from "./query-text"
import {
  auditSearchOf,
  auditViewOf,
  auditWindow,
  followsNow,
  readAuditSearch,
  sameSearchLater,
} from "./search"
import { neighborsOf, stepFromKey } from "./step"
import {
  auditStreamUrl,
  forbiddenText,
  liveRowLimit,
  notAStreamText,
  parseAuditFrame,
  stopFrameText,
  streamRefusal,
  withLiveEvent,
  type AuditEvent,
} from "./stream"
import { must } from "@/panels/must"

function event(patch: Partially<AuditEvent> = {}): AuditEvent {
  return fixture(componentSchemas.AuditEvent, {
    id: "e1",
    occurred_at: "2026-12-01T10:00:00Z",
    action: "dashboard.update",
    outcome: "success",
    actor_kind: "user",
    origin: "web",
    ...patch,
  })
}

const uuid = "0b6a2f4e-7c8d-4e9f-a0b1-c2d3e4f5a6b7"

describe("event text", () => {
  it.each([
    [event({ actor_name: "Ada" }), "Ada"],
    [event({ actor_kind: "system" }), "System"],
    [event({ actor_kind: "anonymous", actor_name: "" }), "Anonymous"],
  ])("names the actor of %#", (value, text) => {
    expect(actorText(value)).toBe(text)
  })

  it.each([
    [event({ target_name: "API", target_id: "d1" }), "API"],
    [event({ target_id: "d1" }), "d1"],
    [
      event({
        target_kind: "service_account",
        target_id: "2dbe319d-5a1c-4c1e-9f0e-4b8b0f3c2a11",
      }),
      "Service account 2dbe319d",
    ],
    [
      event({
        target_kind: "team",
        target_id: "2dbe319d-5a1c-4c1e-9f0e-4b8b0f3c2a11",
      }),
      "User group 2dbe319d",
    ],
    [
      event({ target_kind: "tool", target_id: "list_dashboard_versions" }),
      "Tool list_dashboard_versions",
    ],
    [event(), ""],
  ])("names the target of %#", (value, text) => {
    expect(targetText(value)).toBe(text)
  })

  it.each([
    ["dashboard", "API", "/d/d1/api"],
    ["folder", null, "/f/d1"],
    ["observation", null, "/o/d1"],
    ["proposal", null, "/proposals/d1"],
    ["run", null, "/c/d1"],
    ["service_account", null, "/agents/sa-d1"],
    ["grant", null, "/agents/mcp-d1"],
    ["webhook", null, null],
  ])("links a %s target", (kind, name, path) => {
    const value = event({
      target_kind: kind,
      target_id: "d1",
      target_name: name,
    })
    expect(targetPath(value)).toBe(path)
  })

  it.each([
    ["finding.create", "run", "/findings/r1"],
    ["finding.apply", "run", "/findings/r1"],
    ["finding.pin", "observation", "/o/r1"],
    ["run.cancel", "run", "/c/r1"],
  ])("links a %s on a %s to %s", (action, kind, path) => {
    expect(
      targetPath(event({ action, target_kind: kind, target_id: "r1" }))
    ).toBe(path)
  })

  it("links nothing once the target is gone or unnamed", () => {
    expect(
      targetPath(
        event({
          target_kind: "dashboard",
          target_id: "d1",
          action: "dashboard.delete",
        })
      )
    ).toBeNull()
    expect(
      targetPath(
        event({
          target_kind: "dashboard",
          target_id: "d1",
          action: "dashboard.delete",
          outcome: "denied",
        })
      )
    ).toBe("/d/d1")
    expect(
      targetPath(event({ target_kind: "dashboard", target_id: "" }))
    ).toBeNull()
  })

  it("adds the client to the origin", () => {
    expect(originText(event({ origin: "mcp", origin_client: "Claude" }))).toBe(
      "mcp (Claude)"
    )
    expect(originText(event({ origin: "cli" }))).toBe("cli")
  })

  it("lists the filled scalar fields with readable labels", () => {
    const fields = eventFields(
      event({ actor_name: "Ada", status: 200, reason: "" })
    )
    expect(fields).toContainEqual({
      name: "actor_name",
      label: "Actor name",
      value: "Ada",
    })
    expect(fields).toContainEqual({
      name: "status",
      label: "Status",
      value: "200",
    })
    expect(fields.map((field) => field.name)).not.toContain("reason")
    expect(fields.map((field) => field.name)).not.toContain("data")
  })

  it("prints data only when there is some", () => {
    expect(eventData(event({ data: { panels: 2 } }))).toBe(
      '{\n  "panels": 2\n}'
    )
    expect(eventData(event({ data: {} }))).toBeNull()
  })
})

describe("export", () => {
  it("builds the export address for the window", () => {
    expect(auditExportUrl({ q: "", since: "a", until: "b" }, "csv")).toBe(
      "/api/v1/audit/export?since=a&until=b&format=csv"
    )
    expect(
      auditExportUrl({ q: "outcome:denied", since: "a", until: "b" }, "ndjson")
    ).toBe(
      "/api/v1/audit/export?q=outcome%3Adenied&since=a&until=b&format=ndjson"
    )
  })

  it("warns only past the row limit", () => {
    expect(exportLimitText(1_000_000)).toBeNull()
    expect(exportLimitText(1_234_567)).toBe(
      "1,234,567 events match; the export stops at 1,000,000."
    )
    expect(downloadStartedText("csv")).toBe(
      "Download started: the audit log as CSV."
    )
  })
})

describe("frames", () => {
  const view = {
    q: "a",
    from: "now-1h",
    to: "now",
    event: null,
    page: 1,
    size: 50,
  } as const

  it("keeps a frame the address already shows", () => {
    const frame = frameOf(appliedOf(view), "seen", 1)
    const synced = syncFrame(frame, view, 2)
    expect(synced).toEqual({
      ...frame,
      seen: JSON.stringify(["a", "now-1h", "now"]),
    })
    expect(syncFrame(synced, view, 3)).toBe(synced)
  })

  it("starts a new frame when the address moves elsewhere", () => {
    const frame = frameOf(appliedOf(view), "seen", 1)
    expect(syncFrame(frame, { ...view, q: "b" }, 5)).toEqual({
      applied: { q: "b", from: "now-1h", to: "now" },
      seen: JSON.stringify(["b", "now-1h", "now"]),
      anchor: 5,
      live: [],
    })
  })

  it.each([
    [{ q: "b" }, true],
    [{ q: "  " }, false],
    [{ q: "a" }, false],
    [{ q: "b", from: "now-2h" }, false],
  ])("checks a changed query %j first: %s", (next, check) => {
    expect(needsCheck(appliedOf(view), { ...view, ...next })).toBe(check)
  })
})

describe("histogram", () => {
  it.each([
    [86_400_000, "day"],
    [7_200_000, "2 hours"],
    [60_000, "minute"],
    [30_000, "30 seconds"],
    [1500, "1500 ms"],
  ])("names a %i ms step", (ms, text) => {
    expect(stepText(ms)).toBe(text)
  })

  it("draws empty buckets one pixel tall", () => {
    expect(barHeight(0, 10)).toBe(1)
    expect(barHeight(5, 10)).toBe("50%")
    expect(barHeight(3, 0)).toBe("300%")
  })

  it("turns bars into a range clamped to the window", () => {
    const times = [0, 60_000, 120_000].map(
      (ms) => ms + Date.parse("2026-12-01T10:00:00Z")
    )
    const window = {
      since: "2026-12-01T10:00:30Z",
      until: "2026-12-01T10:02:30Z",
    }
    expect(bucketRange(times, 60_000, window, 2, 0)).toEqual({
      from: "2026-12-01T10:00:30.000Z",
      to: "2026-12-01T10:02:30.000Z",
    })
    expect(bucketRange(times, 60_000, window, 1, 1)).toEqual({
      from: "2026-12-01T10:01:00.000Z",
      to: "2026-12-01T10:02:00.000Z",
    })
    expect(bucketRange(times, 60_000, window, 5, 1)).toBeNull()
    expect(
      bucketRange(times, 0, { since: window.until, until: window.since }, 0, 0)
    ).toBeNull()
  })

  it("counts events and aligns ticks at the edges", () => {
    expect(eventCountText(1)).toBe("1 event")
    expect(eventCountText(12_000)).toBe("12,000 events")
    expect([tickAlign(0, 60), tickAlign(30, 60), tickAlign(59, 60)]).toEqual([
      "start",
      "middle",
      "end",
    ])
  })
})

describe("liveFacetValues", () => {
  const values = [
    { value: "Ada", count: 3 },
    { value: "Bob", count: 1 },
  ]

  it("adds live events to the counts and keeps the top values", () => {
    const live = [
      event({ actor_name: "Bob" }),
      event({ actor_name: "Bob" }),
      event({ actor_name: "Cy" }),
      event({ actor_name: "" }),
    ]
    expect(liveFacetValues(values, live, "actor_name", 2)).toEqual([
      { value: "Ada", count: 3 },
      { value: "Bob", count: 3 },
    ])
    expect(liveFacetValues(values, [], "actor_name", 1)).toEqual(values)
  })
})

describe("facetRemainder", () => {
  const values = [
    { value: "Ada", count: 3 },
    { value: "Bob", count: 1 },
  ]

  it("counts the events the shown values leave out", () => {
    expect(facetRemainder(values, 10)).toBe(6)
    expect(facetRemainder(values, 4)).toBe(0)
    expect(facetRemainder([], 7)).toBe(7)
  })

  it("never goes below zero", () => {
    expect(facetRemainder(values, 2)).toBe(0)
  })
})

describe("auditInLogsLink", () => {
  it("opens the audit datasource with the same query and range", () => {
    expect(
      auditInLogsLink({ q: "outcome:denied", from: "now-1h", to: "now" })
    ).toEqual({
      to: "/logs/$datasourceUid",
      params: { datasourceUid: "observebase-audit" },
      search: { q: "outcome:denied", from: "now-1h", to: "now" },
    })
    expect(
      auditInLogsLink({ q: "", from: "now-1h", to: "now" }).search
    ).toEqual({ from: "now-1h", to: "now" })
  })
})

describe("query problems", () => {
  const response = (status: number) => new Response(null, { status })

  it("keeps the byte span of a rejected query", () => {
    const error = auditError(response(422), {
      code: "query_invalid",
      error: "bad token",
      start: 9,
      end: 10,
    })
    expect(error).toBeInstanceOf(AuditQueryError)
    expect((error as AuditQueryError).span).toEqual({ start: 9, end: 10 })
    expect(
      (
        auditError(response(422), {
          code: "query_invalid",
          start: 1.5,
          end: 2,
        }) as AuditQueryError
      ).span
    ).toBeNull()
    expect(
      (auditError(response(422), "nope") as AuditQueryError).span
    ).toBeNull()
    expect(auditError(response(500), { code: "internal" })).not.toBeInstanceOf(
      AuditQueryError
    )
  })

  it("marks the rejected part of the query", () => {
    expect(markedQuery("action:é bad", { start: 10, end: 13 })).toEqual({
      before: "action:é ",
      marked: "bad",
      after: "",
    })
    expect(markedQuery("abc", { start: 1, end: 1 })).toEqual({
      before: "a",
      marked: "b",
      after: "c",
    })
    expect(markedQuery("abc", { start: 3, end: 3 })).toEqual({
      before: "ab",
      marked: "c",
      after: "",
    })
  })

  it("reports an invalid query, and any other rejection without a mark", () => {
    const invalid = new AuditQueryError(
      new ApiError(422, "query_invalid", "bad"),
      { start: 0, end: 1 }
    )
    const slow = new AuditQueryError(
      new ApiError(422, "query_timeout", "slow"),
      null
    )
    expect(queryProblemOf(invalid, "xy")).toEqual({
      message: "bad",
      marked: { before: "", marked: "x", after: "y" },
    })
    expect(queryProblemOf(slow, "xy")).toBeNull()
    expect(
      queryProblemOf(new ApiError(422, "query_invalid", "bad"), "xy")
    ).toBeNull()
    expect(rejectionOf(slow, "xy")).toEqual({ message: "slow", marked: null })
    expect(rejectionOf(new Error("x"), "xy")).toBeNull()
  })

  it("unwraps a success and throws an audit error otherwise", () => {
    expect(unwrapAudit({ data: 1, response: response(200) })).toBe(1)
    expect(() =>
      unwrapAudit({
        error: { code: "query_invalid", error: "bad" },
        response: response(422),
      })
    ).toThrow(AuditQueryError)
  })
})

describe("query text", () => {
  const actor = { name: "actor_name", aliases: ["actor"] }

  it("suggests field names and aliases", () => {
    expect(suggestedNames([actor, { name: "action", aliases: [] }])).toEqual([
      "actor_name",
      "actor",
      "action",
    ])
  })

  it("edits only KQL", () => {
    expect(canEditTerms("actor:Ada")).toBe(true)
    expect(canEditTerms("lucene:actor:Ada")).toBe(false)
    expect(canEditTerms('{"query":{}}')).toBe(false)
    expect(toggleTerm("lucene:x", actor, "Ada", false)).toBeNull()
    expect(termState("lucene:x", actor, "Ada")).toBeNull()
  })

  it.each([
    ["", false, 'actor_name:"Ada"'],
    ["*", true, 'not actor_name:"Ada"'],
    ["outcome:denied", false, 'outcome:denied and actor_name:"Ada"'],
    ["a or b", false, '(a or b) and actor_name:"Ada"'],
    ['actor:"Ada"', false, ""],
    ['outcome:denied and actor:"Ada"', false, "outcome:denied"],
    ['actor:"Ada" and outcome:denied', false, "outcome:denied"],
    [
      'actor:"Ada" and outcome:denied',
      true,
      'not actor_name:"Ada" and outcome:denied',
    ],
    [
      'not actor_name:"Ada" and x:1 and actor:"Ada"',
      false,
      'actor_name:"Ada" and x:1',
    ],
  ])("toggles Ada in %j (exclude %s)", (text, exclude, next) => {
    expect(toggleTerm(text, actor, "Ada", exclude)).toBe(next)
  })

  it("reads whether a value is included, left out or absent", () => {
    expect(termState('actor:"Ada"', actor, "Ada")).toBe("include")
    expect(termState('x:1 and not actor_name:"Ada"', actor, "Ada")).toBe(
      "exclude"
    )
    expect(termState("actor:Ad*", actor, "Ad*")).toBeNull()
  })

  it("undoes the parentheses it added when the same term is toggled back", () => {
    const added = must(
      toggleTermRemembering("a or b", actor, "Ada", false, null) ?? undefined
    )
    expect(added).toEqual({
      text: '(a or b) and actor_name:"Ada"',
      memory: { before: "a or b", after: '(a or b) and actor_name:"Ada"' },
    })
    expect(
      toggleTermRemembering(added.text, actor, "Ada", false, added.memory)
    ).toEqual({ text: "a or b", memory: null })
    expect(toggleTermRemembering("x", actor, "Ada", false, null)).toEqual({
      text: 'x and actor_name:"Ada"',
      memory: null,
    })
    expect(
      toggleTermRemembering("lucene:x", actor, "Ada", false, null)
    ).toBeNull()
  })

  it("builds queries from an event", () => {
    expect(requestQuery("r1")).toBe('request_id:"r1"')
    expect(runQuery("r2")).toBe('run_id:"r2"')
    expect(actorQuery(event({ actor_id: "u1", actor_name: "Ada" }))).toBe(
      'actor_id:"u1"'
    )
    expect(actorQuery(event({ actor_name: "Ada" }))).toBe('actor_name:"Ada"')
    expect(actorQuery(event({ actor_kind: "system" }))).toBe(
      'actor_kind:"system"'
    )
    expect(
      targetQuery(event({ target_kind: "dashboard", target_id: "d1" }))
    ).toBe('target:"dashboard/d1"')
    expect(targetQuery(event({ target_id: "d1" }))).toBe('target_id:"d1"')
    expect(targetQuery(event({ target_kind: "dashboard" }))).toBe(
      'target_kind:"dashboard"'
    )
    expect(targetQuery(event())).toBeNull()
  })
})

describe("search", () => {
  it("keeps only valid address parameters", () => {
    expect(
      readAuditSearch({ q: "x", from: "now-7d", to: "now", event: uuid })
    ).toEqual({
      q: "x",
      from: "now-7d",
      to: "now",
      event: uuid,
      page: undefined,
      page_size: undefined,
    })
    expect(
      readAuditSearch({ q: "", from: "yesterday", to: 3, event: "e1" })
    ).toEqual({
      q: undefined,
      from: undefined,
      to: undefined,
      event: undefined,
      page: undefined,
      page_size: undefined,
    })
    expect(readAuditSearch({ page: "3", page_size: "100" })).toMatchObject({
      page: 3,
      page_size: 100,
    })
    expect(readAuditSearch({ page: "1", page_size: "50" })).toMatchObject({
      page: undefined,
      page_size: undefined,
    })
    expect(readAuditSearch({ page: "0", page_size: "75" })).toMatchObject({
      page: undefined,
      page_size: undefined,
    })
    expect(readAuditSearch({ q: "x".repeat(65_537) }).q).toBeUndefined()
  })

  it("fills defaults into the view and leaves them out of the address", () => {
    const view = auditViewOf({})
    expect(view).toEqual({
      q: "",
      from: "now-24h",
      to: "now",
      event: null,
      page: 1,
      size: 50,
    })
    expect(auditSearchOf(view)).toEqual({
      q: undefined,
      from: undefined,
      to: undefined,
      event: undefined,
      page: undefined,
      page_size: undefined,
    })
    expect(
      auditSearchOf({
        q: "x",
        from: "now-1h",
        to: "now-5m",
        event: "e",
        page: 4,
        size: 250,
      })
    ).toEqual({
      q: "x",
      from: "now-1h",
      to: "now-5m",
      event: "e",
      page: 4,
      page_size: 250,
    })
    expect(auditViewOf({ page: 4, page_size: 100 })).toMatchObject({
      page: 4,
      size: 100,
    })
    expect(followsNow({ to: "now" })).toBe(true)
    expect(followsNow({ to: "now-5m" })).toBe(false)
  })

  const now = Date.parse("2026-12-01T12:34:56Z")

  it.each([
    [
      "now-1h",
      "now",
      { since: "2026-12-01T11:34:56.000Z", until: "2026-12-01T12:34:56.000Z" },
    ],
    [
      "now/d",
      "now/d",
      { since: "2026-12-01T00:00:00.000Z", until: "2026-12-02T00:00:00.000Z" },
    ],
    ["now", "now-1h", { problem: "The time range ends before it starts." }],
    [
      "now-400d",
      "now",
      { problem: expect.stringMatching(/at most 366 days/) as string },
    ],
    ["soon", "now", { problem: "The time range could not be read." }],
  ])("resolves %s to %s", (from, to, window) => {
    expect(auditWindow(from, to, now, "UTC")).toEqual(window)
  })

  it("treats a later window of the same search as the same search", () => {
    const at = (since: string, until: string, q = "") => ({ q, since, until })
    const first = at("2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z")
    expect(
      sameSearchLater(first, at("2026-12-01T10:05:00Z", "2026-12-01T11:05:00Z"))
    ).toBe(true)
    expect(
      sameSearchLater(first, at("2026-12-01T09:55:00Z", "2026-12-01T10:55:00Z"))
    ).toBe(false)
    expect(
      sameSearchLater(first, at("2026-12-01T10:00:00Z", "2026-12-01T12:00:00Z"))
    ).toBe(false)
    expect(
      sameSearchLater(
        first,
        at("2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z", "x")
      )
    ).toBe(false)
  })
})

describe("stepping through events", () => {
  it("finds the neighbours of the selected event", () => {
    expect(neighborsOf(["a", "b", "c"], "b")).toEqual({
      previous: "a",
      next: "c",
    })
    expect(neighborsOf(["a"], "a")).toEqual({ previous: null, next: null })
    expect(neighborsOf(["a"], "z")).toEqual({ previous: null, next: null })
  })

  function element(
    tag: string,
    attributes: Record<string, string>,
    ...children: Element[]
  ) {
    const node = document.createElement(tag)
    for (const [name, value] of Object.entries(attributes)) {
      node.setAttribute(name, value)
    }
    node.append(...children)
    return node
  }

  function scene() {
    document.body.replaceChildren(
      element(
        "div",
        { role: "region", "aria-label": "Audit events" },
        element("button", { id: "row" }),
        element("input", { id: "field" })
      ),
      element(
        "aside",
        { id: "panel" },
        element("div", { role: "tablist" }, element("button", { id: "tab" })),
        element("p", { id: "text" })
      ),
      element("p", { id: "outside" })
    )
    const at = (id: string) => document.getElementById(id)
    return { at, panel: at("panel") }
  }

  const neighbors = { previous: "a", next: "c" }
  const key = (
    target: EventTarget | null,
    patch: Partial<Parameters<typeof stepFromKey>[0]> = {}
  ) => ({
    key: "ArrowDown",
    defaultPrevented: false,
    metaKey: false,
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    target,
    ...patch,
  })

  it("steps with the arrow keys inside the table or the panel", () => {
    const { at, panel } = scene()
    expect(stepFromKey(key(at("row")), neighbors, panel)).toBe("c")
    expect(
      stepFromKey(key(at("text"), { key: "ArrowUp" }), neighbors, panel)
    ).toBe("a")
    expect(
      stepFromKey(key(at("row"), { key: "Enter" }), neighbors, panel)
    ).toBeNull()
  })

  it.each([
    ["outside both", "outside", {}],
    ["in a text field", "field", {}],
    ["in a tab list", "tab", {}],
    ["with a modifier", "row", { shiftKey: true }],
    ["already handled", "row", { defaultPrevented: true }],
  ])("ignores a key %s", (_name, id, patch) => {
    const { at, panel } = scene()
    expect(stepFromKey(key(at(id), patch), neighbors, panel)).toBeNull()
  })

  it("ignores a key from no element", () => {
    expect(stepFromKey(key(null), neighbors, null)).toBeNull()
  })
})

describe("stream", () => {
  it("follows the query through the address", () => {
    expect(auditStreamUrl(" ")).toBe("/api/v1/audit/stream")
    expect(auditStreamUrl("a b")).toBe("/api/v1/audit/stream?q=a+b")
  })

  it("parses a frame or drops it", () => {
    const value = event()
    expect(
      parseAuditFrame(JSON.stringify(value), componentSchemas.AuditEvent)
    ).toEqual(value)
    expect(parseAuditFrame("{", componentSchemas.AuditEvent)).toBeNull()
  })

  it.each([
    ["forbidden", "", forbiddenText],
    [
      "error",
      JSON.stringify({ code: "query_too_expensive" }),
      /too slow to follow/,
    ],
    [
      "error",
      JSON.stringify({ code: "x", error: "boom" }),
      "Live tail stopped: boom",
    ],
    ["error", "garbage", "Live tail stopped: the stream reported an error."],
  ] as const)("explains a %s frame %s", (name, data, text) => {
    expect(stopFrameText(name, data)).toMatch(text)
  })

  it.each([
    [400, "", { kind: "gap" }],
    [401, "", { kind: "stop", message: "Live tail stopped: sign in again." }],
    [403, "", { kind: "stop", message: forbiddenText }],
    [422, "", { kind: "stop", message: "Live tail stopped: bad query" }],
    [
      429,
      "too_many_streams",
      {
        kind: "stop",
        message: expect.stringMatching(/5 audit streams/) as string,
      },
    ],
    [429, "rate_limited", { kind: "retry" }],
    [503, "", { kind: "retry" }],
  ])("answers a %i %s refusal", (status, code, refusal) => {
    expect(streamRefusal(status, code, "bad query")).toEqual(refusal)
  })

  it("adds new live events on top and trims old ones past the limit", () => {
    const first = event({ id: "e1" })
    const rows = withLiveEvent({ anchor: 0, live: [] }, first, new Set(), 10)
    expect(rows).toEqual({ anchor: 0, live: [first] })
    expect(withLiveEvent(rows, first, new Set(), 10)).toBe(rows)
    expect(withLiveEvent(rows, event({ id: "e2" }), new Set(["e2"]), 10)).toBe(
      rows
    )

    const full = {
      anchor: 0,
      live: Array.from({ length: liveRowLimit }, (_, index) =>
        event({ id: `old${index}`, occurred_at: "2026-12-01T09:00:00Z" })
      ),
    }
    const now = Date.parse("2026-12-01T10:00:00Z")
    const fresh = event({ id: "new", occurred_at: "2026-12-01T10:00:00Z" })
    expect(withLiveEvent(full, fresh, new Set(), now)).toEqual({
      anchor: now,
      live: [fresh],
    })
  })

  it("names what the server answered instead of a stream", () => {
    expect(notAStreamText("text/html")).toMatch(/with text\/html instead/)
    expect(notAStreamText("")).toMatch(/with no content type instead/)
  })
})

describe("auditFolderOf", () => {
  it("finds the audit folder", () => {
    const folders = [
      { id: "f1", audit: false },
      { id: "f2", audit: true },
    ] as Folder[]
    expect(auditFolderOf(folders)?.id).toBe("f2")
    expect(auditFolderOf([])).toBeNull()
    expect(auditFolderOf(undefined)).toBeNull()
  })
})
