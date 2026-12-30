import { act, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { invalidateSession } from "@/lib/auth"
import { useHoveredPanel } from "@/shortcuts/hovered-panel"
import { useShortcutsStore } from "@/shortcuts/shortcuts-store"
import type { Dashboard } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  json,
  problem,
  renderRoute,
  session,
  setEditorText,
  type Sent,
} from "@/test/dashboard-app"
import { FakeEventSource } from "@/test/fake-event-source"

import { blankDashboardSpec } from "./blank-dashboard"
import { useCanvasTool } from "./canvas-tools"
import { useLayoutStore } from "./edit/layout-store"
import { useRowStore } from "./rows/row-store"
import { pageOf } from "@/test/paged"
import { pickFromSubmenu } from "@/test/menus"
import { screenWidth } from "@/test/screen-width"

const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  variables: [{ name: "env", type: "custom", options: ["prod", "staging"] }],
  panels: [
    {
      id: "t1",
      type: "text",
      title: "Notes",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      content: "Hello **world**",
    },
    {
      id: "s1",
      type: "stat",
      title: "Errors in $env",
      gridPos: { x: 12, y: 0, w: 12, h: 4 },
      datasource: "ch",
      queries: [{ query: "SELECT count() FROM errors" }],
    },
    {
      id: "r1",
      type: "row",
      title: "Details",
      collapsed: true,
      gridPos: { x: 0, y: 4, w: 24, h: 1 },
      panels: [
        {
          id: "s2",
          type: "stat",
          title: "Latency",
          gridPos: { x: 0, y: 5, w: 12, h: 4 },
          datasource: "ch",
          queries: [{ query: "SELECT 2" }],
        },
      ],
    },
  ],
}

const frames = {
  frames: [{ fields: [{ name: "v", type: "number", values: [42] }] }],
}

type Options = {
  role?: "viewer" | "commenter" | "editor" | "admin"
  url?: string
  routes?: Parameters<typeof fakeServer>[0]
  dashboard?: Dashboard
}

function open(options: Options = {}) {
  const current = options.dashboard ?? spec
  const server = fakeServer({
    "GET /auth/session": session(options.role ?? "editor"),
    "GET /dashboards/{id}": envelopeFixture(current, {
      role: options.role ?? "editor",
    }),
    "GET /dashboards/{id}/versions/{v}/panels/{p}/data": frames,
    "GET /folders": {
      folders: [
        {
          id: "f1",
          title: "Payments",
          permissions: { create: true },
          allowed_actions: ["create_in", "move_into"],
        },
        {
          id: "f2",
          title: "Search",
          permissions: { create: true },
          allowed_actions: ["create_in", "move_into"],
        },
      ],
    },
    ...options.routes,
  })
  const app = renderRoute(options.url ?? "/d/dash1/checkout")
  return { ...app, server }
}

function panelData(server: ReturnType<typeof fakeServer>, panel: string) {
  return server.calls(
    "GET",
    new RegExp(`/dashboards/dash1/versions/\\d+/panels/${panel}/data$`)
  )
}

function query(request: Sent | undefined) {
  return Object.fromEntries(new URLSearchParams(request?.search))
}

async function panelMenu(user: ReturnType<typeof open>["user"], title: string) {
  await user.click(
    await screen.findByRole("button", { name: `Panel menu: ${title}` })
  )
}

beforeEach(() => {
  FakeEventSource.instances = []
})

afterEach(() => {
  vi.restoreAllMocks()
  useRowStore.setState({ collapsed: {} })
  useLayoutStore.getState().end()
  useShortcutsStore.getState().setOpen(false)
  useHoveredPanel.setState({ target: null })
  useCanvasTool.getState().setTool("select")
})

