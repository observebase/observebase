import { screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { screenWidth } from "@/test/screen-width"
import { ada, renderApp } from "@/test/web-app"

vi.hoisted(() => {
  history.replaceState(null, "", "/w/payments/agents")
})

function workspace(slug: string, name: string) {
  return {
    slug,
    name,
    role: "admin",
    state: "active",
    url: `http://localhost/w/${slug}/`,
  }
}

function openPayments(url = "/agents") {
  renderApp(url, {
    base: "/w/payments",
    principal: { ...ada, manages_install: true },
    routes: {
      "GET /instance": { workspace_mode: "multi" },
      "GET /me/workspaces": {
        workspaces: [
          workspace("search", "Search"),
          workspace("payments", "Payments"),
        ],
        ask: [],
      },
    },
  })
}

async function mainNav() {
  const nav = await screen.findByRole("navigation", { name: "Main" })
  await within(nav).findByRole("link", { name: "Home" })
  return within(nav)
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  localStorage.clear()
})

describe("the workspace in the open edition's navigation", () => {
  it("names the current workspace and offers no switcher", async () => {
    screenWidth(1400)
    openPayments()
    const nav = await mainNav()
    expect(
      await nav.findByRole("group", { name: "Workspace: Payments" })
    ).toHaveTextContent("Payments")
    expect(nav.queryByRole("button", { name: /^Workspace:/ })).toBeNull()
    expect(screen.queryByText(/manage workspaces/i)).toBeNull()
  })

  it("has no workspace in the rail", async () => {
    screenWidth(1000)
    openPayments()
    const nav = await mainNav()
    expect(nav.queryByRole("button", { name: /^Workspace:/ })).toBeNull()
  })

  it("names the workspace under the wordmark on the phone Home", async () => {
    screenWidth(390)
    openPayments("/")
    const menuButton = await screen.findByRole("button", { name: "Menu" })
    const bar = within(menuButton.closest("header") ?? document.body)
    expect(bar.getByRole("link", { name: "Observebase home" })).toBeVisible()
    expect(await bar.findByText("Payments")).toBeVisible()
  })
})
