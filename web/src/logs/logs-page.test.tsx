import { act, screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { WireFrame } from "@/dashboards/queries"
import type { DatasourceStatus } from "@/datasources/queries"
import { isRecord } from "@/lib/parse"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  appAdmin,
  appEditor,
  appProblem,
  renderApp,
  type AppRoutes,
} from "@/test/app-router"
import { FakeEventSource } from "@/test/fake-event-source"
import { frame, num, str, t0 } from "@/test/panel-frames"
import { panelData, stubLayout } from "@/test/panel-render"
import { must } from "@/panels/must"
import { useShortcutsStore } from "@/shortcuts/shortcuts-store"
import { pageOf } from "@/test/paged"

function status(patch: Partially<DatasourceStatus>): DatasourceStatus {
  return fixture(componentSchemas.DatasourceStatus, {
    source: "file",
    healthy: true,
    health_state: "healthy",
    audience: "everyone",
    ...patch,
  })
}

const loki = status({ uid: "loki", type: "loki", name: "Loki" })
const search = status({
  uid: "es",
  type: "elasticsearch",
  name: "Search",
  index: "logs-*",
})
const ch = status({ uid: "ch", type: "clickhouse", name: "House" })
const tempo = status({ uid: "tempo", type: "tempo", name: "Tempo" })

const traceId = "0af7651916cd43dd8448eb211c80319c"

function stream(
  labels: Record<string, string>,
  time: number,
  line: string
): WireFrame {
  return frame(
    [{ name: "Time", type: "time", values: [time] }, str("Line", [line])],
    { labels }
  )
}

function lokiLines(): WireFrame[] {
  return [
    stream(
      { app: "api", level: "error", trace_id: traceId },
      t0 + 2000,
      "token refused"
    ),
    stream({ app: "api", level: "info" }, t0 + 1000, "checking token"),
  ]
}

const volume = fixture(componentSchemas.LogVolume, {
  step_ms: 60_000,
  total: 7,
  partial: false,
  buckets: [
    {
      start: new Date(t0).toISOString(),
      error: 1,
      warning: 0,
      info: 2,
      other: 0,
    },
    {
      start: new Date(t0 + 60_000).toISOString(),
      error: 0,
      warning: 1,
      info: 3,
      other: 0,
    },
  ],
})

const facets = fixture(componentSchemas.LogFacets, {
  sampled: false,
  lines_sampled: 0,
  truncated: false,
  fields: [
    {
      name: "level",
      kind: "label",
      exact: true,
      truncated: false,
      values: [
        { value: "error", count: 3 },
        { value: "info", count: 4 },
      ],
    },
  ],
})

const patterns = fixture(componentSchemas.LogPatterns, {
  source: "loki",
  lines_sampled: 0,
  lines_matched: 10,
  truncated: false,
  patterns: [
    {
      pattern: "token <*>",
      count: 8,
      sample: "token refused",
      first: new Date(t0).toISOString(),
      last: new Date(t0 + 60_000).toISOString(),
      trend: [
        { start: "a", count: 2 },
        { start: "b", count: 6 },
      ],
      level: "error",
    },
  ],
})

function open(url: string, routes: AppRoutes = {}, principal = appEditor) {
  return renderApp(url, {
    principal,
    routes: {
      "GET /datasources": pageOf("datasources", [loki, search, ch, tempo]),
      "POST /datasources/loki/query": panelData(lokiLines()),
      "POST /datasources/loki/log-volume": volume,
      "POST /datasources/loki/log-facets": facets,
      "POST /datasources/loki/log-patterns": patterns,
      "GET /datasources/loki/labels": { labels: ["app", "level"] },
      ...routes,
    },
  })
}

const query = '{app="api"}'
const lokiUrl = `/logs/loki?q=${encodeURIComponent(query)}`

function q(router: ReturnType<typeof open>["router"]): unknown {
  return (router.state.location.search as Record<string, unknown>).q
}

beforeEach(() => stubLayout(1200, 800))
afterEach(() => {
  useShortcutsStore.setState({ open: false })
  toast.dismiss()
  localStorage.clear()
  vi.restoreAllMocks()
})

