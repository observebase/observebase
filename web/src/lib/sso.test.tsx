import { screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { renderApp } from "@/test/web-app"

function signedOut(session: object) {
  return renderApp("/login?return_to=%2Fd%2F1", {
    principal: null,
    routes: { "GET /auth/session": { authenticated: false, ...session } },
  })
}

describe("single sign-on", () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.resetModules()
    history.replaceState(null, "", "/")
  })

  it("is a second way in, named by the server, that returns to the same page", async () => {
    signedOut({ sso_label: "Example SSO" })
    expect(
      await screen.findByRole("link", { name: "Continue with Example SSO" })
    ).toHaveAttribute("href", "/api/v1/auth/sso/login?return_to=%2Fd%2F1")
    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute(
      "href",
      "/api/v1/auth/login?return_to=%2Fd%2F1"
    )
  })

  it("is the only button when the server has no other way in", async () => {
    signedOut({ sso_label: "Example SSO", sso_only: true })
    expect(
      await screen.findByRole("link", { name: "Continue with Example SSO" })
    ).toHaveAttribute("href", "/api/v1/auth/sso/login?return_to=%2Fd%2F1")
    expect(screen.getAllByRole("link")).toHaveLength(1)
  })

  it("leaves the login page with one button when the server offers none", async () => {
    signedOut({})
    await screen.findByRole("link", { name: "Sign in" })
    await waitFor(() => {
      expect(screen.getAllByRole("link")).toHaveLength(1)
    })
  })

  it("learns from a workspace's login page that the server has no identity provider", async () => {
    history.replaceState(null, "", "/w/payments/login")
    vi.resetModules()
    vi.stubGlobal(
      "fetch",
      vi.fn((path: string) =>
        Promise.resolve(
          path === "/api/v1/auth/session"
            ? Response.json({ authenticated: false, sign_in_off: true })
            : Response.json({}, { status: 401 })
        )
      )
    )
    const auth = await import("./auth")
    const session = await auth.getSession()
    if (session.authenticated) throw new Error("signed in")
    await expect(auth.signInOptions(session)).resolves.toEqual({
      authenticated: false,
      signInOff: true,
    })
  })

  it("asks the root of the server from a workspace's login page", async () => {
    history.replaceState(null, "", "/w/payments/login")
    vi.resetModules()
    const fetch = vi.fn((path: string) =>
      Promise.resolve(
        path === "/api/v1/auth/session"
          ? Response.json({ authenticated: false, sso_label: "Example SSO" })
          : Response.json({}, { status: 401 })
      )
    )
    vi.stubGlobal("fetch", fetch)
    const auth = await import("./auth")
    const session = await auth.getSession()
    if (session.authenticated) throw new Error("signed in")
    await expect(auth.signInOptions(session)).resolves.toMatchObject({
      ssoLabel: "Example SSO",
    })

    fetch.mockRejectedValue(new Error("offline"))
    await expect(auth.signInOptions(session)).resolves.toEqual({
      authenticated: false,
    })
  })
})
