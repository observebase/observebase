import { screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { WireFrame } from "@/dashboards/queries"
import type { DatasourceStatus } from "@/datasources/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  appEditor,
  appProblem,
  renderApp,
  type AppRoutes,
} from "@/test/app-router"
import { frame, num, other, str, t0 } from "@/test/panel-frames"
import { panelData, stubLayout } from "@/test/panel-render"
import { pageOf } from "@/test/paged"
import { pickAction } from "@/test/menus"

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
const jaeger = status({ uid: "jaeger", type: "jaeger", name: "Jaeger" })
const loki = status({
  uid: "loki",
  type: "loki",
  name: "Loki",
  trace_search: false,
})
const search = status({
  uid: "es",
  type: "elasticsearch",
  name: "Search",
  trace_search: false,
})

const traceId = "0af7651916cd43dd8448eb211c80319c"

const spanIds: Record<string, string> = {
  root: "1".padStart(16, "0"),
  auth: "2".padStart(16, "0"),
  query: "3".padStart(16, "0"),
}

function spanId(name: string): string {
  return spanIds[name] ?? name.replace("db", "").padStart(16, "d")
}

function spans(extra: string[] = []): WireFrame {
  const ids = ["root", "auth", "query", ...extra]
  const parent = (id: string) =>
    id === "root"
      ? null
      : id === "auth" || id === "query"
        ? spanId("root")
        : spanId("query")
  return frame([
    str(
      "traceID",
      ids.map(() => traceId)
    ),
    str("spanID", ids.map(spanId)),
    str("parentSpanID", ids.map(parent)),
    str(
      "operationName",
      ids.map((id) => (id.startsWith("db") ? "SELECT" : id))
    ),
    str(
      "serviceName",
      ids.map((id) =>
        id === "root" ? "frontend" : id === "auth" ? "auth" : "db"
      )
    ),
    num(
      "startTime",
      ids.map((_, index) => t0 + index * 5)
    ),
    num(
      "duration",
      ids.map((id, index) => (id === "root" ? 200 : 10 + index))
    ),
    str(
      "statusCode",
      ids.map((id) => (id === "auth" ? "2" : "0"))
    ),
    str(
      "statusMessage",
      ids.map((id) => (id === "auth" ? "denied" : ""))
    ),
    str(
      "spanKind",
      ids.map(() => "server")
    ),
    other(
      "tags",
      ids.map((id) => [{ key: "http.route", value: `/${id}` }])
    ),
  ])
}

const logLines = panelData([
  frame([
    { name: "Time", type: "time", values: [t0 + 2, t0 + 1] },
    {
      name: "Line",
      type: "string",
      values: ["token refused", "checking token"],
    },
  ]),
])

function openTrace(url: string, routes: AppRoutes = {}) {
  return renderApp(url, {
    principal: appEditor,
    routes: {
      "GET /datasources": pageOf("datasources", [tempo, jaeger, loki, search]),
      [`GET /datasources/tempo/traces/${traceId}`]: panelData([spans()]),
      [`GET /datasources/jaeger/traces/${traceId}`]: panelData([spans()]),
      "POST /datasources/loki/trace-logs": logLines,
      "POST /datasources/es/trace-logs": logLines,
      ...routes,
    },
  })
}

beforeEach(() => {
  stubLayout(1200, 800)
})

afterEach(() => {
  toast.dismiss()
  vi.restoreAllMocks()
  localStorage.clear()
})

