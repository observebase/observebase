import { screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ada, renderApp, renderPage } from "@/test/web-app"

import { OutsideWorkspacePage } from "./outside-workspace"

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("signed in outside a workspace", () => {
  it("tells a user with no membership at the root", async () => {
    renderApp("/", {
      routes: {
        "GET /auth/session": {
          authenticated: true,
          principal: { ...ada, role: "" },
        },
        "GET /me/workspaces": {
          workspaces: [],
          ask: [{ name: "Grace", email: "grace@example.com" }],
        },
      },
    })
    expect(
      await screen.findByRole("heading", {
        name: "You are not a member of any workspace",
      })
    ).toBeVisible()
    expect(
      await screen.findByRole("link", { name: "grace@example.com" })
    ).toHaveAttribute("href", "mailto:grace@example.com")
    expect(
      screen.getByRole("list", { name: "Admins who can invite you" })
    ).toHaveTextContent("Grace grace@example.com")
    expect(screen.getByRole("button", { name: "Sign out" })).toBeVisible()
    expect(
      screen.queryByRole("link", { name: "Go to your workspace" })
    ).toBeNull()
  })

  it("says so at the root when the user's only workspace is suspended", async () => {
    renderApp("/", {
      routes: {
        "GET /auth/session": {
          authenticated: true,
          principal: { ...ada, role: "" },
        },
        "GET /me/workspaces": {
          workspaces: [
            {
              slug: "support",
              name: "Support",
              role: "editor",
              state: "suspended",
              url: "http://localhost/w/support/",
            },
          ],
          ask: [{ name: "Grace", email: "grace@example.com" }],
        },
      },
    })
    expect(
      await screen.findByRole("heading", { name: "Support is suspended" })
    ).toBeVisible()
    expect(
      screen.getByRole("list", { name: "Superusers who can resume it" })
    ).toHaveTextContent("Grace grace@example.com")
  })

  it("names a workspace it cannot open and links to the user's home", async () => {
    renderPage(<OutsideWorkspacePage workspaceBase="/w/payments" />)
    expect(
      await screen.findByRole("heading", { name: "Workspace not found" })
    ).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Go to your workspace" })
    ).toHaveAttribute("href", "/")
    expect(
      screen.queryByRole("list", { name: "Admins who can invite you" })
    ).toBeNull()
  })
})

describe("under a workspace base", () => {
  it("sends a signed-out visitor to sign in and back to the same workspace page", async () => {
    const { router } = renderApp("/dashboards?q=pay", {
      base: "/w/payments",
      principal: null,
    })
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"))
    expect(router.state.location.publicHref).toMatch(/^\/w\/payments\/login\?/)
    expect(router.state.location.search).toEqual({
      return_to: "/w/payments/dashboards?q=pay",
    })
  })

  it("keeps the base on the app's own links", async () => {
    renderApp("/dashboards", { base: "/w/payments" })
    expect(
      await screen.findByRole("link", { name: "Observebase home" })
    ).toHaveAttribute("href", "/w/payments/")
  })
})
