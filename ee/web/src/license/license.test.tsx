import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import {
  ada,
  problem,
  renderApp,
  type Principal,
  type Routes,
} from "@/test/web-app"

const manager: Principal = { ...ada, manages_install: true }
const superuser: Principal = { ...manager, install_superuser: true }

const license = fixture(componentSchemas.License, {
  id: "0a1b2c3d-0000-4000-8000-0000000000a1",
  customer: "Acme",
  features: ["workspaces", "other"],
  accounts: 2500,
  trial: false,
  issued_at: "2027-03-01T09:00:00Z",
  starts_at: "2027-03-01T09:00:00Z",
  ends_at: "2028-03-01T09:00:00Z",
  source: "file",
  loaded_at: "2027-03-02T09:00:00Z",
})

const unlicensed = {
  state: "unlicensed",
  license: null,
  next: null,
  notices: [],
  accounts_in_use: 40,
  over_limit_since: null,
  read_only: false,
  read_only_from: null,
}
const active = { ...unlicensed, state: "active", license }
const overdue = {
  code: "ended",
  what: "The license ended on 1 March 2028.",
  fix: "Ask Observebase for a new license file and load it.",
}
const ended = { ...active, state: "ended", notices: [overdue] }

function open(url: string, routes: Routes, principal = superuser) {
  return renderApp(url, {
    principal,
    routes: { "GET /instance": { workspace_mode: "single" }, ...routes },
  })
}

const card = (name: string) => screen.findByRole("region", { name })

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe("the license page", () => {
  it("shows the license in use and the renewal that waits", async () => {
    open("/settings#license", {
      "GET /license": {
        ...active,
        next: { ...license, trial: true, accounts: 3000, source: "upload" },
      },
    })
    const current = within(await card("License in use"))
    for (const text of [
      "Active",
      "Acme",
      "Paid",
      "Up to 2,500",
      "Several workspaces, other (not in this version)",
      "The file in OBSERVEBASE_LICENSE_FILE",
    ]) {
      expect(current.getByText(text)).toBeInTheDocument()
    }
    const next = within(await card("Next license"))
    expect(next.getByText("Up to 3,000")).toBeInTheDocument()
    expect(next.getByText("Trial")).toBeInTheDocument()
  })

  it("says what is wrong and how to fix it, once", async () => {
    open("/settings#license", { "GET /license": ended })
    expect(await screen.findByText(overdue.what)).toBeInTheDocument()
    expect(screen.getByText(overdue.fix)).toBeInTheDocument()
    expect(
      screen.queryByRole("link", { name: "Open the license" })
    ).not.toBeInTheDocument()
  })

  it("loads a file and keeps the license in use when it is refused", async () => {
    let answer: unknown = problem(
      422,
      "invalid_license",
      "The license is not genuine. Use the file exactly as Observebase sent it."
    )
    const app = open("/settings#license", {
      "GET /license": unlicensed,
      "POST /license": () => answer,
    })
    expect(await screen.findByText("No license")).toBeInTheDocument()
    const choose = () =>
      app.user.upload(
        screen.getByLabelText("License file"),
        new File(['{"format":"x"}'], "license.json", {
          type: "application/json",
        })
      )
    await choose()
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The license was not loadedThe license is not genuine. Use the file exactly as Observebase sent it."
    )
    expect(screen.getByText("No license")).toBeInTheDocument()
    expect(app.calls("POST", "/license")[0]?.body).toEqual({
      file: '{"format":"x"}',
    })

    answer = Response.json(active)
    await choose()
    expect(await screen.findByText("Acme")).toBeInTheDocument()
    expect(await screen.findByText("Loaded the license")).toBeInTheDocument()
    expect(screen.queryByRole("alert")).not.toBeInTheDocument()
  })

  it("offers no upload to an Admin who is not a Superuser", async () => {
    open("/settings#license", { "GET /license": active }, manager)
    expect(await screen.findByText("Acme")).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Load license" })
    ).not.toBeInTheDocument()
  })

  it("can be read again after a failure", async () => {
    let answer: unknown = problem(500, "internal", "The server failed")
    const app = open("/settings#license", { "GET /license": () => answer })
    const retry = await screen.findByRole("button", { name: "Retry" })
    answer = active
    await app.user.click(retry)
    expect(await screen.findByText("Acme")).toBeInTheDocument()
  })
})

