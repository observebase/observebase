import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { ada, problem, renderApp, type Routes } from "@/test/web-app"
import { pageOf } from "@/test/paged"

const acme = fixture(componentSchemas.Workspace, {
  id: "0a1b2c3d-0000-4000-8000-0000000000a1",
  slug: "acme",
  name: "Acme",
  state: "active",
  first: true,
  member_count: 42,
  created_at: "2026-01-14T10:00:00Z",
  allowed_actions: ["rename"],
})

const support = fixture(componentSchemas.Workspace, {
  id: "0a1b2c3d-0000-4000-8000-0000000000a2",
  slug: "support",
  name: "Support",
  state: "suspended",
  member_count: 6,
  created_at: "2026-09-21T10:00:00Z",
  allowed_actions: ["rename", "resume", "delete"],
})

const payments = fixture(componentSchemas.Workspace, {
  id: "0a1b2c3d-0000-4000-8000-0000000000a3",
  slug: "payments",
  name: "Payments",
  state: "active",
  member_count: 18,
  created_at: "2026-03-03T10:00:00Z",
  allowed_actions: ["rename", "suspend", "delete"],
})

const sandbox = fixture(componentSchemas.Workspace, {
  id: "0a1b2c3d-0000-4000-8000-0000000000a4",
  slug: "sandbox",
  name: "Sandbox",
  state: "deleting",
  allowed_actions: [],
})

function manage(routes: Routes = {}, url = "/workspaces") {
  return renderApp(url, {
    routes: {
      "GET /workspaces": pageOf("workspaces", [
        acme,
        payments,
        support,
        sandbox,
      ]),
      "GET /me/workspaces": {
        workspaces: [
          {
            slug: "payments",
            name: "Payments",
            role: "admin",
            state: "active",
            url: "http://localhost/w/payments/",
          },
        ],
        ask: [],
      },
      ...routes,
    },
  })
}

