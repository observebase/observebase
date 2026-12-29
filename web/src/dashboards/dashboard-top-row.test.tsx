import { act, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { renderWithProviders } from "@/test/render"
import { fakeApi } from "@/test/signed-in"

import { DashboardTopRow, type Tool } from "./dashboard-top-row"
import { useMovedTools } from "./moved-tools"
import type { Movable } from "./top-row-fit"

function screenWidth(width: number) {
  const real = window.matchMedia.bind(window)
  vi.spyOn(window, "matchMedia").mockImplementation((query) => {
    const max = /max-width:\s*(\d+)px/.exec(query)
    return Object.defineProperty(real(query), "matches", {
      value: max === null ? false : width <= Number(max[1]),
    })
  })
}

function renderRow() {
  fakeApi({})
  return renderWithProviders(
    <DashboardTopRow
      title="Checkout service"
      madeBy={null}
      versionControl={null}
      tools={[]}
    />,
    { route: { path: "/", url: "/" } }
  )
}

describe("the dashboard top row", () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it("shows the title on a wide screen", async () => {
    screenWidth(1440)
    renderRow()
    const heading = await screen.findByRole("heading", {
      name: "Checkout service",
    })
    expect(heading).not.toHaveClass("sr-only")
  })

  it("keeps the title for screen readers only on a phone, where the phone bar shows it", async () => {
    screenWidth(390)
    renderRow()
    const heading = await screen.findByRole("heading", {
      name: "Checkout service",
    })
    expect(heading).toHaveClass("sr-only")
  })
})

const room = { width: 0 }

const watching = new Set<() => void>()

class ObserverThatReportsOnStart {
  private started = false
  private readonly report: () => void

  constructor(report: () => void) {
    this.report = report
  }

  observe() {
    if (this.started) return
    this.started = true
    watching.add(this.report)
    queueMicrotask(() => {
      if (this.started) this.report()
    })
  }

  disconnect() {
    this.started = false
    watching.delete(this.report)
  }

  unobserve() {}
}

function resizeTo(available: number) {
  room.width = available
  act(() => {
    for (const report of watching) report()
  })
}

function layOut(available: number, textWidths: Record<string, number> = {}) {
  room.width = available
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(
    function (this: HTMLElement) {
      return this.tagName === "HEADER" ? room.width : 0
    }
  )
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
    function (this: Element) {
      const width = Number(
        this.getAttribute("data-width") ?? textWidths[this.textContent] ?? 0
      )
      return DOMRect.fromRect({ width, height: width > 0 ? 32 : 0 })
    }
  )
}

function MoreMenuStandIn() {
  const moved = useMovedTools()
  return (
    <>
      <button type="button" data-width={32}>
        More
      </button>
      <ul aria-label="In the More menu">
        {moved.map((tool) => (
          <li key={tool.key}>{tool.item}</li>
        ))}
      </ul>
    </>
  )
}

function movable(key: Movable, label: string, width: number): Tool {
  return {
    key,
    row: (
      <button type="button" data-width={width}>
        {label}
      </button>
    ),
    menu: label,
  }
}

const tools: Tool[] = [
  {
    key: "time",
    row: (
      <button type="button" data-width={120}>
        Time range
      </button>
    ),
  },
  {
    key: "refresh",
    row: (
      <button type="button" data-width={50}>
        Refresh now
      </button>
    ),
  },
  movable("share", "Share", 80),
  {
    key: "activity",
    row: (
      <button type="button" data-width={56}>
        Activity
      </button>
    ),
  },
  movable("proposals", "2 open proposals", 130),
  { key: "more", row: <MoreMenuStandIn /> },
]

function rowWith(available: number) {
  layOut(available)
  return (
    <DashboardTopRow
      title="Checkout service"
      madeBy={null}
      versionControl={null}
      tools={tools}
    />
  )
}

function shownWidth() {
  return screen
    .getAllByRole("button")
    .reduce(
      (sum, button) => sum + Number(button.getAttribute("data-width") ?? 0),
      0
    )
}

