import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { FakeEventSource } from "@/test/fake-event-source"
import { must } from "@/test/must"
import { screenWidth } from "@/test/screen-width"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"

import { usePaletteStore } from "./palette-store"
import { useSidebarStore } from "./sidebar-store"
import { pageOf } from "@/test/paged"

const loki = fixture(componentSchemas.DatasourceStatus, {
  uid: "loki",
  name: "Loki",
  type: "loki",
})
const tempo = fixture(componentSchemas.DatasourceStatus, {
  uid: "tempo",
  name: "Tempo",
  type: "tempo",
  trace_search: true,
})

const observation = fixture(componentSchemas.Observation, {
  id: "0a1b2c3d-0000-4000-8000-0000000000b1",
  title: "Checkout slow since deploy",
  state: "open",
})

const dashboard = fixture(componentSchemas.DashboardListItem, {
  id: "0a1b2c3d-0000-4000-8000-0000000000d1",
  title: "Checkout overview",
})

const moreLogs = Array.from({ length: 5 }, (_, index) =>
  fixture(componentSchemas.DatasourceStatus, {
    uid: `loki-${index}`,
    name: `Loki ${index}`,
    type: "loki",
  })
)
const jaeger = fixture(componentSchemas.DatasourceStatus, {
  uid: "jaeger",
  name: "Jaeger",
  type: "jaeger",
  trace_search: true,
})

const workspace: Routes = {
  "GET /datasources": pageOf("datasources", [loki, ...moreLogs, tempo, jaeger]),
  "GET /observations": {
    observations: [observation],
    next_cursor: "more",
    total_count: 1,
  },
  "GET /stars": {
    items: [
      {
        id: dashboard.id,
        title: "Checkout overview",
        folder_id: "0a1b2c3d-0000-4000-8000-0000000000f1",
        folder_title: "Payments",
        starred_at: "2026-12-01T10:00:00Z",
      },
    ],
  },
  "GET /dashboards": { dashboards: [dashboard], next_cursor: null },
}

function signingOut(answer: unknown = null): Routes {
  let signedIn = true
  return {
    "POST /auth/logout": () => {
      signedIn = answer !== null
      return answer
    },
    "GET /auth/session": () =>
      signedIn
        ? { authenticated: true, principal: asRole("admin") }
        : { authenticated: false },
  }
}

function app(
  url = "/agents",
  routes: Routes = {},
  role: "admin" | "viewer" = "admin"
) {
  return renderApp(url, {
    principal: asRole(role),
    routes: { ...workspace, ...routes },
  })
}

async function mainNav() {
  const nav = await screen.findByRole("navigation", { name: "Main" })
  await within(nav).findByRole("link", { name: "Home" })
  return nav
}

beforeEach(() => {
  useSidebarStore.setState({
    closed: [],
    collapsed: false,
    peeking: false,
    peekOpened: [],
    width: 248,
  })
  usePaletteStore.setState({ open: false })
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  localStorage.clear()
})

describe("the signed-in layout", () => {
  it("asks for agent info before any page needs it", async () => {
    const api = app("/preferences")
    await mainNav()
    expect(api.calls("GET", "/agent")).toHaveLength(1)
  })

  it("asks for no agent info for a signed-out visitor", async () => {
    const api = renderApp("/preferences", { principal: null })
    await waitFor(() =>
      expect(api.router.state.location.pathname).toBe("/login")
    )
    await waitFor(() => expect(api.router.state.status).toBe("idle"))
    expect(api.calls("GET", "/agent")).toHaveLength(0)
  })
})