describe("logs page", () => {
  it("answers j, Enter and ? from the page", async () => {
    const { user } = open(lokiUrl)
    const lines = await screen.findByRole("list", { name: /log lines/i })
    await waitFor(() =>
      expect(lines.querySelector("li > button")).not.toBeNull()
    )
    await user.keyboard("j")
    const first = must(lines.querySelector<HTMLElement>("li > button"))
    expect(first).toHaveFocus()
    await user.keyboard("{Enter}")
    expect(first).toHaveAttribute("aria-expanded", "true")
    await user.keyboard("?")
    const dialog = await screen.findByRole("dialog", {
      name: "Keyboard shortcuts",
    })
    expect(
      within(dialog).getByRole("region", { name: "On the logs page" })
    ).toHaveTextContent("Move to the next or previous line")
  })

  it("says when the chosen levels leave the page empty and shows every level again", async () => {
    const app = open(`${lokiUrl}&levels=warning`)
    expect(
      await screen.findByText("No Warning lines on this page")
    ).toBeInTheDocument()
    expect(
      await screen.findByText(/^2 lines.*, counting every level$/)
    ).toBeInTheDocument()
    await app.user.click(
      await screen.findByRole("button", {
        name: "Show the newest Warning lines",
      })
    )
    await waitFor(() =>
      expect(app.router.state.location.search).toMatchObject({
        from: new Date(t0 + 60_000).toISOString(),
        to: new Date(t0 + 120_000).toISOString(),
        levels: "warning",
      })
    )
    await app.user.click(
      await screen.findByRole("button", { name: "Show every level" })
    )
    await waitFor(() =>
      expect(
        screen.queryByText("No Warning lines on this page")
      ).not.toBeInTheDocument()
    )
    expect(
      (app.router.state.location.search as Record<string, unknown>).levels
    ).toBeUndefined()
  })

  it("pages on to the level lines once the range is down to their bucket", async () => {
    const from = new Date(t0 + 60_000).toISOString()
    const to = new Date(t0 + 120_000).toISOString()
    const app = open(`${lokiUrl}&from=${from}&to=${to}&levels=warning`, {
      "POST /datasources/loki/query": panelData(lokiLines(), {
        page: {
          page: 1,
          page_size: 50,
          total: 50,
          total_relation: "gte",
          has_next: true,
          has_prev: false,
          next: "c2",
        },
      }),
    })
    await app.user.click(
      await screen.findByRole("button", {
        name: "Show the newest Warning lines",
      })
    )
    await waitFor(() =>
      expect(
        app.sent("POST", "/datasources/loki/query").at(-1)?.body
      ).toMatchObject({ from, to, page: 2, cursor: "c2" })
    )
  })

  it("runs the query with its volume and field counts over the same range", async () => {
    const app = open(lokiUrl)
    const lines = await screen.findByRole("list", {
      name: "Query results log lines",
    })
    expect(
      within(lines)
        .getAllByRole("listitem")
        .map((item) => item.textContent)
    ).toEqual([
      expect.stringContaining("token refused"),
      expect.stringContaining("checking token"),
    ])
    const sent = app.sent("POST", "/datasources/loki/query")[0]?.body
    const bounds = isRecord(sent) ? sent : {}
    expect(sent).toEqual({
      query,
      kind: "instant",
      from: bounds.from,
      to: bounds.to,
      timezone: "UTC",
      page_size: 50,
      page: 1,
    })
    expect(String(bounds.to)).toMatch(/^\d+$/)
    expect(Number(bounds.to) - Number(bounds.from)).toBe(3_600_000)
    expect(
      app.sent("POST", "/datasources/loki/log-volume")[0]?.body
    ).toMatchObject({ query, from: "now-1h", to: "now" })
    await screen.findByRole("img", {
      name: /^7 lines: 1 error, 1 warning, 5 info/,
    })
    expect(
      screen.getByRole("heading", { name: "Logs in Loki" })
    ).toBeInTheDocument()
    const fields = screen.getByRole("complementary", { name: "Fields" })
    await app.user.click(
      await within(fields).findByRole("button", { name: /level/ })
    )
    expect(
      within(fields).getByRole("group", { name: "Top values of level" })
    ).toHaveTextContent("Top 2 values")
  })

  it("opens a source with no query on every stream", async () => {
    const app = open("/logs/loki")
    await waitFor(() => expect(q(app.router)).toBe('{service_name=~".+"}'))
  })

  it("narrows the query from a field value and a level", async () => {
    const app = open(lokiUrl)
    const fields = await screen.findByRole("complementary", { name: "Fields" })
    await app.user.click(
      await within(fields).findByRole("button", { name: /level/ })
    )
    await app.user.click(
      await within(fields).findByRole("button", { name: "Include level error" })
    )
    await waitFor(() =>
      expect(q(app.router)).toBe('{app="api"} | level="error"')
    )
    await app.user.click(await screen.findByRole("button", { name: /^Error/ }))
    await waitFor(() =>
      expect(
        (app.router.state.location.search as Record<string, unknown>).levels
      ).toBe("error")
    )
  })

  it("shows a line's labels and trace and filters the query from them", async () => {
    const app = open(lokiUrl)
    const lines = await screen.findByRole("list", {
      name: "Query results log lines",
    })
    await app.user.click(
      within(lines).getByRole("button", { name: /token refused/ })
    )
    const panel = await screen.findByRole("complementary", { name: "Line" })
    expect(
      within(panel).getByRole("link", { name: `Open trace ${traceId}` })
    ).toHaveAttribute(
      "href",
      `/t/${traceId}?ds=tempo&from=${t0 + 2000 - 3_600_000}&to=${t0 + 2000 + 3_600_000}`
    )
    expect(
      within(panel).getByRole("region", { name: "Labels" })
    ).toHaveTextContent("Labels2Indexed by Loki")
    expect(
      within(panel).getByRole("region", { name: "Structured metadata" })
    ).toHaveTextContent(traceId)
    await app.user.click(
      within(panel).getByRole("button", { name: "Exclude level error" })
    )
    await waitFor(() =>
      expect(
        app.sent("POST", "/datasources/loki/query").at(-1)?.body
      ).toMatchObject({ query: '{app="api", level!="error"}' })
    )
    expect(q(app.router)).toBe(query)
    expect(
      within(screen.getByRole("list", { name: "Filters" })).getAllByRole(
        "listitem"
      )
    ).toHaveLength(1)
  })
})