describe("the dashboard top row's tools", () => {
  beforeEach(() => {
    vi.stubGlobal("ResizeObserver", ObserverThatReportsOnStart)
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    watching.clear()
  })

  it("keeps every tool in the row while it fits", async () => {
    screenWidth(1440)
    fakeApi({})
    renderWithProviders(rowWith(800), { route: { path: "/", url: "/" } })
    await screen.findByRole("heading", { name: "Checkout service" })
    expect(screen.getByRole("button", { name: "Share" })).toBeVisible()
    expect(
      within(
        screen.getByRole("list", { name: "In the More menu" })
      ).queryAllByRole("listitem")
    ).toEqual([])
  })

  it("puts the Inbox bell at the far right, after More", async () => {
    screenWidth(1440)
    fakeApi({})
    renderWithProviders(rowWith(800), { route: { path: "/", url: "/" } })
    await screen.findByRole("heading", { name: "Checkout service" })
    const names = screen
      .getAllByRole("button")
      .map((button) => button.getAttribute("aria-label") ?? button.textContent)
    expect(names.slice(-2)).toEqual(["More", "Inbox"])
  })

  it("leaves a screen reader hint out of the width the tools need", async () => {
    screenWidth(1440)
    fakeApi({})
    layOut(800)
    renderWithProviders(
      <DashboardTopRow
        title="Checkout service"
        madeBy={null}
        versionControl={null}
        tools={[
          ...tools,
          {
            key: "hint",
            row: <span style={{ position: "absolute" }} data-width={400} />,
          },
        ]}
      />,
      { route: { path: "/", url: "/" } }
    )
    await screen.findByRole("heading", { name: "Checkout service" })
    expect(screen.getByRole("button", { name: "Share" })).toBeVisible()
  })

  it("moves the fewest tools into More, in the menu order, so the row does not wrap", async () => {
    screenWidth(1100)
    fakeApi({})
    const { container } = renderWithProviders(rowWith(400), {
      route: { path: "/", url: "/" },
    })
    await screen.findByRole("heading", { name: "Checkout service" })
    expect(shownWidth()).toBeLessThanOrEqual(400)
    expect(container.querySelector("header")).toHaveAttribute(
      "data-fit",
      "tight"
    )
    for (const name of [
      "Time range",
      "Refresh now",
      "Activity",
      "2 open proposals",
      "More",
    ]) {
      expect(screen.getByRole("button", { name })).toBeInTheDocument()
    }
    expect(
      within(screen.getByRole("list", { name: "In the More menu" }))
        .getAllByRole("listitem")
        .map((item) => item.textContent)
    ).toEqual(["Share"])
  })

  it("gives the tools back to the row when the room comes back", async () => {
    screenWidth(1100)
    fakeApi({})
    renderWithProviders(rowWith(250), { route: { path: "/", url: "/" } })
    await screen.findByRole("heading", { name: "Checkout service" })
    resizeTo(400)
    expect(shownWidth()).toBeLessThanOrEqual(400)
    expect(
      within(screen.getByRole("list", { name: "In the More menu" }))
        .getAllByRole("listitem")
        .map((item) => item.textContent)
    ).toEqual(["Share"])
    resizeTo(800)
    expect(screen.getByRole("button", { name: "Share" })).toBeVisible()
  })

  it("never moves the time range, Refresh, More or Activity, even with no room at all", async () => {
    screenWidth(1100)
    fakeApi({})
    renderWithProviders(rowWith(50), { route: { path: "/", url: "/" } })
    await screen.findByRole("heading", { name: "Checkout service" })
    for (const name of ["Time range", "Refresh now", "More", "Activity"]) {
      expect(screen.getByRole("button", { name })).toBeInTheDocument()
    }
    expect(
      within(screen.getByRole("list", { name: "In the More menu" }))
        .getAllByRole("listitem")
        .map((item) => item.textContent)
    ).toEqual(["Share", "2 open proposals"])
  })

  it("wraps the tools under the title at the last step, so the title never paints over them", async () => {
    screenWidth(1100)
    fakeApi({})
    const { container } = renderWithProviders(rowWith(50), {
      route: { path: "/", url: "/" },
    })
    await screen.findByRole("heading", { name: "Checkout service" })
    expect(container.querySelector("header")).toHaveClass("flex-wrap")
    expect(screen.getByRole("navigation", { name: "Breadcrumb" })).toHaveClass(
      "flex-[1_1_auto]"
    )
    resizeTo(800)
    expect(container.querySelector("header")).not.toHaveClass("flex-wrap")
    expect(screen.getByRole("navigation", { name: "Breadcrumb" })).toHaveClass(
      "flex-1"
    )
  })

  it("keeps every tool in the Controls sheet on a phone", async () => {
    screenWidth(390)
    fakeApi({})
    const { user } = renderWithProviders(rowWith(50), {
      route: { path: "/", url: "/" },
    })
    await user.click(await screen.findByRole("button", { name: "Controls" }))
    const sheet = await screen.findByRole("dialog", { name: "Controls" })
    expect(
      within(sheet).getByRole("button", { name: "Share" })
    ).toBeInTheDocument()
    expect(within(sheet).queryAllByRole("listitem")).toEqual([])
  })
})