describe("the accounts in use", () => {
  const overLimit = {
    ...active,
    accounts_in_use: 2501,
    notices: [
      {
        code: "over_limit",
        what: "2501 accounts are in use, and the license covers 2500.",
        fix: "Deactivate accounts that nobody uses.",
      },
    ],
  }
  const byLastSignIn = "/users?sort=last_sign_in"

  it("are reported against the limit and for each workspace", async () => {
    open("/settings#license", {
      "GET /license": overLimit,
      "GET /license/usage": {
        accounts_in_use: 2501,
        idle: 310,
        without_workspace: 4,
        workspaces: [
          { slug: "payments", name: "Payments", accounts: 2000 },
          { slug: "search", name: "Search", accounts: 600 },
        ],
      },
    })
    const usage = within(await card("Accounts in use"))
    for (const text of ["2,501 of 2,500", "310", "In Payments", "600"]) {
      expect(await usage.findByText(text)).toBeInTheDocument()
    }
    for (const link of screen.getAllByRole("link", { name: /last sign-in/ })) {
      expect(link).toHaveAttribute("href", byLastSignIn)
    }
  })

  it("over the limit lead from every page to the users to review", async () => {
    open("/agents", { "GET /license": overLimit })
    expect(
      await screen.findByRole("link", { name: "Review users by last sign-in" })
    ).toHaveAttribute("href", byLastSignIn)
  })
})

it("clears the notice once enough people are deactivated", async () => {
  const idle = fixture(componentSchemas.User, {
    id: "0a1b2c3d-0000-4000-8000-000000000009",
    name: "Ishan",
    email: "ishan@example.com",
    role: "viewer",
    allowed_actions: ["deactivate"],
  })
  let status: unknown = {
    ...active,
    notices: [{ code: "over_limit", what: "Over.", fix: "Deactivate." }],
  }
  const app = open("/users", {
    "GET /license": () => status,
    "GET /users": { users: [idle], next_cursor: null, total_count: 1 },
    [`POST /users/${idle.id}/deactivate`]: () => {
      status = active
      return new Response(null, { status: 204 })
    },
  })
  expect(await screen.findByText("Over. Deactivate.")).toBeInTheDocument()
  await app.user.click(await screen.findByRole("button", { name: /Ishan/ }))
  await app.user.click(
    await screen.findByRole("menuitem", { name: /Deactivate/ })
  )
  await app.user.click(
    await screen.findByRole("button", { name: /Deactivate/ })
  )
  await waitFor(() =>
    expect(screen.queryByText("Over. Deactivate.")).not.toBeInTheDocument()
  )
})

describe("the license notice", () => {
  it("follows the people who manage the install to every page", async () => {
    open("/agents", { "GET /license": ended })
    const link = await screen.findByRole("link", { name: "Open the license" })
    expect(link).toHaveAttribute("href", "/settings#license")
    expect(link.closest('[role="status"]')).toHaveTextContent(
      "The license ended on 1 March 2028. Ask Observebase for a new license file and load it."
    )
  })

  it("is empty without a notice", async () => {
    const app = open("/agents", { "GET /license": active })
    await waitFor(() => expect(app.calls("GET", "/license")).toHaveLength(1))
    expect(
      screen.queryByRole("link", { name: /Open the license/ })
    ).not.toBeInTheDocument()
  })

  it("asks nothing for anyone else", async () => {
    const app = open("/agents", { "GET /license": ended }, ada)
    expect(
      await screen.findByRole("navigation", { name: "Main" })
    ).toBeInTheDocument()
    expect(app.calls("GET", "/license")).toHaveLength(0)
  })
})