async function openMenu(user: ReturnType<typeof manage>["user"], name: string) {
  await user.click(
    await screen.findByRole("button", { name: `More for ${name}` })
  )
  return screen.findByRole("menu")
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("Manage workspaces", () => {
  it("lists every workspace with its address, members and state", async () => {
    manage()
    const grid = await screen.findByRole("grid", { name: "Workspaces" })
    await within(grid).findByText("Acme")
    expect(within(grid).getByText("/w/acme")).toBeInTheDocument()
    expect(within(grid).getByText("First workspace")).toBeInTheDocument()
    expect(within(grid).getByText("42")).toBeInTheDocument()
    expect(within(grid).getByText("Suspended")).toBeInTheDocument()
    expect(within(grid).getByText("Deleting")).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "More for Sandbox" })
    ).not.toBeInTheDocument()
  })

  it("opens at the root for a Superuser with no workspace role", async () => {
    manage({
      "GET /instance": { workspace_mode: "multi" },
      "GET /auth/session": {
        authenticated: true,
        principal: { ...ada, role: "", install_superuser: true },
      },
    })
    const grid = await screen.findByRole("grid", { name: "Workspaces" })
    expect(await within(grid).findByText("Acme")).toBeInTheDocument()
    expect(
      screen.queryByRole("heading", {
        name: "You are not a member of any workspace",
      })
    ).toBeNull()
  })

  it("offers only what a workspace's state allows", async () => {
    const { user } = manage()
    const first = await openMenu(user, "Acme")
    expect(
      within(first)
        .getAllByRole("menuitem")
        .map((item) => item.textContent)
    ).toEqual(["Members", "Rename"])
    await user.keyboard("{Escape}")
    const suspended = await openMenu(user, "Support")
    expect(
      within(suspended)
        .getAllByRole("menuitem")
        .map((item) => item.textContent)
    ).toEqual(["Members", "Rename", "Resume", "Delete"])
  })

  it("links back to the workspace the user came from", async () => {
    manage({}, "/workspaces?from=payments")
    expect(
      await screen.findByRole("link", { name: "Back to Payments" })
    ).toHaveAttribute("href", "/w/payments/")
  })

  it("creates a workspace at the address suggested from its name", async () => {
    const { user, calls } = manage({
      "POST /workspaces": fixture(componentSchemas.Workspace, {
        name: "Customer support",
        slug: "customer-support",
      }),
    })
    await user.click(
      await screen.findByRole("button", { name: "Create workspace" })
    )
    const dialog = await screen.findByRole("dialog", {
      name: "Create workspace",
    })
    await user.type(within(dialog).getByLabelText("Name"), "Customer support")
    expect(within(dialog).getByLabelText("Address")).toHaveValue(
      "customer-support"
    )
    await user.click(
      within(dialog).getByRole("button", { name: "Create workspace" })
    )
    await waitFor(() => expect(calls("POST", "/workspaces")).toHaveLength(1))
    expect(calls("POST", "/workspaces")[0]?.body).toEqual({
      name: "Customer support",
      slug: "customer-support",
    })
    expect(
      await screen.findByText("Created Customer support")
    ).toBeInTheDocument()
  })

  it("checks the address as it is typed and says when it is taken", async () => {
    const { user, calls } = manage({
      "POST /workspaces": problem(409, "slug_taken"),
    })
    await user.click(
      await screen.findByRole("button", { name: "Create workspace" })
    )
    const dialog = await screen.findByRole("dialog", {
      name: "Create workspace",
    })
    await user.type(within(dialog).getByLabelText("Name"), "Payments")
    const address = within(dialog).getByLabelText("Address")
    await user.clear(address)
    await user.type(address, "Pay--ments")
    expect(address).toHaveAttribute("aria-invalid", "true")
    expect(dialog).toHaveTextContent("Use lowercase letters")
    await user.click(
      within(dialog).getByRole("button", { name: "Create workspace" })
    )
    expect(calls("POST", "/workspaces")).toHaveLength(0)
    await user.clear(address)
    await user.type(address, "payments")
    await user.click(
      within(dialog).getByRole("button", { name: "Create workspace" })
    )
    expect(
      await within(dialog).findByText(
        "Another workspace has this address. Pick another."
      )
    ).toBeInTheDocument()
  })

  it("renames a workspace", async () => {
    const { user, calls } = manage({
      [`PATCH /workspaces/${acme.id}`]: { ...acme, name: "Acme Corp" },
    })
    const menu = await openMenu(user, "Acme")
    await user.click(within(menu).getByRole("menuitem", { name: "Rename" }))
    const dialog = await screen.findByRole("dialog", { name: "Rename Acme" })
    const name = within(dialog).getByLabelText("Name")
    await user.clear(name)
    await user.type(name, "Acme Corp")
    await user.click(within(dialog).getByRole("button", { name: "Rename" }))
    await waitFor(() =>
      expect(calls("PATCH", `/workspaces/${acme.id}`)).toHaveLength(1)
    )
    expect(calls("PATCH", `/workspaces/${acme.id}`)[0]?.body).toEqual({
      name: "Acme Corp",
    })
    expect(await screen.findByText("Renamed to Acme Corp")).toBeInTheDocument()
  })

  it("suspends a workspace after saying what stops", async () => {
    const { user, calls } = manage({
      [`PATCH /workspaces/${payments.id}`]: {
        ...payments,
        state: "suspended",
      },
    })
    const menu = await openMenu(user, "Payments")
    await user.click(within(menu).getByRole("menuitem", { name: "Suspend" }))
    const dialog = await screen.findByRole("dialog", {
      name: "Suspend Payments?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Suspend workspace" })
    )
    await waitFor(() =>
      expect(calls("PATCH", `/workspaces/${payments.id}`)).toHaveLength(1)
    )
    expect(calls("PATCH", `/workspaces/${payments.id}`)[0]?.body).toEqual({
      state: "suspended",
    })
  })

  it("says why the first workspace cannot be suspended", async () => {
    const { user } = manage({
      [`PATCH /workspaces/${payments.id}`]: problem(409, "first_workspace"),
    })
    const menu = await openMenu(user, "Payments")
    await user.click(within(menu).getByRole("menuitem", { name: "Suspend" }))
    const dialog = await screen.findByRole("dialog", {
      name: "Suspend Payments?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Suspend workspace" })
    )
    expect(
      await within(dialog).findByText(
        "The first workspace cannot be suspended or deleted."
      )
    ).toBeInTheDocument()
  })

  it("resumes a suspended workspace at once", async () => {
    const { user, calls } = manage({
      [`PATCH /workspaces/${support.id}`]: { ...support, state: "active" },
    })
    const menu = await openMenu(user, "Support")
    await user.click(within(menu).getByRole("menuitem", { name: "Resume" }))
    await waitFor(() =>
      expect(calls("PATCH", `/workspaces/${support.id}`)).toHaveLength(1)
    )
    expect(calls("PATCH", `/workspaces/${support.id}`)[0]?.body).toEqual({
      state: "active",
    })
    expect(await screen.findByText("Resumed Support")).toBeInTheDocument()
  })

  it("keeps the dialog open on Escape until a change is answered", async () => {
    let answer: (response: Response) => void = () => undefined
    const pending = new Promise<Response>((resolve) => {
      answer = resolve
    })
    const { user } = manage({
      [`DELETE /workspaces/${support.id}`]: () => pending,
    })
    const menu = await openMenu(user, "Support")
    await user.click(within(menu).getByRole("menuitem", { name: "Delete" }))
    const dialog = await screen.findByRole("dialog", {
      name: "Delete Support?",
    })
    await user.type(
      within(dialog).getByLabelText("Type support to confirm"),
      "support"
    )
    await user.click(
      within(dialog).getByRole("button", { name: "Delete workspace" })
    )
    await waitFor(() =>
      expect(
        within(dialog).getByRole("button", { name: "Delete workspace" })
      ).toHaveAttribute("aria-busy", "true")
    )
    await user.keyboard("{Escape}")
    expect(dialog).toBeInTheDocument()
    answer(problem(409, "invalid_transition"))
    expect(
      await within(dialog).findByText(/changed state since the page loaded/)
    ).toBeInTheDocument()
  })

  it("deletes a workspace only once its address is typed", async () => {
    const { user, calls } = manage({
      [`DELETE /workspaces/${support.id}`]: { ...support, state: "deleting" },
    })
    const menu = await openMenu(user, "Support")
    await user.click(within(menu).getByRole("menuitem", { name: "Delete" }))
    const dialog = await screen.findByRole("dialog", {
      name: "Delete Support?",
    })
    const button = within(dialog).getByRole("button", {
      name: "Delete workspace",
    })
    const confirm = within(dialog).getByLabelText("Type support to confirm")
    await user.type(confirm, "suppo")
    expect(button).toBeDisabled()
    await user.type(confirm, "rt")
    expect(button).toBeEnabled()
    await user.click(button)
    await waitFor(() =>
      expect(calls("DELETE", `/workspaces/${support.id}`)).toHaveLength(1)
    )
    expect(await screen.findByText("Deleting Support")).toBeInTheDocument()
  })

  it("tells someone who is not a Superuser that only Superusers manage workspaces", async () => {
    manage({ "GET /workspaces": problem(403, "forbidden") })
    expect(
      await screen.findByRole("heading", {
        name: "Only Superusers manage workspaces",
      })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Create workspace" })
    ).not.toBeInTheDocument()
  })

  it("says a single-workspace server runs one workspace", async () => {
    manage({ "GET /workspaces": problem(404, "not_found") })
    expect(
      await screen.findByRole("heading", {
        name: "This server runs one workspace",
      })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Create workspace" })
    ).not.toBeInTheDocument()
  })

  it("asks for the page and page size in the address and keeps from in the links", async () => {
    const { calls } = manage(
      {
        "GET /workspaces": pageOf("workspaces", [acme], 230),
      },
      "/workspaces?from=payments&page=2&page_size=100"
    )
    await screen.findByRole("grid", { name: "Workspaces" })
    expect(
      Object.fromEntries(calls("GET", "/workspaces")[0]?.search ?? [])
    ).toEqual({ limit: "100", offset: "100" })
    expect(await screen.findByText("101-200 of 230 workspaces")).toBeVisible()
    expect(screen.getByRole("link", { name: "Next page" })).toHaveAttribute(
      "href",
      "/workspaces?from=payments&page=3&page_size=100"
    )
    expect(screen.getByRole("link", { name: "Previous page" })).toHaveAttribute(
      "href",
      "/workspaces?from=payments&page_size=100"
    )
  })

  it("moves to the next page by click and keeps every row reader on the cursor", async () => {
    const { user, router } = manage({
      "GET /workspaces": (request: { search: URLSearchParams }) =>
        pageOf(
          "workspaces",
          [request.search.get("offset") === "50" ? payments : acme],
          120
        ),
    })
    await screen.findByText("1-50 of 120 workspaces")
    await user.click(screen.getByRole("link", { name: "Next page" }))
    expect(await screen.findByText("51-100 of 120 workspaces")).toBeVisible()
    expect(router.state.location.search).toEqual({ page: "2" })
  })
})
