import {
  act,
  fireEvent,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { PanelDataMeta, WireFrame } from "@/dashboards/queries"
import type { DatasourceStatus } from "@/datasources/queries"
import { draftFinished } from "@/drafts/draft-wake"
import { fixture, type Partially } from "@/test/api-fixtures"
import { draftJob, draftJobId } from "@/test/drafts"
import { must } from "@/panels/must"
import { useShortcutsStore } from "@/shortcuts/shortcuts-store"
import {
  appEditor,
  appProblem,
  renderApp,
  type AppRequest,
  type AppRoutes,
} from "@/test/app-router"
import { pageOf } from "@/test/paged"

import { useRangeClock } from "./search"

function status(patch: Partially<DatasourceStatus>): DatasourceStatus {
  return fixture(componentSchemas.DatasourceStatus, {
    source: "file",
    healthy: true,
    health_state: "healthy",
    audience: "everyone",
    trace_search: true,
    ...patch,
  })
}

const tempo = status({ uid: "tempo", type: "tempo", name: "Tempo" })
const clicks = status({ uid: "ch", type: "clickhouse", name: "Clicks" })
const jaeger = status({ uid: "jaeger", type: "jaeger", name: "Jaeger" })

const now = Date.now()
const traces = [
  {
    id: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    ago: 50 * 60_000,
    service: "checkout",
    span: "POST /pay",
    ms: 1800,
    spans: 40,
    errors: 2,
  },
  {
    id: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    ago: 30 * 60_000,
    service: "cart",
    span: "GET /cart",
    ms: 120,
    spans: 8,
    errors: 0,
  },
  {
    id: "cccccccccccccccccccccccccccccccc",
    ago: 10 * 60_000,
    service: "ads",
    span: "GET /ads",
    ms: 15,
    spans: 3,
    errors: 0,
  },
]

function traceFrame(rows = traces): WireFrame {
  return {
    ref: "A",
    fields: [
      { name: "TraceId", type: "string", values: rows.map((row) => row.id) },
      {
        name: "StartTime",
        type: "time",
        values: rows.map((row) => now - row.ago),
      },
      {
        name: "ServiceName",
        type: "string",
        values: rows.map((row) => row.service),
      },
      { name: "SpanName", type: "string", values: rows.map((row) => row.span) },
      {
        name: "Duration",
        type: "number",
        values: rows.map((row) => row.ms * 1e6),
      },
      { name: "Spans", type: "number", values: rows.map((row) => row.spans) },
      { name: "Errors", type: "number", values: rows.map((row) => row.errors) },
    ],
  }
}

function meta(patch: Partially<PanelDataMeta> = {}): PanelDataMeta {
  return fixture(componentSchemas.DataMeta, {
    kind: "instant",
    truncated: false,
    partial: false,
    rows: 3,
    ...patch,
  })
}

const stats = {
  step_ms: 60_000,
  partial: false,
  spans: 51,
  errors: 2,
  buckets: [],
  histogram: [
    { le_ms: 100, count: 2 },
    { le_ms: 2000, count: 1 },
  ],
}

function body(request: AppRequest) {
  return request.body as {
    query: string
    page?: number
    sort?: string
    as_written?: boolean
  }
}

function open(url: string, routes: AppRoutes = {}) {
  return renderApp(url, {
    principal: appEditor,
    routes: {
      "GET /datasources": pageOf("datasources", [tempo, clicks, jaeger]),
      "GET /agent": {
        available: false,
        provider: null,
        model: null,
        effort: null,
        daily_max_cost_usd: null,
        today_cost_usd: null,
      },
      "POST /datasources/tempo/query": { frames: [traceFrame()], meta: meta() },
      "POST /datasources/ch/query": {
        frames: [traceFrame()],
        meta: meta({
          page: {
            page: 1,
            page_size: 50,
            total: 3,
            total_relation: "eq",
            has_next: false,
            has_prev: false,
          },
        }),
      },
      "POST /datasources/jaeger/query": {
        frames: [traceFrame()],
        meta: meta(),
      },
      "POST /datasources/tempo/trace-stats": stats,
      "POST /datasources/ch/trace-stats": stats,
      "GET /datasources/jaeger/labels/service/values": {
        datasource: "jaeger",
        label: "service",
        values: ["checkout", "cart"],
        truncated: false,
      },
      "GET /saved-searches": { saved_searches: [], next_cursor: null },
      ...routes,
    },
  })
}

async function grid() {
  return within(await screen.findByRole("grid", { name: "Traces" }))
}

afterEach(() => {
  useShortcutsStore.setState({ open: false })
  toast.dismiss()
  vi.restoreAllMocks()
  vi.useRealTimers()
  localStorage.clear()
  sessionStorage.clear()
})

describe("writing a query from a question", () => {
  it("puts the question on its own row, under the input modes", async () => {
    localStorage.setItem("observebase-input-mode", "ask")
    open("/traces/tempo", { "GET /agent": { available: true } })
    const question = await screen.findByRole("textbox", { name: "Question" })
    expect(question).toHaveAttribute("placeholder", "Describe the query")
    const modes = screen.getByRole("radiogroup", { name: "Input mode" })
    expect(modes.parentElement).not.toContainElement(question)
    expect(modes.compareDocumentPosition(question)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING
    )
  })
})

describe("a question asked before a reload", () => {
  const place = `observebase-draft-traces-tempo:${appEditor.id}`

  async function resumed() {
    localStorage.setItem("observebase-input-mode", "ask")
    sessionStorage.setItem(
      place,
      JSON.stringify({
        id: draftJobId,
        over: JSON.stringify([null, null, null, null, null, null]),
      })
    )
    let state = draftJob({ state: "running", request: "slow checkout" })
    const page = open("/traces/tempo", {
      "GET /agent": { available: true },
      [`GET /drafts/${draftJobId}`]: () => Response.json(state),
    })
    expect(
      await screen.findByRole("button", { name: "Writing query" })
    ).toBeInTheDocument()
    return {
      ...page,
      finish: () => {
        state = draftJob({
          state: "succeeded",
          request: "slow checkout",
          finished_at: "2026-12-04T10:00:09Z",
          query: {
            query: "",
            language: "filters",
            trace_filters: { service: "checkout" },
            explanation: "Traces of checkout.",
            warnings: [],
          },
        })
        act(() => draftFinished(draftJobId))
      },
    }
  }

  it("fills the search once it is answered", async () => {
    const { finish, router } = await resumed()
    finish()
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        service: "checkout",
        ask: "slow checkout",
      })
    )
  })

  it("leaves the search alone once the person went on to write their own", async () => {
    const { finish, router, user } = await resumed()
    await user.click(screen.getByRole("radio", { name: "TraceQL" }))
    finish()
    await waitFor(() => expect(sessionStorage.getItem(place)).toBeNull())
    expect(router.state.location.search).not.toHaveProperty("service")
  })
})

