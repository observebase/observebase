import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { encodePills, type Pill } from "@/logs/pills"
import { fixture } from "@/test/api-fixtures"

import {
  defaultTitle,
  logsDraft,
  logsTitle,
  matchesSaved,
  metricsDraft,
  noSaveFolderText,
  saveBlockedText,
  saveTargets,
  tracesDraft,
  type SearchDraft,
} from "./draft"
import { folderLabel } from "./folder-label"
import { savedSearchLocation } from "./links"

const range = { from: "now-1h", to: "now" }

function folder(
  id: string,
  options: { create?: boolean; personal?: boolean; general?: boolean } = {}
) {
  return fixture(componentSchemas.Folder, {
    id,
    title: id,
    personal: options.personal ?? false,
    own: options.personal ?? false,
    general: options.general ?? false,
    permissions: {
      manage: false,
      edit: false,
      comment: false,
      create: options.create ?? true,
    },
  })
}

const savedLogs = fixture(componentSchemas.SavedSearch, {
  id: "s1",
  kind: "logs",
  datasource_uid: "loki",
  query: '{app="cart"}',
  filters: {},
  from: "now-1h",
  to: "now",
})

describe("logsTitle", () => {
  it("names the source and the filters that apply", () => {
    expect(logsTitle("ClickHouse", undefined)).toBe("ClickHouse logs")
    const filters = encodePills([
      {
        id: "a",
        kind: "is",
        field: "ServiceName",
        value: "frontend",
        negate: false,
        pinned: false,
        paused: false,
      },
      {
        id: "b",
        kind: "is",
        field: "SeverityText",
        value: "DEBUG",
        negate: false,
        pinned: false,
        paused: true,
      },
    ])
    expect(logsTitle("ClickHouse", filters)).toBe(
      "ClickHouse logs, ServiceName: frontend"
    )
  })
})

describe("defaultTitle", () => {
  it.each<[string, SearchDraft, string]>([
    [
      "the query",
      { kind: "logs", datasource_uid: "l", query: "error", ...range },
      "error",
    ],
    [
      "the query with control characters and runs of spaces flattened",
      {
        kind: "logs",
        datasource_uid: "l",
        query: "  a\n\tb   c\u0007 ",
        ...range,
      },
      "a b c",
    ],
    [
      "the trace service and span when there is no query",
      {
        kind: "traces",
        datasource_uid: "t",
        filters: { service: "cart", span: "GET /checkout" },
        ...range,
      },
      "cart GET /checkout",
    ],
    [
      "nothing when a trace search has no filters",
      { kind: "traces", datasource_uid: "t", ...range },
      "",
    ],
  ])("titles a search by %s", (_, draft, title) => {
    expect(defaultTitle(draft)).toBe(title)
  })

  it("cuts a long query to 80 characters without splitting one", () => {
    const query = `${"😀".repeat(79)} ${"x".repeat(10)}`
    const title = defaultTitle({
      kind: "logs",
      datasource_uid: "l",
      query,
      ...range,
    })
    expect(Array.from(title)).toHaveLength(79)
    expect(title).toBe("😀".repeat(79))
  })
})

describe("matchesSaved", () => {
  const draft: SearchDraft = {
    kind: "logs",
    datasource_uid: "loki",
    query: '{app="cart"}',
    ...range,
  }

  it("matches a draft with the saved query, range and filters", () => {
    expect(matchesSaved(draft, savedLogs)).toBe(true)
    expect(
      matchesSaved({ ...draft, filters: { errors: false } }, savedLogs)
    ).toBe(true)
  })

  it.each<[string, Partial<SearchDraft>]>([
    ["query", { query: "{}" }],
    ["start", { from: "now-6h" }],
    ["end", { to: "now-5m" }],
    ["columns", { filters: { columns: ["level"] } }],
    ["service", { filters: { service: "cart" } }],
    ["span", { filters: { span: "GET" } }],
    ["minimum", { filters: { min: "10ms" } }],
    ["maximum", { filters: { max: "1s" } }],
    ["errors only", { filters: { errors: true } }],
    ["table mode", { filters: { mode: "table" } }],
  ])("tells a changed %s apart", (_, change) => {
    expect(matchesSaved({ ...draft, ...change }, savedLogs)).toBe(false)
  })

  it("treats a missing query as the saved null query", () => {
    expect(
      matchesSaved(
        { kind: "traces", datasource_uid: "t", ...range },
        { query: null, filters: {}, ...range }
      )
    ).toBe(true)
  })
})

