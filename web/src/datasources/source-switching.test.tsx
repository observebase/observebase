import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import {
  appEditor,
  appProblem,
  renderApp,
  type AppRoutes,
} from "@/test/app-router"
import { pageOf } from "@/test/paged"

import { useSourceMemory } from "./datasource-memory"

const sources = [
  { uid: "loki", type: "loki", name: "Loki" },
  { uid: "es", type: "elasticsearch", name: "Elastic" },
  { uid: "os", type: "opensearch", name: "Open" },
  { uid: "tempo", type: "tempo", name: "Tempo", trace_search: true },
  { uid: "tempo2", type: "tempo", name: "Second", trace_search: true },
  { uid: "jaeger", type: "jaeger", name: "Jaeger", trace_search: true },
].map((source) =>
  fixture(componentSchemas.DatasourceStatus, {
    source: "file",
    healthy: true,
    health_state: "healthy",
    audience: "everyone",
    ...source,
  })
)

function open(path: string, routes: AppRoutes = {}) {
  return renderApp(path, {
    principal: appEditor,
    routes: { "GET /datasources": pageOf("datasources", sources), ...routes },
  })
}

function location(app: ReturnType<typeof open>) {
  const { pathname } = app.router.state.location
  const search: unknown = app.router.state.location.search
  return { pathname, search }
}

function screenWidth(width: number) {
  const real = window.matchMedia.bind(window)
  vi.spyOn(window, "matchMedia").mockImplementation((query) => {
    const max = /max-width:\s*(\d+)px/.exec(query)
    return Object.defineProperty(real(query), "matches", {
      value: max === null ? false : width <= Number(max[1]),
    })
  })
}

function searchOf(link: HTMLElement) {
  const href = link.getAttribute("href") ?? ""
  const { searchParams } = new URL(href, "http://localhost")
  return Object.fromEntries(searchParams)
}

async function sidebarLink(list: string, name: string) {
  const sources = within(await screen.findByRole("list", { name: list }))
  return sources.findByRole("link", { name })
}

afterEach(() => {
  localStorage.clear()
  useSourceMemory.setState(useSourceMemory.getInitialState())
  vi.restoreAllMocks()
})

describe("switching to another source", () => {
  beforeEach(() => screenWidth(1400))

  it("keeps a TraceQL query only for another Tempo", async () => {
    const q = "{ status = error }"
    open(
      `/traces/tempo?${new URLSearchParams({ q, from: "now-3h", to: "now" }).toString()}`
    )
    expect(
      searchOf(await sidebarLink("Trace sources", "Second"))
    ).toMatchObject({ q })
    const jaeger = searchOf(await sidebarLink("Trace sources", "Jaeger"))
    expect(jaeger).not.toHaveProperty("q")
    expect(jaeger).toMatchObject({ from: "now-3h", to: "now" })
  })

  it("keeps the fields of a trace search on any source", async () => {
    open("/traces/tempo?service=api&page=2")
    const jaeger = searchOf(await sidebarLink("Trace sources", "Jaeger"))
    expect(jaeger).toMatchObject({ service: "api" })
    expect(jaeger).not.toHaveProperty("page")
  })

  it("keeps KQL between search clusters and drops it for LogQL", async () => {
    open("/logs/es?q=status:500")
    expect(searchOf(await sidebarLink("Log sources", "Open"))).toMatchObject({
      q: "status:500",
    })
    expect(
      searchOf(await sidebarLink("Log sources", "Loki"))
    ).not.toHaveProperty("q")
  })

  it("keeps only the range between logs and traces", async () => {
    open("/traces/tempo?service=api&from=now-3h&to=now")
    expect(searchOf(await sidebarLink("Log sources", "Loki"))).toEqual({
      from: "now-3h",
      to: "now",
    })
  })
})

describe("switching source on a phone", () => {
  it("opens the sources from the title and closes on a pick", async () => {
    screenWidth(600)
    const app = open("/logs/es?q=status:500")
    await app.user.click(
      await screen.findByRole("button", {
        name: "Logs in Elastic, KQL. Switch log source",
      })
    )
    const sheet = within(
      await screen.findByRole("dialog", { name: "Log sources" })
    )
    expect(sheet.getByRole("link", { name: "Elastic" })).toHaveAttribute(
      "aria-current",
      "page"
    )
    await app.user.click(sheet.getByRole("link", { name: "Open" }))
    await waitFor(() =>
      expect(location(app)).toEqual({
        pathname: "/logs/os",
        search: { q: "status:500" },
      })
    )
    await waitFor(() =>
      expect(
        screen.queryByRole("dialog", { name: "Log sources" })
      ).not.toBeInTheDocument()
    )
  })
})

describe("an address with a search and no source", () => {
  it("opens the source used last with the search", async () => {
    useSourceMemory.getState().remember("logs", "os")
    const app = open("/logs?q=status:500")
    await waitFor(() =>
      expect(location(app)).toEqual({
        pathname: "/logs/os",
        search: { q: "status:500" },
      })
    )
  })

  it("opens Tempo for traces when none was used", async () => {
    const app = open("/traces?service=api")
    await waitFor(() =>
      expect(location(app).pathname).toMatch(/^\/traces\/tempo/)
    )
    expect(location(app).search).toEqual({ service: "api" })
  })

  it("stays on the list when the sources cannot load", async () => {
    const app = open("/logs?q=a", {
      "GET /datasources": () => appProblem(500, "internal"),
    })
    await screen.findByRole("navigation", { name: "Main" })
    expect(location(app).pathname).toBe("/logs")
  })
})
