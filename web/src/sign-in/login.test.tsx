import { screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ada, problem, renderApp, type Principal } from "@/test/web-app"

afterEach(() => {
  vi.unstubAllGlobals()
})

function serverWithLink(answer: () => Response) {
  let signedIn: Principal | null = null
  return {
    "GET /auth/session": () =>
      signedIn === null
        ? { authenticated: false, sign_in_off: true }
        : { authenticated: true, principal: signedIn },
    "POST /auth/link": () => {
      const response = answer()
      if (response.ok) signedIn = ada
      return response
    },
  }
}

const accepted = () => new Response(null, { status: 204 })

describe("signing in without an identity provider", () => {
  it("says how to get in when the visitor has no link", async () => {
    renderApp("/login", { routes: serverWithLink(accepted) })
    expect(await screen.findByText(/one-time link.*sign-in-link/)).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Read how to sign in" })
    ).toHaveAttribute(
      "href",
      "https://docs.observebase.com/get-started/install#sign-in-without-an-identity-provider"
    )
    expect(screen.queryByRole("link", { name: "Sign in" })).toBeNull()
  })

  it("spends a setup link only on submit and takes it out of the address", async () => {
    let answer = () => problem(400, "invalid_email")
    const { calls, router, user } = renderApp("/login#setup=obs_first", {
      routes: serverWithLink(() => answer()),
    })
    const email = await screen.findByLabelText("Email")
    await waitFor(() => expect(router.state.location.hash).toBe(""))
    expect(calls("POST", "/auth/link")).toHaveLength(0)

    await user.type(email, "ada")
    await user.type(screen.getByLabelText("Name"), "Ada")
    const create = screen.getByRole("button", {
      name: "Create the first Admin",
    })
    await user.click(create)
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Enter a full email address"
    )
    expect(email).toHaveAttribute("aria-invalid", "true")

    answer = accepted
    await user.type(email, "@example.com")
    await user.click(create)
    await waitFor(() =>
      expect(router.state.location.pathname).not.toBe("/login")
    )
    expect(calls("POST", "/auth/link").at(-1)?.body).toEqual({
      token: "obs_first",
      email: "ada@example.com",
      name: "Ada",
    })
  })

  it("asks an existing Admin for nothing and explains a refused link", async () => {
    const { calls, user } = renderApp("/login#sign_in=obs_again", {
      routes: serverWithLink(() => problem(403, "link_refused")),
    })
    await user.click(await screen.findByRole("button", { name: "Sign in" }))
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "already used, has expired"
    )
    expect(screen.queryByLabelText("Email")).toBeNull()
    expect(calls("POST", "/auth/link")[0]?.body).toEqual({ token: "obs_again" })
  })

  it("offers the provider in place of a link once the server has one", async () => {
    renderApp("/login#sign_in=obs_old", {
      routes: {
        "GET /auth/session": {
          authenticated: false,
          sign_in_off: false,
          sso_label: "Example SSO",
        },
      },
    })
    expect(
      await screen.findByRole("link", { name: "Continue with Example SSO" })
    ).toBeVisible()
    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute(
      "href",
      "/api/v1/auth/login?return_to=%2F"
    )
    expect(screen.queryByRole("button", { name: "Sign in" })).toBeNull()
  })

  it("says the server is unreachable when the request fails", async () => {
    const { user } = renderApp("/login#sign_in=obs_again", {
      routes: serverWithLink(() => {
        throw new TypeError("offline")
      }),
    })
    await user.click(await screen.findByRole("button", { name: "Sign in" }))
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Observebase is unavailable"
    )
  })
})