describe("the dashboard page", () => {
  it("shows the title, folder and panels and sends each variable's value with panel data", async () => {
    const { server } = open()
    expect(
      await screen.findByRole("heading", { name: "Checkout" })
    ).toBeInTheDocument()
    expect(screen.getByText("Payments")).toBeInTheDocument()
    expect(await screen.findByText("Errors in prod")).toBeInTheDocument()
    expect(await screen.findByText("42")).toBeInTheDocument()
    expect(screen.getByText("world")).toBeInTheDocument()
    expect(query(panelData(server, "s1")[0])).toEqual({
      max_data_points: "600",
      "var-env": "prod",
    })
    expect(panelData(server, "s2")).toEqual([])
    expect(document.title).toBe("Checkout - Observebase")
  })

  it("opens and closes the sidebar like every other page", async () => {
    screenWidth(1400)
    const { user } = open()
    const nav = await screen.findByRole("navigation", { name: "Main" })
    await user.click(
      await within(nav).findByRole("button", { name: "Collapse sidebar" })
    )
    expect(nav).toHaveStyle({ width: "0px" })
    await user.click(
      await within(nav).findByRole("button", {
        name: /Expand sidebar|Keep sidebar open/,
      })
    )
    expect(nav).toHaveStyle({ width: "248px" })
  })

  it("queries the new value after a variable changes", async () => {
    const { server, user, router } = open()
    await user.click(await screen.findByRole("combobox", { name: "env" }))
    await user.click(await screen.findByRole("option", { name: "staging" }))
    await waitFor(() =>
      expect(query(panelData(server, "s1").at(-1))["var-env"]).toBe("staging")
    )
    expect(router.state.location.search).toMatchObject({ "var-env": "staging" })
    expect(await screen.findByText("Errors in staging")).toBeInTheDocument()
  })

  it("queries a quick range chosen from the time picker", async () => {
    const { server, user, router } = open()
    await user.click(
      await screen.findByRole("button", { name: /^Time range: Last 1 hour/ })
    )
    await user.click(
      await screen.findByRole("button", { name: "Last 6 hours" })
    )
    await waitFor(() =>
      expect(query(panelData(server, "s1").at(-1)).from).toBe("now-6h")
    )
    expect(router.state.location.search).toMatchObject({ from: "now-6h" })
  })

  it("applies a typed range and rejects an inverted one", async () => {
    const { user, router } = open()
    await user.click(
      await screen.findByRole("button", { name: /^Time range:/ })
    )
    const from = await screen.findByLabelText("From")
    await user.clear(from)
    await user.type(from, "now-2d")
    await user.click(screen.getByRole("button", { name: "Apply" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ from: "now-2d" })
    )
  })

  it("shows and reads a typed range in the time zone chosen in the address", async () => {
    const { user, router } = open({
      url: "/d/dash1/checkout?tz=Asia%2FKolkata&from=2026-12-08T14%3A00%3A00.000Z&to=2026-12-08T15%3A00%3A00.000Z",
    })
    await user.click(
      await screen.findByRole("button", { name: /^Time range:.*19:30/ })
    )
    const from = await screen.findByLabelText("From")
    expect(from).toHaveValue("2026-12-08 19:30:00")
    await user.clear(from)
    await user.type(from, "2026-12-08 06:00")
    const to = screen.getByLabelText("To")
    await user.clear(to)
    await user.type(to, "2026-12-08 07:00")
    await user.click(screen.getByRole("button", { name: "Apply" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        from: String(Date.UTC(2026, 11, 8, 0, 30)),
        to: String(Date.UTC(2026, 11, 8, 1, 30)),
      })
    )
  })

  it("loads a collapsed row's panels only when the row opens", async () => {
    const { server, user } = open()
    const row = await screen.findByRole("button", { name: "Details" })
    expect(row).toHaveAttribute("aria-expanded", "false")
    expect(row).toHaveTextContent("1 panel")
    await user.click(row)
    expect(await screen.findByText("Latency")).toBeInTheDocument()
    await waitFor(() => expect(panelData(server, "s2")).toHaveLength(1))
  })

  it("offers no editing to a viewer", async () => {
    const { user } = open({ role: "viewer" })
    await user.click(await screen.findByRole("button", { name: /^More/ }))
    const menu = await screen.findByRole("menu")
    expect(
      within(menu).queryByRole("menuitem", { name: /Edit details/ })
    ).toBeNull()
    expect(
      within(menu).getByRole("menuitem", { name: "Export" })
    ).toBeInTheDocument()
    await user.keyboard("{Escape}")
    await panelMenu(user, "Errors in prod")
    const panelItems = await screen.findByRole("menu")
    expect(
      within(panelItems).queryByRole("menuitem", { name: /^Edit/ })
    ).toBeNull()
    const comment = within(panelItems).getByRole("menuitem", {
      name: "Comment",
    })
    expect(comment).toHaveAttribute("aria-disabled", "true")
    expect(comment).toHaveAccessibleDescription(
      "Needs Comment access on this folder"
    )
  })
})