describe("saveTargets", () => {
  it.each([
    [
      "the personal folder first",
      [
        folder("a"),
        folder("g", { general: true }),
        folder("p", { personal: true }),
      ],
      "p",
    ],
    [
      "the General folder next",
      [folder("a"), folder("g", { general: true })],
      "g",
    ],
    ["the first folder otherwise", [folder("a"), folder("b")], "a"],
    [
      "nothing when no folder takes a new search",
      [folder("p", { personal: true, create: false })],
      null,
    ],
  ])("picks %s", (_, folders, initial) => {
    expect(saveTargets(folders).initial).toBe(initial)
  })

  it("never defaults to someone else's My Dashboards, which a Superuser also lists", () => {
    const theirs = { ...folder("theirs", { personal: true }), own: false }
    expect(saveTargets([theirs, folder("g", { general: true })]).initial).toBe(
      "g"
    )
  })

  it("offers only the folders the user can create in", () => {
    const choices = saveTargets([
      folder("a"),
      folder("b", { create: false }),
    ]).choices
    expect(choices.map((choice) => choice.id)).toEqual(["a"])
  })

  it("says why saving is blocked only once folders load without a target", () => {
    expect(saveBlockedText(undefined)).toBeUndefined()
    expect(saveBlockedText([folder("a")])).toBeUndefined()
    expect(saveBlockedText([folder("a", { create: false })])).toBe(
      noSaveFolderText
    )
  })
})

describe("logsDraft", () => {
  it("saves a filter in KQL for a source that reads Lucene", () => {
    const pill = {
      id: "0",
      kind: "is" as const,
      field: "level",
      value: "error",
      negate: false,
      pinned: false,
      paused: false,
    }
    expect(
      logsDraft({
        uid: "os",
        type: "opensearch",
        language: "lucene",
        search: { q: "*", f: encodePills([pill]) },
        range,
      })
    ).toMatchObject({ draft: { query: 'kql: level:"error"' } })
  })

  it("needs a query", () => {
    expect(
      logsDraft({
        uid: "loki",
        type: "loki",
        language: "kql",
        search: {},
        range,
      })
    ).toEqual({ blocked: "no-query" })
  })

  it("saves the query, columns and range", () => {
    expect(
      logsDraft({
        uid: "loki",
        type: "loki",
        language: "kql",
        search: { q: '{app="cart"}', cols: "level,msg" },
        range,
      })
    ).toEqual({
      draft: {
        kind: "logs",
        datasource_uid: "loki",
        query: '{app="cart"}',
        filters: { columns: ["level", "msg"] },
        ...range,
      },
    })
  })

  it("folds active pills into the saved query", () => {
    const pill: Pill = {
      id: "p1",
      kind: "is",
      field: "level",
      value: "error",
      negate: false,
      pinned: false,
      paused: false,
    }
    const result = logsDraft({
      uid: "es",
      type: "elasticsearch",
      language: "kql",
      search: { q: "status:500", f: encodePills([pill]) },
      range,
    })
    expect(result).toMatchObject({ draft: { kind: "logs" } })
    const query = "draft" in result ? result.draft.query : undefined
    expect(query).toContain("status:500")
    expect(query).toContain("level")
    expect(query).not.toBe("status:500")
  })

  it("refuses pills the query language cannot carry", () => {
    const pill: Pill = {
      id: "p1",
      kind: "is",
      field: "level",
      value: "error",
      negate: false,
      pinned: false,
      paused: false,
    }
    expect(
      logsDraft({
        uid: "es",
        type: "elasticsearch",
        language: "kql",
        search: { q: '{"match_all":{}}', f: encodePills([pill]) },
        range,
      })
    ).toEqual({ blocked: "pills" })
  })
})

