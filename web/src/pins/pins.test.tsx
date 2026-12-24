import { QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { pinKeys } from "@/api/keys"
import { componentSchemas } from "@/api/schema.zod.gen"
import {
  DropdownMenu,
  DropdownMenuContent,
} from "@/components/ui/dropdown-menu"
import { fixture } from "@/test/api-fixtures"
import { problem, serveApi } from "@/test/api-routes"
import { renderWithProviders, testQueryClient } from "@/test/render"

import { pinProblemText } from "./pin-problems"
import {
  DashboardsFlyoutItems,
  PinnedDashboards,
  useVisiblePins,
} from "./pinned-dashboards"
import { PinItem, PinToggle } from "./pin-toggle"
import { withPin, type Pin } from "./pins"

const one = "11111111-1111-4111-8111-111111111111"
const two = "22222222-2222-4222-8222-222222222222"

function pin(id: string, title: string): Pin {
  return {
    id,
    title,
    folder_id: "f1",
    folder_title: "Payments",
    starred_at: "2026-11-01T00:00:00Z",
  }
}

function health(id: string, kinds: string[], state = "failing") {
  return fixture(componentSchemas.HealthItem, {
    id,
    state: state as "failing",
    problems: kinds.map((kind) => ({ kind: kind as "no_data" })),
  })
}

const route = { path: "/", url: "/" }

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe("withPin", () => {
  const now = new Date("2026-12-01T00:00:00Z")
  const target = { id: two, title: "API", folder_id: "f", folder_title: "F" }

  it("puts a new pin first with the current time", () => {
    expect(withPin([pin(one, "A")], target, true, now)).toEqual([
      { ...target, starred_at: "2026-12-01T00:00:00.000Z" },
      pin(one, "A"),
    ])
  })

  it("keeps an existing pin where it is", () => {
    const items = [pin(one, "A"), pin(two, "API")]
    expect(withPin(items, target, true, now)).toEqual(items)
  })

  it("drops the target when unpinning", () => {
    expect(
      withPin([pin(one, "A"), pin(two, "API")], target, false, now)
    ).toEqual([pin(one, "A")])
  })
})

describe("pinProblemText", () => {
  it.each([
    [undefined, null],
    [health(one, [], "healthy"), null],
    [health(one, ["unopened"]), null],
    [health(one, ["no_data"]), "1 problem"],
    [health(one, ["no_data", "query_failed"]), "2 problems"],
    [health(one, ["no_data", "duplicate_title"], "outdated"), "1 problem"],
  ])("counts the problems a reader can act on", (item, text) => {
    expect(pinProblemText(item)).toBe(text)
  })
})

describe("PinToggle", () => {
  function serveDashboard(initial: Pin[]) {
    let pins = initial
    return serveApi({
      "GET /stars": () => ({ items: pins }),
      [`GET /dashboards/${one}`]: {
        dashboard: {
          id: one,
          title: "Checkout",
          folder: { id: "f1", title: "Payments" },
        },
      },
      [`PUT /dashboards/${one}/star`]: () => {
        pins = [pin(one, "Checkout")]
        return null
      },
      [`DELETE /dashboards/${one}/star`]: problem(500, "internal"),
    })
  }

  it("pins the dashboard with its folder and shows it pinned at once", async () => {
    const api = serveDashboard([])
    const { user, queryClient } = renderWithProviders(
      <PinToggle dashboardId={one} />
    )
    const button = await screen.findByRole("button", { name: "Pin to sidebar" })
    await waitFor(() => expect(button).toBeEnabled())
    await user.click(button)
    expect(
      await screen.findByRole("button", { name: "Unpin from sidebar" })
    ).toHaveAttribute("aria-pressed", "true")
    await waitFor(() =>
      expect(api.calls("PUT", `/dashboards/${one}/star`)).toHaveLength(1)
    )
    expect(queryClient.getQueryData<Pin[]>(pinKeys.list())?.[0]).toMatchObject({
      id: one,
      title: "Checkout",
      folder_id: "f1",
      folder_title: "Payments",
    })
  })

  it("pins the dashboard from the More menu when the row has no room for it", async () => {
    const api = serveDashboard([])
    const { user } = renderWithProviders(
      <DropdownMenu open>
        <DropdownMenuContent>
          <PinItem dashboardId={one} />
        </DropdownMenuContent>
      </DropdownMenu>
    )
    const item = await screen.findByRole("menuitem", { name: "Pin to sidebar" })
    await waitFor(() => expect(item).not.toHaveAttribute("aria-disabled"))
    await user.click(item)
    await waitFor(() =>
      expect(api.calls("PUT", `/dashboards/${one}/star`)).toHaveLength(1)
    )
  })

  it("restores the pin and says so when unpinning fails", async () => {
    serveDashboard([pin(one, "Checkout")])
    const { user, queryClient } = renderWithProviders(
      <PinToggle dashboardId={one} />
    )
    const button = await screen.findByRole("button", {
      name: "Unpin from sidebar",
    })
    await waitFor(() => expect(button).toBeEnabled())
    await user.click(button)
    await waitFor(() =>
      expect(queryClient.getQueryData<Pin[]>(pinKeys.list())).toHaveLength(1)
    )
  })
})

describe("PinnedDashboards", () => {
  it("lists pins with their problems and marks the open dashboard", async () => {
    serveApi({
      "GET /dashboard-health": { dashboards: [health(two, ["no_data"])] },
    })
    const onToggle = vi.fn()
    const { user } = renderWithProviders(
      <PinnedDashboards
        pins={[pin(one, "Checkout"), pin(two, "API")]}
        more
        expanded={false}
        onToggle={onToggle}
        currentId={one}
      />,
      { route }
    )
    const list = await screen.findByRole("list", { name: "Pinned dashboards" })
    expect(list).toBeInTheDocument()
    expect(screen.getByRole("link", { name: /Checkout/ })).toHaveAttribute(
      "aria-current",
      "page"
    )
    expect(await screen.findByText("1 problem")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: /API/ })).toHaveAttribute(
      "title",
      "API, 1 problem"
    )
    await user.click(screen.getByRole("button", { name: "Show all pins" }))
    expect(onToggle).toHaveBeenCalledOnce()
  })

  it("offers to show fewer once expanded", async () => {
    serveApi({ "GET /dashboard-health": { dashboards: [] } })
    renderWithProviders(
      <PinnedDashboards
        pins={[pin(one, "Checkout")]}
        more
        expanded
        onToggle={() => {}}
        currentId={null}
      />,
      { route }
    )
    expect(
      await screen.findByRole("button", { name: "Show fewer pins" })
    ).toHaveAttribute("aria-expanded", "true")
  })

  it("renders nothing without pins and a skeleton while loading", () => {
    localStorage.setItem("observebase-sidebar-rows", '{"pins":2}')
    const { container } = renderWithProviders(
      <PinnedDashboards
        pins={[]}
        more={false}
        expanded={false}
        onToggle={() => {}}
        currentId={null}
      />
    )
    expect(container).toBeEmptyDOMElement()
    renderWithProviders(
      <PinnedDashboards
        pins={[]}
        more={false}
        expanded={false}
        onToggle={() => {}}
        currentId={null}
        pending
      />
    )
    expect(screen.queryByRole("list")).not.toBeInTheDocument()
  })
})