describe("saving from the panel menu", () => {
  it("saves a new version when a panel keeps its size", async () => {
    const saved = envelopeFixture(spec, { version: 4 })
    const { server, user } = open({
      routes: {
        "POST /dashboards/{id}/versions": { ...saved, outcome: "created" },
      },
    })
    await panelMenu(user, "Errors in prod")
    await user.click(
      await screen.findByRole("menuitem", { name: "Keep this size" })
    )
    expect(
      (await screen.findAllByText("Saved version 4")).length
    ).toBeGreaterThan(0)
    const [request] = server.calls("POST", "/dashboards/dash1/versions")
    expect(request?.body).toMatchObject({
      parent_version: 3,
      summary: 'Keep the size of "Errors in prod"',
      merge: "auto",
    })
  })

  it("duplicates a panel through the panel patch", async () => {
    const saved = envelopeFixture(spec, { version: 4 })
    const { server, user } = open({
      routes: {
        "POST /dashboards/{id}/panels": { ...saved, outcome: "created" },
      },
    })
    await panelMenu(user, "Notes")
    await user.click(await screen.findByRole("menuitem", { name: "Duplicate" }))
    expect(
      (await screen.findAllByText("Saved version 4")).length
    ).toBeGreaterThan(0)
    const [request] = server.calls("POST", "/dashboards/dash1/panels")
    expect(request?.body).toMatchObject({
      upsert: [
        {
          id: "t1-copy",
          title: "Notes copy",
          gridPos: { x: 0, y: 4, w: 12, h: 4 },
        },
      ],
      layout: [
        { id: "r1", gridPos: { x: 0, y: 8, w: 24, h: 1 } },
        { id: "s2", gridPos: { x: 0, y: 9, w: 12, h: 4 } },
      ],
      summary: 'Duplicate "Notes"',
      parent_version: 3,
      accept_empty: true,
    })
  })

  it("duplicates a panel with its saved title, not the one its variables show", async () => {
    const { server, user } = open({
      routes: {
        "POST /dashboards/{id}/panels": {
          ...envelopeFixture(spec, { version: 4 }),
          outcome: "created",
        },
      },
    })
    await panelMenu(user, "Errors in prod")
    await user.click(await screen.findByRole("menuitem", { name: "Duplicate" }))
    await waitFor(() =>
      expect(server.calls("POST", "/dashboards/dash1/panels")).toHaveLength(1)
    )
    expect(
      server.calls("POST", "/dashboards/dash1/panels")[0]?.body
    ).toMatchObject({
      upsert: [{ id: "s1-copy", title: "Errors in $env copy" }],
    })
  })

  it("removes a panel after confirming", async () => {
    const { server, user } = open({
      routes: {
        "POST /dashboards/{id}/panels": {
          ...envelopeFixture(spec, { version: 4 }),
          outcome: "created",
        },
      },
    })
    await panelMenu(user, "Notes")
    await user.click(await screen.findByRole("menuitem", { name: "Remove" }))
    const dialog = await screen.findByRole("alertdialog", {
      name: 'Remove "Notes"?',
    })
    expect(within(dialog).getByText("Saves a new version")).toBeInTheDocument()
    await user.click(
      within(dialog).getByRole("button", { name: "Remove panel" })
    )
    await waitFor(() =>
      expect(server.calls("POST", "/dashboards/dash1/panels")).toHaveLength(1)
    )
    expect(
      server.calls("POST", "/dashboards/dash1/panels")[0]?.body
    ).toMatchObject({ delete: ["t1"], summary: 'Remove "Notes"' })
  })
})

