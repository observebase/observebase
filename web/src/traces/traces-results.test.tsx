import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { PanelDataMeta, WireFrame } from "@/dashboards/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  appEditor,
  appProblem,
  renderApp,
  type AppRequest,
  type AppRoutes,
} from "@/test/app-router"
import { setEditorText } from "@/test/dashboard-app"
import { pageOf } from "@/test/paged"

const sources = [
  { uid: "tempo", type: "tempo", name: "Tempo" },
  { uid: "ch", type: "clickhouse", name: "Clicks" },
].map((source) =>
  fixture(componentSchemas.DatasourceStatus, {
    source: "file",
    healthy: true,
    health_state: "healthy",
    audience: "everyone",
    trace_search: true,
    ...source,
  })
)

const traceId = "a".repeat(32)

function traceFrame(service = "checkout"): WireFrame {
  return {
    ref: "A",
    fields: [
      { name: "TraceId", type: "string", values: [traceId] },
      { name: "StartTime", type: "time", values: [Date.now() - 60_000] },
      { name: "ServiceName", type: "string", values: [service] },
      { name: "SpanName", type: "string", values: ["POST /pay"] },
      { name: "Duration", type: "number", values: [5e6] },
      { name: "Spans", type: "number", values: [3] },
      { name: "Errors", type: "number", values: [0] },
    ],
  }
}

function answer(frames: WireFrame[], meta: Partially<PanelDataMeta> = {}) {
  return {
    frames,
    meta: fixture(componentSchemas.DataMeta, {
      kind: "instant",
      truncated: false,
      partial: false,
      rows: 1,
      ...meta,
    }),
  }
}

function open(url: string, routes: AppRoutes = {}) {
  return renderApp(url, {
    principal: appEditor,
    routes: {
      "GET /datasources": pageOf("datasources", sources),
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: false }),
      "POST /datasources/tempo/query": answer([traceFrame()]),
      "POST /datasources/ch/query": answer([traceFrame()]),
      "GET /saved-searches": { saved_searches: [], next_cursor: null },
      ...routes,
    },
  })
}

type App = ReturnType<typeof open>

function queries(app: App, uid: string) {
  return app
    .sent("POST", `/datasources/${uid}/query`)
    .map((request) => request.body as Record<string, unknown>)
}

function address(app: App) {
  return app.router.state.location.search as Record<string, unknown>
}

afterEach(() => {
  localStorage.clear()
  vi.restoreAllMocks()
})

describe("searching traces", () => {
  it("searches again when the same search is pressed again", async () => {
    const app = open("/traces/tempo?service=checkout")
    await screen.findByText("POST /pay")
    const before = queries(app, "tempo").length
    await app.user.click(screen.getByRole("button", { name: "Search traces" }))
    await waitFor(() =>
      expect(queries(app, "tempo").length).toBeGreaterThan(before)
    )
  })

  it("runs the same SQL again", async () => {
    const sql = "SELECT TraceId FROM otel_traces"
    const app = open(`/traces/ch?q=${encodeURIComponent(sql)}`)
    await screen.findByRole("link", { name: traceId })
    const before = queries(app, "ch").length
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    await waitFor(() =>
      expect(queries(app, "ch").length).toBeGreaterThan(before)
    )
    expect(queries(app, "ch").at(-1)).toMatchObject({ query: sql, page: 1 })
  })

  it("goes back to the first page on a repeated search", async () => {
    const app = open("/traces/ch?service=checkout&page=3")
    await screen.findByText("POST /pay")
    expect(queries(app, "ch").at(-1)).toMatchObject({ page: 3 })
    await app.user.click(screen.getByRole("button", { name: "Search traces" }))
    await waitFor(() =>
      expect(queries(app, "ch").at(-1)).toMatchObject({ page: 1 })
    )
    expect(address(app)).not.toHaveProperty("page")
  })
})

describe("paging through Tempo", () => {
  function paged(cursor: unknown) {
    const page = cursor === undefined ? 1 : 2
    return answer([traceFrame(page === 1 ? "checkout" : "cart")], {
      page: {
        page,
        page_size: 50,
        has_next: page === 1,
        has_prev: page === 2,
        ...(page === 1 ? { next: "older" } : {}),
      },
    })
  }
  const routes: AppRoutes = {
    "POST /datasources/tempo/query": (request: AppRequest) =>
      paged((request.body as Record<string, unknown>).cursor),
  }

  it("asks for the next page where the last one ended", async () => {
    const app = open("/traces/tempo", routes)
    await screen.findByText("checkout")
    await app.user.click(screen.getByRole("button", { name: "Next page" }))
    expect(await screen.findByText("cart")).toBeInTheDocument()
    expect(queries(app, "tempo").at(-1)).toMatchObject({ cursor: "older" })
    expect(address(app)).toMatchObject({ page: "2" })
  })

  it("starts over, saying so, when the address names a page it cannot reach", async () => {
    const app = open("/traces/tempo?page=4", routes)
    expect(
      await screen.findByText("Page 4 could not be restored; showing page 1")
    ).toBeInTheDocument()
    expect(await screen.findByText("checkout")).toBeInTheDocument()
    expect(address(app)).not.toHaveProperty("page")
  })
})

describe("the results of trace SQL", () => {
  const url = `/traces/ch?q=${encodeURIComponent("SELECT 1")}`

  it("runs what was typed and drops the fields it replaces", async () => {
    const app = open(`${url}&service=checkout&sort=duration.desc`)
    await screen.findByRole("link", { name: traceId })
    await setEditorText("SQL query", "SELECT count() FROM otel_traces")
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    await waitFor(() =>
      expect(queries(app, "ch").at(-1)).toMatchObject({
        query: "SELECT count() FROM otel_traces",
        as_written: true,
      })
    )
    expect(address(app)).toEqual({ q: "SELECT count() FROM otel_traces" })
  })

  it("does not run an empty query", async () => {
    open(url)
    const run = await screen.findByRole("button", { name: "Run query" })
    await setEditorText("SQL query", "  ")
    await waitFor(() => expect(run).toBeDisabled())
  })

  it("explains a failure and tries again", async () => {
    let failing = true
    const app = open(url, {
      "POST /datasources/ch/query": () =>
        failing
          ? appProblem(400, "query_invalid", "Unknown column Foo")
          : answer([traceFrame()]),
    })
    const failure = await screen.findByRole("alert")
    expect(failure).toHaveTextContent("Unknown column Foo")
    failing = false
    await app.user.click(within(failure).getByRole("button", { name: "Retry" }))
    expect(
      await screen.findByRole("link", { name: traceId })
    ).toBeInTheDocument()
  })

  it("says when no row matched, with a way back from a later page", async () => {
    const app = open(`${url}&page=2`, {
      "POST /datasources/ch/query": answer([], {
        page: { page: 2, page_size: 50, has_next: false, has_prev: true },
      }),
    })
    expect(
      await screen.findByText("No rows in the last hour.")
    ).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Previous page" }))
    await waitFor(() =>
      expect(queries(app, "ch").at(-1)).toMatchObject({ page: 1 })
    )
  })

  it("does not ask for a range that has not started", async () => {
    const from = new Date(Date.now() + 86_400_000).toISOString()
    const to = new Date(Date.now() + 90_000_000).toISOString()
    const app = open(`${url}&from=${from}&to=${to}`)
    expect(
      await screen.findByText(/^This time range starts in the future/)
    ).toBeInTheDocument()
    expect(queries(app, "ch")).toHaveLength(0)
  })
})