describe("traces page", () => {
  it("lists the matching traces with their duration, spans and status", async () => {
    const { sent } = open("/traces/tempo")
    const table = await grid()
    expect(await table.findByText("checkout")).toBeInTheDocument()
    expect(table.getByText("Failed · 2 errors")).toBeInTheDocument()
    expect(table.getAllByText("OK")).toHaveLength(2)
    expect(
      table.getByRole("link", {
        name: "Open trace aaaaaaaa, POST /pay, 1.80 seconds",
      })
    ).toHaveAttribute(
      "href",
      expect.stringContaining("/t/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
    )
    expect(
      screen.getByRole("heading", { name: "3 traces" })
    ).toBeInTheDocument()
    expect(await screen.findByText("2 s p95 of all traces")).toBeInTheDocument()
    expect(
      screen.getByRole("img", {
        name: "Duration of matching traces; the p95 of all traces is 2 s",
      })
    ).toBeInTheDocument()
    expect(body(must(sent("POST", "/datasources/tempo/query")[0])).query).toBe(
      "{}"
    )
    expect(document.title).toBe("Traces / Tempo - Observebase")
  })

  it.each([
    ["datasources", pageOf("datasources", [tempo, clicks, jaeger])],
    ["agent", { available: true }],
  ])(
    "opens on a skeleton while the %s request is slow",
    async (path, answer) => {
      let resolve: (answer: unknown) => void = () => undefined
      const promise = new Promise((settle) => {
        resolve = settle
      })
      const { container } = open("/traces/tempo", {
        [`GET /${path}`]: () => promise,
      })
      await waitFor(() =>
        expect(container.querySelector("main .appear-late")).not.toBeNull()
      )
      expect(screen.queryByRole("region", { name: "Query" })).toBeNull()
      resolve(answer)
      expect(
        await screen.findByRole("region", { name: "Query" })
      ).toBeInTheDocument()
    }
  )

  it("says when the datasources could not load and tries again", async () => {
    let fails = true
    const { user } = open("/traces/tempo", {
      "GET /datasources": () =>
        fails
          ? appProblem(500, "internal")
          : pageOf("datasources", [tempo, clicks, jaeger]),
    })
    expect(
      await screen.findByText("Could not load the datasources")
    ).toBeInTheDocument()
    fails = false
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(
      await screen.findByRole("region", { name: "Query" })
    ).toBeInTheDocument()
  })

  it("moves through the traces with j and k and opens one with Enter", async () => {
    const { user, router } = open("/traces/tempo")
    const table = await grid()
    const cellOf = (id: string) =>
      must(
        table
          .getByRole("link", { name: new RegExp(`Open trace ${id}`) })
          .closest("[role=gridcell]")
      )
    await table.findByText("checkout")
    await user.keyboard("k")
    expect(document.activeElement?.closest("[role=grid]")).toBeNull()
    await user.keyboard("j")
    expect(cellOf("aaaaaaaa")).toHaveFocus()
    await user.keyboard("k")
    expect(cellOf("aaaaaaaa")).toHaveFocus()
    await user.keyboard("j")
    expect(cellOf("bbbbbbbb")).toHaveFocus()
    await user.keyboard("{Enter}")
    await waitFor(() =>
      expect(router.state.location.pathname).toBe(
        "/t/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
      )
    )
  })

  it("types j into a field and leaves it alone on a button", async () => {
    const { user } = open("/traces/tempo")
    const table = await grid()
    await table.findByText("checkout")
    const service = screen.getByLabelText("Service")
    await user.type(service, "j")
    expect(service).toHaveFocus()
    expect(service).toHaveValue("j")
    const columns = screen.getByRole("button", { name: "Columns" })
    columns.focus()
    await user.keyboard("j")
    expect(columns).toHaveFocus()
  })

  it("lists its own keys in the shortcuts dialog", async () => {
    const { user } = open("/traces/tempo")
    await grid()
    await user.keyboard("?")
    const dialog = await screen.findByRole("dialog", {
      name: "Keyboard shortcuts",
    })
    expect(
      within(dialog).getByRole("region", { name: "In the trace search" })
    ).toHaveTextContent("Move to the next or previous trace")
    await user.keyboard("j")
    expect(dialog).toContainElement(document.activeElement as HTMLElement)
  })

  it("searches with the form and checks the durations first", async () => {
    const { user, router, sent } = open("/traces/tempo")
    const form = within(
      await screen.findByRole("form", { name: "Search traces" })
    )
    await user.type(form.getByLabelText("Service"), "checkout")
    await user.type(form.getByLabelText("Min span duration"), "fast")
    await user.click(screen.getByRole("button", { name: "Search traces" }))
    expect(
      form.getByText("Use a number and a unit, like 250ms or 1.5s.")
    ).toBeInTheDocument()
    await user.clear(form.getByLabelText("Min span duration"))
    await user.type(form.getByLabelText("Min span duration"), "100ms")
    await user.click(form.getByRole("checkbox", { name: "Errors only" }))
    await user.click(screen.getByRole("button", { name: "Search traces" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        service: "checkout",
        min: "100ms",
        errors: "1",
      })
    )
    await waitFor(() =>
      expect(
        sent("POST", "/datasources/tempo/query").map(
          (request) => body(request).query
        )
      ).toContain(
        '{resource.service.name = "checkout" && duration >= 100ms && status = error}'
      )
    )
  })

  it("lets a written TraceQL query replace the fields", async () => {
    const { user, router } = open("/traces/tempo")
    const form = within(
      await screen.findByRole("form", { name: "Search traces" })
    )
    await user.type(form.getByLabelText("TraceQL"), '{{ name = "x" }')
    expect(form.getByLabelText("Span name")).toBeDisabled()
    await user.click(screen.getByRole("button", { name: "Search traces" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        q: '{ name = "x" }',
      })
    )
  })

  it("explains a TraceQL mistake and offers a shorter range when Tempo refuses a long one", async () => {
    open("/traces/tempo?q=%7B%20a%20%3D%20%7D&from=now-30d", {
      "POST /datasources/tempo/query": Response.json(
        {
          error: "parse error at line 1, col 7: syntax error: unexpected $end",
          code: "invalid_query",
        },
        { status: 400 }
      ),
    })
    expect(
      await screen.findByText(
        'Invalid TraceQL at line 1, column 7 after "{ a =": unexpected end of the query.'
      )
    ).toBeInTheDocument()
  })

  it("offers the longest range Tempo allows", async () => {
    const { user, router } = open("/traces/tempo?from=now-30d", {
      "POST /datasources/tempo/query": Response.json(
        {
          error: "Tempo searches at most 7 days at a time",
          code: "invalid_query",
        },
        { status: 400 }
      ),
    })
    await user.click(await screen.findByRole("button", { name: "Last 7 days" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        from: "now-7d",
        to: "now",
      })
    )
  })

  it.each([
    [{ partial: false }, /^No traces match in /],
    [
      { partial: true },
      /^Tempo stopped searching at its time limit before it found a trace/,
    ],
  ])("says when no trace matches (%j)", async (patch, text) => {
    open("/traces/tempo", {
      "POST /datasources/tempo/query": {
        frames: [],
        meta: meta({ ...patch, rows: 0 }),
      },
    })
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it("explains that a range in the future cannot match", async () => {
    const { sent } = open("/traces/tempo?from=now%2B1h&to=now%2B2h")
    expect(
      await screen.findByText(/This time range starts in the future/)
    ).toBeInTheDocument()
    expect(sent("POST", "/datasources/tempo/query")).toHaveLength(0)
  })

  it("a range picked after the page opened is judged against the time it was picked", async () => {
    const openedAt = Date.parse("2026-12-15T10:00:00.000Z")
    vi.useFakeTimers({ toFake: ["Date"] })
    vi.setSystemTime(openedAt)
    const { router, sent } = open("/traces/tempo")
    await (await grid()).findByText("checkout")
    vi.setSystemTime(openedAt + 2 * 3_600_000)
    const from = new Date(openedAt + 3_600_000).toISOString()
    const to = new Date(openedAt + 5_400_000).toISOString()
    await router.navigate({
      to: ".",
      search: (prev: Record<string, unknown>) => ({ ...prev, from, to }),
    })
    await waitFor(() =>
      expect(
        sent("POST", "/datasources/tempo/query").map((request) => request.body)
      ).toContainEqual(expect.objectContaining({ from, to }))
    )
    expect(screen.queryByText(/starts in the future/)).not.toBeInTheDocument()
  })

  it("says plainly that more traces wait on the next page", async () => {
    open("/traces/tempo", {
      "POST /datasources/tempo/query": {
        frames: [traceFrame()],
        meta: meta({ truncated: true }),
      },
    })
    expect(
      await screen.findByText(/more matches are on the next pages\.$/)
    ).toBeInTheDocument()
    expect(screen.queryByText("Partial")).not.toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: /^Keep only / })
    ).not.toBeInTheDocument()
  })

  it("marks a page Tempo cut short and offers to keep only what it covers", async () => {
    const { user, router } = open("/traces/tempo", {
      "POST /datasources/tempo/query": {
        frames: [traceFrame()],
        meta: meta({ partial: true }),
      },
    })
    expect(
      await screen.findByText(
        /^Tempo stopped searching at its time limit, so some matching traces may be missing\. The 3 found cover/
      )
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: /^Keep only / }))
    await waitFor(() =>
      expect(router.state.location.search).toHaveProperty(
        "to",
        new Date(now - must(traces[2]).ago).toISOString()
      )
    )
  })

  it("reports failed stats without hiding the traces", async () => {
    open("/traces/tempo", {
      "POST /datasources/tempo/trace-stats": appProblem(
        502,
        "upstream",
        "stats backend down"
      ),
    })
    expect(await screen.findByText(/^Stats failed:/)).toBeInTheDocument()
    expect(await (await grid()).findByText("checkout")).toBeInTheDocument()
  })

  it("selects traces on the chart, compares them and narrows the search", async () => {
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue(
      DOMRect.fromRect({ x: 0, y: 0, width: 600, height: 300 })
    )
    const { user, router, sent } = open("/traces/tempo", {
      "POST /datasources/tempo/trace-compare": {
        selected: { requested: 1, read: 1 },
        baseline: { requested: 2, read: 2 },
        attributes: 30,
        partial: false,
        truncated: false,
        differences: [
          {
            attribute: "span.db.system",
            value: "postgres",
            selected_share: 1,
            baseline_share: 0,
            selected_count: 1,
            baseline_count: 0,
          },
          {
            attribute: "span.retry",
            value: "true",
            selected_share: 0.5,
            baseline_share: 0.4,
            selected_count: 1,
            baseline_count: 1,
          },
        ],
      },
    })
    await (await grid()).findByText("checkout")
    const chart = must(
      screen.getByRole("img", { name: /^Duration of matching traces/ })
        .parentElement ?? undefined
    )
    fireEvent.pointerDown(chart, {
      button: 0,
      clientX: 1,
      clientY: 1,
      pointerId: 1,
    })
    fireEvent.pointerMove(chart, { clientX: 599, clientY: 299, pointerId: 1 })
    fireEvent.pointerUp(chart, { clientX: 599, clientY: 299, pointerId: 1 })
    expect(
      await screen.findByRole("heading", { name: "3 selected traces" })
    ).toBeInTheDocument()
    expect(screen.getByText(/^Showing only the selection/)).toBeInTheDocument()
    expect(
      screen.getByRole("group", { name: "Selection on the chart" })
    ).toBeInTheDocument()

    await user.click(
      screen.getByRole("button", { name: "Clear the selection" })
    )
    fireEvent.pointerDown(chart, {
      button: 0,
      clientX: 1,
      clientY: 1,
      pointerId: 1,
    })
    fireEvent.pointerMove(chart, { clientX: 599, clientY: 80, pointerId: 1 })
    fireEvent.pointerUp(chart, { clientX: 599, clientY: 80, pointerId: 1 })
    expect(
      await screen.findByRole("heading", { name: "1 selected trace" })
    ).toBeInTheDocument()
    const floor = screen.getByRole("button", {
      name: /^Move the duration floor/,
    })
    floor.focus()
    await user.keyboard("{ArrowUp}{ArrowDown}")

    const compare = within(
      await screen.findByRole("region", {
        name: "What is different about the selected traces",
      })
    )
    expect(await compare.findByText("postgres")).toBeInTheDocument()
    expect(
      sent("POST", "/datasources/tempo/trace-compare")[0]?.body
    ).toMatchObject({ selected: [must(traces[0]).id] })
    await user.click(
      compare.getByRole("button", {
        name: "Filter the search to db.system = postgres",
      })
    )
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        q: '{span.db.system = "postgres"}',
      })
    )
  })

  it("keeps only the selected durations in the search", async () => {
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue(
      DOMRect.fromRect({ x: 0, y: 0, width: 600, height: 300 })
    )
    const { user, router } = open("/traces/jaeger")
    await (await grid()).findByText("checkout")
    const chart = must(
      screen.getByRole("img", { name: /^Duration of matching traces/ })
        .parentElement ?? undefined
    )
    fireEvent.pointerDown(chart, {
      button: 0,
      clientX: 1,
      clientY: 1,
      pointerId: 1,
    })
    fireEvent.pointerMove(chart, { clientX: 599, clientY: 299, pointerId: 1 })
    fireEvent.pointerUp(chart, { clientX: 599, clientY: 299, pointerId: 1 })
    await user.click(
      await screen.findByRole("button", { name: "Keep only the selection" })
    )
    await waitFor(() =>
      expect(router.state.location.search).toHaveProperty("min", "1ms")
    )
    expect(
      screen.queryByRole("region", {
        name: "What is different about the selected traces",
      })
    ).not.toBeInTheDocument()
  })

  it("sorts all matching ClickHouse traces on the server", async () => {
    const { user, router, sent } = open("/traces/ch")
    const table = await grid()
    await table.findByText("checkout")
    await user.click(table.getByRole("button", { name: "Spans" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ sort: "spans" })
    )
    await waitFor(() =>
      expect(
        sent("POST", "/datasources/ch/query").map(
          (request) => body(request).sort
        )
      ).toContain("Spans")
    )
  })

  it("sorts a Tempo page in the browser", async () => {
    const { user } = open("/traces/tempo")
    const table = await grid()
    await table.findByText("checkout")
    await user.click(table.getByRole("button", { name: "Root service" }))
    const services = table
      .getAllByText(/^(checkout|cart|ads)$/)
      .map((cell) => ({
        row: Number(
          cell.closest("[aria-rowindex]")?.getAttribute("aria-rowindex")
        ),
        service: cell.textContent,
      }))
      .sort((a, b) => a.row - b.row)
      .map((cell) => cell.service)
    expect(services).toEqual(["ads", "cart", "checkout"])
  })

  it("suggests services from a Jaeger source", async () => {
    const { user } = open("/traces/jaeger")
    const form = within(
      await screen.findByRole("form", { name: "Search traces" })
    )
    await user.click(form.getByLabelText("Service"))
    await user.click(await screen.findByRole("option", { name: "cart" }))
    expect(form.getByLabelText("Service")).toHaveValue("cart")
    expect(form.getByLabelText("Search")).toBeInTheDocument()
  })

  it("runs ClickHouse SQL and links each trace id", async () => {
    const sqlFrame: WireFrame = {
      ref: "A",
      fields: [
        {
          name: "TraceId",
          type: "string",
          values: [must(traces[0]).id, "not-an-id"],
        },
        { name: "Duration", type: "number", values: [2e6, 1e6] },
      ],
    }
    const { user, router, sent } = open("/traces/ch", {
      "POST /datasources/ch/query": (request: AppRequest) =>
        body(request).as_written === true
          ? { frames: [sqlFrame], meta: meta({ rows: 2 }) }
          : { frames: [traceFrame()], meta: meta() },
    })
    await (await grid()).findByText("checkout")
    await user.click(screen.getByRole("radio", { name: "SQL" }))
    await user.click(await screen.findByRole("button", { name: "Run query" }))
    await waitFor(() =>
      expect(router.state.location.search).toHaveProperty(
        "q",
        expect.stringMatching(/^SELECT TraceId/)
      )
    )
    expect(
      await screen.findByRole("link", { name: must(traces[0]).id })
    ).toBeInTheDocument()
    expect(screen.getByText("not-an-id")).toBeInTheDocument()
    expect(
      sent("POST", "/datasources/ch/query").some(
        (request) => body(request).as_written === true
      )
    ).toBe(true)
  })

  it("lists the other sources when the address names an unknown one", async () => {
    open("/traces/gone")
    expect(
      await screen.findByRole("link", { name: "Open Tempo" })
    ).toHaveAttribute("href", "/traces/tempo")
  })

  it("says when no trace source is configured", async () => {
    open("/traces/tempo", { "GET /datasources": pageOf("datasources", []) })
    expect(
      await screen.findByText(/^No traces datasource is configured/)
    ).toBeInTheDocument()
  })
})

describe("useRangeClock", () => {
  it("reads the clock again only when the range changes", () => {
    const openedAt = Date.parse("2026-12-15T10:00:00.000Z")
    vi.useFakeTimers({ toFake: ["Date"] })
    vi.setSystemTime(openedAt)
    const { result, rerender } = renderHook(useRangeClock, {
      initialProps: { from: "now-1h", to: "now" },
    })
    expect(result.current).toBe(openedAt)
    vi.setSystemTime(openedAt + 60_000)
    rerender({ from: "now-1h", to: "now" })
    expect(result.current).toBe(openedAt)
    rerender({ from: "now-1h", to: "now-5m" })
    expect(result.current).toBe(openedAt + 60_000)
  })
})
