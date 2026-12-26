import { screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { screenWidth } from "@/test/screen-width"
import { ada, renderApp, type Routes } from "@/test/web-app"

vi.hoisted(() => {
  history.replaceState(null, "", "/w/payments/agents")
})

function workspace(
  slug: string,
  name: string,
  role: "admin" | "editor" | "viewer",
  state: "active" | "suspended" = "active"
) {
  return { slug, name, role, state, url: `http://localhost/w/${slug}/` }
}

const multi: Routes = {
  "GET /instance": { workspace_mode: "multi" },
  "GET /me/workspaces": {
    workspaces: [
      workspace("payments", "Payments", "admin"),
      workspace("search", "Search", "viewer"),
      workspace("support", "Support", "editor", "suspended"),
    ],
    ask: [],
  },
}

function inPayments(
  options: { installSuperuser?: boolean; url?: string } = {}
) {
  return renderApp(options.url ?? "/agents", {
    base: "/w/payments",
    principal: {
      ...ada,
      manages_install: options.installSuperuser ?? false,
    },
    routes: multi,
  })
}

async function mainNav() {
  const nav = await screen.findByRole("navigation", { name: "Main" })
  await within(nav).findByRole("link", { name: "Home" })
  return nav
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  localStorage.clear()
})

describe("the workspace switcher", () => {
  it("lists the user's workspaces with their roles and opens each at its base", async () => {
    screenWidth(1400)
    const { user } = inPayments({ installSuperuser: true })
    const nav = await mainNav()
    await user.click(
      await within(nav).findByRole("button", { name: "Workspace: Payments" })
    )
    const menu = await screen.findByRole("menu", { name: "Workspaces" })
    const rows = within(menu).getAllByRole("menuitem")
    expect(rows.map((row) => row.getAttribute("href"))).toEqual([
      "/w/payments/",
      "/w/search/",
      "/w/support/",
      "/workspaces?from=payments",
    ])
    expect(rows.map((row) => row.textContent)).toEqual([
      "PPaymentsAdmin",
      "SSearchViewer",
      "SSupportEditorSuspended",
      "Manage workspaces",
    ])
    expect(rows[0]).toHaveAttribute("aria-current", "true")
    expect(rows[1]).not.toHaveAttribute("aria-current")
  })

  it("names the only workspace and offers no list", async () => {
    screenWidth(1400)
    renderApp("/agents", {
      base: "/w/payments",
      routes: {
        "GET /instance": { workspace_mode: "single" },
        "GET /me/workspaces": {
          workspaces: [workspace("payments", "Payments", "admin")],
          ask: [],
        },
      },
    })
    const nav = await mainNav()
    expect(
      await within(nav).findByRole("group", { name: "Workspace: Payments" })
    ).toBeVisible()
    expect(
      within(nav).queryByRole("button", { name: /^Workspace:/ })
    ).toBeNull()
  })

  it("offers Manage workspaces only to a Superuser", async () => {
    screenWidth(1400)
    const { user } = inPayments()
    const nav = await mainNav()
    await user.click(
      await within(nav).findByRole("button", { name: "Workspace: Payments" })
    )
    const menu = await screen.findByRole("menu", { name: "Workspaces" })
    expect(within(menu).getAllByRole("menuitem")).toHaveLength(3)
    expect(
      within(menu).queryByRole("menuitem", { name: "Manage workspaces" })
    ).not.toBeInTheDocument()
  })

  it("shows the workspace mark in the rail and opens the list beside it", async () => {
    screenWidth(1000)
    const { user } = inPayments()
    const nav = await mainNav()
    await user.click(
      await within(nav).findByRole("button", { name: "Workspace: Payments" })
    )
    const menu = await screen.findByRole("menu", { name: "Workspaces" })
    expect(
      within(menu).getByRole("menuitem", { name: /Search/ })
    ).toHaveAttribute("href", "/w/search/")
  })

  it("names the workspace under the phone title and starts the menu with the switcher", async () => {
    screenWidth(390)
    const { user } = inPayments({ url: "/settings" })
    const menuButton = await screen.findByRole("button", { name: "Menu" })
    const bar = within(menuButton.closest("header") ?? document.body)
    expect(await bar.findByText("Payments")).toBeVisible()
    await user.click(menuButton)
    const sheet = await screen.findByRole("dialog", { name: "Menu" })
    const buttons = await within(sheet).findAllByRole("button")
    expect(buttons[0]).toHaveAccessibleName("Workspace: Payments")
  })
})
