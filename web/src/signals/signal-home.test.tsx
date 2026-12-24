import { screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { composerFrameClass } from "@/conversation/composer-parts"
import { useSourceMemory } from "@/datasources/datasource-memory"
import type { DatasourceStatus } from "@/datasources/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  appAdmin,
  appViewer,
  renderApp,
  type AppRoutes,
} from "@/test/app-router"
import { pageOf } from "@/test/paged"

import { dockRows } from "./query-box"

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
const tempo = status({
  uid: "tempo",
  type: "tempo",
  name: "Tempo",
  trace_search: true,
})
const jaeger = status({
  uid: "jaeger",
  type: "jaeger",
  name: "Jaeger",
  trace_search: true,
})
const prom = status({ uid: "prom", type: "prometheus", name: "Prom" })
const all = [loki, tempo, jaeger, prom]

const meOn = fixture(componentSchemas.Me, {
  id: appAdmin.id,
  name: appAdmin.name,
  role: "admin",
  builtin_agent: true,
  studio: true,
})

const meOff = { ...meOn, builtin_agent: false, studio: false }

function home(url: string, routes: AppRoutes = {}, principal = appAdmin) {
  return renderApp(url, {
    principal,
    routes: {
      "GET /me": meOn,
      "GET /datasources": pageOf("datasources", all),
      "GET /saved-searches": {
        saved_searches: [],
        next_cursor: null,
        total_count: 0,
      },
      ...routes,
    },
  })
}

afterEach(() => {
  localStorage.clear()
  useSourceMemory.setState({ logs: [], traces: [], metrics: [] })
})

describe("signal homes", () => {
  it.each([
    ["/logs", "What do you want to find in logs?"],
    ["/traces", "What do you want to find in traces?"],
    ["/explore/metrics", "What do you want to see in metrics?"],
  ])("shows the home at %s", async (url, heading) => {
    home(url)
    expect(
      await screen.findByRole("heading", { name: heading })
    ).toBeInTheDocument()
  })

  it("docks the composer with a context chip on the signal's sources", async () => {
    home("/logs", {
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    })
    const field = await screen.findByPlaceholderText(
      "Search or ask about your logs"
    )
    expect(field.closest("form")).toHaveClass(...composerFrameClass.split(" "))
    expect(field).toHaveAttribute("rows", String(dockRows))
    expect(screen.getByText("All log sources")).toBeInTheDocument()
  })

  it("replaces the composer with a query box of the same frame and size when the agent is off", async () => {
    home("/logs", { "GET /me": meOff })
    const run = await screen.findByRole("button", { name: "Run query" })
    const box = run.closest("form")
    expect(box).toHaveClass(...composerFrameClass.split(" "))
    expect(screen.getByLabelText("Query")).toHaveAttribute(
      "rows",
      String(dockRows)
    )
    expect(
      screen.queryByPlaceholderText("Search or ask about your logs")
    ).toBeNull()
  })
})

describe("the signal composer", () => {
  const agent = {
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /models": fixture(componentSchemas.ModelCatalogue, {
      default_model: "anthropic/m1",
      models: [
        fixture(componentSchemas.ModelEntry, {
          id: "anthropic/m1",
          provider: "anthropic",
          model: "m1",
          label: "M1",
          efforts: [],
          default_effort: null,
          priced: true,
        }),
      ],
    }),
    "GET /chats": { chats: [], next_cursor: null },
    "POST /runs": {
      request: fixture(componentSchemas.AgentRequest, {
        id: "r9",
        status: "queued",
      }),
    },
  }

  it("searches by default and sends the signal in the scope of the new chat", async () => {
    const { user, sent } = home("/logs", agent)
    const field = await screen.findByPlaceholderText(
      "Search or ask about your logs"
    )
    expect(
      screen.getByRole("combobox", { name: "Search or ask" })
    ).toHaveTextContent("Search")
    await waitFor(() => expect(field).not.toBeDisabled())
    await user.click(field)
    await user.keyboard("checkout timeouts{Enter}")
    await waitFor(() => expect(sent("POST", "/runs")).toHaveLength(1))
    expect(sent("POST", "/runs")[0]?.body).toMatchObject({
      prompt: "checkout timeouts",
      kind: "search",
      signal: "logs",
    })
  }, 20000)

  it("sends no signal once the context chip is removed", async () => {
    const { user, sent } = home("/traces", agent)
    await screen.findByPlaceholderText("Search or ask about your traces")
    await user.click(
      screen.getByRole("button", { name: "Remove All trace sources" })
    )
    expect(screen.queryByText("All trace sources")).toBeNull()
    await user.click(
      screen.getByPlaceholderText("Search or ask about your traces")
    )
    await user.keyboard("what is the p99 latency of checkout{Enter}")
    await waitFor(() => expect(sent("POST", "/runs")).toHaveLength(1))
    expect(sent("POST", "/runs")[0]?.body).toMatchObject({ kind: "auto" })
    expect(sent("POST", "/runs")[0]?.body).not.toHaveProperty("signal")
  }, 20000)
})

describe("explore entry addresses", () => {
  it.each([
    ["/logs?q=error", "/logs/loki", "error"],
    ["/traces?q=%7B%7D", "/traces/tempo", "{}"],
  ])("opens %s at %s", async (url, path, query) => {
    const { router } = home(url)
    await expect.poll(() => router.state.location.pathname).toBe(path)
    expect((router.state.location.search as { q?: string }).q).toBe(query)
  })

  it("opens the recently used source when the address carries a search", async () => {
    useSourceMemory.getState().remember("traces", "jaeger")
    const { router } = home("/traces?q=x")
    await expect
      .poll(() => router.state.location.pathname)
      .toBe("/traces/jaeger")
  })

  it("stays on the home when no source fits", async () => {
    const { router } = home("/explore/metrics?q=up", {
      "GET /datasources": pageOf("datasources", [loki]),
    })
    expect(await screen.findByText("No metric sources")).toBeInTheDocument()
    expect(router.state.location.pathname).toBe("/explore/metrics")
    expect(
      screen.getByRole("button", { name: "Add a source" })
    ).toBeInTheDocument()
    expect(screen.queryByText("Only an Admin can add one.")).toBeNull()
  })

  it("tells a Viewer who can add a source when none fits", async () => {
    home(
      "/explore/metrics",
      { "GET /datasources": pageOf("datasources", [loki]) },
      appViewer
    )
    expect(await screen.findByText("No metric sources")).toBeInTheDocument()
    expect(screen.getByText("Only an Admin can add one.")).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Add a source" })).toBeNull()
  })
})