describe("logs page JSON lines", () => {
  it("offers to format JSON when a line is JSON, and formats it", async () => {
    const { user } = open(`/logs/loki?q=${encodeURIComponent(query)}`, {
      "POST /datasources/loki/query": panelData([
        stream({ app: "api" }, t0, '{"order":42}'),
      ]),
    })
    const button = await screen.findByRole("button", { name: "Format JSON" })
    await user.click(button)
    expect(button).toHaveAttribute("aria-pressed", "true")
    await waitFor(() =>
      expect(document.body.textContent).toContain('{\n  "order": 42\n}')
    )
  })

  it("leaves the button out when no line is JSON", async () => {
    open(`/logs/loki?q=${encodeURIComponent(query)}`)
    expect(await screen.findByText("token refused")).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Format JSON" })
    ).not.toBeInTheDocument()
  })
})

describe("logs page context", () => {
  it("loads the lines around the selected one", async () => {
    const app = open(lokiUrl, {
      "POST /datasources/loki/log-context": fixture(
        componentSchemas.LogContext,
        {
          anchor: "x",
          before: {
            frames: [
              frame([
                { name: "Time", type: "time", values: [t0 + 500] },
                str("Line", ["before the line"]),
              ]),
            ],
            truncated: false,
          },
          after: {
            frames: [
              frame([
                { name: "Time", type: "time", values: [t0 + 3000] },
                str("Line", ["after the line"]),
              ]),
            ],
            truncated: true,
          },
        }
      ),
    })
    const lines = await screen.findByRole("list", {
      name: "Query results log lines",
    })
    await app.user.click(
      within(lines).getByRole("button", { name: /token refused/ })
    )
    const panel = await screen.findByRole("complementary", { name: "Line" })
    await app.user.click(within(panel).getByRole("tab", { name: "Context" }))
    expect(
      await within(panel).findByText("before the line")
    ).toBeInTheDocument()
    expect(within(panel).getByText("after the line")).toBeInTheDocument()
    expect(
      app.sent("POST", "/datasources/loki/log-context")[0]?.body
    ).toMatchObject({ query: '{app="api", level="error"}' })
    await app.user.click(within(panel).getByRole("tab", { name: "JSON" }))
    expect(
      within(panel).getByText(/"message": "token refused"/)
    ).toBeInTheDocument()
  })
})