describe("trace page", () => {
  it("refuses an address that is not a trace id", async () => {
    openTrace("/t/nope")
    expect(
      await screen.findByText(/This is not a trace id/)
    ).toBeInTheDocument()
  })

  it("says when no traces datasource is configured", async () => {
    openTrace(`/t/${traceId}`, {
      "GET /datasources": pageOf("datasources", [loki]),
    })
    expect(
      await screen.findByText(/^No traces datasource is configured/)
    ).toBeInTheDocument()
    expect(screen.getByText("Only an Admin can add one.")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Search traces" })).toHaveAttribute(
      "href",
      "/traces"
    )
  })

  it("asks which source holds the trace when the address names none", async () => {
    const { user, router } = openTrace(`/t/${traceId}`, {
      "GET /datasources": pageOf("datasources", [tempo, jaeger]),
    })
    expect(
      await screen.findByText("Which source holds this trace?")
    ).toBeInTheDocument()
    expect(
      screen.queryByText(/^No traces datasource is configured/)
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Jaeger" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ ds: "jaeger" })
    )
  })

  it("shows the trace's summary, services and span tree", async () => {
    openTrace(`/t/${traceId}?ds=tempo`)
    expect(
      await screen.findByRole("heading", { name: "frontend root" })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("toolbar", { name: "Trace tools" })
    ).toBeInTheDocument()
    const tree = await screen.findByRole("tree")
    expect(within(tree).getAllByRole("treeitem")).toHaveLength(3)
    expect(screen.getByRole("button", { name: /^auth\s*1/ })).toHaveAttribute(
      "aria-pressed",
      "true"
    )
    expect(document.title).toBe("frontend root - Trace - Observebase")
  })

  it("finds spans, turns on the critical path and dims a service", async () => {
    const { user, router } = openTrace(`/t/${traceId}?ds=tempo`)
    await screen.findByRole("tree")
    await user.type(
      screen.getByRole("searchbox", {
        name: "Find spans by name, service or attribute value",
      }),
      "auth"
    )
    await user.click(screen.getByRole("button", { name: "Next match" }))
    await waitFor(() =>
      expect(router.state.location.search).toHaveProperty(
        "span",
        spanId("auth")
      )
    )
    expect(
      await screen.findByRole("complementary", { name: "auth" })
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Previous match" }))

    await user.click(screen.getByRole("button", { name: "Critical path" }))
    expect(
      screen.getByText(/^Critical path on: \d+ outlined spans/)
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Errors only" }))
    expect(screen.getByRole("button", { name: "Errors only" })).toHaveAttribute(
      "aria-pressed",
      "true"
    )
    await user.click(screen.getByRole("button", { name: /^db\s*1/ }))
    expect(screen.getByRole("button", { name: /^db\s*1/ })).toHaveAttribute(
      "aria-pressed",
      "false"
    )
    await user.click(screen.getByRole("button", { name: "Collapse all" }))
    await user.click(screen.getByRole("button", { name: "Expand all" }))
  })

  it("previews a span's logs and opens the whole trace's logs", async () => {
    const { user, sent } = openTrace(
      `/t/${traceId}?ds=tempo&span=${spanId("auth")}`
    )
    const details = within(
      await screen.findByRole("complementary", { name: "auth" })
    )
    expect(await details.findByText("token refused")).toBeInTheDocument()
    expect(details.getByRole("link", { name: "Open in Logs" })).toHaveAttribute(
      "href",
      expect.stringContaining("/logs/loki")
    )
    expect(sent("POST", "/datasources/loki/trace-logs")[0]?.body).toMatchObject(
      { trace_id: traceId, span_id: spanId("auth"), service: "auth" }
    )

    await user.click(
      screen.getByRole("button", { name: "Logs for this trace" })
    )
    const logs = within(
      await screen.findByRole("complementary", { name: "Logs for this trace" })
    )
    expect(
      await logs.findByRole("heading", { name: /Logs for this trace\s*2$/ })
    ).toBeInTheDocument()
  })

  it("lets the reader pick another logs source and offers the whole trace when a span has none", async () => {
    const { user } = openTrace(
      `/t/${traceId}?ds=jaeger&span=${spanId("query")}`,
      {
        "POST /datasources/loki/trace-logs": panelData([]),
      }
    )
    const details = within(
      await screen.findByRole("complementary", { name: "query" })
    )
    expect(
      await details.findByText("No log lines for this span.")
    ).toBeInTheDocument()
    await user.click(details.getByRole("combobox"))
    await user.click(await screen.findByRole("option", { name: /Search/ }))
    await waitFor(() =>
      expect(localStorage.getItem("observebase-trace-logs-datasource")).toBe(
        "es"
      )
    )
  })

  it("says when a trace has no spans in the range and widens it", async () => {
    const { user, router } = openTrace(`/t/${traceId}?ds=tempo`, {
      [`GET /datasources/tempo/traces/${traceId}`]: appProblem(
        404,
        "not_found"
      ),
    })
    expect(
      await screen.findByText(/^No spans for this trace in Tempo in/)
    ).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Search Tempo" })).toHaveAttribute(
      "href",
      "/traces/tempo"
    )
    expect(screen.getByRole("button", { name: "Try Jaeger" })).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Last 7 days" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        from: "now-7d",
        to: "now",
      })
    )
  })

  it("offers a retry when the trace cannot load", async () => {
    let fail = true
    const { user } = openTrace(`/t/${traceId}?ds=tempo`, {
      [`GET /datasources/tempo/traces/${traceId}`]: () =>
        fail ? appProblem(500, "internal", "tempo down") : panelData([spans()]),
    })
    await user.click(
      await screen.findByRole("button", { name: "Retry" }, { timeout: 8000 })
    )
    fail = false
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByRole("tree")).toBeInTheDocument()
  })

  it("warns about a cut or folded trace", async () => {
    const folded = Array.from(
      { length: 60 },
      (_, index) => `db${String(index)}`
    )
    openTrace(`/t/${traceId}?ds=tempo`, {
      [`GET /datasources/tempo/traces/${traceId}`]: panelData([spans(folded)], {
        truncated: true,
        rows: 63,
        rows_total: 900,
        partial: true,
      }),
    })
    expect(
      await screen.findByText(/^This trace has 900 spans\. The first 63/)
    ).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Critical path" })).toBeDisabled()
  })

  it("downloads the trace as JSON", async () => {
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(() => undefined)
    vi.stubGlobal(
      "URL",
      Object.assign(URL, {
        createObjectURL: () => "blob:trace",
        revokeObjectURL: () => undefined,
      })
    )
    const { user } = openTrace(`/t/${traceId}?ds=tempo`)
    await screen.findByRole("tree")
    await pickAction(user, "Download JSON")
    expect(click).toHaveBeenCalled()
  })
})