describe("tracesDraft", () => {
  it("saves every trace filter that is set", () => {
    expect(
      tracesDraft({
        uid: "tempo",
        search: {
          q: "{ .http.status = 500 }",
          service: "cart",
          span: "GET",
          min: "10ms",
          max: "2s",
          errors: "1",
        },
        range,
      })
    ).toEqual({
      kind: "traces",
      datasource_uid: "tempo",
      query: "{ .http.status = 500 }",
      filters: {
        service: "cart",
        span: "GET",
        min: "10ms",
        max: "2s",
        errors: true,
      },
      ...range,
    })
  })

  it("leaves out filters that are not set", () => {
    expect(tracesDraft({ uid: "tempo", search: {}, range })).toEqual({
      kind: "traces",
      datasource_uid: "tempo",
      filters: {},
      ...range,
    })
  })
})

describe("metricsDraft", () => {
  it.each([
    [{}, { blocked: "no-query" }],
    [
      { q: "up" },
      {
        draft: {
          kind: "metrics",
          datasource_uid: "prom",
          query: "up",
          ...range,
        },
      },
    ],
    [
      { q: "up", mode: "table" as const },
      {
        draft: {
          kind: "metrics",
          datasource_uid: "prom",
          query: "up",
          filters: { mode: "table" },
          ...range,
        },
      },
    ],
  ])("drafts %j", (search, expected) => {
    expect(metricsDraft({ uid: "prom", search, range })).toEqual(expected)
  })
})

describe("savedSearchLocation", () => {
  it("opens a logs search with its query, columns, range and id", () => {
    expect(
      savedSearchLocation({
        ...savedLogs,
        filters: { columns: ["level", "msg"] },
      })
    ).toEqual({
      to: "/logs/$datasourceUid",
      params: { datasourceUid: "loki" },
      search: {
        q: '{app="cart"}',
        cols: "level,msg",
        from: "now-1h",
        to: "now",
        saved: "s1",
      },
    })
  })

  it("opens a logs search without a query or columns", () => {
    expect(savedSearchLocation({ ...savedLogs, query: null }).search).toEqual({
      from: "now-1h",
      to: "now",
      saved: "s1",
    })
  })

  it.each([
    [{}, undefined],
    [{ mode: "table" as const }, "table"],
  ])("opens a metrics search with filters %j", (filters, mode) => {
    const location = savedSearchLocation({
      ...savedLogs,
      kind: "metrics",
      datasource_uid: "prom",
      query: "up",
      filters,
    })
    expect(location.to).toBe("/explore/metrics/$datasourceUid")
    expect(location.search).toEqual({
      q: "up",
      mode,
      from: "now-1h",
      to: "now",
      saved: "s1",
    })
  })

  it("opens a trace search with every filter", () => {
    const location = savedSearchLocation({
      ...savedLogs,
      kind: "traces",
      datasource_uid: "tempo",
      query: "{}",
      filters: {
        service: "cart",
        span: "GET",
        min: "1ms",
        max: "1s",
        errors: true,
      },
    })
    expect(location).toEqual({
      to: "/traces/$datasourceUid",
      params: { datasourceUid: "tempo" },
      search: {
        service: "cart",
        span: "GET",
        min: "1ms",
        max: "1s",
        errors: "1",
        q: "{}",
        from: "now-1h",
        to: "now",
        saved: "s1",
      },
    })
  })

  it("opens a trace search with no filters", () => {
    expect(
      savedSearchLocation({
        ...savedLogs,
        kind: "traces",
        query: null,
        filters: {},
      }).search
    ).toEqual({ from: "now-1h", to: "now", saved: "s1" })
  })
})

describe("folderLabel", () => {
  it.each([
    [{ personal: true, title: "ada@example.com" }, "My Dashboards"],
    [{ personal: false, title: "Payments" }, "Payments"],
  ])("labels %j as %s", (folder, label) => {
    expect(folderLabel(folder)).toBe(label)
  })
})