describe("DashboardsFlyoutItems", () => {
  it("lists the pinned dashboards under the Dashboards link", async () => {
    serveApi({
      "GET /stars": { items: [pin(one, "Checkout")] },
      "GET /dashboard-health": { dashboards: [health(one, ["query_failed"])] },
    })
    renderWithProviders(
      <DropdownMenu open>
        <DropdownMenuContent>
          <DashboardsFlyoutItems />
        </DropdownMenuContent>
      </DropdownMenu>,
      { route }
    )
    const item = await screen.findByRole("menuitem", { name: /Checkout/ })
    await waitFor(() =>
      expect(item).toHaveAttribute("title", "Checkout, 1 problem")
    )
    expect(
      screen.getByRole("menuitem", { name: "Dashboards" })
    ).toBeInTheDocument()
    expect(screen.getByText("Pinned")).toBeInTheDocument()
  })
})

describe("useVisiblePins", () => {
  it("shows ten pins until expanded", async () => {
    const pins = Array.from({ length: 12 }, (_, index) =>
      pin(
        `00000000-0000-4000-8000-0000000000${String(index).padStart(2, "0")}`,
        `D${index}`
      )
    )
    serveApi({ "GET /stars": { items: pins } })
    const { result } = renderHook(() => useVisiblePins(), {
      wrapper: ({ children }) => (
        <QueryClientProvider client={testQueryClient()}>
          {children}
        </QueryClientProvider>
      ),
    })
    await waitFor(() => expect(result.current.pending).toBe(false))
    expect(result.current.pins).toHaveLength(10)
    expect(result.current.more).toBe(true)
    act(() => result.current.onToggle())
    expect(result.current.pins).toHaveLength(12)
    expect(result.current.expanded).toBe(true)
  })
})