describe("logs page patterns", () => {
  it("groups lines into patterns and filters the query to one", async () => {
    const app = open(`${lokiUrl}&view=patterns`)
    const grid = await screen.findByRole("grid", { name: "Patterns" })
    expect(within(grid).getByText("token")).toBeInTheDocument()
    await app.user.click(
      within(grid).getByRole("button", { name: "Filter out this pattern" })
    )
    await waitFor(() =>
      expect(q(app.router)).toBe('{app="api"} !~ "token .*?"')
    )
  })
})

describe("logs page live tail", () => {
  it("streams new lines and stops", async () => {
    const app = open(lokiUrl)
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(screen.getByRole("button", { name: "Live tail" }))
    const tail = must(
      FakeEventSource.open().find((source) => source.url.includes("/tail?"))
    )
    expect(tail.url).toContain(
      "/api/v1/datasources/loki/tail?query=%7Bapp%3D%22api%22%7D"
    )
    const now = Date.now()
    act(() => {
      tail.emit("ready", { from: new Date(now - 1000).toISOString() })
      tail.emit("lines", {
        frames: [
          frame([
            { name: "Time", type: "time", values: [now] },
            str("Line", ["fresh line"]),
          ]),
        ],
        newest: new Date(now).toISOString(),
      })
    })
    expect(await screen.findByText("fresh line")).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Stop live tail" }))
    await waitFor(() => expect(tail.closed).toBe(true))
    await app.user.click(
      screen.getByRole("button", { name: "Clear the lines shown" })
    )
    expect(await screen.findByText("Live tail stopped")).toBeInTheDocument()
    expect(screen.queryByText(/^Newest 0 lines/)).not.toBeInTheDocument()
    await app.user.click(
      screen.getByRole("button", { name: "Back to results" })
    )
    expect(
      await screen.findByRole("list", { name: "Query results log lines" })
    ).toBeInTheDocument()
  })

  it("keeps the focus on Format JSON as new lines arrive", async () => {
    const app = open(lokiUrl)
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(screen.getByRole("button", { name: "Live tail" }))
    const tail = must(
      FakeEventSource.open().find((source) => source.url.includes("/tail?"))
    )
    const now = Date.now()
    const emitLine = (order: number) =>
      act(() =>
        tail.emit("lines", {
          frames: [
            frame([
              { name: "Time", type: "time", values: [now + order] },
              str("Line", [`{"order":${order}}`]),
            ]),
          ],
          newest: new Date(now + order).toISOString(),
        })
      )
    act(() => tail.emit("ready", { from: new Date(now - 1000).toISOString() }))
    emitLine(1)
    const button = await screen.findByRole("button", { name: "Format JSON" })
    button.focus()
    emitLine(2)
    expect(await screen.findByText(/"order":2/)).toBeInTheDocument()
    expect(button).toHaveFocus()
  })
})