describe("sidebar on a wide screen", () => {
  beforeEach(() => {
    screenWidth(1400)
  })

  it("lists the pages a role reaches with open observations, stars and sources under them", async () => {
    app("/logs/loki")
    const nav = await mainNav()
    expect(within(nav).getByRole("link", { name: "Users" })).toBeInTheDocument()
    const open = await within(nav).findByRole("list", {
      name: "Open observations",
    })
    expect(
      within(open).getByRole("link", { name: "Checkout slow since deploy" })
    ).toHaveAttribute("href", `/o/${observation.id}`)
    expect(
      within(open).getByRole("link", { name: "All observations" })
    ).toBeInTheDocument()
    const logs = await within(nav).findByRole("list", { name: "Log sources" })
    const links = within(logs).getAllByRole("link")
    expect(links.map((link) => link.getAttribute("href"))).toEqual([
      "/logs/loki",
      "/logs/loki-0",
      "/logs/loki-1",
      "/logs/loki-2",
      "/logs/loki-3",
      "/logs",
    ])
    expect(links[0]).toHaveAttribute("aria-current", "page")
    expect(links[1]).not.toHaveAttribute("aria-current")
    const more = within(logs).getByRole("link", { name: "More log sources" })
    expect(more).toHaveAttribute("href", "/logs")
    expect(more).not.toHaveAttribute("aria-current")
    expect(
      await within(nav).findByRole("list", { name: "Trace sources" })
    ).toBeInTheDocument()
    expect(
      await within(nav).findByText("Checkout overview")
    ).toBeInTheDocument()
    expect(
      within(nav).getByRole("group", { name: "Manage" })
    ).toBeInTheDocument()
  })

  it("groups the pages by task and keeps search out of the sidebar", async () => {
    app("/agents")
    const nav = within(await mainNav())
    const pages = (name: string) =>
      within(nav.getByRole("group", { name }))
        .getAllByRole("link")
        .map((link) => link.getAttribute("href"))
    expect(pages("Respond")).toEqual(
      expect.arrayContaining(["/alerts", "/observations"])
    )
    expect(pages("Agents")).toEqual(["/agents", "/knowledge"])
    expect(nav.queryByRole("button", { name: "Search or jump to" })).toBeNull()
  })

  it("closes an item with items under it, says what it hides, and remembers it", async () => {
    const down = fixture(componentSchemas.DatasourceStatus, {
      uid: "loki-down",
      name: "Loki down",
      type: "loki",
      healthy: false,
      message: "refused",
    })
    const { user } = app("/logs/loki", {
      "GET /datasources": pageOf("datasources", [
        { ...loki, healthy: true },
        down,
      ]),
    })
    const nav = within(await mainNav())
    const toggle = await nav.findByRole("button", { name: "Log sources" })
    expect(toggle).toHaveAttribute("aria-expanded", "true")
    await user.click(toggle)
    expect(nav.queryByRole("list", { name: "Log sources" })).toBeNull()
    const closed = nav.getByRole("button", {
      name: "Log sources, 2, 1 unavailable",
    })
    expect(closed).toHaveAttribute("aria-expanded", "false")
    expect(nav.getByRole("link", { name: "Logs" })).toHaveAttribute(
      "aria-current",
      "true"
    )
    expect(localStorage.getItem("observebase-sidebar-closed")).toBe('["/logs"]')
    await user.click(closed)
    expect(nav.getByRole("list", { name: "Log sources" })).toBeInTheDocument()
    expect(localStorage.getItem("observebase-sidebar-closed")).toBeNull()
  })

  it("closes the pages to manage, and marks them when one is open", async () => {
    const { user } = app("/trash")
    const nav = within(await mainNav())
    await user.click(nav.getByRole("button", { name: "Manage" }))
    expect(nav.queryByRole("link", { name: "Settings" })).toBeNull()
    expect(nav.getByRole("button", { name: "Manage" })).toHaveAttribute(
      "aria-current",
      "true"
    )
    await user.click(nav.getByRole("button", { name: "Manage" }))
    expect(nav.getByRole("link", { name: "Settings" })).toBeInTheDocument()
  })

  it("shows each source's logo and no language, and marks an unavailable one", async () => {
    const down = fixture(componentSchemas.DatasourceStatus, {
      uid: "loki-down",
      name: "Loki down",
      type: "loki",
      healthy: false,
      message: "refused",
    })
    app("/logs/loki", {
      "GET /datasources": pageOf("datasources", [
        { ...loki, healthy: true },
        down,
      ]),
    })
    const nav = await mainNav()
    const logs = await within(nav).findByRole("list", { name: "Log sources" })
    const healthy = within(logs).getByRole("link", { name: "Loki" })
    expect(healthy).toHaveAttribute("title", "Loki, LogQL")
    expect(healthy).not.toHaveTextContent("LogQL")
    expect(healthy.querySelectorAll('img[aria-hidden="true"]')).toHaveLength(1)
    const unavailable = within(logs).getByRole("link", {
      name: /^Loki down\s*, unavailable$/,
    })
    expect(unavailable).toHaveAttribute(
      "title",
      "Loki down, LogQL, unavailable: refused"
    )
    expect(unavailable).not.toHaveTextContent("LogQL")
  })

  it("drops an observation another user put in the trash", async () => {
    let open = [observation]
    app("/logs/loki", {
      "GET /observations": () => ({
        observations: open,
        next_cursor: null,
        total_count: open.length,
      }),
    })
    const nav = await mainNav()
    const list = await within(nav).findByRole("list", {
      name: "Open observations",
    })
    await within(list).findByRole("link", {
      name: "Checkout slow since deploy",
    })
    const parent = within(nav).getByRole("link", { name: "Observations" })
    parent.focus()
    open = []
    const stream = must(
      FakeEventSource.open().find((source) => source.url.endsWith("/stream"))
    )
    stream.emit("ready")
    stream.emit(
      "activity",
      fixture(componentSchemas.ActivityEvent, {
        seq: 3,
        type: "observation.deleted",
        target: { kind: "observation", id: observation.id },
        actor: { kind: "user", id: "u3", name: "Lin", label: "Lin" },
      })
    )
    await waitFor(() =>
      expect(
        within(nav).queryByRole("link", { name: "Checkout slow since deploy" })
      ).not.toBeInTheDocument()
    )
    expect(parent).toHaveFocus()
  })

  it("hides the pages for Admins from a Viewer", async () => {
    app("/agents", {}, "viewer")
    const nav = await mainNav()
    expect(
      within(nav).queryByRole("link", { name: "Users" })
    ).not.toBeInTheDocument()
    expect(
      within(nav).getByRole("link", { name: "Settings" })
    ).toBeInTheDocument()
    expect(
      within(nav).getByRole("link", { name: "Agent Studio" })
    ).toHaveAttribute("aria-current", "page")
  })

  it("hides and shows again from the button or the shortcut", async () => {
    const { user } = app()
    const nav = await mainNav()
    await user.click(
      within(nav).getByRole("button", { name: "Collapse sidebar" })
    )
    expect(localStorage.getItem("observebase-sidebar-collapsed")).toBe("true")
    await user.click(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    )
    expect(
      await within(nav).findByRole("button", { name: "Collapse sidebar" })
    ).toBeInTheDocument()
    expect(localStorage.getItem("observebase-sidebar-collapsed")).toBeNull()
    await user.keyboard("{Control>}\\{/Control}")
    expect(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    ).toBeInTheDocument()
    await user.keyboard("{Control>}\\{/Control}")
    expect(
      await within(nav).findByRole("button", { name: "Collapse sidebar" })
    ).toBeInTheDocument()
  })

  it("shows the whole sidebar while the pointer is over the button", async () => {
    useSidebarStore.setState({ collapsed: true })
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    await user.hover(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    )
    expect(
      await within(nav).findByRole("button", { name: "Keep sidebar open" })
    ).toBeInTheDocument()
    expect(nav).toHaveStyle({ width: "0px" })
    await user.hover(document.body)
    expect(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    ).toBeInTheDocument()
    expect(useSidebarStore.getState().collapsed).toBe(true)
  })

  it("keeps the sidebar open from the button in the hovered sidebar", async () => {
    useSidebarStore.setState({ collapsed: true })
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    await user.hover(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    )
    await user.click(
      await within(nav).findByRole("button", { name: "Keep sidebar open" })
    )
    expect(
      await within(nav).findByRole("button", { name: "Collapse sidebar" })
    ).toBeInTheDocument()
    expect(nav).toHaveStyle({ width: "248px" })
  })

  it("closes the hovered sidebar with Escape until the pointer comes back", async () => {
    useSidebarStore.setState({ collapsed: true })
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    await user.hover(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    )
    await within(nav).findByRole("button", { name: "Keep sidebar open" })
    await user.keyboard("{Escape}")
    await user.hover(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    )
    await new Promise((resolve) => setTimeout(resolve, 300))
    expect(
      within(nav).getByRole("button", { name: "Expand sidebar" })
    ).toBeInTheDocument()
    await user.hover(document.body)
    await user.hover(
      within(nav).getByRole("button", { name: "Expand sidebar" })
    )
    expect(
      await within(nav).findByRole("button", { name: "Keep sidebar open" })
    ).toBeInTheDocument()
  })

  it("stays open while its account menu is in use", async () => {
    useSidebarStore.setState({ collapsed: true })
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    await user.hover(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    )
    await within(nav).findByRole("button", { name: "Keep sidebar open" })
    await user.click(within(nav).getByRole("button", { name: /^Account/ }))
    await user.hover(await screen.findByRole("menuitem", { name: "Sign out" }))
    await new Promise((resolve) => setTimeout(resolve, 400))
    expect(screen.getByRole("menuitem", { name: "Sign out" })).toBeVisible()
  })

  it("closes with Escape and keeps the keyboard focus on the button", async () => {
    useSidebarStore.setState({ collapsed: true })
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    await user.hover(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    )
    const keep = await within(nav).findByRole("button", {
      name: "Keep sidebar open",
    })
    act(() => keep.focus())
    await user.keyboard("{Escape}")
    const expand = await within(nav).findByRole("button", {
      name: "Expand sidebar",
    })
    await waitFor(() => expect(expand).toHaveFocus())
  })

  it("closes once its menu closes after the pointer left", async () => {
    useSidebarStore.setState({ collapsed: true })
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    await user.hover(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    )
    await within(nav).findByRole("button", { name: "Keep sidebar open" })
    await user.click(within(nav).getByRole("button", { name: /^Account/ }))
    await screen.findByRole("menuitem", { name: "Sign out" })
    fireEvent.pointerLeave(document.documentElement)
    await new Promise((resolve) => setTimeout(resolve, 400))
    await user.keyboard("{Escape}")
    await waitFor(() =>
      expect(
        within(nav).getByRole("button", { name: /^Account/ })
      ).toHaveFocus()
    )
    act(() => screen.getByRole("button", { name: /^Search/ }).focus())
    expect(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    ).toBeInTheDocument()
  })

  it("keeps the lists closed until their arrow opens them", async () => {
    useSidebarStore.setState({ collapsed: true })
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    await user.hover(
      await within(nav).findByRole("button", { name: "Expand sidebar" })
    )
    await within(nav).findByRole("button", { name: "Keep sidebar open" })
    const arrow = await within(nav).findByRole("button", {
      name: /^Open observations/,
    })
    expect(within(nav).queryByRole("list")).not.toBeInTheDocument()
    await user.click(arrow)
    expect(
      within(nav).getByRole("list", { name: "Open observations" })
    ).toBeInTheDocument()
    await user.hover(document.body)
    act(() => (document.activeElement as HTMLElement).blur())
    await within(nav).findByRole("button", { name: "Expand sidebar" })
    expect(within(nav).queryByRole("list")).not.toBeInTheDocument()
    expect(localStorage.getItem("observebase-sidebar-closed")).toBeNull()
  })

  it("resizes from the keyboard and resets on double-click", async () => {
    const { user } = app()
    const nav = await mainNav()
    const grip = within(nav).getByRole("separator", { name: "Resize sidebar" })
    expect(grip).toHaveAttribute("aria-valuenow", "248")
    act(() => {
      grip.focus()
    })
    await user.keyboard("{ArrowRight}")
    expect(grip).toHaveAttribute("aria-valuenow", "256")
    await user.keyboard("{Shift>}{ArrowLeft}{/Shift}")
    expect(grip).toHaveAttribute("aria-valuenow", "216")
    await user.keyboard("x")
    expect(localStorage.getItem("observebase-sidebar-width")).toBe("216")
    await user.dblClick(grip)
    expect(grip).toHaveAttribute("aria-valuenow", "248")
  })

  it("resizes by dragging and keeps the width it was dropped at", async () => {
    app()
    const nav = await mainNav()
    const grip = within(nav).getByRole("separator", { name: "Resize sidebar" })
    grip.setPointerCapture = () => undefined
    grip.hasPointerCapture = () => true
    grip.releasePointerCapture = () => undefined
    fireEvent.pointerMove(grip, { clientX: 300 })
    fireEvent.pointerDown(grip, { button: 2, clientX: 248, pointerId: 1 })
    expect(document.body.style.cursor).toBe("")
    fireEvent.pointerDown(grip, { button: 0, clientX: 248, pointerId: 1 })
    expect(document.body.style.cursor).toBe("col-resize")
    fireEvent.pointerMove(grip, { clientX: 300, pointerId: 1 })
    expect(grip).toHaveAttribute("aria-valuenow", "300")
    fireEvent.pointerUp(grip, { clientX: 300, pointerId: 1 })
    expect(document.body.style.cursor).toBe("")
    expect(localStorage.getItem("observebase-sidebar-width")).toBe("300")
    fireEvent.pointerUp(grip, { pointerId: 1 })
    expect(grip).toHaveAttribute("aria-valuenow", "300")
  })
})

