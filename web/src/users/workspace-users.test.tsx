import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { ada, problem, renderApp, type Routes } from "@/test/web-app"

vi.hoisted(() => {
  history.replaceState(null, "", "/w/payments/users")
})

const me = fixture(componentSchemas.User, {
  id: ada.id,
  name: ada.name,
  email: "ada@example.com",
  role: "admin",
  role_source: "first_user",
})
const grace = fixture(componentSchemas.User, {
  id: "u-grace",
  name: "Grace Hopper",
  email: "grace@example.com",
  role: "viewer",
  role_source: "manual",
  role_set_by: "Ada Lovelace",
  last_seen_at: "2026-01-01T00:00:00Z",
  key_count: 2,
})
const linus = fixture(componentSchemas.User, {
  id: "u-linus",
  name: "Linus",
  email: "linus@example.com",
  role: "editor",
  role_source: "group",
  role_group: "platform",
  role_locked: true,
  deactivated_at: "2026-02-01T00:00:00Z",
  deactivated_by: "Ada Lovelace",
  personal_items: { dashboards: 2, observations: 1, saved_searches: 0 },
})

function usersInPayments(installSuperuser: boolean, routes: Routes = {}) {
  return renderApp("/users", {
    base: "/w/payments",
    principal: { ...ada, manages_install: installSuperuser },
    routes: {
      "GET /users": {
        users: [me, grace, linus],
        next_cursor: null,
        total_count: 3,
      },
      "GET /invites": { invites: [], next_cursor: null, total_count: 0 },
      "GET /teams": pageOf("teams", []),
      "GET /instance": fixture(componentSchemas.Instance, {
        workspace_mode: "multi",
      }),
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

async function menuFor(
  user: ReturnType<typeof usersInPayments>["user"],
  name: string
) {
  await user.click(
    await screen.findByRole("button", { name: `More for ${name}` })
  )
  return screen.findByRole("menu")
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("Users in a multi-workspace server", () => {
  it("offers a workspace Admin only Remove from workspace", async () => {
    const { user } = usersInPayments(false)
    const menu = await menuFor(user, "Grace Hopper")
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent)
    ).toEqual(["Remove from workspace"])
    expect(
      screen.queryByRole("button", { name: "More for Linus" })
    ).not.toBeInTheDocument()
  })

  it("offers a Superuser Remove from workspace first, then the install actions", async () => {
    const { user } = usersInPayments(true)
    const menu = await menuFor(user, "Grace Hopper")
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent)
    ).toEqual(["Sign out everywhere", "Remove from workspace", "Deactivate"])
  })

  it("removes a user from this workspace through its base", async () => {
    const { user, sent } = usersInPayments(false, {
      "DELETE /users/u-grace/membership": undefined,
    })
    const menu = await menuFor(user, "Grace Hopper")
    await user.click(
      within(menu).getByRole("menuitem", { name: "Remove from workspace" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Remove Grace Hopper from Payments?",
      description: "A folder that listed only them becomes Admins only.",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Remove from workspace" })
    )
    await waitFor(() =>
      expect(
        sent.filter(
          (call) =>
            call.method === "DELETE" &&
            call.path === "/users/u-grace/membership"
        )
      ).toEqual([expect.objectContaining({ base: "/w/payments" })])
    )
    expect(
      await screen.findByText("Removed Grace Hopper from Payments")
    ).toBeInTheDocument()
  })

  it("says why a removal from the workspace was refused", async () => {
    const { user } = usersInPayments(false, {
      "DELETE /users/u-grace/membership": problem(409, "last_admin"),
    })
    const menu = await menuFor(user, "Grace Hopper")
    await user.click(
      within(menu).getByRole("menuitem", { name: "Remove from workspace" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Remove from workspace" })
    )
    expect(
      await within(dialog).findByText(
        "At least one active Admin must remain in this workspace."
      )
    ).toBeInTheDocument()
  })

  it("still offers Remove from workspace when the workspace list fails", async () => {
    const { user } = usersInPayments(false, {
      "GET /me/workspaces": problem(500, "internal"),
    })
    const menu = await menuFor(user, "Grace Hopper")
    await user.click(
      within(menu).getByRole("menuitem", { name: "Remove from workspace" })
    )
    expect(
      await screen.findByRole("alertdialog", {
        name: "Remove Grace Hopper from this workspace?",
      })
    ).toBeInTheDocument()
  })

  it("names the workspace an invite is for", async () => {
    const { user } = usersInPayments(false)
    await user.click(
      await screen.findByRole("button", { name: "Invite a user" })
    )
    expect(
      await screen.findByRole("dialog", { name: "Invite to Payments" })
    ).toBeInTheDocument()
  })
})