describe("logs page problems", () => {
  it("explains a failed query", async () => {
    open(lokiUrl, {
      "POST /datasources/loki/query": appProblem(
        400,
        "query_invalid",
        "parse error at line 1"
      ),
    })
    expect(
      (await screen.findAllByText(/parse error at line 1/)).length
    ).toBeGreaterThan(0)
  })

  it("says when the range has no lines", async () => {
    open(lokiUrl, { "POST /datasources/loki/query": panelData([]) })
    expect(
      await screen.findByText(/^No lines in the last hour/)
    ).toBeInTheDocument()
  })

  it("words an empty day range so it reads after No lines", async () => {
    open(`${lokiUrl}&from=now-1d%2Fd&to=now-1d%2Fd`, {
      "POST /datasources/loki/query": panelData([]),
    })
    expect(await screen.findByText(/^No lines yesterday\./)).toBeInTheDocument()
  })

  it("checks KQL before Elasticsearch is asked", async () => {
    const app = open(`/logs/es?q=${encodeURIComponent("status:")}`)
    expect(
      await screen.findByText("A value is missing, column 7")
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        /Nothing ran\. Checked by the KQL parser before Elasticsearch is asked/
      )
    ).toBeInTheDocument()
    expect(app.sent("POST", "/datasources/es/query")).toHaveLength(0)
  })

  it.each([
    [
      { "GET /datasources": appProblem(500, "internal") },
      "Could not load the datasources",
    ],
    [
      { "GET /datasources": pageOf("datasources", [tempo]) },
      /^No logs datasource is configured/,
    ],
    [{}, /not a logs datasource|could not be found|No logs datasource/i],
  ])("explains a page with nothing to show (%#)", async (routes, text) => {
    open("/logs/missing", routes, appAdmin)
    expect((await screen.findAllByText(text)).length).toBeGreaterThan(0)
  })
})

describe("logs page tables", () => {
  it("shows a ClickHouse result with no log lines as a table", async () => {
    open(
      `/logs/ch?q=${encodeURIComponent("SELECT count() AS n FROM otel_logs")}`,
      {
        "POST /datasources/ch/query": panelData([frame([num("n", [42])])]),
      }
    )
    expect(
      await screen.findByRole("gridcell", { name: "42" })
    ).toBeInTheDocument()
  })
})

describe("logs page editor mode", () => {
  it("keeps the chosen editor in the address and opens in it", async () => {
    const app = open(lokiUrl)
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(screen.getByRole("radio", { name: "Builder" }))
    await waitFor(() =>
      expect(app.router.state.location.search).toMatchObject({
        editor: "builder",
      })
    )
    app.unmount()
    open(`${lokiUrl}&editor=builder`)
    expect(
      await screen.findByRole("region", { name: "Label browser" })
    ).toBeInTheDocument()
  })

  it("opens a search source in the builder when the address asks for it", async () => {
    open("/logs/es?q=*&editor=builder", searchRoutes())
    await screen.findByRole("list", { name: "Query results log lines" })
    expect(screen.getByRole("radio", { name: "Builder" })).toHaveAttribute(
      "aria-checked",
      "true"
    )
  })
})