describe("sidebar on a medium screen", () => {
  beforeEach(() => {
    screenWidth(1000)
  })

  it("opens over the page from the shortcut and gives the focus back", async () => {
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    const toggle = await within(nav).findByRole("button", {
      name: "Expand sidebar",
    })
    const search = screen.getByRole("button", { name: /^Search/ })
    act(() => search.focus())
    expect(toggle).toHaveAttribute("aria-expanded", "false")
    await user.keyboard("{Control>}\\{/Control}")
    expect(toggle).toHaveAttribute("aria-expanded", "true")
    expect(toggle).toHaveFocus()
    expect(nav).toHaveStyle({ width: "0px" })
    await user.keyboard("{Control>}\\{/Control}")
    expect(toggle).toHaveAttribute("aria-expanded", "false")
    expect(search).toHaveFocus()
  })

  it("opens and closes from the keyboard on its button", async () => {
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    const toggle = await within(nav).findByRole("button", {
      name: "Expand sidebar",
    })
    act(() => toggle.focus())
    await user.keyboard("{Enter}")
    await waitFor(() => expect(toggle).toHaveAttribute("aria-expanded", "true"))
    await user.keyboard("{Enter}")
    await waitFor(() =>
      expect(toggle).toHaveAttribute("aria-expanded", "false")
    )
  })

  it("closes after a link in it is used", async () => {
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    const toggle = await within(nav).findByRole("button", {
      name: "Expand sidebar",
    })
    await user.keyboard("{Control>}\\{/Control}")
    act(() => within(nav).getByRole("link", { name: "Settings" }).focus())
    await user.keyboard("{Enter}")
    expect(
      await screen.findByRole("heading", { name: "Settings", level: 1 })
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(toggle).toHaveAttribute("aria-expanded", "false")
    )
    await waitFor(() =>
      expect(screen.getByRole("heading", { level: 1 })).toHaveFocus()
    )
  })

  it("stays open when it is opened right after the focus left the page", async () => {
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    const toggle = await within(nav).findByRole("button", {
      name: "Expand sidebar",
    })
    act(() => screen.getByRole("button", { name: /^Search/ }).focus())
    act(() => toggle.focus())
    await user.keyboard("{Enter}")
    await new Promise((resolve) => setTimeout(resolve, 400))
    expect(toggle).toHaveAttribute("aria-expanded", "true")
  })

  it("puts the focus back on its button when the shortcut closes it from a link", async () => {
    const { user } = app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    const toggle = await within(nav).findByRole("button", {
      name: "Expand sidebar",
    })
    act(() => toggle.focus())
    await user.keyboard("{Enter}")
    act(() => within(nav).getByRole("link", { name: "Settings" }).focus())
    await user.keyboard("{Control>}\\{/Control}")
    expect(toggle).toHaveAttribute("aria-expanded", "false")
    expect(toggle).toHaveFocus()
  })

  it("closes with a second tap on its button", async () => {
    app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    const toggle = await within(nav).findByRole("button", {
      name: "Expand sidebar",
    })
    const tap = () =>
      fireEvent(
        toggle,
        new PointerEvent("click", {
          bubbles: true,
          detail: 1,
          pointerType: "touch",
        })
      )
    tap()
    expect(toggle).toHaveAttribute("aria-expanded", "true")
    tap()
    expect(toggle).toHaveAttribute("aria-expanded", "false")
  })

  it("opens with a tap and closes with a tap on the page", async () => {
    app()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    const toggle = await within(nav).findByRole("button", {
      name: "Expand sidebar",
    })
    fireEvent.click(toggle)
    expect(toggle).toHaveAttribute("aria-expanded", "true")
    fireEvent.pointerDown(screen.getByRole("main"), { pointerType: "touch" })
    expect(toggle).toHaveAttribute("aria-expanded", "false")
  })
})

