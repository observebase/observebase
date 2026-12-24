import { screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { problem, renderApp, type Routes } from "@/test/web-app"

vi.hoisted(() => {
  history.replaceState(null, "", "/w/support/dashboards")
})

function workspace(
  slug: string,
  name: string,
  state: "active" | "suspended" = "active"
) {
  return {
    slug,
    name,
    role: "editor" as const,
    state,
    url: `http://localhost/w/${slug}/`,
  }
}

function openSupport(routes: Routes) {
  return renderApp("/dashboards", {
    base: "/w/support",
    routes: {
      "GET /me": problem(404, "not_found", "Not found"),
      ...routes,
    },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("a workspace the user cannot open", () => {
  it("says a suspended workspace is suspended and offers the others", async () => {
    openSupport({
      "GET /me/workspaces": {
        workspaces: [
          workspace("payments", "Payments"),
          workspace("support", "Support", "suspended"),
          workspace("search", "Search", "suspended"),
        ],
        ask: [],
      },
    })
    expect(
      await screen.findByRole("heading", { name: "Support is suspended" })
    ).toBeVisible()
    const others = screen.getByRole("navigation", {
      name: "Your other workspaces",
    })
    expect(
      within(others)
        .getAllByRole("link")
        .map((link) => link.getAttribute("href"))
    ).toEqual(["/w/payments/"])
    expect(screen.queryByRole("button", { name: "Sign out" })).toBeNull()
  })

  it("names Superusers to ask when it was the user's only workspace", async () => {
    openSupport({
      "GET /me/workspaces": {
        workspaces: [workspace("support", "Support", "suspended")],
        ask: [{ name: "Grace", email: "grace@example.com" }],
      },
    })
    expect(
      await screen.findByRole("heading", { name: "Support is suspended" })
    ).toBeVisible()
    expect(
      screen.getByRole("list", { name: "Superusers who can resume it" })
    ).toHaveTextContent("Grace grace@example.com")
    expect(screen.getByRole("button", { name: "Sign out" })).toBeVisible()
  })

  it("says Workspace not found when the user has no such workspace", async () => {
    openSupport({
      "GET /me/workspaces": {
        workspaces: [workspace("payments", "Payments")],
        ask: [],
      },
    })
    expect(
      await screen.findByRole("heading", { name: "Workspace not found" })
    ).toBeVisible()
  })
})