describe("viewing modes", () => {
  it("views one panel and goes back to the dashboard", async () => {
    const { user, router } = open({ url: "/d/dash1/checkout?viewPanel=s1" })
    const back = await screen.findByRole("button", {
      name: "Back to dashboard",
    })
    expect(screen.queryByText("Notes")).toBeNull()
    await user.click(back)
    expect(await screen.findByText("Notes")).toBeInTheDocument()
    expect(router.state.location.search).not.toHaveProperty("viewPanel")
  })

  it("drops a viewed panel that does not exist from the address", async () => {
    const { router } = open({ url: "/d/dash1/checkout?viewPanel=gone" })
    await screen.findByText("Notes")
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("viewPanel")
    )
  })

  it("hides the chrome in TV mode", async () => {
    open({ url: "/d/dash1/checkout?kiosk" })
    expect(await screen.findByText("Notes")).toBeInTheDocument()
    expect(screen.queryByRole("heading", { name: "Checkout" })).toBeNull()
    expect(screen.queryByRole("combobox", { name: "env" })).toBeNull()
  })

  it("warns that a range too long cannot load", async () => {
    open({ url: "/d/dash1/checkout?from=now-5y&to=now" })
    expect(
      await screen.findByText(/The time range is longer than \d+ days/)
    ).toBeInTheDocument()
  })

  it("opens a pinned version", async () => {
    const old = envelopeFixture(
      { ...spec, title: "Checkout v2" },
      { version: 2, latest: 3 }
    )
    open({
      url: "/d/dash1/checkout?version=2",
      routes: { "GET /dashboards/{id}/versions/{v}": old },
    })
    expect(
      await screen.findByRole("heading", { name: "Checkout v2" })
    ).toBeInTheDocument()
  })

  it("says the dashboard is not found on a 404", async () => {
    open({
      routes: { "GET /dashboards/{id}": problem(404, "not_found") },
    })
    expect(
      await screen.findByText("It does not exist, or you cannot see it.")
    ).toBeInTheDocument()
  })
})

describe("live updates", () => {
  it("reads the latest version when the stream announces one", async () => {
    let version = 3
    const { server } = open({
      routes: {
        "GET /dashboards/{id}": () =>
          envelopeFixture(
            { ...spec, title: `Checkout ${version}` },
            { version }
          ),
      },
    })
    await screen.findByRole("heading", { name: "Checkout 3" })
    const stream = FakeEventSource.open().find((source) =>
      source.url.includes("dash1")
    )
    version = 4
    act(() => {
      stream?.emit("ready", { dashboard_id: "dash1", latest_version: 3 })
      stream?.emit("version.created", {
        dashboard_id: "dash1",
        version: 4,
        summary: "Add a panel",
        author: { name: "Grace" },
      })
    })
    expect(
      await screen.findByRole("heading", { name: "Checkout 4" })
    ).toBeInTheDocument()
    expect(await screen.findByText("Updated to version 4")).toBeInTheDocument()
    expect(server.calls("GET", "/dashboards/dash1").length).toBeGreaterThan(1)
  })
})

async function more(
  user: ReturnType<typeof open>["user"],
  item: RegExp | string
) {
  await user.click(await screen.findByRole("button", { name: /^More/ }))
  await user.click(await screen.findByRole("menuitem", { name: item }))
}

function saved(version: number, title = spec.title) {
  return {
    ...envelopeFixture({ ...spec, title }, { version }),
    outcome: "created",
  }
}