describe("phone bar", () => {
  it("opens the menu sheet", async () => {
    screenWidth(600)
    const { user } = app()
    await user.click(await screen.findByRole("button", { name: "Menu" }))
    expect(
      await screen.findByRole("dialog", { name: "Menu" })
    ).toBeInTheDocument()
  })

  it("opens the palette", async () => {
    screenWidth(600)
    const { user } = app()
    await user.click(
      await screen.findByRole("button", { name: "Search or jump to" })
    )
    expect(
      await screen.findByRole("dialog", { name: "Search or jump to" })
    ).toBeInTheDocument()
  })
})

describe("with Agent Studio switched off", () => {
  function withoutStudio(url = "/") {
    return app(url, {
      "GET /me": fixture(componentSchemas.Me, {
        ...asRole("admin"),
        builtin_agent: false,
        studio: false,
      }),
    })
  }

  it("leaves it out of the sidebar", async () => {
    screenWidth(1400)
    withoutStudio()
    const nav = await mainNav()
    expect(
      within(nav).getByRole("link", { name: "Settings" })
    ).toBeInTheDocument()
    expect(
      within(nav).queryByRole("link", { name: "Agent Studio" })
    ).not.toBeInTheDocument()
  })

  it("leaves it out of the menu sheet", async () => {
    screenWidth(600)
    const { user } = withoutStudio()
    await user.click(await screen.findByRole("button", { name: "Menu" }))
    const sheet = await screen.findByRole("dialog", { name: "Menu" })
    expect(
      within(sheet).getByRole("link", { name: "Settings" })
    ).toBeInTheDocument()
    expect(
      within(sheet).queryByRole("link", { name: "Agent Studio" })
    ).not.toBeInTheDocument()
  })
})

