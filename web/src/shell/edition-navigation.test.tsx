import { screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import type { Edition } from "@/edition/slots"
import { screenWidth } from "@/test/screen-width"
import { ada, renderApp } from "@/test/web-app"

vi.mock("@/edition", (): { edition: Edition } => ({
  edition: {
    SidebarWorkspace: () => <p>sidebar slot</p>,
    RailWorkspace: () => <p>rail slot</p>,
  },
}))

async function openNav() {
  renderApp("/agents", {
    principal: { ...ada, manages_install: true },
    routes: {
      "GET /instance": { workspace_mode: "single" },
      "GET /me/workspaces": {
        workspaces: [
          {
            slug: "default",
            name: "Acme",
            role: "admin",
            state: "active",
            url: "http://localhost/w/default/",
          },
        ],
        ask: [],
      },
    },
  })
  const nav = await screen.findByRole("navigation", { name: "Main" })
  await within(nav).findByRole("link", { name: "Home" })
  return within(nav)
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  localStorage.clear()
})

describe("an edition's navigation slots", () => {
  it("replaces the name in the sidebar", async () => {
    screenWidth(1400)
    const nav = await openNav()
    expect(nav.getByText("sidebar slot")).toBeVisible()
    expect(nav.queryByRole("group", { name: /^Workspace:/ })).toBeNull()
  })

  it("adds its own to the rail", async () => {
    screenWidth(1000)
    expect((await openNav()).getByText("rail slot")).toBeVisible()
  })
})
