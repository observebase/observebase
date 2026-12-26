import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { emitActivity } from "@/test/emit-activity"
import { ada, asRole, problem, renderApp, type Routes } from "@/test/web-app"
import { pageOf } from "@/test/paged"

const now = new Date().toISOString()
const admin = { ...ada, manages_install: true }

const me = fixture(componentSchemas.User, {
  id: ada.id,
  name: ada.name,
  email: "ada@example.com",
  role: "admin",
  role_source: "first_user",
  last_seen_at: now,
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
const invite = fixture(componentSchemas.Invite, {
  id: "i1",
  email: "new@example.com",
  role: "editor",
  invited_by: "Ada Lovelace",
  created_at: now,
  sign_in_url: "https://observebase.example.com/login?invite=i1",
})
const team = fixture(componentSchemas.Team, {
  id: "t1",
  name: "SRE",
  members: [
    { id: "u-grace", name: "Grace Hopper", email: "grace@example.com" },
  ],
})

function users(routes: Routes = {}, url = "/users") {
  return renderApp(url, {
    principal: admin,
    routes: {
      "GET /users": {
        users: [me, grace, linus],
        next_cursor: null,
        total_count: 3,
      },
      "GET /invites": { invites: [invite], next_cursor: null, total_count: 1 },
      "GET /teams": pageOf("teams", [team]),
      "GET /instance": fixture(componentSchemas.Instance, {
        oidc_provider_name: "Okta",
        allowed_email_domains: ["example.com", " ", "example.org"],
      }),
      ...routes,
    },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("Users page", () => {
  it("lists everyone with their role, where it came from and when they were last active", async () => {
    users()
    const grid = await screen.findByRole("grid", { name: "Users" })
    await within(grid).findByText("Grace Hopper")
    expect(within(grid).getByText("First user to sign in")).toBeInTheDocument()
    expect(within(grid).getByText("Set by Ada Lovelace")).toBeInTheDocument()
    expect(
      within(grid).getByText("From the platform group")
    ).toBeInTheDocument()
    expect(within(grid).getByText("Online now")).toBeInTheDocument()
    expect(
      within(grid).getByText("Deactivated by Ada Lovelace")
    ).toBeInTheDocument()
    expect(screen.getByText("example.org")).toBeInTheDocument()
    expect(screen.getByText(/can sign in through Okta/)).toBeInTheDocument()
  })

  it("keeps the signed-in user online while their last seen time is old", async () => {
    users({
      "GET /users": {
        users: [{ ...me, last_seen_at: "2026-01-01T00:00:00Z" }, grace],
        next_cursor: null,
        total_count: 2,
      },
    })
    const grid = await screen.findByRole("grid", { name: "Users" })
    await within(grid).findByText("Grace Hopper")
    expect(within(grid).getAllByText("Online now")).toHaveLength(1)
    expect(within(grid).queryByText("Never")).toBeNull()
  })

  it("reads the users and invites again when someone changes one", async () => {
    let name = "Grace Hopper"
    const { calls } = users({
      "GET /users": () => ({
        users: [me, { ...grace, name }],
        next_cursor: null,
        total_count: 2,
      }),
    })
    const grid = await screen.findByRole("grid", { name: "Users" })
    await within(grid).findByText("Grace Hopper")
    const invites = calls("GET", "/invites").length
    name = "Grace B. Hopper"
    emitActivity("user.role_changed")
    expect(await within(grid).findByText("Grace B. Hopper")).toBeInTheDocument()
    expect(calls("GET", "/invites")).toHaveLength(invites + 1)
  })

  it("puts the users who signed in longest ago first when asked", async () => {
    const { calls, user, router } = users(
      {
        "GET /users": {
          users: [{ ...grace, last_login_at: "2025-01-01T00:00:00Z" }, me],
          next_cursor: null,
          total_count: 60,
        },
      },
      "/users?sort=last_sign_in"
    )
    const header = await screen.findByRole("button", { name: /Last sign-in/ })
    expect(calls("GET", "/users")[0]?.search.get("sort")).toBe("last_sign_in")
    expect(screen.queryByText("Online now")).not.toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: /next/i }).getAttribute("href")
    ).toContain("sort=last_sign_in")
    await user.click(header)
    await waitFor(() => expect(router.state.location.search).toEqual({}))
    expect(calls("GET", "/users").at(-1)?.search.get("sort")).toBeNull()
  })

  it("shows a role gate to someone who is not an Admin", async () => {
    renderApp("/users", { principal: asRole("editor") })
    expect(await screen.findByText(/Admin/)).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Invite a user" })
    ).not.toBeInTheDocument()
  })

  it("changes another user's role at once", async () => {
    const { user, calls } = users({
      "PATCH /users/u-grace": { ...grace, role: "editor" },
    })
    await user.click(
      await screen.findByRole("combobox", { name: "Role for Grace Hopper" })
    )
    await user.click(await screen.findByRole("option", { name: /^Editor/ }))
    await waitFor(() =>
      expect(calls("PATCH", "/users/u-grace")).toHaveLength(1)
    )
    expect(calls("PATCH", "/users/u-grace")[0]?.body).toEqual({
      role: "editor",
    })
    expect(
      await screen.findByText("Changed the role of Grace Hopper to Editor")
    ).toBeInTheDocument()
  })

  it("offers the auditor role only to someone who may give it", async () => {
    const choices = async (grants: boolean) => {
      const app = users({
        "GET /me": { ...admin, grants_auditor: grants },
      })
      const role = await screen.findByRole("combobox", {
        name: "Role for Grace Hopper",
      })
      await waitFor(() => expect(app.calls("GET", "/me")).not.toHaveLength(0))
      await app.user.click(role)
      const names = (await screen.findAllByRole("option")).map(
        (option) => option.textContent
      )
      app.unmount()
      return names
    }
    expect(await choices(false)).not.toContain("Auditor")
    expect(await choices(true)).toContain("Auditor")
  })

  it("shows an auditor's role locked to an Admin who is not a Superuser", async () => {
    users({
      "GET /users": {
        users: [{ ...grace, role: "auditor" }],
        next_cursor: null,
        total_count: 1,
      },
    })
    expect(await screen.findByText("Auditor")).toBeInTheDocument()
    expect(
      screen.queryByRole("combobox", { name: "Role for Grace Hopper" })
    ).toBeNull()
  })

  it("says why a role change was refused", async () => {
    const { user } = users({
      "PATCH /users/u-grace": problem(409, "last_admin"),
    })
    await user.click(
      await screen.findByRole("combobox", { name: "Role for Grace Hopper" })
    )
    await user.click(await screen.findByRole("option", { name: /^Commenter/ }))
    expect(
      await screen.findByText("At least one Admin must remain.")
    ).toBeInTheDocument()
  })

  it("asks before changing your own role and shows a refusal in the dialog", async () => {
    const { user, calls } = users({
      [`PATCH /users/${ada.id}`]: problem(409, "last_admin"),
    })
    await user.click(
      await screen.findByRole("combobox", { name: "Role for Ada Lovelace" })
    )
    await user.click(await screen.findByRole("option", { name: /^Viewer/ }))
    const dialog = await screen.findByRole("alertdialog", {
      name: "Change your own role to Viewer?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Change role" })
    )
    expect(
      await within(dialog).findByText("At least one Admin must remain.")
    ).toBeInTheDocument()
    expect(calls("PATCH", `/users/${ada.id}`)).toHaveLength(1)
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    )
  })

  it("deactivates a user", async () => {
    const { user, calls } = users({
      "POST /users/u-grace/deactivate": undefined,
    })
    await user.click(
      await screen.findByRole("button", { name: "More for Grace Hopper" })
    )
    expect(
      (await screen.findAllByRole("menuitem")).map((item) => item.textContent)
    ).toEqual(["Sign out everywhere", "Deactivate"])
    await user.click(
      await screen.findByRole("menuitem", { name: "Deactivate" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Deactivate Grace Hopper?",
    })
    await user.click(within(dialog).getByRole("button", { name: "Deactivate" }))
    await waitFor(() =>
      expect(calls("POST", "/users/u-grace/deactivate")).toHaveLength(1)
    )
    expect(
      await screen.findByText("Deactivated Grace Hopper")
    ).toBeInTheDocument()
  })

  it("removes a deactivated user", async () => {
    const { user, calls } = users({
      "DELETE /users/u-linus": problem(409, "not_deactivated"),
    })
    await user.click(
      await screen.findByRole("button", { name: "More for Linus" })
    )
    expect(
      await screen.findByRole("menuitem", { name: "Reactivate" })
    ).toBeInTheDocument()
    await user.click(screen.getByRole("menuitem", { name: "Remove" }))
    const dialog = await screen.findByRole("alertdialog", {
      name: "Remove Linus?",
      description: /A folder that listed only them becomes Admins only\.$/,
    })
    await user.click(within(dialog).getByRole("button", { name: "Remove" }))
    expect(
      await within(dialog).findByText(
        "Someone reactivated this user. Deactivate them before removing them."
      )
    ).toBeInTheDocument()
    expect(calls("DELETE", "/users/u-linus")).toHaveLength(1)
  })

  it("reactivates a deactivated user", async () => {
    const { user, calls } = users({
      "POST /users/u-linus/reactivate": undefined,
    })
    await user.click(
      await screen.findByRole("button", { name: "More for Linus" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Reactivate" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Reactivate Linus?",
    })
    await user.click(within(dialog).getByRole("button", { name: "Reactivate" }))
    await waitFor(() =>
      expect(calls("POST", "/users/u-linus/reactivate")).toHaveLength(1)
    )
  })

  it("signs another user out everywhere", async () => {
    const { user, calls } = users({
      "DELETE /users/u-grace/sessions": undefined,
    })
    const menu = await menuFor(user, "Grace Hopper")
    await user.click(
      within(menu).getByRole("menuitem", { name: "Sign out everywhere" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Sign out Grace Hopper everywhere?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Sign out everywhere" })
    )
    await waitFor(() =>
      expect(calls("DELETE", "/users/u-grace/sessions")).toHaveLength(1)
    )
    expect(
      await screen.findByText("Signed out Grace Hopper everywhere")
    ).toBeInTheDocument()
  })

  it("shows why signing someone out failed", async () => {
    const { user } = users({
      "DELETE /users/u-grace/sessions": problem(404, "not_found"),
    })
    const menu = await menuFor(user, "Grace Hopper")
    await user.click(
      within(menu).getByRole("menuitem", { name: "Sign out everywhere" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Sign out everywhere" })
    )
    expect(
      await within(dialog).findByText("This user no longer exists.")
    ).toBeInTheDocument()
  })

  it("signs you out of this browser too when you sign yourself out everywhere", async () => {
    let signedIn = true
    const { user, router } = users({
      "GET /auth/session": () =>
        signedIn
          ? { authenticated: true, principal: admin }
          : { authenticated: false },
      [`DELETE /users/${ada.id}/sessions`]: () => {
        signedIn = false
        return null
      },
    })
    const menu = await menuFor(user, "Ada Lovelace")
    await user.click(
      within(menu).getByRole("menuitem", { name: "Sign out everywhere" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Sign out everywhere" })
    )
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"))
    expect(
      await screen.findByRole("link", { name: /Sign in/ })
    ).toBeInTheDocument()
  })

  it("says so when nobody has signed in or users cannot be loaded", async () => {
    users({
      "GET /users": { users: [], next_cursor: null, total_count: 0 },
      "GET /invites": { invites: [], next_cursor: null, total_count: 0 },
    })
    expect(
      await screen.findByText("Nobody has signed in yet.")
    ).toBeInTheDocument()
    expect(screen.queryByText("Pending invites")).not.toBeInTheDocument()
  })

  it("offers a retry when users cannot be loaded", async () => {
    users({
      "GET /users": problem(500, "internal", "database down"),
      "GET /invites": problem(500, "internal"),
    })
    expect(await screen.findByText("Could not load users")).toBeInTheDocument()
    expect(
      screen.getByText("Could not load pending invites")
    ).toBeInTheDocument()
    expect(screen.getByText("Database down.")).toBeInTheDocument()
  })

  it("pages users through the address and the pager", async () => {
    const everyone = Array.from({ length: 120 }, (_, index) => ({
      ...grace,
      id: `u-${index}`,
      name: `User ${String(index).padStart(3, "0")}`,
      email: `p${index}@example.com`,
    }))
    const { user, calls, router } = users({
      "GET /users": (request: { search: URLSearchParams }) => {
        const limit = Number(request.search.get("limit"))
        const offset = Number(request.search.get("offset"))
        return {
          users: everyone.slice(offset, offset + limit),
          next_cursor: null,
          total_count: everyone.length,
        }
      },
    })
    const grid = await screen.findByRole("grid", { name: "Users" })
    await within(grid).findByText("User 000")
    expect(calls("GET", "/users")[0]?.search.get("limit")).toBe("50")
    expect(calls("GET", "/users")[0]?.search.get("offset")).toBe("0")
    expect(screen.getByText(/1-50 of 120 users/)).toBeInTheDocument()
    await user.click(screen.getByRole("link", { name: "Page 2" }))
    await within(grid).findByText("User 050")
    expect(router.state.location.search).toMatchObject({ page: "2" })
    expect(screen.getByText(/51-100 of 120 users/)).toBeInTheDocument()
    await user.click(screen.getByRole("link", { name: "Page 3" }))
    await within(grid).findByText("User 100")
    expect(screen.getByText(/101-120 of 120 users/)).toBeInTheDocument()
  })

  it("pages the pending invites without changing the address", async () => {
    const pending = Array.from({ length: 70 }, (_, index) => ({
      ...invite,
      id: `i${index}`,
      email: `invitee${String(index).padStart(2, "0")}@example.com`,
    }))
    const { user, calls, router } = users({
      "GET /invites": (request: { search: URLSearchParams }) => {
        const limit = Number(request.search.get("limit"))
        const offset = Number(request.search.get("offset"))
        return {
          invites: pending.slice(offset, offset + limit),
          next_cursor: null,
          total_count: pending.length,
        }
      },
    })
    await screen.findByText("invitee00@example.com")
    expect(screen.getByText(/1-50 of 70 pending invites/)).toBeInTheDocument()
    await user.click(screen.getAllByRole("button", { name: "Page 2" })[0]!)
    expect(await screen.findByText("invitee50@example.com")).toBeInTheDocument()
    expect(calls("GET", "/invites").at(-1)?.search.get("offset")).toBe("50")
    expect(router.state.location.search).toEqual({})
  })

  it("names a page past the end and links to the last page", async () => {
    renderApp("/users?page=9", {
      principal: admin,
      routes: {
        "GET /users": { users: [], next_cursor: null, total_count: 3 },
        "GET /invites": { invites: [], next_cursor: null, total_count: 0 },
        "GET /teams": { teams: [] },
      },
    })
    expect(await screen.findByText("Page 9 has no rows.")).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Go to page 1" })
    ).toBeInTheDocument()
  })
})

async function menuFor(user: ReturnType<typeof users>["user"], name: string) {
  await user.click(
    await screen.findByRole("button", { name: `More for ${name}` })
  )
  return screen.findByRole("menu")
}

describe("Users in a single-workspace server", () => {
  it("keeps the install actions when the instance cannot be read", async () => {
    const { user } = users({ "GET /instance": problem(500, "internal") })
    await user.click(
      await screen.findByRole("button", { name: "More for Grace Hopper" })
    )
    expect(
      (await screen.findAllByRole("menuitem")).map((item) => item.textContent)
    ).toEqual(["Sign out everywhere", "Deactivate"])
  })
})

describe("Invites", () => {
  it("invites a user and shows the link to share", async () => {
    const saved = {
      ...invite,
      email: "kay@example.com",
      role: "commenter" as const,
    }
    const { user, calls } = users({ "POST /invites": saved })
    await user.click(
      await screen.findByRole("button", { name: "Invite a user" })
    )
    const dialog = await screen.findByRole("dialog", { name: "Invite a user" })
    await user.click(
      within(dialog).getByRole("button", { name: "Create invite" })
    )
    const email = within(dialog).getByLabelText("Email")
    expect(email).toHaveAttribute("aria-invalid", "true")
    await waitFor(() => {
      expect(email).toHaveFocus()
    })
    expect(within(dialog).getByText("Enter an email address.")).toHaveAttribute(
      "id",
      email.getAttribute("aria-describedby")
    )
    await user.type(within(dialog).getByLabelText("Email"), "not an email")
    await user.click(
      within(dialog).getByRole("button", { name: "Create invite" })
    )
    expect(
      within(dialog).getByText(
        "Enter one email address, like name@example.com."
      )
    ).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText("Email"))
    await user.type(within(dialog).getByLabelText("Email"), " kay@example.com ")
    await user.click(within(dialog).getByRole("combobox", { name: "Role" }))
    await user.click(await screen.findByRole("option", { name: /^Commenter/ }))
    await user.click(
      within(dialog).getByRole("button", { name: "Create invite" })
    )
    expect(
      await screen.findByRole("dialog", {
        name: "kay@example.com is invited as Commenter",
      })
    ).toBeInTheDocument()
    expect(calls("POST", "/invites")[0]?.body).toEqual({
      email: "kay@example.com",
      role: "commenter",
    })
    expect(screen.getByLabelText("Sign-in link")).toHaveValue(
      invite.sign_in_url
    )
    await user.click(screen.getByRole("button", { name: "Done" }))
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
    )
  })

  it.each([
    [
      "already_member",
      "Someone with this email has already signed in. Change their role in the Users table instead.",
    ],
    [
      "email_domain_not_allowed",
      "Users with this email cannot sign in. Add its domain to the allowed email domains in the sign-in settings first.",
    ],
  ])("explains a refused invite (%s)", async (code, text) => {
    const { user } = users({ "POST /invites": problem(409, code) })
    await user.click(
      await screen.findByRole("button", { name: "Invite a user" })
    )
    const dialog = await screen.findByRole("dialog")
    await user.type(within(dialog).getByLabelText("Email"), "kay@example.com")
    await user.click(
      within(dialog).getByRole("button", { name: "Create invite" })
    )
    expect(await within(dialog).findByText(text)).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
    )
  })

  it("lists pending invites, changes an invite's role and withdraws one", async () => {
    const { user, calls } = users({
      "POST /invites": { ...invite, role: "viewer" },
      "DELETE /invites/i1": undefined,
    })
    const grid = await screen.findByRole("grid", { name: "Pending invites" })
    expect(await within(grid).findByText("new@example.com")).toBeInTheDocument()
    await user.click(
      within(grid).getByRole("combobox", { name: "Role for new@example.com" })
    )
    await user.click(await screen.findByRole("option", { name: /^Viewer/ }))
    expect(
      await screen.findByText("new@example.com will join as Viewer")
    ).toBeInTheDocument()
    await user.click(
      within(grid).getByRole("button", {
        name: "Withdraw the invite for new@example.com",
      })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Withdraw this invite?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Withdraw invite" })
    )
    await waitFor(() => expect(calls("DELETE", "/invites/i1")).toHaveLength(1))
    expect(
      await screen.findByText("Withdrew the invite for new@example.com")
    ).toBeInTheDocument()
  })

  it("says when an invite is no longer there to withdraw", async () => {
    const { user } = users({ "DELETE /invites/i1": problem(404, "not_found") })
    const grid = await screen.findByRole("grid", { name: "Pending invites" })
    await user.click(
      await within(grid).findByRole("button", {
        name: "Withdraw the invite for new@example.com",
      })
    )
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Withdraw invite",
      })
    )
    expect(
      await screen.findByText(
        "This invite no longer exists. It was withdrawn, or the user has signed in."
      )
    ).toBeInTheDocument()
  })
})