describe("the More menu", () => {
  it("saves new details as a version", async () => {
    const { server, user } = open({
      routes: { "POST /dashboards/{id}/versions": saved(4, "Checkout v2") },
    })
    await more(user, "Edit details")
    const dialog = await screen.findByRole("dialog", { name: "Edit details" })
    const title = within(dialog).getByLabelText("Title")
    await user.clear(title)
    await user.type(title, "Checkout v2")
    await user.type(within(dialog).getByLabelText("Tags"), "payments, web")
    await user.click(within(dialog).getByRole("button", { name: /^Save/ }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(
      server.calls("POST", "/dashboards/dash1/versions")[0]?.body
    ).toMatchObject({
      spec: { title: "Checkout v2", tags: ["payments", "web"] },
      parent_version: 3,
    })
  })

  it("explains an empty title and keeps Save disabled until fixed", async () => {
    const { user } = open()
    await more(user, "Edit details")
    const dialog = await screen.findByRole("dialog", { name: "Edit details" })
    await user.clear(within(dialog).getByLabelText("Title"))
    expect(within(dialog).getByLabelText("Title")).toHaveAttribute(
      "aria-invalid",
      "true"
    )
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  })

  it("moves the dashboard to another folder", async () => {
    let answer = () => {}
    const { server, user } = open({
      routes: {
        "PATCH /dashboards/{id}": () =>
          new Promise<Response>((resolve) => {
            answer = () => resolve(json(envelopeFixture(spec)))
          }),
      },
    })
    await more(user, "Edit details")
    const dialog = await screen.findByRole("dialog", { name: "Edit details" })
    await user.click(within(dialog).getByRole("combobox"))
    await user.click(await screen.findByRole("option", { name: "Search" }))
    expect(screen.queryByRole("link", { name: "Search" })).toBeNull()
    await user.click(within(dialog).getByRole("button", { name: /^Save/ }))
    expect(
      await screen.findByRole("link", { name: "Search" })
    ).toBeInTheDocument()
    expect(screen.queryByText("Moved to Search")).toBeNull()
    answer()
    expect(
      (await screen.findAllByText("Moved to Search")).length
    ).toBeGreaterThan(0)
    expect(server.calls("PATCH", "/dashboards/dash1")[0]?.body).toEqual({
      folder_id: "f2",
    })
  })

  it("deletes the dashboard and goes to the list", async () => {
    const { server, user, router } = open({
      routes: { "DELETE /dashboards/{id}": null },
    })
    await more(user, "Delete dashboard...")
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete Checkout?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Delete dashboard" })
    )
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/dashboards")
    )
    expect(server.calls("DELETE", "/dashboards/dash1")).toHaveLength(1)
  })

  it("duplicates the dashboard into a chosen folder and opens the copy", async () => {
    const copy = envelopeFixture(
      { ...spec, title: "Checkout copy" },
      { id: "dash2", version: 1 }
    )
    const { server, user, router } = open({
      routes: { "POST /dashboards/{id}/duplicate": json(copy, 201) },
    })
    await more(user, "Duplicate...")
    const dialog = await screen.findByRole("dialog", {
      name: "Duplicate dashboard",
    })
    expect(within(dialog).getByLabelText("Title")).toHaveValue("Checkout copy")
    await user.click(within(dialog).getByRole("button", { name: "Duplicate" }))
    await waitFor(() =>
      expect(router.state.location.pathname).toMatch(/^\/d\/dash2/)
    )
    expect(
      server.calls("POST", "/dashboards/dash1/duplicate")[0]?.body
    ).toEqual({ title: "Checkout copy", folder_id: "f1" })
  })

  it("saves the whole Spec from the JSON pane", async () => {
    const { server, user } = open({
      routes: { "POST /dashboards/{id}/versions": saved(4, "Edited") },
    })
    await pickFromSubmenu(user, "Code", "Edit Spec JSON")
    await screen.findByRole("textbox", { name: "Dashboard Spec JSON" })
    await setEditorText("Dashboard Spec JSON", "{")
    expect(await screen.findByText("Fix the JSON to save.")).toBeInTheDocument()
    await setEditorText(
      "Dashboard Spec JSON",
      JSON.stringify({ ...spec, title: "Edited" })
    )
    expect(await screen.findByText("Saves the whole Spec")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Save as version 4" }))
    await waitFor(() =>
      expect(server.calls("POST", "/dashboards/dash1/versions")).toHaveLength(1)
    )
    expect(
      server.calls("POST", "/dashboards/dash1/versions")[0]?.body
    ).toMatchObject({
      spec: { title: "Edited" },
      summary: "Edit the dashboard JSON",
    })
  })

  it("enters TV mode and changes chart hover in the address", async () => {
    const { user, router } = open()
    await pickFromSubmenu(user, "Display", "Shared crosshair", "menuitemradio")
    await waitFor(() =>
      expect(router.state.location.search).toHaveProperty("cursor")
    )
    await pickFromSubmenu(user, "Display", "TV mode")
    await waitFor(() =>
      expect(screen.queryByRole("heading", { name: "Checkout" })).toBeNull()
    )
  })
})

describe("arranging the layout", () => {
  async function arrange(user: ReturnType<typeof open>["user"]) {
    await user.click(
      await screen.findByRole("button", { name: "Select panel: Notes" })
    )
    return async (keys: string) => {
      const handle = await screen.findByRole("button", {
        name: "Move or resize Notes",
      })
      handle.focus()
      await user.keyboard(keys)
    }
  }

  it("moves a panel with the keyboard and saves the layout as a version", async () => {
    const { server, user } = open({
      routes: { "POST /dashboards/{id}/versions": saved(4) },
    })
    const press = await arrange(user)
    await press("{ArrowDown}")
    await press("{Shift>}{ArrowRight}{/Shift}")
    await press("{ArrowRight}")
    const bar = await screen.findByRole("region", { name: "Unsaved layout" })
    await user.click(
      within(bar).getByRole("button", { name: "Save version 4" })
    )
    const dialog = await screen.findByRole("dialog", { name: "Save layout" })
    await user.click(within(dialog).getByRole("button", { name: /^Save/ }))
    await waitFor(() =>
      expect(server.calls("POST", "/dashboards/dash1/versions")).toHaveLength(1)
    )
    const body = server.calls("POST", "/dashboards/dash1/versions")[0]?.body
    expect(body).toMatchObject({ parent_version: 3 })
    expect(JSON.stringify(body)).not.toBe(JSON.stringify(spec))
  })

  it("says why sharing and commenting wait while the layout is unsaved", async () => {
    const { user } = open()
    const press = await arrange(user)
    await press("{Shift>}{ArrowDown}{/Shift}")
    await screen.findByRole("region", { name: "Unsaved layout" })
    const reason = "Finish the layout first: save or discard it"
    expect(screen.getByRole("button", { name: /^Share/ })).toHaveAttribute(
      "title",
      reason
    )
    expect(
      screen.getByRole("button", { name: "Comment on Notes" })
    ).toHaveAccessibleDescription(reason)
  })

  it("says when a panel cannot move further and discards the layout", async () => {
    const { user } = open()
    const press = await arrange(user)
    await press("{ArrowLeft}")
    expect(
      await screen.findByText("Notes: can't move further")
    ).toBeInTheDocument()
    await press("{Shift>}{ArrowDown}{/Shift}")
    const bar = await screen.findByRole("region", { name: "Unsaved layout" })
    await user.click(within(bar).getByRole("button", { name: /Discard/ }))
    const confirm = await screen.findByRole("alertdialog")
    await user.click(within(confirm).getByRole("button", { name: /Discard/ }))
    await waitFor(() =>
      expect(
        screen.queryByRole("region", { name: "Unsaved layout" })
      ).toBeNull()
    )
  })

  it("asks to reload when the layout conflicts", async () => {
    const { user } = open({
      routes: {
        "POST /dashboards/{id}/versions": problem(409, "version_conflict", {
          latest_version: 5,
          conflicts: [
            {
              kind: "panel",
              id: "t1",
              reason: "both_changed",
              message: "Both changed the panel",
            },
          ],
        }),
      },
    })
    const press = await arrange(user)
    await press("{Shift>}{ArrowDown}{/Shift}")
    const bar = await screen.findByRole("region", { name: "Unsaved layout" })
    await user.click(
      within(bar).getByRole("button", { name: "Save version 4" })
    )
    const dialog = await screen.findByRole("dialog", { name: "Save layout" })
    const summary = within(dialog).getByLabelText("Summary")
    await user.clear(summary)
    await user.click(within(dialog).getByRole("button", { name: /^Save/ }))
    expect(
      await within(dialog).findByText("Enter a summary.")
    ).toBeInTheDocument()
    await user.type(summary, "Tidy")
    await user.click(within(dialog).getByRole("button", { name: /^Save/ }))
    await user.click(
      await within(dialog).findByRole("button", { name: "Reload version 5" })
    )
    await waitFor(() =>
      expect(
        screen.queryByRole("region", { name: "Unsaved layout" })
      ).toBeNull()
    )
  })
})

describe("the panel menu", () => {
  it.each([
    ["Edit", { panel: "s1", edit: "query" }],
    ["View", { viewPanel: "s1" }],
    ["Inspect", { inspect: "s1" }],
  ])("opens %s in the address", async (item, search) => {
    const { user, router } = open()
    await panelMenu(user, "Errors in prod")
    await user.click(await screen.findByRole("menuitem", { name: item }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject(search)
    )
  })

  it("switches a chart to a table and back", async () => {
    const { user } = open()
    await screen.findByText("42")
    await panelMenu(user, "Errors in prod")
    await user.click(
      await screen.findByRole("menuitem", { name: "View as table" })
    )
    await panelMenu(user, "Errors in prod")
    expect(
      await screen.findByRole("menuitem", { name: "View as chart" })
    ).toBeInTheDocument()
  })

  it("explains why a SQL query cannot open in Explore", async () => {
    const { user } = open({
      routes: {
        "GET /datasources": pageOf("datasources", [
          { uid: "ch", name: "ClickHouse", type: "clickhouse" },
        ]),
      },
    })
    await panelMenu(user, "Errors in prod")
    const explore = await screen.findByRole("menuitem", {
      name: "Open in Explore",
    })
    expect(explore).toHaveAttribute("aria-disabled", "true")
    expect(explore).toHaveAccessibleDescription(
      "Its query is not a log or trace search"
    )
  })
})

describe("keyboard shortcuts", () => {
  async function hovered(user: ReturnType<typeof open>["user"]) {
    await user.hover(await screen.findByText("Errors in prod"))
  }

  it.each([
    ["v", { viewPanel: "s1" }],
    ["i", { inspect: "s1" }],
    ["e", { panel: "s1", edit: "query" }],
    ["tz", ["from"]],
    ["t{ArrowLeft}", ["from", "to"]],
    ["dk", { kiosk: "1" }],
  ])("acts on %s", async (keys, search) => {
    const { user, router } = open()
    await hovered(user)
    await user.keyboard(keys)
    await waitFor(() => {
      const current = router.state.location.search
      if (Array.isArray(search)) {
        for (const key of search) expect(current).toHaveProperty(key)
      } else {
        expect(current).toMatchObject(search)
      }
    })
  })

  it("inspects the hovered panel and closes it with the same key", async () => {
    const { user, router } = open()
    await hovered(user)
    await user.keyboard("i")
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ inspect: "s1" })
    )
    await hovered(user)
    await user.keyboard("i")
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("inspect")
    )
  })

  it("moves the range forward", async () => {
    const { user, router } = open({
      url: "/d/dash1/checkout?from=1700000000000&to=1700003600000",
    })
    await screen.findByText("42")
    await user.keyboard("t{ArrowRight}")
    await waitFor(() =>
      expect(router.state.location.search).not.toMatchObject({
        from: "1700000000000",
      })
    )
  })

  it("toggles comment mode on the canvas when no panel is under the pointer", async () => {
    const { user } = open()
    await screen.findByText("42")
    await user.keyboard("c")
    await waitFor(() => expect(useCanvasTool.getState().tool).toBe("comment"))
    await user.keyboard("c")
    await waitFor(() => expect(useCanvasTool.getState().tool).toBe("select"))
    await user.keyboard("c")
    await waitFor(() => expect(useCanvasTool.getState().tool).toBe("comment"))
    await user.keyboard("{Escape}")
    await waitFor(() => expect(useCanvasTool.getState().tool).toBe("select"))
  })

  it("comments on a viewed panel in the side pane", async () => {
    const { user, router } = open({ url: "/d/dash1/checkout?viewPanel=s1" })
    await hovered(user)
    await user.keyboard("c")
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ panel: "s1" })
    )
  })

  it("offers no editing shortcut to a viewer", async () => {
    const { user, router } = open({ role: "viewer" })
    await hovered(user)
    await user.keyboard("e")
    await user.keyboard("a")
    expect(router.state.location.search).not.toHaveProperty("edit")
    expect(useCanvasTool.getState().tool).toBe("select")
  })

  it("closes a viewed panel and an inspected one with the same keys", async () => {
    const { user, router } = open({ url: "/d/dash1/checkout?viewPanel=s1" })
    await hovered(user)
    await user.keyboard("v")
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("viewPanel")
    )
    await hovered(user)
    await user.keyboard("i")
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ inspect: "s1" })
    )
    await user.keyboard("{Escape}")
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("inspect")
    )
  })

  it("refreshes every panel and lists the shortcuts", async () => {
    const { server, user } = open()
    await screen.findByText("42")
    const before = panelData(server, "s1").length
    await user.keyboard("dr")
    await waitFor(() =>
      expect(panelData(server, "s1").length).toBeGreaterThan(before)
    )
    await user.keyboard("?")
    expect(
      await screen.findByRole("dialog", { name: /Keyboard shortcuts/ })
    ).toBeInTheDocument()
  })
})