describe("logs page sort", () => {
  it("reads oldest first from the start of the range and keeps it in the address", async () => {
    const sql =
      "SELECT Timestamp, Body FROM otel_logs WHERE $__timeFilter(Timestamp)"
    const app = open(`/logs/ch?q=${encodeURIComponent(sql)}&page=2`, {
      "POST /datasources/ch/query": panelData([
        frame([
          { name: "Timestamp", type: "time", values: [t0 + 2000, t0 + 1000] },
          str("Body", ["later", "earlier"]),
        ]),
      ]),
    })
    await screen.findByRole("list", { name: "Query results log lines" })
    expect(
      app.sent("POST", "/datasources/ch/query").at(-1)?.body
    ).not.toHaveProperty("sort")
    await app.user.click(screen.getByRole("combobox", { name: "Sort" }))
    await app.user.click(
      await screen.findByRole("option", { name: "Oldest first" })
    )
    await waitFor(() =>
      expect(
        app.sent("POST", "/datasources/ch/query").at(-1)?.body
      ).toMatchObject({
        sort: "Timestamp",
        page: 1,
      })
    )
    expect(app.router.state.location.search).toMatchObject({ order: "oldest" })
    expect(app.router.state.location.search).not.toHaveProperty("page")
  })

  it("pages a relative range over the moment its first page was read, and reads it again on a new run", async () => {
    const sql =
      "SELECT Timestamp, Body FROM otel_logs WHERE $__timeFilter(Timestamp)"
    const realNow = Date.now.bind(Date)
    let ahead = 0
    vi.spyOn(Date, "now").mockImplementation(() => realNow() + ahead)
    const app = open(`/logs/ch?q=${encodeURIComponent(sql)}`, {
      "POST /datasources/ch/query": panelData(
        [
          frame([
            { name: "Timestamp", type: "time", values: [t0 + 2000] },
            str("Body", ["later"]),
          ]),
        ],
        {
          page: {
            page: 1,
            page_size: 50,
            total: 200,
            total_relation: "eq",
            has_next: true,
            has_prev: false,
          },
        }
      ),
    })
    const lastBounds = () => {
      const body = app.sent("POST", "/datasources/ch/query").at(-1)?.body
      const sent = isRecord(body) ? body : {}
      return { from: Number(sent.from), to: Number(sent.to), page: sent.page }
    }
    await screen.findByRole("list", { name: "Query results log lines" })
    const first = lastBounds()
    expect(first.to - first.from).toBe(3_600_000)
    expect(first.page).toBe(1)
    ahead = 30_000
    await app.user.click(await screen.findByRole("button", { name: "Page 2" }))
    await waitFor(() => expect(lastBounds()).toEqual({ ...first, page: 2 }))
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    await waitFor(() =>
      expect(lastBounds().to).toBeGreaterThanOrEqual(first.to + 30_000)
    )
    expect(lastBounds()).toMatchObject({ page: 2 })
  })

  it("asks Loki for the oldest lines of the range", async () => {
    const app = open(`${lokiUrl}&order=oldest`)
    await screen.findByRole("list", { name: "Query results log lines" })
    expect(app.sent("POST", "/datasources/loki/query")[0]?.body).toMatchObject({
      sort: "Timestamp",
    })
  })

  it("says oldest first orders only the page where the source cannot sort the range", async () => {
    const app = open("/logs/es?q=*&order=oldest", searchRoutes())
    const lines = await screen.findByRole("list", {
      name: "Query results log lines",
    })
    expect(
      within(lines)
        .getAllByRole("listitem")
        .map((item) => item.textContent)
    ).toEqual([
      expect.stringContaining("payment ok"),
      expect.stringContaining("payment failed"),
    ])
    expect(
      app.sent("POST", "/datasources/es/query")[0]?.body
    ).not.toHaveProperty("sort")
    expect(screen.getByRole("combobox", { name: "Sort" })).toHaveTextContent(
      "Oldest first on this page"
    )
  })
})

function searchRoutes(): AppRoutes {
  return {
    "POST /datasources/es/query": panelData([
      frame([
        { name: "@timestamp", type: "time", values: [t0 + 2000, t0 + 1000] },
        str("message", ["payment failed", "payment ok"]),
        str("level", ["error", "info"]),
        str("_index", ["logs-1", "logs-1"]),
      ]),
    ]),
    "POST /datasources/es/log-volume": volume,
    "POST /datasources/es/log-facets": { ...facets, fields: [] },
    "GET /datasources/es/labels": {
      datasource: "es",
      labels: ["level", "service"],
      truncated: false,
    },
    "GET /datasources/es/labels/level/values": {
      datasource: "es",
      label: "level",
      values: ["error", "info"],
      truncated: false,
    },
  }
}

function lastQuery(app: ReturnType<typeof open>, uid: string): unknown {
  return (
    app.sent("POST", `/datasources/${uid}/query`).at(-1)?.body as
      { query?: unknown } | undefined
  )?.query
}

