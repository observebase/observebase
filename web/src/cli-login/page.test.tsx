import { screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ada, problem, renderApp, type Routes } from "@/test/web-app"

import { computerText, loopbackUrl } from "./loopback"

const request = {
  id: "r1",
  label: "ada-laptop",
  access: "read",
  redirect_host: "127.0.0.1:43123",
  user: { name: "Ada Lovelace", email: "ada@example.com" },
  expires_at: "2026-12-04T00:10:00Z",
}

function signIn(routes: Routes = {}) {
  const assign = vi.fn()
  vi.spyOn(window.location, "assign").mockImplementation(assign)
  const app = renderApp("/cli-login/r1", {
    routes: { "GET /auth/cli/requests/r1": request, ...routes },
  })
  return { ...app, assign }
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe("loopback address", () => {
  it.each([
    ["http://127.0.0.1:43123/callback?code=x", true],
    ["http://[::1]:8/callback?code=x", true],
    ["https://127.0.0.1:43123/callback", false],
    ["http://localhost:43123/callback", false],
    ["http://evil.example/callback", false],
    ["javascript:alert(1)", false],
    ["not a url", false],
  ])("opens %s: %s", (raw, opened) => {
    expect(loopbackUrl(raw)).toBe(opened ? raw : null)
  })

  it("names a computer that gave no name", () => {
    expect(computerText(null)).toBe("a computer that gave no name")
    expect(computerText("desk")).toBe("desk")
  })
})

describe("CLI sign-in page", () => {
  it("opens for a user signed in at the root without a workspace role", async () => {
    signIn({
      "GET /auth/session": {
        authenticated: true,
        principal: { ...ada, role: "" },
      },
    })
    expect(
      await screen.findByRole("heading", {
        name: "Sign in the observebase CLI",
      })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole("heading", {
        name: "You are not a member of any workspace",
      })
    ).toBeNull()
  })

  it("keeps the next visit to Home from opening the home dashboard", async () => {
    sessionStorage.clear()
    signIn()
    expect(
      await screen.findByRole("heading", {
        name: "Sign in the observebase CLI",
      })
    ).toBeInTheDocument()
    expect(sessionStorage.getItem("observebase.home-dashboard-checked")).toBe(
      "1"
    )
  })

  it("sends a signed-out visitor to sign in and back", async () => {
    const { router } = renderApp("/cli-login/r1", { principal: null })
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"))
    expect(router.state.location.search).toEqual({
      return_to: "/cli-login/r1",
    })
  })

  it("asks to allow the CLI and returns to it", async () => {
    const { user, assign, calls } = signIn({
      "POST /auth/cli/requests/r1/approve": Response.json({
        redirect_to: "http://127.0.0.1:43123/callback?code=obl_x&state=s",
      }),
    })
    expect(
      await screen.findByRole("heading", {
        name: "Sign in the observebase CLI",
      })
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        "Allow the observebase CLI on ada-laptop to act as you, Ada Lovelace (ada@example.com)?"
      )
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        "After you answer, your browser returns to 127.0.0.1:43123."
      )
    ).toBeInTheDocument()
    expect(document.title).toBe("Sign in the observebase CLI - Observebase")
    await user.click(screen.getByRole("button", { name: "Allow" }))
    expect(
      await screen.findByText("Allowed. Return to your terminal.")
    ).toBeInTheDocument()
    expect(assign).toHaveBeenCalledWith(
      "http://127.0.0.1:43123/callback?code=obl_x&state=s"
    )
    expect(calls("POST", "/auth/cli/requests/r1/approve")).toHaveLength(1)
    expect(screen.getByRole("button", { name: "Cancel" })).toBeDisabled()
  })

  it.each([
    ["read", "This sign-in only reads.", "This sign-in can make changes."],
    ["write", "This sign-in can make changes.", "This sign-in only reads."],
  ])("says what a %s sign-in may do", async (access, shown, absent) => {
    signIn({ "GET /auth/cli/requests/r1": { ...request, access } })
    expect(await screen.findByText(shown)).toBeInTheDocument()
    expect(screen.queryByText(absent)).toBeNull()
  })

  it("cancels the sign-in", async () => {
    const { user, assign } = signIn({
      "GET /auth/cli/requests/r1": { ...request, label: null },
      "POST /auth/cli/requests/r1/deny": Response.json({
        redirect_to: "http://127.0.0.1:43123/callback?error=access_denied",
      }),
    })
    expect(
      await screen.findByText(/on a computer that gave no name to act as you/)
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    expect(
      await screen.findByText("Cancelled. Return to your terminal.")
    ).toBeInTheDocument()
    expect(assign).toHaveBeenCalledWith(
      "http://127.0.0.1:43123/callback?error=access_denied"
    )
  })

  it("opens nothing but the loopback address", async () => {
    const { user, assign } = signIn({
      "POST /auth/cli/requests/r1/approve": Response.json({
        redirect_to: "https://evil.example/callback?code=x",
      }),
    })
    await user.click(await screen.findByRole("button", { name: "Allow" }))
    expect(
      await screen.findByText(
        /got an address back that this page will not open/
      )
    ).toBeInTheDocument()
    expect(assign).not.toHaveBeenCalled()
  })

  it("shows an answer problem and lets the user try again", async () => {
    const { user } = signIn({
      "POST /auth/cli/requests/r1/approve": problem(
        500,
        "internal",
        "Store down"
      ),
    })
    await user.click(await screen.findByRole("button", { name: "Allow" }))
    expect(await screen.findByText(/Store down/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Allow" })).toBeEnabled()
  })

  it.each([
    [
      "the sign-in is gone",
      { "GET /auth/cli/requests/r1": problem(404, "not_found") },
      "This sign-in is no longer open",
    ],
    [
      "another browser started it",
      { "GET /auth/cli/requests/r1": problem(403, "browser_mismatch") },
      "This sign-in was started in another browser",
    ],
    [
      "an answer finds it gone",
      { "POST /auth/cli/requests/r1/deny": problem(404, "not_found") },
      "This sign-in is no longer open",
    ],
  ])("says when %s", async (name, routes, heading) => {
    const { user } = signIn(routes)
    if (name.startsWith("an answer")) {
      await user.click(await screen.findByRole("button", { name: "Cancel" }))
    }
    expect(
      await screen.findByRole("heading", { name: heading })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Go to Observebase" })
    ).toHaveAttribute("href", "/")
    expect(
      screen.getByText("observebase login --browser", { selector: "code" })
    ).toBeInTheDocument()
  })

  it("offers a retry when the sign-in cannot be loaded", async () => {
    signIn({ "GET /auth/cli/requests/r1": problem(500, "internal") })
    expect(
      await screen.findByText("Could not load this sign-in")
    ).toBeInTheDocument()
  })
})
