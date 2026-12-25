import { describe, expect, it } from "vitest"

import { ApiError, NetworkError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"

import { decidable } from "./access-requests"
import { datasourceNameOf } from "./queries"
import {
  parseMemory,
  rememberIn,
  recentSources,
  useSourceMemory,
} from "./datasource-memory"
import {
  addressHint,
  draftOf,
  emptyForm,
  fieldsOf,
  formOf,
  isAudience,
  savedCredentials,
  splitProblems,
  toggleClear,
  validate,
  type DatasourceConfig,
  type FormValues,
} from "./draft"
import {
  exploreTargets,
  failureAdvice,
  rowLabel,
  sourceLabel,
  statusExplanation,
  statusOf,
  typeLabel,
  usageLabel,
} from "./format"
import {
  contextProblemText,
  createBody,
  failureText,
  hasReadOnlyToApprove,
  toolMark,
  sourceProblems,
  sourceStatus,
  toolStatus,
  toolSummary,
  updateBody,
  type SourceInput,
} from "./mcp-sources/problems"
import type { MCPSource, MCPTool } from "./mcp-sources/queries"
import { usersSummary } from "./problems"
import type { DatasourceStatus } from "./queries"
import { serviceSearch } from "./services"
import {
  browsableSources,
  carriedRange,
  carriesSearch,
  defaultSource,
  exploreKindOfPath,
  exploreLink,
  isSourcePage,
  languageReference,
  listedSources,
  logsSwitchSearch,
  metricsSwitchSearch,
  orderSources,
  sourceLanguage,
  sourceRows,
  sourcesOf,
  tracesSwitchSearch,
} from "./sources"
import { must } from "@/panels/must"

function status(patch: Partially<DatasourceStatus>): DatasourceStatus {
  return fixture(componentSchemas.DatasourceStatus, {
    source: "file",
    healthy: true,
    health_state: "healthy",
    ...patch,
  })
}

function config(patch: Partially<DatasourceConfig>): DatasourceConfig {
  return fixture(componentSchemas.DatasourceConfig, {
    uid: "es",
    type: "elasticsearch",
    name: "Search",
    audience: "admins",
    address: "https://es:9200",
    secrets_set: [],
    ...patch,
  })
}

describe("credentials never reach the browser", () => {
  it("has no member that could carry a stored secret in a datasource's config or status", () => {
    for (const secret of [
      "password",
      "bearer_token",
      "api_key",
      "secrets",
      "headers",
    ]) {
      expect(() => config({ [secret]: "hunter2" })).toThrow(
        /not in the API document/
      )
      expect(() => status({ [secret]: "hunter2" })).toThrow(
        /not in the API document/
      )
    }
  })

  it("loads a stored datasource into the form with every credential empty", () => {
    const values = formOf(
      config({
        username: "reader",
        secrets_set: ["password", "bearer_token", "api_key", "header:X-Org"],
      })
    )
    expect(values).toMatchObject({
      username: "reader",
      password: "",
      bearerToken: "",
      apiKey: "",
      headers: [],
      clear: [],
    })
    expect(
      savedCredentials(["password", "bearer_token", "api_key", "header:X-Org"])
    ).toEqual({
      password: true,
      bearerToken: true,
      apiKey: true,
      headers: ["X-Org"],
    })
  })

  it("sends no credentials unless one was typed or cleared", () => {
    const values = formOf(config({ secrets_set: ["password"] }))
    const draft = draftOf(values, "edit")
    expect(draft).not.toHaveProperty("secrets")
    expect(draft).not.toHaveProperty("clear_secrets")
    expect(
      draftOf({ ...values, clear: toggleClear([], "password") }, "edit")
        .clear_secrets
    ).toEqual(["password"])
  })
})

describe("form fields by type", () => {
  it.each([
    [
      "prometheus",
      {
        scrapeInterval: true,
        tenantId: false,
        database: false,
        index: false,
        bearerToken: true,
        apiKey: false,
        headers: true,
      },
    ],
    [
      "loki",
      {
        scrapeInterval: false,
        tenantId: true,
        database: false,
        index: false,
        bearerToken: true,
        apiKey: false,
        headers: true,
      },
    ],
    [
      "clickhouse",
      {
        scrapeInterval: false,
        tenantId: false,
        database: true,
        index: false,
        bearerToken: false,
        apiKey: false,
        headers: false,
      },
    ],
    [
      "opensearch",
      {
        scrapeInterval: false,
        tenantId: false,
        database: false,
        index: true,
        bearerToken: true,
        apiKey: true,
        headers: true,
      },
    ],
    [
      "",
      {
        scrapeInterval: false,
        tenantId: false,
        database: false,
        index: false,
        bearerToken: false,
        apiKey: false,
        headers: false,
      },
    ],
  ] as const)("shows the %s fields", (type, fields) => {
    expect(fieldsOf(type)).toEqual(fields)
  })

  it.each([
    ["clickhouse", /clickhouse:9000/],
    ["prometheus", /prometheus\.example\.com/],
    ["loki", /loki/],
    ["tempo", /tempo/],
    ["jaeger", /jaeger/],
    ["elasticsearch", /:9200/],
    ["", "Choose a type first"],
  ] as const)("hints the %s address", (type, hint) => {
    expect(addressHint(type)).toMatch(hint)
  })

  it("accepts only known audiences", () => {
    expect(isAudience("admins")).toBe(true)
    expect(isAudience("users")).toBe(false)
  })
})

describe("formOf", () => {
  it("reads every setting of a search datasource", () => {
    expect(
      formOf(
        config({
          name: "es",
          uid: "es",
          index: "logs-*",
          time_field: "@timestamp",
          query_language: "lucene",
          fields: {
            message: "msg",
            level: "lvl",
            service: "svc",
            trace_id: "tid",
            span_id: "sid",
          },
          limits: {
            timeout: "30s",
            max_series: 0,
            max_points: 100,
            max_rows: 5,
            max_concurrent_queries: 2,
          },
          grafana_uids: ["a", "b"],
        })
      )
    ).toEqual({
      ...emptyForm,
      type: "elasticsearch",
      uid: "es",
      name: "",
      audience: "admins",
      address: "https://es:9200",
      index: "logs-*",
      timeField: "@timestamp",
      queryLanguage: "lucene",
      fieldMessage: "msg",
      fieldLevel: "lvl",
      fieldService: "svc",
      fieldTraceId: "tid",
      fieldSpanId: "sid",
      timeout: "30s",
      maxPoints: "100",
      maxRows: "5",
      maxConcurrent: "2",
      grafanaUids: "a, b",
    })
  })

  it("leaves an unknown type and language empty", () => {
    expect(
      formOf(config({ type: "graphite", query_language: "sql" }))
    ).toMatchObject({ type: "", queryLanguage: "" })
  })
})

describe("validate", () => {
  const form = (patch: Partial<FormValues>): FormValues => ({
    ...emptyForm,
    type: "prometheus",
    uid: "prom",
    address: "https://prom:9090",
    ...patch,
  })

  it("accepts a complete form", () => {
    expect(validate(form({}), "create")).toEqual({})
  })

  it.each<[Partial<FormValues>, string, RegExp]>([
    [{ type: "" }, "type", /Choose a type/],
    [{ uid: " " }, "uid", /Enter an id/],
    [{ uid: "-bad" }, "uid", /up to 40 letters/],
    [{ address: "" }, "address", /Enter the address/],
    [{ type: "clickhouse", address: "https://ch" }, "address", /host:port/],
    [{ address: "prom:9090" }, "address", /./],
    [
      { maxSeries: "ten" },
      "limits.max_series",
      /Max series must be a whole number/,
    ],
    [{ maxConcurrent: "1.5" }, "limits.max_concurrent_queries", /whole number/],
    [
      { headers: [{ name: "", value: "x" }] },
      "headers.0",
      /Enter the header name/,
    ],
    [
      { headers: [{ name: "X-A", value: "" }] },
      "headers.0",
      /Enter the header value/,
    ],
    [
      { headers: [{ name: "x".repeat(257), value: "v" }] },
      "headers.0",
      /too long/,
    ],
    [
      {
        headers: [
          { name: "X-A", value: "1" },
          { name: "x-a", value: "2" },
        ],
      },
      "headers.1",
      /listed twice/,
    ],
  ])("reports %j at %s", (patch, path, problem) => {
    expect(validate(form(patch), "create")[path]).toMatch(problem)
  })

  it("skips id and type when editing, and empty header rows always", () => {
    expect(
      validate(
        form({
          type: "clickhouse",
          uid: "",
          address: "[::1]:9000",
          headers: [{ name: "", value: "" }],
        }),
        "edit"
      )
    ).toEqual({})
  })
})

describe("draftOf", () => {
  it("builds a new ClickHouse datasource without HTTP credentials", () => {
    const draft = draftOf(
      {
        ...emptyForm,
        type: "clickhouse",
        uid: " ch ",
        name: " Clicks ",
        address: " ch:9000 ",
        database: " otel ",
        tls: true,
        password: "pw",
        bearerToken: "ignored",
        headers: [{ name: "X-A", value: "ignored" }],
        maxRows: " 10 ",
        grafanaUids: "a, , b",
      },
      "create"
    )
    expect(draft).toEqual({
      uid: "ch",
      type: "clickhouse",
      name: "Clicks",
      audience: "everyone",
      address: "ch:9000",
      username: "",
      grafana_uids: ["a", "b"],
      limits: {
        timeout: "",
        max_series: 0,
        max_points: 0,
        max_rows: 10,
        max_concurrent_queries: 0,
      },
      database: "otel",
      tls: true,
      secrets: { password: "pw" },
    })
  })

  it("builds a search datasource with its field roles and every typed credential", () => {
    const draft = draftOf(
      {
        ...emptyForm,
        type: "opensearch",
        address: "https://os",
        index: "logs-*",
        queryLanguage: "kql",
        fieldService: " svc ",
        bearerToken: "tok",
        apiKey: "key",
        headers: [
          { name: " X-A ", value: "1" },
          { name: "", value: "" },
        ],
      },
      "edit"
    )
    expect(draft).not.toHaveProperty("uid")
    expect(draft).toMatchObject({
      index: "logs-*",
      time_field: "",
      query_language: "kql",
      fields: {
        message: "",
        level: "",
        service: "svc",
        trace_id: "",
        span_id: "",
      },
      secrets: { bearer_token: "tok", api_key: "key", headers: { "X-A": "1" } },
    })
  })

  it("adds the tenant for Loki and the scrape interval for Prometheus", () => {
    expect(
      draftOf({ ...emptyForm, type: "loki", tenantId: " t1 " }, "edit")
        .tenant_id
    ).toBe("t1")
    expect(
      draftOf(
        { ...emptyForm, type: "prometheus", scrapeInterval: "15s" },
        "edit"
      ).scrape_interval
    ).toBe("15s")
  })

  it("toggles a credential in and out of the clear list", () => {
    expect(toggleClear(["password"], "api_key")).toEqual([
      "password",
      "api_key",
    ])
    expect(toggleClear(["password", "api_key"], "password")).toEqual([
      "api_key",
    ])
  })
})

describe("splitProblems", () => {
  it("puts problems of shown fields inline, once, and lists the rest", () => {
    expect(
      splitProblems(
        [
          { field: "address", message: "bad address" },
          { field: "address", message: "second" },
          { field: "secrets.headers[0]", message: "bad header" },
          { field: "index", message: "not shown for Prometheus" },
          { field: "uid", message: "taken" },
        ],
        "prometheus",
        "edit"
      )
    ).toEqual({
      inline: { address: "bad address", "secrets.headers": "bad header" },
      general: ["index: not shown for Prometheus", "uid: taken"],
    })
    expect(
      splitProblems(
        [{ field: "fields.level", message: "x" }],
        "opensearch",
        "create"
      ).inline
    ).toEqual({ "fields.level": "x" })
    expect(
      splitProblems(
        [{ field: "database", message: "x" }],
        "clickhouse",
        "create"
      ).inline
    ).toEqual({ database: "x" })
    expect(
      splitProblems(
        [
          { field: "tenant_id", message: "x" },
          { field: "scrape_interval", message: "y" },
        ],
        "loki",
        "create"
      )
    ).toEqual({
      inline: { tenant_id: "x" },
      general: ["scrape_interval: y"],
    })
  })
})

describe("format", () => {
  it.each([
    ["prometheus", "Prometheus", ["metrics"]],
    ["clickhouse", "ClickHouse, read only", ["logs", "traces"]],
    ["loki", "Loki", ["logs"]],
    ["tempo", "Tempo", ["traces"]],
    ["jaeger", "Jaeger", ["traces"]],
    ["elasticsearch", "Elasticsearch", ["logs"]],
    ["opensearch", "OpenSearch", ["logs"]],
    ["graphite", "graphite", []],
  ])("labels %s and its explore pages", (type, label, targets) => {
    expect(typeLabel(type)).toBe(label)
    expect(exploreTargets(type)).toEqual(targets)
  })

  it("names where a datasource comes from and how many dashboards use it", () => {
    expect([
      sourceLabel("file"),
      sourceLabel("app"),
      sourceLabel("builtin"),
    ]).toEqual(["From file", "Added in the app", "Built in"])
    expect([usageLabel(0), usageLabel(1), usageLabel(7)]).toEqual([
      "No dashboards",
      "1 dashboard",
      "7 dashboards",
    ])
  })

  it("adds the id only to names that repeat", () => {
    const all = [
      { uid: "a", name: "Prod" },
      { uid: "b", name: "Prod" },
      { uid: "c", name: "Dev" },
    ]
    expect(rowLabel(must(all[0]), all)).toBe("Prod (a)")
    expect(rowLabel(must(all[2]), all)).toBe("Dev")
  })

  it.each([
    ["transient", /temporary/],
    ["credentials", /username, password or token/],
    ["configuration", /setting needs to change/],
    ["unsupported", /version/],
    ["unknown", /could not tell/],
  ] as const)("advises on a %s failure", (kind, advice) => {
    expect(failureAdvice(kind)).toMatch(advice)
  })

  it("sends an unreachable address to its settings, and a timeout to wait", () => {
    expect(failureAdvice("transient", "The datasource is not answering")).toBe(
      "Check the address and that the Observebase server can reach it."
    )
    expect(
      failureAdvice("transient", "Timed out waiting for the datasource")
    ).toMatch(/temporary/)
  })

  it("describes health", () => {
    expect(statusOf(status({ healthy: true }))).toEqual({
      tone: "ok",
      text: "Healthy",
    })
    expect(
      statusOf(
        status({
          healthy: false,
          message: "refused",
          failure_kind: "credentials",
        })
      )
    ).toEqual({
      tone: "critical",
      text: "Unavailable: refused",
      advice: "Check the username, password or token.",
    })
    expect(statusOf(status({ healthy: false }))).toEqual({
      tone: "critical",
      text: "Unavailable",
      advice: undefined,
    })
  })
})

describe("usersSummary", () => {
  it("links dashboards and counts what the reader cannot see", () => {
    expect(
      usersSummary(
        [
          { kind: "dashboard", id: "d1", title: "API" },
          { kind: "saved_search", id: "s1", title: "Errors" },
        ],
        1
      )
    ).toEqual([
      {
        key: "d1",
        text: "Dashboard: API",
        dashboard: { id: "d1", title: "API" },
      },
      { key: "s1", text: "Saved search: Errors" },
      { key: "hidden", text: "1 more in a folder you cannot see" },
    ])
    expect(usersSummary([], 3)).toEqual([
      { key: "hidden", text: "3 more in folders you cannot see" },
    ])
  })
})

describe("explore sources", () => {
  const loki = status({ uid: "loki", type: "loki", name: "Loki" })
  const es = status({ uid: "es", type: "elasticsearch", name: "es" })
  const audit = status({
    uid: "observebase-audit",
    type: "opensearch",
    name: "Audit",
    source: "builtin",
  })
  const tempo = status({ uid: "tempo", type: "tempo", name: "Tempo" })
  const jaeger = status({ uid: "jaeger", type: "jaeger", name: "A Jaeger" })
  const prom = status({ uid: "prom", type: "prometheus", name: "Prom" })
  const all = [loki, es, audit, tempo, jaeger, prom]

  it("lists the sources of each kind, hiding the audit trail from browsing logs", () => {
    expect(sourcesOf("logs", all).map((source) => source.uid)).toEqual([
      "loki",
      "es",
      "observebase-audit",
    ])
    expect(
      browsableSources("logs", sourcesOf("logs", all)).map(
        (source) => source.uid
      )
    ).toEqual(["loki", "es"])
    expect(sourcesOf("metrics", all)).toEqual([prom])
    expect(browsableSources("metrics", [prom])).toEqual([prom])
    expect(sourcesOf("traces", undefined)).toEqual([])
  })

  it.each([
    ["metrics", "prometheus", "PromQL", "PromQL reference"],
    ["logs", "loki", "LogQL", "LogQL reference"],
    ["traces", "tempo", "TraceQL", "TraceQL reference"],
    ["traces", "clickhouse", "Search", null],
    ["traces", "jaeger", "Search", null],
    ["traces", "elasticsearch", "Query", null],
  ] as const)(
    "names the %s language of %s",
    (kind, type, language, reference) => {
      expect(sourceLanguage(kind, { type })).toBe(language)
      expect(languageReference(kind, { type })?.label ?? null).toBe(reference)
    }
  )

  it("names the language an index reads by default", () => {
    const source = { type: "opensearch", query_language: "lucene" } as const
    expect(sourceLanguage("logs", { type: "opensearch" })).toBe("KQL")
    expect(sourceLanguage("logs", source)).toBe("Lucene")
    expect(languageReference("logs", source)?.label).toBe("Lucene reference")
  })

  it("orders recent sources first, then by name", () => {
    expect(
      orderSources([prom, jaeger, tempo], ["tempo", "gone"]).map(
        (source) => source.uid
      )
    ).toEqual(["tempo", "jaeger", "prom"])
  })

  it("defaults to the recent source, or Tempo for traces", () => {
    expect(defaultSource("traces", [jaeger, tempo], [])?.uid).toBe("tempo")
    expect(defaultSource("traces", [jaeger], [])?.uid).toBe("jaeger")
    expect(defaultSource("traces", [jaeger, tempo], ["jaeger"])?.uid).toBe(
      "jaeger"
    )
    expect(defaultSource("logs", [loki, es], [])?.uid).toBe("es")
    expect(defaultSource("logs", [], [])).toBeUndefined()
  })

  it("lists up to five sources when there is a choice", () => {
    expect(listedSources([loki])).toEqual({ shown: [], more: false })
    const six = Array.from({ length: 6 }, (_, index) =>
      status({ uid: `s${index}` })
    )
    expect(listedSources(six)).toMatchObject({ more: true })
    expect(listedSources(six).shown).toHaveLength(5)
  })

  it("builds navigation rows and links for each kind", () => {
    expect(sourceRows("logs", [loki])).toEqual([
      { id: "loki", paths: ["/logs/loki"] },
    ])
    expect(sourceRows("traces", [tempo])[0]?.paths).toEqual(["/traces/tempo"])
    expect(sourceRows("metrics", [prom])[0]?.paths).toEqual([
      "/explore/metrics/prom",
    ])
    expect(exploreLink("logs", "loki", {}).to).toBe("/logs/$datasourceUid")
    expect(exploreLink("traces", "tempo", {}).to).toBe("/traces/$datasourceUid")
    expect(exploreLink("metrics", "prom", {}).to).toBe(
      "/explore/metrics/$datasourceUid"
    )
  })

  it("knows which explore page an address is on", () => {
    expect(isSourcePage("logs", "/logs/loki")).toBe(true)
    expect(isSourcePage("logs", "/logs")).toBe(false)
    expect(exploreKindOfPath("/explore/metrics/prom")).toBe("metrics")
    expect(exploreKindOfPath("/dashboards")).toBeUndefined()
  })

  it("carries only what still applies when switching sources", () => {
    const search = {
      q: "x",
      ask: "a",
      line: "1:a",
      cols: "c",
      saved: "s",
      page: 2,
      from: "now-1h",
      to: "now",
    }
    expect(
      logsSwitchSearch(
        search,
        { type: "elasticsearch" },
        { type: "opensearch" }
      )
    ).toEqual({
      q: "x",
      from: "now-1h",
      to: "now",
    })
    expect(
      logsSwitchSearch(search, { type: "loki" }, { type: "opensearch" })
    ).toEqual({
      from: "now-1h",
      to: "now",
    })
    expect(
      logsSwitchSearch(
        { q: "a:1 or b:2" },
        { type: "elasticsearch", query_language: "kql" },
        { type: "opensearch", query_language: "lucene" }
      )
    ).toEqual({ q: "kql: a:1 or b:2" })
    expect(logsSwitchSearch(search, undefined, { type: "loki" }).q).toBe(
      undefined
    )
    expect(
      tracesSwitchSearch({ q: "x", ask: "a", page: 2 }, "tempo", "tempo")
    ).toEqual({ q: "x" })
    expect(metricsSwitchSearch({ q: "x", ask: "a" })).toEqual({ q: "x" })
    expect(carriedRange({ from: "now-1h", to: "now" })).toEqual({
      from: "now-1h",
      to: "now",
    })
    expect(carriedRange({ from: "now-1h" })).toEqual({})
  })

  it("knows whether an entry address carries a search", () => {
    expect(carriesSearch({ q: undefined })).toBe(false)
    expect(carriesSearch({ q: "x" })).toBe(true)
  })
})

describe("source memory", () => {
  it("reads stored sources and drops what is not a list of them", () => {
    expect(parseMemory(null)).toEqual({ logs: [], traces: [], metrics: [] })
    expect(parseMemory("{")).toEqual({ logs: [], traces: [], metrics: [] })
    expect(
      parseMemory(
        JSON.stringify({ logs: ["loki"], traces: ["t", 3], metrics: 5 })
      )
    ).toEqual({
      logs: ["loki"],
      traces: ["t"],
      metrics: [],
    })
  })

  it("remembers the latest source first, without repeats, up to twenty", () => {
    expect(rememberIn(["a", "b", "c"], "b")).toEqual(["b", "a", "c"])
    expect(
      rememberIn(
        Array.from({ length: 20 }, (_, index) => `s${index}`),
        "new"
      )
    ).toHaveLength(20)
  })

  it("stores what it remembers", () => {
    useSourceMemory.getState().remember("traces", "tempo")
    expect(recentSources("traces")[0]).toBe("tempo")
    expect(
      parseMemory(localStorage.getItem("observebase-explore-datasource"))
        .traces[0]
    ).toBe("tempo")
  })
})

describe("services", () => {
  it("opens a service as a logs filter or a traces search", () => {
    expect(serviceSearch("traces", "service.name", "cart")).toEqual({
      service: "cart",
    })
    expect(serviceSearch("logs", "service.name", "cart")).toHaveProperty(
      "f",
      expect.any(String)
    )
  })
})

describe("decidable", () => {
  it("decides access only for app datasources set to Admins only", () => {
    const sources = [
      status({ uid: "a", source: "app", audience: "admins" }),
      status({ uid: "b", source: "file", audience: "admins" }),
      status({ uid: "c", source: "app", audience: "everyone" }),
    ]
    expect(decidable(sources).map((source) => source.uid)).toEqual(["a"])
  })
})

describe("MCP sources", () => {
  const input = (patch: Partial<SourceInput> = {}): SourceInput => ({
    uid: "docs",
    name: "Docs",
    description: "",
    url: "https://mcp.example.com/mcp",
    audience: "everyone",
    secretHeader: "",
    secret: "",
    clearSecret: false,
    ...patch,
  })

  function source(patch: Partially<MCPSource> = {}): MCPSource {
    return fixture(componentSchemas.MCPSource, {
      uid: "docs",
      name: "Docs",
      description: null,
      url: "https://mcp.example.com/mcp",
      audience: "everyone",
      secret_header: null,
      state: "ready",
      failure: null,
      ...patch,
    })
  }

  function tool(patch: Partially<MCPTool> = {}): MCPTool {
    return fixture(componentSchemas.MCPSourceTool, {
      name: "search",
      state: "offered",
      refusal: null,
      seen: null,
      read_only: true,
      ...patch,
    })
  }

  it("accepts a valid source", () => {
    expect(sourceProblems(input(), "add", false)).toEqual({})
  })

  it.each<[Partial<SourceInput>, keyof SourceInput, RegExp]>([
    [{ uid: "-x" }, "uid", /up to 40 letters/],
    [{ name: "n".repeat(101) }, "name", /at most 100/],
    [{ name: "a​b" }, "name", /invisible/],
    [{ description: "d".repeat(301) }, "description", /at most 300/],
    [{ description: "line\nbreak" }, "description", /one line/],
    [{ url: "" }, "url", /Enter the address/],
    [{ url: "http://mcp.example.com/mcp" }, "url", /./],
    [
      { url: "https://user:pw@mcp.example.com/mcp" },
      "url",
      /user name or password/,
    ],
    [
      { url: "https://mcp.example.com/mcp?key=1" },
      "url",
      /query or a # fragment/,
    ],
    [{ url: "https://mcp.example.com/mcp?" }, "url", /query or a # fragment/],
    [
      { secret: "s".repeat(4097), secretHeader: "X-Key" },
      "secret",
      /at most 4096/,
    ],
    [{ secret: "a\nb", secretHeader: "X-Key" }, "secret", /line breaks/],
    [{ secret: "s3cret" }, "secretHeader", /Enter the header/],
  ])("reports %j at %s", (patch, field, problem) => {
    expect(sourceProblems(input(patch), "add", false)[field]).toMatch(problem)
  })

  it("needs the header while a stored secret is kept, and not once it is cleared", () => {
    expect(
      sourceProblems(input({ uid: "" }), "edit", true).secretHeader
    ).toBeDefined()
    expect(
      sourceProblems(input({ uid: "", clearSecret: true }), "edit", true)
    ).toEqual({})
  })

  it("sends a new source with only the filled fields", () => {
    expect(createBody(input({ name: " ", secret: "" }))).toEqual({
      uid: "docs",
      url: "https://mcp.example.com/mcp",
      audience: "everyone",
    })
    expect(
      createBody(
        input({
          description: " Runbooks ",
          secret: "s",
          secretHeader: " X-Key ",
        })
      )
    ).toEqual({
      uid: "docs",
      name: "Docs",
      description: "Runbooks",
      url: "https://mcp.example.com/mcp",
      audience: "everyone",
      secret: "s",
      secret_header: "X-Key",
    })
  })

  it("sends only what changed on an edit, and a clear on its own", () => {
    const stored = source({ secret_header: "X-Key", description: "old" })
    expect(
      updateBody(stored, input({ description: "old", secretHeader: "X-Key" }))
    ).toEqual({})
    expect(
      updateBody(
        stored,
        input({
          name: "Wiki",
          description: "",
          url: "https://other.example.com/mcp",
          audience: "admins",
          secret: "new",
          secretHeader: "Authorization",
        })
      )
    ).toEqual({
      name: "Wiki",
      description: "",
      url: "https://other.example.com/mcp",
      audience: "admins",
      secret: "new",
      secret_header: "Authorization",
    })
    expect(
      updateBody(
        stored,
        input({ description: "old", clearSecret: true, secret: "ignored" })
      )
    ).toEqual({ clear_secret: true })
  })

  it.each([
    ["secret_key_missing", /OBSERVEBASE_SECRET_KEY/],
    ["too_many_mcp_sources", /At most 50/],
    ["too_many_domains", /allowlist is full/],
    ["uid_taken", /already exists/],
    ["provisioned", /MCP sources file/],
    ["source_changed", /Run discovery again/],
    ["tool_changed", /Review it again/],
    ["tool_refused", /cannot be approved/],
    ["outbound_domain_not_allowed", /set by configuration/],
  ])("explains %s", (code, text) => {
    expect(contextProblemText(new ApiError(409, code, "x"))).toMatch(text)
  })

  it("explains a missing source, any other refusal and a network failure", () => {
    expect(contextProblemText(new ApiError(404, "not_found", "x"))).toBe(
      "That MCP source no longer exists."
    )
    expect(contextProblemText(new ApiError(500, "internal", "Boom"))).toBe(
      "Boom"
    )
    expect(contextProblemText(new NetworkError("down"))).toMatch(
      /Could not reach the server/
    )
  })

  it("names why a check failed", () => {
    expect(failureText(null)).toBe("The last check failed")
    expect(failureText("timeout")).toBe("The server did not answer in time")
    expect(failureText("weird")).toBe("weird")
  })

  it("summarises a source's state and tools", () => {
    expect(sourceStatus(source({ state: "unchecked" })).label).toBe("Unchecked")
    expect(
      sourceStatus(
        source({
          state: "unchecked",
          tools: { approved: 0, offered: 0, changed: 0, gone: 0, refused: 0 },
        })
      ).detail
    ).toBe("0 approved")
    expect(
      sourceStatus(source({ state: "unreachable", failure: "unauthorized" }))
    ).toEqual({
      tone: "critical",
      label: "Unreachable",
      detail: "The server refused the secret",
    })
    expect(
      sourceStatus(
        source({
          tools: { approved: 2, offered: 1, changed: 1, gone: 1, refused: 1 },
        })
      ).detail
    ).toBe("2 approved, 1 to review, 1 changed, 1 gone, 1 refused")
    expect(
      toolSummary({ approved: 0, offered: 0, changed: 0, gone: 0, refused: 0 })
    ).toBe("0 approved")
  })

  it.each([
    ["approved", "Approved", "ok"],
    ["offered", "Offered", "none"],
    ["changed", "Changed", "warning"],
    ["gone", "Gone", "warning"],
    ["refused", "Refused", "critical"],
  ] as const)("labels a %s tool", (state, label, tone) => {
    expect(toolStatus(tool({ state }))).toMatchObject({ label, tone })
  })

  it("gives a detail only to a refused tool", () => {
    expect(toolStatus(tool({ state: "approved" })).detail).toBeNull()
    expect(toolStatus(tool({ state: "offered" })).detail).toBeNull()
    expect(toolStatus(tool({ state: "changed" })).detail).toBeNull()
    expect(toolStatus(tool({ state: "gone" })).detail).toBeNull()
    expect(
      toolStatus(tool({ state: "refused", refusal: null })).detail
    ).toBeNull()
  })

  it("reads the marks from the latest definition", () => {
    expect(
      toolStatus(tool({ state: "refused", refusal: "too long" })).detail
    ).toBe("too long")
    expect(
      toolMark(
        tool({
          read_only: true,
          seen: {
            read_only: false,
            destructive: false,
            description: "",
            hash: "h",
            input_schema: {},
          },
        })
      )
    ).toBe("Not marked read-only, each call waits for approval")
    expect(toolMark(tool({ read_only: false, destructive: true }))).toBe(
      "Destructive, each call waits for approval"
    )
    expect(toolMark(tool({ read_only: true }))).toBeNull()
    expect(toolMark(tool({ state: "refused", read_only: false }))).toBeNull()
    expect(
      hasReadOnlyToApprove([
        tool({ state: "approved" }),
        tool({ read_only: false }),
      ])
    ).toBe(false)
    expect(hasReadOnlyToApprove([tool()])).toBe(true)
  })
})

describe("statusExplanation", () => {
  it("closes a detail that has no punctuation before the advice", () => {
    expect(
      statusExplanation("The server refused the secret", "Check the token.")
    ).toBe("The server refused the secret. Check the token.")
  })

  it("keeps a detail that already ends a sentence", () => {
    expect(statusExplanation("The server is down.", "Try later.")).toBe(
      "The server is down. Try later."
    )
  })

  it("is empty when there is neither", () => {
    expect(statusExplanation(undefined, undefined)).toBe("")
    expect(statusExplanation("", undefined)).toBe("")
  })
})

describe("datasourceNameOf", () => {
  const list = [
    { uid: "ch", name: "ClickHouse" },
    { uid: "prom", name: "Prometheus" },
  ]

  it("names a datasource by its name, not its uid", () => {
    expect(datasourceNameOf(list, "prom")).toBe("Prometheus")
  })

  it("falls back to the uid for one it does not know", () => {
    expect(datasourceNameOf(list, "gone")).toBe("gone")
    expect(datasourceNameOf(undefined, "ch")).toBe("ch")
  })
})