describe("logs page filters", () => {
  it("adds, excludes, pauses and deletes a filter on a search source", async () => {
    const app = open("/logs/es?q=*", searchRoutes())
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(screen.getByRole("button", { name: "Add filter" }))
    const form = await screen.findByRole("dialog")
    await app.user.type(
      within(form).getByRole("combobox", { name: "Field" }),
      "level"
    )
    await app.user.type(within(form).getByLabelText("Value"), "error")
    await app.user.click(
      within(form).getByRole("button", { name: "Add filter", hidden: true })
    )
    await waitFor(() => expect(lastQuery(app, "es")).toBe('level:"error"'))
    const pill = await screen.findByRole("button", { name: /^Filter level/ })
    await app.user.click(pill)
    await app.user.click(await screen.findByRole("button", { name: "Exclude" }))
    await waitFor(() => expect(lastQuery(app, "es")).toBe('not level:"error"'))
    await app.user.click(screen.getByRole("button", { name: /^Filter / }))
    await app.user.click(await screen.findByRole("button", { name: "Pause" }))
    await waitFor(() => expect(lastQuery(app, "es")).toBe("*"))
    await app.user.click(screen.getByRole("button", { name: /^Filter / }))
    await app.user.click(await screen.findByRole("button", { name: "Delete" }))
    await waitFor(() =>
      expect(
        screen.queryByRole("button", { name: /^Filter / })
      ).not.toBeInTheDocument()
    )
  })

  it("builds a KQL query from filter rows", async () => {
    const app = open("/logs/es?q=*", searchRoutes())
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(screen.getByRole("radio", { name: "Builder" }))
    await app.user.click(
      await screen.findByRole("button", { name: "Add a filter" })
    )
    const form = await screen.findByRole("dialog")
    await app.user.type(
      within(form).getByRole("combobox", { name: "Field" }),
      "service"
    )
    await app.user.type(within(form).getByLabelText("Value"), "checkout")
    await app.user.click(
      within(form).getByRole("button", { name: "Add filter", hidden: true })
    )
    await waitFor(() => expect(q(app.router)).toBe("* and service : checkout"))
    await app.user.click(
      screen.getByRole("button", { name: "Remove filter service : checkout" })
    )
    await waitFor(() => expect(q(app.router)).toBe("*"))
    await app.user.click(
      screen.getByRole("button", { name: "Remove filter *" })
    )
    expect(await screen.findByText("No filters yet")).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Edit as KQL" }))
    expect(screen.getByRole("radio", { name: "KQL" })).toHaveAttribute(
      "aria-checked",
      "true"
    )
  })

  it("puts a picked Loki label into the stream selector", async () => {
    const app = open(lokiUrl, {
      "GET /datasources/loki/labels": {
        datasource: "loki",
        labels: ["app", "level"],
        truncated: false,
      },
      "GET /datasources/loki/labels/app/values": {
        datasource: "loki",
        label: "app",
        values: ["api", "web"],
        truncated: false,
      },
    })
    await screen.findByRole("list", { name: "Query results log lines" })
    await app.user.click(screen.getByRole("radio", { name: "Builder" }))
    const browser = await screen.findByRole("region", { name: "Label browser" })
    await app.user.click(
      await within(browser).findByRole("button", { name: "app" })
    )
    await app.user.click(
      await within(browser).findByRole("button", { name: "web" })
    )
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    await waitFor(() => expect(q(app.router)).toBe('{app="web"}'))
  })
})

describe("logs page volume", () => {
  it("zooms to buckets selected from the keyboard", async () => {
    const app = open(lokiUrl)
    const chart = await screen.findByRole("img", {
      name: /drag to select a range/,
    })
    chart.focus()
    await app.user.keyboard("{ArrowRight}{Shift>}{ArrowRight}{/Shift}")
    expect(
      await screen.findByText(/^Selected .+, 7 lines$/)
    ).toBeInTheDocument()
    await app.user.click(
      screen.getByRole("button", { name: "Zoom to selection" })
    )
    await waitFor(() =>
      expect(app.router.state.location.search).toMatchObject({
        from: new Date(t0).toISOString(),
        to: new Date(t0 + 120_000).toISOString(),
      })
    )
  })

  it("shows only the chosen levels", async () => {
    const app = open(lokiUrl)
    await screen.findByRole("img", { name: /^7 lines/ })
    const levels = must(screen.getAllByRole("group", { name: "Levels" }).at(-1))
    await app.user.click(
      within(levels).getByRole("button", { name: /^Warning/ })
    )
    await waitFor(() =>
      expect(app.router.state.location.search).toMatchObject({
        levels: "warning",
      })
    )
    expect(
      within(levels).getByRole("button", { name: /^Warning/ })
    ).toHaveAttribute("aria-pressed", "true")
    await app.user.click(within(levels).getByRole("button", { name: /^All/ }))
    await waitFor(() =>
      expect(app.router.state.location.search).not.toHaveProperty("levels")
    )
  })
})