describe("the dashboard top row's title", () => {
  beforeEach(() => {
    vi.stubGlobal("ResizeObserver", ObserverThatReportsOnStart)
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    watching.clear()
  })

  const titleWidths = {
    Dashboards: 70,
    "My Dashboards": 90,
    "Checkout service": 110,
    "2 views in 30 days": 100,
    "…": 10,
  }

  function rowAt(available: number) {
    screenWidth(1440)
    fakeApi({})
    layOut(available, titleWidths)
    return renderWithProviders(
      <DashboardTopRow
        title="Checkout service"
        folder={{ id: "f1", title: "My Dashboards" }}
        madeBy={null}
        views="2 views in 30 days"
        versionControl={<span data-width={60}>Version 3</span>}
        tools={tools}
      />,
      { route: { path: "/", url: "/" } }
    )
  }

  function movedNames() {
    return within(screen.getByRole("list", { name: "In the More menu" }))
      .queryAllByRole("listitem")
      .map((item) => item.textContent)
  }

  it("shows every part of the title while it all fits", async () => {
    const { container } = rowAt(968)
    await screen.findByRole("heading", { name: "Checkout service" })
    expect(screen.getByText("2 views in 30 days")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "My Dashboards" })).toBeVisible()
    expect(container.querySelector("header")).toHaveAttribute(
      "data-version",
      "long"
    )
  })

  it("hides the view count first", async () => {
    rowAt(868)
    await screen.findByRole("heading", { name: "Checkout service" })
    expect(screen.queryByText("2 views in 30 days")).toBeNull()
    expect(screen.getByRole("link", { name: "My Dashboards" })).toBeVisible()
    expect(movedNames()).toEqual([])
  })

  it("then folds the parent crumbs into one ellipsis that still names them", async () => {
    rowAt(768)
    await screen.findByRole("heading", { name: "Checkout service" })
    expect(screen.queryByRole("link", { name: "My Dashboards" })).toBeNull()
    expect(
      screen.getByRole("link", { name: "Dashboards / My Dashboards" })
    ).toHaveTextContent("…")
    expect(movedNames()).toEqual([])
  })

  it("measures the title whole while the views and crumbs still show, not as flex shrink squeezed it", async () => {
    layOut(868, titleWidths)
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
      function (this: Element) {
        const squeezed =
          this.tagName === "H1" && !this.classList.contains("shrink-0")
        const width = squeezed
          ? 60
          : Number(
              this.getAttribute("data-width") ??
                (titleWidths as Record<string, number>)[this.textContent] ??
                0
            )
        return DOMRect.fromRect({ width, height: width > 0 ? 32 : 0 })
      }
    )
    screenWidth(1440)
    fakeApi({})
    renderWithProviders(
      <DashboardTopRow
        title="Checkout service"
        folder={{ id: "f1", title: "My Dashboards" }}
        madeBy={null}
        views="2 views in 30 days"
        versionControl={<span data-width={60}>Version 3</span>}
        tools={tools}
      />,
      { route: { path: "/", url: "/" } }
    )
    const heading = await screen.findByRole("heading", {
      name: "Checkout service",
    })
    expect(heading).toHaveClass("shrink-0")
    expect(screen.queryByText("2 views in 30 days")).toBeNull()
  })

  it("lets the title truncate only once the version is short", async () => {
    rowAt(608)
    const heading = await screen.findByRole("heading", {
      name: "Checkout service",
    })
    expect(heading).not.toHaveClass("shrink-0")
  })

  it("shortens the version before any tool moves into More", async () => {
    const { container } = rowAt(608)
    await screen.findByRole("heading", { name: "Checkout service" })
    const header = container.querySelector("header")
    expect(header).toHaveAttribute("data-version", "short")
    expect(header).toHaveAttribute("data-fit", "tight")
    expect(movedNames()).toEqual(["Share"])
  })
})