describe("command palette", () => {
  beforeEach(() => {
    screenWidth(1400)
  })

  async function openPalette(user: ReturnType<typeof app>["user"]) {
    await mainNav()
    await user.keyboard("{Control>}k{/Control}")
    const dialog = await screen.findByRole("dialog", {
      name: "Search or jump to",
    })
    return {
      dialog,
      input: within(dialog).getByRole("combobox", {
        name: "Search or jump to a page",
      }),
    }
  }

  it("opens and closes with the shortcut", async () => {
    const { user } = app()
    await openPalette(user)
    await user.keyboard("{Control>}k{/Control}")
    await waitFor(() => {
      expect(
        screen.queryByRole("dialog", { name: "Search or jump to" })
      ).not.toBeInTheDocument()
    })
  })

  it("jumps to a page", async () => {
    const { user, router } = app()
    const { input } = await openPalette(user)
    await user.type(input, "user")
    await user.click(await screen.findByRole("option", { name: "Users" }))
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/users")
    })
    expect(
      screen.queryByRole("dialog", { name: "Search or jump to" })
    ).not.toBeInTheDocument()
  })

  it("searches the workspace and opens a result", async () => {
    const found = fixture(componentSchemas.SearchResult, {
      kind: "observation",
      id: "0a1b2c3d-0000-4000-8000-0000000000b9",
      title: "Cart errors",
      snippet: [
        { text: "errors in ", match: false },
        { text: "cart", match: true },
      ],
      url: "/o/0a1b2c3d-0000-4000-8000-0000000000b9",
      folder: null,
      target: null,
      thread_id: null,
    })
    const { user, router, calls } = app("/agents", {
      "GET /search": { results: [found], next_cursor: null },
    })
    const { input } = await openPalette(user)
    await user.type(input, "cart")
    const option = await screen.findByRole("option", { name: /Cart errors/ })
    expect(within(option).getByText("cart").tagName).toBe("MARK")
    expect(calls("GET", "/search").at(-1)?.search.get("q")).toBe("cart")
    expect(
      screen.getByRole("option", { name: 'See all results for "cart"' })
    ).toBeInTheDocument()
    await user.click(option)
    await waitFor(() => {
      expect(router.state.location.pathname).toBe(`/o/${found.id}`)
    })
  })

  it("opens a result in a new tab", async () => {
    const opened = vi.spyOn(window, "open").mockReturnValue(null)
    const { user } = app()
    const { input } = await openPalette(user)
    await user.type(input, "checkout")
    const option = await screen.findByRole("option", {
      name: /Checkout overview/,
    })
    await user.click(
      within(option).getByRole("button", {
        name: "Open Checkout overview in a new tab",
      })
    )
    expect(opened).toHaveBeenCalledWith(
      `/d/${dashboard.id}/checkout-overview`,
      "_blank",
      "noopener"
    )
  })

  it("opens a highlighted result in a new tab with the modifier and Enter", async () => {
    const opened = vi.spyOn(window, "open").mockReturnValue(null)
    const { user } = app()
    const { input } = await openPalette(user)
    await user.type(input, "checkout overview")
    await screen.findByRole("option", { name: /Checkout overview/ })
    await user.keyboard("{Control>}{Enter}{/Control}")
    expect(opened).toHaveBeenCalledWith(
      `/d/${dashboard.id}/checkout-overview`,
      "_blank",
      "noopener"
    )
  })

  it("says when nothing matches", async () => {
    const { user } = app()
    const { input } = await openPalette(user)
    await user.type(input, "z")
    expect(await screen.findByText('Nothing matches "z".')).toBeInTheDocument()
  })

  it("offers to retry a failed search", async () => {
    let fail = true
    const { user, calls } = app("/agents", {
      "GET /search": () =>
        fail
          ? problem(500, "internal", "Broken")
          : { results: [], next_cursor: null },
    })
    const { input } = await openPalette(user)
    await user.type(input, "cart")
    expect(await screen.findByText("Could not search.")).toBeInTheDocument()
    fail = false
    const before = calls("GET", "/search").length
    await user.click(screen.getByRole("button", { name: "Retry" }))
    await waitFor(() => {
      expect(screen.queryByText("Could not search.")).not.toBeInTheDocument()
    })
    expect(calls("GET", "/search").length).toBeGreaterThan(before)
  })

  it("treats a refused search as no results", async () => {
    const { user, calls } = app("/agents", {
      "GET /search": problem(400, "invalid_query"),
    })
    const { input } = await openPalette(user)
    await user.type(input, "c(")
    expect(
      await screen.findByRole("option", { name: 'See all results for "c("' })
    ).toBeInTheDocument()
    await waitFor(() => {
      expect(calls("GET", "/search")).toHaveLength(1)
    })
    expect(screen.queryByText("Could not search.")).not.toBeInTheDocument()
  })

  it("offers to retry when dashboards fail to load", async () => {
    let fail = true
    const { user } = app("/agents", {
      "GET /dashboards": () =>
        fail
          ? problem(500, "internal", "Broken")
          : { dashboards: [dashboard], next_cursor: null },
    })
    await openPalette(user)
    expect(
      await screen.findByText("Could not load dashboards.")
    ).toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(
      await screen.findByRole("option", { name: /Checkout overview/ })
    ).toBeInTheDocument()
  })

  it.each([
    ["Import a dashboard", "/import", ""],
    ["New observation", "/", "?tab=observe"],
    ["Ask Observer", "/", ""],
  ])("runs the %s action", async (label, pathname, search) => {
    const { user, router } = app()
    const { input } = await openPalette(user)
    await user.type(input, label.slice(0, 6))
    await user.click(await screen.findByRole("option", { name: label }))
    await waitFor(() => {
      expect(router.state.location.pathname).toBe(pathname)
    })
    expect(router.state.location.searchStr).toBe(search)
  })

  it("searches everything from the last entry", async () => {
    const { user, router } = app("/agents", {
      "GET /search": { results: [], next_cursor: null },
    })
    const { input } = await openPalette(user)
    await user.type(input, "latency")
    await user.click(
      await screen.findByRole("option", {
        name: 'See all results for "latency"',
      })
    )
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/search")
    })
    expect(router.state.location.search).toEqual({ q: "latency" })
  })

  it("opens the docs, the shortcuts and the inbox", async () => {
    const opened = vi.spyOn(window, "open").mockReturnValue(null)
    const { user } = app()
    let { input } = await openPalette(user)
    await user.type(input, "help")
    await user.click(
      await screen.findByRole("option", { name: "Help and docs" })
    )
    expect(opened).toHaveBeenCalledWith(
      expect.stringContaining("docs"),
      "_blank",
      "noopener"
    )
    ;({ input } = await openPalette(user))
    await user.type(input, "keyboard")
    await user.click(
      await screen.findByRole("option", { name: "Keyboard shortcuts" })
    )
    expect(
      await screen.findByRole("dialog", { name: "Keyboard shortcuts" })
    ).toBeInTheDocument()
    await user.keyboard("{Escape}")
    ;({ input } = await openPalette(user))
    await user.type(input, "inbox")
    await user.click(await screen.findByRole("option", { name: "Inbox" }))
    expect(
      await screen.findByRole("complementary", { name: "Inbox" })
    ).toBeInTheDocument()
  })

  it("switches the theme", async () => {
    const { user } = app()
    const { input } = await openPalette(user)
    await user.type(input, "theme")
    await user.click(
      await screen.findByRole("option", { name: "Switch theme" })
    )
    expect(document.documentElement.classList.contains("dark")).toBe(false)
    expect(localStorage.getItem("observebase-theme")).toBe("light")
  })

  it("signs out", async () => {
    const { user, router, calls } = app("/agents", signingOut())
    const { input } = await openPalette(user)
    await user.type(input, "sign")
    await user.click(await screen.findByRole("option", { name: "Sign out" }))
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/login")
    })
    expect(calls("POST", "/auth/logout")).toHaveLength(1)
  })
})

