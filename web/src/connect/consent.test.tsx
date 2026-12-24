import { screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ada, problem, renderApp, type Routes, type Sent } from "@/test/web-app"

import {
  clientText,
  clientTextAtStart,
  remoteWarning,
  returnUrl,
} from "./consent-text"

const request = {
  id: "r1",
  client: {
    id: "c1",
    name: "Claude Code",
    registered_at: "2026-12-04T00:00:00Z",
    redirect_host: "localhost:33418",
    local: true,
  },
  user: {
    id: "u1",
    name: "Ada Lovelace",
    email: "ada@example.com",
    role: "editor" as const,
  },
  workspace: null,
  replaces_grant: false,
  expires_at: "2026-12-04T01:00:00Z",
}

function member(slug: string, name: string, state = "active") {
  return {
    slug,
    name,
    role: "editor",
    state,
    url: `http://localhost/w/${slug}`,
  }
}

function inWorkspaces(routes: Routes = {}) {
  return consent({
    "GET /instance": { workspace_mode: "multi" },
    "GET /me/workspaces": {
      workspaces: [
        member("acme", "Acme"),
        member("payments", "Payments"),
        member("old", "Old", "suspended"),
      ],
    },
    "GET /oauth/requests/r1": (sent: Sent) => ({
      ...request,
      user: {
        ...request.user,
        role: sent.base === "" ? null : "viewer",
      },
    }),
    "POST /oauth/requests/r1/approve": () =>
      Response.json({
        redirect_to: "http://localhost:33418/callback?code=abc",
      }),
    "POST /oauth/requests/r1/deny": () =>
      Response.json({
        redirect_to: "http://localhost:33418/callback?error=access_denied",
      }),
    ...routes,
  })
}