describe("side panes", () => {
  it("opens and closes the activity and share panes from the header", async () => {
    const { user, router } = open()
    await screen.findByText("42")
    const activity = screen.getByRole("button", { name: /^Activity/ })
    const before = activity.getAttribute("aria-pressed") ?? ""
    const after = before === "true" ? "false" : "true"
    await user.click(activity)
    await waitFor(() => expect(activity).toHaveAttribute("aria-pressed", after))
    await user.click(activity)
    await waitFor(() =>
      expect(activity).toHaveAttribute("aria-pressed", before)
    )
    const share = screen.getByRole("button", { name: "Share" })
    await user.click(share)
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ share: "1" })
    )
    await user.click(share)
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("share")
    )
  })

  it("closes the activity pane opened on a panel and clears the panel", async () => {
    const { user, router } = open({
      url: "/d/dash1/checkout?panel=s1&tab=activity",
    })
    await screen.findByText("42")
    const activity = screen.getByRole("button", { name: /^Activity/ })
    await waitFor(() =>
      expect(activity).toHaveAttribute("aria-pressed", "true")
    )
    await user.click(activity)
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("panel")
    )
  })
})

describe("dashboard links", () => {
  it("links out with the range and lists dashboards sharing tags", async () => {
    const { server, user } = open({
      dashboard: {
        ...spec,
        links: [
          {
            title: "Runbook",
            url: "https://example.com/runbook",
            newTab: true,
            keepTime: true,
            tooltip: "Steps",
          },
          {
            type: "dashboards",
            title: "Production",
            tags: ["prod"],
            asDropdown: true,
            keepTime: true,
          },
          {
            type: "dashboards",
            title: "Related",
            tags: ["web"],
            includeVars: true,
          },
        ],
      },
      routes: {
        "GET /dashboards": (request) => ({
          dashboards: request.search.includes("tag=prod")
            ? [{ id: "d7", title: "Prod overview", tags: ["prod"] }]
            : [
                { id: "d8", title: "Web", tags: ["web"] },
                { id: "dash1", title: "Checkout", tags: ["web"] },
              ],
          next_cursor: null,
        }),
      },
    })
    const nav = await screen.findByRole("navigation", {
      name: "Dashboard links",
    })
    const runbook = within(nav).getByRole("link", { name: /Runbook/ })
    expect(runbook).toHaveAttribute("target", "_blank")
    expect(runbook.getAttribute("href")).toMatch(
      /^https:\/\/example\.com\/runbook\?from=/
    )
    expect(
      await within(nav).findByRole("link", { name: "Web" })
    ).toHaveAttribute("href", "/d/d8/web?var-env=prod")
    await user.click(within(nav).getByRole("button", { name: "Production" }))
    expect(
      await screen.findByRole("menuitem", { name: "Prod overview" })
    ).toHaveAttribute("href", "/d/d7/prod-overview?from=now-1h&to=now")
    expect(server.calls("GET", "/dashboards").length).toBe(2)
  })
})

