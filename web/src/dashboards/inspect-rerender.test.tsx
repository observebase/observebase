import { act, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { Dashboard } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  renderRoute,
  session,
} from "@/test/dashboard-app"

const renders = vi.hoisted(() => ({ page: 0, grid: 0 }))

vi.mock("./use-variables", async (load) => {
  const actual = await load<typeof import("./use-variables")>()
  return {
    useVariables: (...args: Parameters<typeof actual.useVariables>) => {
      renders.page += 1
      return actual.useVariables(...args)
    },
  }
})

vi.mock("react-grid-layout", async (load) => {
  const actual = await load<typeof import("react-grid-layout")>()
  return {
    ...actual,
    useContainerWidth: (
      ...args: Parameters<typeof actual.useContainerWidth>
    ) => {
      renders.grid += 1
      return actual.useContainerWidth(...args)
    },
  }
})

const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: ["s1", "s2"].map((id, index) => ({
    id,
    type: "stat",
    title: `Panel ${id}`,
    gridPos: { x: 0, y: index * 4, w: 12, h: 4 },
    datasource: "ch",
    queries: [{ query: "SELECT 1" }],
  })),
}

let value = 0

let saved = { version: 3, spec }

function open(url: string) {
  value = 0
  saved = { version: 3, spec }
  fakeServer({
    "GET /auth/session": session("editor"),
    "GET /dashboards/{id}": () =>
      envelopeFixture(saved.spec, { role: "editor", version: saved.version }),
    "GET /dashboards/{id}/versions/{v}/panels/{p}/data": (_, params) => {
      value += 1
      return {
        frames: [
          {
            fields: [
              { name: "v", type: "number", values: [100 + value] },
              {
                name: "from",
                type: "string",
                values: [`rows of ${params[0]} ${params[2]}`],
              },
            ],
          },
        ],
      }
    },
  })
  return renderRoute(url)
}

type App = ReturnType<typeof open>

const inspectPane = () => screen.getByRole("complementary", { name: "Inspect" })

async function settled(app: App) {
  await waitFor(() => expect(app.queryClient.isFetching()).toBe(0))
  await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
}

async function refresh(app: App) {
  await act(() =>
    app.queryClient.invalidateQueries({
      predicate: ({ queryKey }) => JSON.stringify(queryKey).includes("s1"),
    })
  )
  await settled(app)
}

beforeEach(() => {
  renders.page = 0
  renders.grid = 0
})

describe("new data for the inspected panel", () => {
  it("reaches the panel and the pane without rendering the page or the grid", async () => {
    const app = open("/d/dash1/checkout?inspect=s1")
    await screen.findByRole("heading", { name: /Inspect/ })
    await settled(app)
    const before = { ...renders }
    const shown = String(100 + value + 1)

    await refresh(app)

    await waitFor(() => {
      expect(within(inspectPane()).getByText(shown)).toBeInTheDocument()
      expect(screen.getAllByText(shown).length).toBeGreaterThan(1)
    })
    expect({
      page: renders.page - before.page,
      grid: renders.grid - before.grid,
    }).toEqual({ page: 0, grid: 0 })
  })
})

describe("a page change the grid does not show", () => {
  it("leaves the grid alone", async () => {
    const app = open("/d/dash1/checkout?inspect=s1")
    await screen.findByRole("heading", { name: /Inspect/ })
    await settled(app)
    const before = { ...renders }

    await app.user.click(screen.getByRole("tab", { name: "Stats" }))
    await settled(app)

    expect(renders.page).toBeGreaterThan(before.page)
    expect(renders.grid - before.grid).toBe(0)
  })
})

describe("the inspect pane", () => {
  it("follows the address to another panel, closes and opens again", async () => {
    const app = open("/d/dash1/checkout?inspect=s1")
    await screen.findByRole("heading", { name: /Inspect/ })
    const rows = (panel: string) =>
      within(inspectPane()).queryByText(`rows of dash1 ${panel}`)
    const go = (inspect: string) =>
      act(() => app.router.navigate({ to: ".", search: { inspect } }))
    await waitFor(() => expect(rows("s1")).toBeInTheDocument())

    await go("s2")
    await waitFor(() => expect(rows("s2")).toBeInTheDocument())
    expect(rows("s1")).not.toBeInTheDocument()

    await app.user.click(screen.getByRole("button", { name: "Close panel" }))
    await waitFor(() =>
      expect(
        screen.queryByRole("complementary", { name: "Inspect" })
      ).not.toBeInTheDocument()
    )

    await go("s1")
    await waitFor(() => expect(rows("s1")).toBeInTheDocument())
  })

  it("never shows another dashboard's panel with the same id", async () => {
    const app = open("/d/dash1/checkout?inspect=s1")
    await screen.findByRole("heading", { name: /Inspect/ })
    const rows = (dashboard: string) =>
      within(inspectPane()).queryByText(`rows of ${dashboard} s1`)
    const go = (dashboardId: string) =>
      act(() =>
        app.router.navigate({
          to: "/d/$dashboardId/{-$slug}",
          params: { dashboardId, slug: "checkout" },
          search: { inspect: "s1" },
        })
      )
    await waitFor(() => expect(rows("dash1")).toBeInTheDocument())

    await go("dash2")
    await waitFor(() => expect(rows("dash2")).toBeInTheDocument())
    expect(rows("dash1")).not.toBeInTheDocument()

    await go("dash1")
    await waitFor(() => expect(rows("dash1")).toBeInTheDocument())
    expect(rows("dash2")).not.toBeInTheDocument()
  })

  it("closes when the inspected panel is deleted", async () => {
    const app = open("/d/dash1/checkout?inspect=s1")
    await screen.findByRole("heading", { name: /Inspect/ })
    await settled(app)

    saved = {
      version: 4,
      spec: { ...spec, panels: spec.panels.slice(1) },
    }
    await act(() => app.queryClient.invalidateQueries())

    await waitFor(() => {
      expect(app.router.state.location.search).not.toHaveProperty("inspect")
      expect(
        screen.queryByRole("complementary", { name: "Inspect" })
      ).not.toBeInTheDocument()
    })
  })
})