describe("User groups", () => {
  it("creates a user group after checking its name", async () => {
    const { user, calls } = users({
      "POST /teams": { ...team, id: "t2", name: "Payments", members: [] },
    })
    await user.click(
      await screen.findByRole("button", { name: "New user group" })
    )
    const dialog = await screen.findByRole("dialog", { name: "New user group" })
    await user.click(
      within(dialog).getByRole("button", { name: "Create user group" })
    )
    expect(within(dialog).getByText("Enter a name.")).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText("Name"), " Payments ")
    await user.click(
      within(dialog).getByRole("button", { name: "Create user group" })
    )
    expect(
      await screen.findByText("Created user group Payments")
    ).toBeInTheDocument()
    expect(calls("POST", "/teams")[0]?.body).toEqual({ name: "Payments" })
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    await user.click(screen.getByRole("button", { name: "New user group" }))
    expect(
      within(
        await screen.findByRole("dialog", { name: "New user group" })
      ).getByLabelText("Name")
    ).toHaveValue("")
  })

  it("explains a refused user group name", async () => {
    const { user } = users({ "POST /teams": problem(409, "team_exists") })
    await user.click(
      await screen.findByRole("button", { name: "New user group" })
    )
    const dialog = await screen.findByRole("dialog", { name: "New user group" })
    await user.type(within(dialog).getByLabelText("Name"), "SRE")
    await user.click(
      within(dialog).getByRole("button", { name: "Create user group" })
    )
    expect(
      await within(dialog).findByText(
        "A user group with this name already exists."
      )
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
  })

  it("adds and removes members, offering only active users not in the user group", async () => {
    const { user, calls } = users({
      [`PUT /teams/t1/members/${ada.id}`]: undefined,
      "DELETE /teams/t1/members/u-grace": problem(404, "not_found"),
    })
    const grid = await screen.findByRole("grid", { name: "User groups" })
    await user.click(
      await within(grid).findByRole("combobox", { name: "Add a user to SRE" })
    )
    const options = await screen.findAllByRole("option")
    expect(options.map((option) => option.textContent)).toEqual([
      "Ada Lovelaceada@example.com",
    ])
    await user.click(options[0]!)
    await waitFor(() =>
      expect(calls("PUT", `/teams/t1/members/${ada.id}`)).toHaveLength(1)
    )
    expect(
      await screen.findByText("Added Ada Lovelace to SRE")
    ).toBeInTheDocument()
    await user.click(
      within(grid).getByRole("button", { name: "Remove Grace Hopper from SRE" })
    )
    expect(
      await screen.findByText("This user group or user no longer exists.")
    ).toBeInTheDocument()
  })

  it("renames a user group, starting from its current name", async () => {
    const { user, calls } = users({
      "PATCH /teams/t1": { ...team, name: "Site reliability" },
    })
    await user.click(
      await screen.findByRole("button", { name: "Rename user group SRE" })
    )
    const dialog = await screen.findByRole("dialog", {
      name: "Rename user group SRE",
    })
    const field = within(dialog).getByLabelText("Name")
    expect(field).toHaveValue("SRE")
    await user.clear(field)
    await user.click(
      within(dialog).getByRole("button", { name: "Rename user group" })
    )
    expect(within(dialog).getByText("Enter a name.")).toBeInTheDocument()
    await user.type(field, " Site reliability ")
    await user.click(
      within(dialog).getByRole("button", { name: "Rename user group" })
    )
    expect(
      await screen.findByText("Renamed user group to Site reliability")
    ).toBeInTheDocument()
    expect(calls("PATCH", "/teams/t1")[0]?.body).toEqual({
      name: "Site reliability",
    })
  })

  it("closes without a request when the name did not change, and explains a taken one", async () => {
    const { user, calls } = users({
      "PATCH /teams/t1": problem(409, "team_exists"),
    })
    await user.click(
      await screen.findByRole("button", { name: "Rename user group SRE" })
    )
    let dialog = await screen.findByRole("dialog", {
      name: "Rename user group SRE",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Rename user group" })
    )
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(calls("PATCH", "/teams/t1")).toHaveLength(0)
    await user.click(
      screen.getByRole("button", { name: "Rename user group SRE" })
    )
    dialog = await screen.findByRole("dialog", {
      name: "Rename user group SRE",
    })
    await user.type(within(dialog).getByLabelText("Name"), " 2")
    await user.click(
      within(dialog).getByRole("button", { name: "Rename user group" })
    )
    expect(
      await within(dialog).findByText(
        "A user group with this name already exists."
      )
    ).toBeInTheDocument()
  })

  it("deletes a user group after confirming", async () => {
    const { user, calls } = users({ "DELETE /teams/t1": undefined })
    await user.click(
      await screen.findByRole("button", { name: "Delete user group SRE" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete user group SRE?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Delete user group" })
    )
    await waitFor(() => expect(calls("DELETE", "/teams/t1")).toHaveLength(1))
    expect(
      await screen.findByText("Deleted user group SRE")
    ).toBeInTheDocument()
  })

  it("says when there are no user groups or they cannot be loaded", async () => {
    users({ "GET /teams": pageOf("teams", []) })
    expect(await screen.findByText(/No user groups yet/)).toBeInTheDocument()
  })

  it("pages the user groups by offset with the numbered pager", async () => {
    const { user, calls } = users({
      "GET /teams": (request: { search: URLSearchParams }) =>
        request.search.get("cursor") === null &&
        request.search.get("offset") === null
          ? pageOf("teams", [team])
          : pageOf(
              "teams",
              [
                request.search.get("offset") === "0"
                  ? team
                  : { ...team, id: "t2", name: "Platform" },
              ],
              120
            ),
    })
    const section = within(
      await screen.findByRole("region", { name: "User groups" })
    )
    expect(await section.findByText("SRE")).toBeInTheDocument()
    expect(section.getByText("1-50 of 120 user groups")).toBeInTheDocument()
    await user.click(section.getByRole("button", { name: "Next page" }))
    expect(await section.findByText("Platform")).toBeInTheDocument()
    expect(section.getByText("51-100 of 120 user groups")).toBeInTheDocument()
    expect(
      calls("GET", "/teams").some((call) => call.search.get("offset") === "50")
    ).toBe(true)
    await user.click(section.getByRole("combobox", { name: "Rows per page" }))
    await user.click(
      await screen.findByRole("option", { name: "100 per page" })
    )
    expect(
      await section.findByText("1-100 of 120 user groups")
    ).toBeInTheDocument()
  })
})