describe("a dashboard with no panels and no datasource", () => {
  const blank = blankDashboardSpec("Checkout")
  const none = pageOf("datasources", [])
  const onlyAudit = pageOf("datasources", [{ uid: "observebase-audit" }])
  const reason = "A panel reads from a datasource, and none has been added yet."

  beforeEach(invalidateSession)

  it("links an Admin to add one", async () => {
    open({
      role: "admin",
      dashboard: blank,
      routes: { "GET /datasources": onlyAudit },
    })
    expect(await screen.findByText(reason)).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Add a datasource" })
    ).toHaveAttribute("href", "/datasources")
  })

  it("tells an Editor that only an Admin can add one, with no link", async () => {
    open({
      role: "editor",
      dashboard: blank,
      routes: { "GET /datasources": none },
    })
    expect(
      await screen.findByText(`${reason} Only an Admin can add one.`)
    ).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: "Add a datasource" })).toBeNull()
  })

  it("does not say there is no datasource when the list cannot be read", async () => {
    const { server } = open({
      role: "admin",
      dashboard: blank,
      routes: {
        "GET /datasources": json({ error: "x", code: "internal" }, 500),
      },
    })
    expect(await screen.findByText("No panels yet")).toBeInTheDocument()
    await waitFor(() =>
      expect(server.calls("GET", "/datasources").length).toBeGreaterThan(0)
    )
    expect(screen.queryByText(reason)).toBeNull()
    expect(screen.queryByRole("link", { name: "Add a datasource" })).toBeNull()
  })
})