function consent(routes: Routes = {}) {
  const assign = vi.fn()
  vi.spyOn(window.location, "assign").mockImplementation(assign)
  const app = renderApp("/connect/r1", {
    routes: { "GET /oauth/requests/r1": request, ...routes },
  })
  return { ...app, assign }
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("consent text", () => {
  it.each([
    [null, "an unnamed MCP client", "An unnamed MCP client"],
    ["Cursor", "Cursor", "Cursor"],
  ])("names client %j", (name, inline, start) => {
    expect(clientText(name)).toBe(inline)
    expect(clientTextAtStart(name)).toBe(start)
  })

  it.each([
    [
      null,
      "Unverified client. It gave no name, and approving sends your access to evil.example,",
    ],
    [
      "Claude",
      'Unverified client. "Claude" is only the name it gave, and approving sends your access to evil.example,',
    ],
  ])("warns about a remote client named %j", (name, start) => {
    expect(remoteWarning(name, "evil.example").startsWith(start)).toBe(true)
  })

  it.each([
    [
      "http://localhost:33418/callback?code=x",
      "http://localhost:33418/callback?code=x",
    ],
    ["https://agent.example/cb", "https://agent.example/cb"],
    ["javascript:alert(1)", null],
    ["data:text/html,hi", null],
    ["not a url", null],
  ])("opens only web addresses: %s", (raw, opened) => {
    expect(returnUrl(raw)).toBe(opened)
  })
})

describe("Consent page", () => {
  it("opens for a user signed in at the root without a workspace role", async () => {
    consent({
      "GET /auth/session": {
        authenticated: true,
        principal: { ...ada, role: "" },
      },
    })
    expect(
      await screen.findByRole("heading", {
        name: "Connect Claude Code to Observebase",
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
    consent()
    expect(
      await screen.findByRole("heading", {
        name: "Connect Claude Code to Observebase",
      })
    ).toBeInTheDocument()
    expect(sessionStorage.getItem("observebase.home-dashboard-checked")).toBe(
      "1"
    )
  })

  it("sends a signed-out visitor to sign in and back", async () => {
    const { router } = renderApp("/connect/r1", { principal: null })
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"))
    expect(router.state.location.search).toEqual({ return_to: "/connect/r1" })
  })

  it("explains what a local client may do and approves it", async () => {
    const { user, assign, calls } = consent({
      "POST /oauth/requests/r1/approve": Response.json({
        redirect_to: "http://localhost:33418/callback?code=abc",
      }),
    })
    expect(
      await screen.findByRole("heading", {
        name: "Connect Claude Code to Observebase",
      })
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        "Acts as you, Ada Lovelace (ada@example.com), with your access"
      )
    ).toBeInTheDocument()
    expect(screen.queryByText(/After you approve/)).not.toBeInTheDocument()
    expect(
      screen.getByText(/receives this approval on this computer/)
    ).toBeInTheDocument()
    expect(screen.queryByText("Unverified")).not.toBeInTheDocument()
    expect(document.title).toBe("Connect an agent - Observebase")
    await user.click(screen.getByRole("button", { name: "Approve" }))
    expect(
      await screen.findByText("Approved. Returning to localhost:33418.")
    ).toBeInTheDocument()
    expect(assign).toHaveBeenCalledWith(
      "http://localhost:33418/callback?code=abc"
    )
    expect(
      calls("POST", "/oauth/requests/r1/approve").map((sent) => sent.base)
    ).toEqual([""])
    expect(screen.getByRole("button", { name: "Deny" })).toBeDisabled()
    expect(calls("GET", "/me/workspaces")).toHaveLength(0)
  })

  it("approves a connection that names a workspace through that workspace", async () => {
    const { user, calls } = inWorkspaces({
      "GET /oauth/requests/r1": (sent: Sent) => ({
        ...request,
        workspace: "payments",
        user: {
          ...request.user,
          role: sent.base === "/w/payments" ? "viewer" : null,
        },
      }),
    })
    expect(await screen.findByText("Workspace: Payments")).toBeInTheDocument()
    expect(await screen.findByText(/^Acts as you/)).toBeInTheDocument()
    expect(
      screen.queryByRole("combobox", { name: "Workspace" })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Approve" }))
    await screen.findByText("Approved. Returning to localhost:33418.")
    expect(
      calls("POST", "/oauth/requests/r1/approve").map((sent) => sent.base)
    ).toEqual(["/w/payments"])
  })

  it("picks the workspace of a bare connection before approving", async () => {
    const { user, calls } = inWorkspaces()
    const picker = await screen.findByRole("combobox", { name: "Workspace" })
    expect(screen.getByRole("button", { name: "Approve" })).toBeDisabled()
    await user.click(picker)
    await user.click(await screen.findByRole("option", { name: "Acme" }))
    expect(
      screen.queryByRole("option", { name: "Old" })
    ).not.toBeInTheDocument()
    expect(await screen.findByText(/^Acts as you/)).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Approve" }))
    await screen.findByText("Approved. Returning to localhost:33418.")
    expect(
      calls("POST", "/oauth/requests/r1/approve").map((sent) => sent.base)
    ).toEqual(["/w/acme"])
  })

  it("picks the one active workspace a user belongs to", async () => {
    const { user, calls } = inWorkspaces({
      "GET /me/workspaces": {
        workspaces: [member("acme", "Acme"), member("old", "Old", "suspended")],
      },
    })
    expect(await screen.findByText(/^Acts as you/)).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Approve" }))
    await screen.findByText("Approved. Returning to localhost:33418.")
    expect(
      calls("POST", "/oauth/requests/r1/approve").map((sent) => sent.base)
    ).toEqual(["/w/acme"])
  })

  it("cannot approve for a user in no active workspace", async () => {
    inWorkspaces({ "GET /me/workspaces": { workspaces: [] } })
    expect(
      await screen.findByText(/not a member of any active workspace/)
    ).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Approve" })).toBeDisabled()
  })

  it("denies at the root for a connection that names a workspace", async () => {
    const { user, calls } = inWorkspaces({
      "GET /oauth/requests/r1": { ...request, workspace: "acme" },
    })
    await user.click(await screen.findByRole("button", { name: "Deny" }))
    await screen.findByText("Denied. Returning to localhost:33418.")
    expect(
      calls("POST", "/oauth/requests/r1/deny").map((sent) => sent.base)
    ).toEqual([""])
  })

  it("warns about an unverified remote client and denies it", async () => {
    const { user, assign } = consent({
      "GET /oauth/requests/r1": {
        ...request,
        client: {
          ...request.client,
          name: null,
          local: false,
          redirect_host: "agent.example",
        },
        replaces_grant: true,
      },
      "POST /oauth/requests/r1/deny": Response.json({
        redirect_to: "https://agent.example/cb?error=denied",
      }),
    })
    expect(
      await screen.findByRole("heading", {
        name: "Connect an unnamed MCP client to Observebase",
      })
    ).toBeInTheDocument()
    expect(screen.getByText("Unverified")).toBeInTheDocument()
    expect(
      screen.getByText(/^Unverified client\. It gave no name/)
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        "You connected this client before. Approving replaces that connection."
      )
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Deny" }))
    expect(
      await screen.findByText("Denied. Returning to agent.example.")
    ).toBeInTheDocument()
    expect(assign).toHaveBeenCalledWith("https://agent.example/cb?error=denied")
  })

  it("refuses to open an address that is not a web page", async () => {
    const { user, assign } = consent({
      "POST /oauth/requests/r1/approve": Response.json({
        redirect_to: "javascript:alert(1)",
      }),
    })
    await user.click(await screen.findByRole("button", { name: "Approve" }))
    expect(
      await screen.findByText(
        /got an address back that this page will not open/
      )
    ).toBeInTheDocument()
    expect(assign).not.toHaveBeenCalled()
    expect(screen.queryByText(/^Approved\./)).not.toBeInTheDocument()
  })

  it("points to Settings when the user has too many agents", async () => {
    const { user } = consent({
      "POST /oauth/requests/r1/approve": problem(
        409,
        "too_many_grants",
        "you have 20 connected agents"
      ),
    })
    await user.click(await screen.findByRole("button", { name: "Approve" }))
    expect(
      await screen.findByText("You have 20 connected agents.")
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Open Preferences" })
    ).toHaveAttribute("href", "/preferences#connected-agents")
  })

  it("shows any other answer problem", async () => {
    const { user } = consent({
      "POST /oauth/requests/r1/approve": problem(500, "internal", "Store down"),
    })
    await user.click(await screen.findByRole("button", { name: "Approve" }))
    expect(await screen.findByText(/Store down/)).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Approve" })).toBeEnabled()
  })

  it.each([
    [
      "the request is gone",
      { "GET /oauth/requests/r1": problem(404, "not_found") },
      "This request is no longer open",
    ],
    [
      "another browser started it",
      { "GET /oauth/requests/r1": problem(403, "browser_mismatch") },
      "This connection was started in another browser",
    ],
  ])("says when %s", async (_, routes, heading) => {
    consent(routes)
    expect(
      await screen.findByRole("heading", { name: heading })
    ).toBeInTheDocument()
  })

  it.each([
    ["expired", problem(404, "not_found"), "This request is no longer open"],
    [
      "other browser",
      problem(403, "browser_mismatch"),
      "This connection was started in another browser",
    ],
  ])("says when an answer finds the request %s", async (_, answer, heading) => {
    const { user } = consent({ "POST /oauth/requests/r1/deny": answer })
    await user.click(await screen.findByRole("button", { name: "Deny" }))
    expect(
      await screen.findByRole("heading", { name: heading })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Go to Observebase" })
    ).toHaveAttribute("href", "/")
  })

  it("offers a retry when the request cannot be loaded", async () => {
    consent({ "GET /oauth/requests/r1": problem(500, "internal") })
    expect(
      await screen.findByText("Could not load this request")
    ).toBeInTheDocument()
  })

  it("shows it is loading the request", async () => {
    let answer: (value: Response) => void = () => undefined
    consent({
      "GET /oauth/requests/r1": () =>
        new Promise<Response>((resolve) => {
          answer = resolve
        }),
    })
    expect(
      await screen.findByRole("status", { name: "Loading request" })
    ).toBeInTheDocument()
    answer(Response.json(request))
    await waitFor(() => {
      expect(
        screen.queryByRole("status", { name: "Loading request" })
      ).not.toBeInTheDocument()
    })
  })
})