describe("account menu", () => {
  beforeEach(() => {
    screenWidth(1400)
  })

  async function openMenu(user: ReturnType<typeof app>["user"]) {
    const nav = await mainNav()
    await user.click(
      within(nav).getByRole("button", {
        name: "Account: Ada Lovelace, ada@example.com",
      })
    )
    return screen.findByRole("menu")
  }

  it("names the sign-in provider and picks a theme", async () => {
    const { user } = app("/agents", {
      "GET /instance": fixture(componentSchemas.Instance, {
        oidc_provider_name: "Google",
      }),
    })
    const nav = await mainNav()
    expect(
      await within(nav).findByText("Signed in with Google")
    ).toBeInTheDocument()
    const menu = await openMenu(user)
    expect(
      within(menu).getByRole("menuitem", { name: "Help and docs" })
    ).toHaveAttribute("target", "_blank")
    const theme = within(menu).getByRole("menuitem", { name: "Theme" })
    act(() => {
      theme.focus()
    })
    await user.keyboard("{ArrowRight}")
    const dark = await screen.findByRole("menuitemradio", { name: "Dark" })
    act(() => {
      dark.focus()
    })
    await user.keyboard("{Enter}")
    expect(localStorage.getItem("observebase-theme")).toBe("dark")
    expect(document.documentElement).toHaveClass("dark")
  })

  it("signs out", async () => {
    const { user, router } = app("/agents", signingOut())
    const menu = await openMenu(user)
    await user.click(within(menu).getByRole("menuitem", { name: "Sign out" }))
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/login")
    })
  })

  it("drops loaded data when the person signs out", async () => {
    const { user, router, queryClient } = app("/agents", signingOut())
    const menu = await openMenu(user)
    queryClient.setQueryData(["observation"], "read by Ada")
    await user.click(within(menu).getByRole("menuitem", { name: "Sign out" }))
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/login")
    })
    expect(queryClient.getQueryData(["observation"])).toBeUndefined()
  })

  it("says when signing out fails", async () => {
    const { user, router } = app(
      "/agents",
      signingOut(problem(500, "internal"))
    )
    const menu = await openMenu(user)
    await user.click(within(menu).getByRole("menuitem", { name: "Sign out" }))
    expect(
      await screen.findByText("Sign out failed. Try again.")
    ).toBeInTheDocument()
    expect(router.state.location.pathname).toBe("/agents")
  })
})

describe("not found", () => {
  it("names the missing address and links back", async () => {
    screenWidth(1400)
    app("/no/such/page")
    expect(
      await screen.findByRole("heading", { name: "Page not found" })
    ).toBeInTheDocument()
    expect(screen.getByText("/no/such/page")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Back to home" })).toHaveAttribute(
      "href",
      "/"
    )
    await waitFor(() => {
      expect(document.title).toBe("Page not found - Observebase")
    })
  })
})
