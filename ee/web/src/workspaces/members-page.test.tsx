import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { problem, renderApp, type Routes } from "@/test/web-app"
import { pageOf } from "@/test/paged"

const payments = fixture(componentSchemas.Workspace, {
  id: "0a1b2c3d-0000-4000-8000-0000000000a3",
  slug: "payments",
  name: "Payments",
  state: "active",
  member_count: 3,
  allowed_actions: ["rename", "suspend", "delete"],
})

const ada = fixture(componentSchemas.WorkspaceMember, {
  id: "0a1b2c3d-0000-4000-8000-000000000001",
  name: "Ada Park",
  email: "ada@example.com",
  role: "admin",
  role_source: "manual",
  install_superuser: true,
  state: "active",
})

const sam = fixture(componentSchemas.WorkspaceMember, {
  id: "0a1b2c3d-0000-4000-8000-000000000002",
  name: "Sam Lee",
  email: "sam@example.com",
  role: "editor",
  role_source: "manual",
  state: "active",
})

const priya = fixture(componentSchemas.WorkspaceMember, {
  id: "0a1b2c3d-0000-4000-8000-000000000003",
  name: "Priya Nair",
  email: "priya@example.com",
  role: "admin",
  role_source: "admin_emails",
  role_locked: true,
  state: "active",
})

const tom = fixture(componentSchemas.InstallUser, {
  id: "0a1b2c3d-0000-4000-8000-000000000004",
  name: "Tom Reyes",
  email: "tom@example.com",
  state: "active",
})

const membersPath = `/workspaces/${payments.id}/members`

