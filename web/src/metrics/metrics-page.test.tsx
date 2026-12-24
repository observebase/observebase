import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import {
  appAdmin,
  appProblem,
  appViewer,
  renderApp,
  type AppRoutes,
} from "@/test/app-router"
import { pageOf } from "@/test/paged"

vi.mock("@prometheus-io/codemirror-promql", () => ({
  PromQLExtension: class {
    activateLinter() {
      return this
    }
    setComplete() {
      return this
    }
    asExtension() {
      return []
    }
  },
}))

const prom = {
  uid: "prom",
  type: "prometheus",
  name: "Prod Prometheus",
  source: "file",
  healthy: true,
  health_state: "healthy",
  checked_at: "2026-12-01T10:00:00Z",
  dashboard_count: 0,
}

const listed: AppRoutes = { "GET /datasources": pageOf("datasources", [prom]) }

function tableData(rows: number, truncated = false) {
  return {
    frames: [
      {
        ref: "A",
        fields: [
          { name: "job", type: "string", values: Array(rows).fill("api") },
          { name: "Value", type: "number", values: Array(rows).fill(1) },
        ],
      },
    ],
    meta: { kind: "instant", rows, truncated, elapsed_ms: 120 },
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("metrics page", () => {
  it("tells an Admin with no Prometheus datasource where to add one", async () => {
    renderApp("/explore/metrics/prom", {
      principal: appAdmin,
      routes: { "GET /datasources": pageOf("datasources", []) },
    })
    expect(
      await screen.findByText(/No metrics datasource is configured/)
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Add a datasource" })
    ).toHaveAttribute("href", "/datasources")
  })

  it("tells a Viewer that only an Admin can add one, with no link", async () => {
    renderApp("/explore/metrics/prom", {
      principal: appViewer,
      routes: { "GET /datasources": pageOf("datasources", []) },
    })
    await screen.findByText(/No metrics datasource is configured/)
    expect(screen.getByText("Only an Admin can add one.")).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: "Add a datasource" })).toBeNull()
  })

  it("names a datasource that is not a metrics source", async () => {
    renderApp("/explore/metrics/loki", { routes: listed })
    expect(
      await screen.findByRole("heading", {
        name: "No metrics datasource named loki",
      })
    ).toBeInTheDocument()
  })

  it("shows a load problem when the datasources cannot be listed, and retries", async () => {
    let fail = true
    const app = renderApp("/explore/metrics/prom", {
      routes: {
        "GET /datasources": () =>
          fail
            ? appProblem(500, "internal", "database down")
            : { datasources: [prom] },
      },
    })
    expect(
      await screen.findByText("Could not load the datasources")
    ).toBeInTheDocument()
    fail = false
    await app.user.click(screen.getByRole("button", { name: "Retry" }))
    expect(
      await screen.findByRole("heading", { name: "Metrics in Prod Prometheus" })
    ).toBeInTheDocument()
  })

  it("asks for a query before running anything", async () => {
    const app = renderApp("/explore/metrics/prom", { routes: listed })
    expect(
      await screen.findByText("Write a query and press Run query")
    ).toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "Add to dashboard" })
    ).toBeDisabled()
    expect(screen.getByRole("button", { name: "Run query" })).toBeDisabled()
    expect(app.sent("POST", "/datasources/prom/query")).toHaveLength(0)
  })

  it("runs the address's query as an instant table and summarises it", async () => {
    const app = renderApp(
      "/explore/metrics/prom?q=up&mode=table&from=now-6h&to=now",
      {
        routes: {
          ...listed,
          "POST /datasources/prom/query": tableData(2, true),
        },
      }
    )
    expect(await screen.findByText("2 rows in 0.1 s")).toBeInTheDocument()
    expect(
      screen.getByText(/stopped at the server's row limit/)
    ).toBeInTheDocument()
    expect(app.sent("POST", "/datasources/prom/query")[0]?.body).toMatchObject({
      query: "up",
      kind: "instant",
      from: "now-6h",
      to: "now",
    })
    expect(document.title).toBe("Metrics / Prod Prometheus - Observebase")
  })

  it("explains an empty result for the range", async () => {
    renderApp("/explore/metrics/prom?q=up&mode=table", {
      routes: { ...listed, "POST /datasources/prom/query": tableData(0) },
    })
    expect(await screen.findByText("No data in this range")).toBeInTheDocument()
  })

  it("runs the same query again when Run query is pressed", async () => {
    const app = renderApp("/explore/metrics/prom?q=up&mode=table", {
      routes: { ...listed, "POST /datasources/prom/query": tableData(1) },
    })
    await screen.findByText("1 row in 0.1 s")
    await app.user.click(screen.getByRole("button", { name: "Run query" }))
    await waitFor(() =>
      expect(app.sent("POST", "/datasources/prom/query")).toHaveLength(2)
    )
  })

  it("switches between the graph and table views through the address", async () => {
    const app = renderApp("/explore/metrics/prom?q=up&mode=table", {
      routes: { ...listed, "POST /datasources/prom/query": tableData(1) },
    })
    await screen.findByText("1 row in 0.1 s")
    await app.user.click(screen.getByRole("tab", { name: "Graph" }))
    await waitFor(() =>
      expect(app.router.state.location.search).not.toHaveProperty("mode")
    )
    expect(screen.getByRole("tabpanel", { name: "Graph" })).toBeInTheDocument()
    await app.user.click(screen.getByRole("tab", { name: "Table" }))
    await waitFor(() =>
      expect(app.router.state.location.search).toMatchObject({ mode: "table" })
    )
  })

  it("points at the syntax error when the server rejects the query", async () => {
    const app = renderApp("/explore/metrics/prom?q=sum(up&mode=table", {
      routes: {
        ...listed,
        "POST /datasources/prom/query": appProblem(
          400,
          "query_invalid",
          "parse error"
        ),
        "POST /datasources/prom/lint": {
          diagnostics: [
            {
              severity: "error",
              message: "unclosed left parenthesis",
              start: 3,
              end: 4,
            },
          ],
        },
      },
    })
    const alert = await screen.findByText(
      "Line 1, column 4: unclosed left parenthesis"
    )
    expect(alert.closest("[role=alert]")).toHaveTextContent("Nothing ran.")
    expect(app.sent("POST", "/datasources/prom/lint")[0]?.body).toEqual({
      query: "sum(up",
    })
  })

  it("explains a query that hit the server's limit and retries it", async () => {
    let fail = true
    const app = renderApp("/explore/metrics/prom?q=up&mode=table", {
      routes: {
        ...listed,
        "POST /datasources/prom/query": () =>
          fail
            ? appProblem(422, "limit_exceeded", "Too many series")
            : tableData(1),
      },
    })
    const results = await screen.findByRole("region", { name: "Results" })
    const failure = await within(results).findByRole("alert")
    expect(failure).toHaveTextContent("Too many series")
    expect(screen.getByText(/more than the server allows/)).toBeInTheDocument()
    fail = false
    await app.user.click(within(failure).getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("1 row in 0.1 s")).toBeInTheDocument()
  })

  it("opens the metric browser beside the editor", async () => {
    const app = renderApp("/explore/metrics/prom", { routes: listed })
    await screen.findByText("Write a query and press Run query")
    await app.user.click(screen.getByRole("button", { name: "Browse metrics" }))
    expect(
      screen.getByRole("button", { name: "Hide metrics" })
    ).toHaveAttribute("aria-expanded", "true")
  })

  it("opens the add-to-observation panel for a query that ran", async () => {
    const app = renderApp(
      "/explore/metrics/prom?q=up&mode=table&observation=0b6a2f4e-7c8d-4e9f-a0b1-c2d3e4f5a6b7",
      {
        routes: { ...listed, "POST /datasources/prom/query": tableData(1) },
      }
    )
    await screen.findByText("1 row in 0.1 s")
    await app.user.click(
      screen.getByRole("button", { name: "Add to observation" })
    )
    expect(await screen.findByRole("complementary")).toBeInTheDocument()
    await app.user.click(
      screen.getByRole("button", { name: "Add to dashboard" })
    )
  })
})