function members(routes: Routes = {}) {
  return renderApp(`/workspaces/${payments.id}?from=payments`, {
    routes: {
      "GET /workspaces": pageOf("workspaces", [payments]),
      [`GET ${membersPath}`]: {
        members: [ada, sam, priya],
        next_cursor: null,
        total_count: 3,
      },
      "GET /install/users": {
        users: [
          tom,
          fixture(componentSchemas.InstallUser, {
            id: sam.id,
            name: sam.name,
            email: sam.email,
          }),
        ],
        next_cursor: null,
      },
      ...routes,
    },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("A workspace's members", () => {
  it("lists the members with their role and where it comes from", async () => {
    members()
    expect(
      await screen.findByRole("heading", { name: /Payments/ })
    ).toHaveTextContent("Active")
    const grid = await screen.findByRole("grid", {
      name: "Members of Payments",
    })
    await within(grid).findByText("Sam Lee")
    expect(within(grid).getByText("Superuser")).toBeInTheDocument()
    expect(
      within(grid).getByText("Set in the server's settings")
    ).toBeInTheDocument()
    expect(within(grid).getAllByText("Set by an Admin")).toHaveLength(2)
    expect(
      screen.getByRole("link", { name: "Open workspace" })
    ).toHaveAttribute("href", "/w/payments/")
  })

  it("shows a locked role with no controls", async () => {
    members()
    await screen.findByRole("combobox", { name: "Role for Sam Lee" })
    expect(
      screen.queryByRole("combobox", { name: "Role for Priya Nair" })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Remove Priya Nair" })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "Remove Sam Lee" })
    ).toBeInTheDocument()
  })

  it("changes a member's role", async () => {
    const { user, calls } = members({
      [`PUT ${membersPath}/${sam.id}`]: { ...sam, role: "viewer" },
    })
    await user.click(
      await screen.findByRole("combobox", { name: "Role for Sam Lee" })
    )
    await user.click(await screen.findByRole("option", { name: /^Viewer/ }))
    await waitFor(() =>
      expect(calls("PUT", `${membersPath}/${sam.id}`)).toHaveLength(1)
    )
    expect(calls("PUT", `${membersPath}/${sam.id}`)[0]?.body).toEqual({
      role: "viewer",
    })
    expect(await screen.findByText("Sam Lee is now Viewer")).toBeInTheDocument()
  })

  it("says why a role change was refused", async () => {
    const { user } = members({
      [`PUT ${membersPath}/${ada.id}`]: problem(409, "last_admin"),
    })
    await user.click(
      await screen.findByRole("combobox", { name: "Role for Ada Park" })
    )
    await user.click(await screen.findByRole("option", { name: /^Editor/ }))
    expect(
      await screen.findByText(
        "At least one active Admin must remain in this workspace."
      )
    ).toBeInTheDocument()
  })

  it("removes a member from this workspace after saying what goes", async () => {
    const { user, calls } = members({
      [`DELETE ${membersPath}/${sam.id}`]: undefined,
    })
    await user.click(
      await screen.findByRole("button", { name: "Remove Sam Lee" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Remove Sam Lee from Payments?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Remove from Payments" })
    )
    await waitFor(() =>
      expect(calls("DELETE", `${membersPath}/${sam.id}`)).toHaveLength(1)
    )
    expect(
      await screen.findByText("Removed Sam Lee from Payments")
    ).toBeInTheDocument()
  })

  it("shows a refused removal in the dialog", async () => {
    const { user } = members({
      [`DELETE ${membersPath}/${sam.id}`]: problem(409, "role_locked"),
    })
    await user.click(
      await screen.findByRole("button", { name: "Remove Sam Lee" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Remove from Payments" })
    )
    expect(
      await within(dialog).findByText(/comes from a setting or a group/)
    ).toBeInTheDocument()
  })

  it("adds someone who has signed in with the role picked", async () => {
    const { user, calls } = members({
      [`PUT ${membersPath}/${tom.id}`]: fixture(
        componentSchemas.WorkspaceMember,
        { id: tom.id, name: tom.name, role: "commenter" }
      ),
    })
    await user.click(await screen.findByRole("button", { name: "Add users" }))
    const dialog = await screen.findByRole("dialog", {
      name: "Add users to Payments",
    })
    await user.type(within(dialog).getByLabelText("User"), "sam")
    expect(
      await screen.findByRole("option", { name: /Editor here/ })
    ).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText("User"))
    await user.type(within(dialog).getByLabelText("User"), "tom")
    await user.click(await screen.findByRole("option", { name: /Tom Reyes/ }))
    await user.click(within(dialog).getByRole("combobox", { name: "Role" }))
    await user.click(await screen.findByRole("option", { name: /^Commenter/ }))
    await user.click(
      within(dialog).getByRole("button", { name: "Add to Payments" })
    )
    await waitFor(() =>
      expect(calls("PUT", `${membersPath}/${tom.id}`)).toHaveLength(1)
    )
    expect(calls("PUT", `${membersPath}/${tom.id}`)[0]?.body).toEqual({
      role: "commenter",
    })
    expect(
      await screen.findByText("Tom Reyes is Commenter in Payments")
    ).toBeInTheDocument()
  })

  it("lists a deleting workspace's members without controls", async () => {
    members({
      "GET /workspaces": pageOf("workspaces", [
        { ...payments, state: "deleting", allowed_actions: [] },
      ]),
    })
    const grid = await screen.findByRole("grid", {
      name: "Members of Payments",
    })
    expect(await within(grid).findByText("Sam Lee")).toBeInTheDocument()
    expect(
      screen.queryByRole("combobox", { name: /^Role for/ })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: /^Remove/ })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Add users" })
    ).not.toBeInTheDocument()
  })

  it("names the role the server stored and offers no locked member", async () => {
    const { user } = members({
      "GET /install/users": {
        users: [
          tom,
          fixture(componentSchemas.InstallUser, {
            id: priya.id,
            name: priya.name,
            email: priya.email,
          }),
        ],
        next_cursor: null,
      },
      [`PUT ${membersPath}/${tom.id}`]: fixture(
        componentSchemas.WorkspaceMember,
        {
          id: tom.id,
          name: tom.name,
          role: "admin",
          role_source: "group",
          role_group: "sre",
          role_locked: true,
        }
      ),
    })
    await user.click(await screen.findByRole("button", { name: "Add users" }))
    const dialog = await screen.findByRole("dialog", {
      name: "Add users to Payments",
    })
    await user.type(within(dialog).getByLabelText("User"), "priya")
    expect(
      await screen.findByRole("option", { name: /Admin here, locked/ })
    ).toHaveAttribute("aria-disabled", "true")
    await user.clear(within(dialog).getByLabelText("User"))
    await user.type(within(dialog).getByLabelText("User"), "tom")
    await user.click(await screen.findByRole("option", { name: /Tom Reyes/ }))
    await user.click(
      within(dialog).getByRole("button", { name: "Add to Payments" })
    )
    expect(
      await screen.findByText("Tom Reyes is Admin in Payments")
    ).toBeInTheDocument()
    expect(
      screen.getByText("The role is locked. From the sre group.")
    ).toBeInTheDocument()
  })

  it("pages the members through the address and keeps where it came from", async () => {
    const everyone = Array.from({ length: 120 }, (_, index) => ({
      ...sam,
      id: `0a1b2c3d-0000-4000-8000-${String(index + 100).padStart(12, "0")}`,
      name: `Member ${String(index).padStart(3, "0")}`,
    }))
    const { user, calls, router } = members({
      [`GET ${membersPath}`]: (request: { search: URLSearchParams }) => {
        const limit = Number(request.search.get("limit"))
        const offset = Number(request.search.get("offset"))
        return {
          members: everyone.slice(offset, offset + limit),
          next_cursor: null,
          total_count: everyone.length,
        }
      },
    })
    const grid = await screen.findByRole("grid", {
      name: "Members of Payments",
    })
    await within(grid).findByText("Member 000")
    expect(calls("GET", membersPath)[0]?.search.get("offset")).toBe("0")
    expect(screen.getByText(/1-50 of 120 members/)).toBeInTheDocument()
    await user.click(screen.getByRole("link", { name: "Page 3" }))
    await within(grid).findByText("Member 100")
    expect(router.state.location.search).toMatchObject({
      page: "3",
      from: "payments",
    })
    expect(screen.getByText(/101-120 of 120 members/)).toBeInTheDocument()
  })

  it("says when the workspace no longer exists", async () => {
    members({ "GET /workspaces": pageOf("workspaces", []) })
    expect(
      await screen.findByRole("heading", { name: "Workspace not found" })
    ).toBeInTheDocument()
  })
})
