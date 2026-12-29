import { screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { must } from "@/test/must"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"

const folder = fixture(componentSchemas.Folder, {
  id: "f1",
  title: "Payments",
  kind: "restricted",
  restricted: true,
  dashboard_count: 0,
  created_by: { kind: "user", id: "u2", name: "Grace Hopper" },
  allowed_actions: ["rename", "set_permissions", "delete"],
  permissions: { manage: true, edit: true, comment: true, create: true },
  level: "admin",
})
const grace = {
  kind: "user" as const,
  user: {
    id: "u2",
    name: "Grace Hopper",
    email: "grace@example.com",
    role: "viewer" as const,
  },
  level: "edit" as const,
}
const sre = {
  kind: "group" as const,
  group: "sre",
  member_count: 1,
  level: "view" as const,
}
const saved = fixture(componentSchemas.SavedSearch, {
  id: "s1",
  kind: "logs",
  title: "Checkout errors",
  datasource_uid: "loki",
})
const observation = fixture(componentSchemas.Observation, {
  id: "o1",
  title: "Slow checkout",
  state: "open",
})

function folderPage(
  url = "/f/f1?settings=1",
  routes: Routes = {},
  role: "admin" | "editor" = "admin"
) {
  return renderApp(url, {
    principal: asRole(role),
    routes: {
      "GET /folders/f1": folder,
      "GET /folders/f1/permissions": {
        restricted: true,
        admins_only: false,
        entries: [grace, sre],
      },
      "GET /saved-searches": {
        saved_searches: [saved],
        next_cursor: null,
        total_count: 1,
      },
      "GET /observations": {
        observations: [observation],
        next_cursor: null,
        total_count: 1,
      },
      "GET /users": {
        users: [
          fixture(componentSchemas.User, {
            id: "u3",
            email: "kay@example.com",
            name: "Kay",
          }),
        ],
        next_cursor: null,
        total_count: 1,
      },
      ...routes,
    },
  })
}

afterEach(() => {
  toast.dismiss()
  vi.unstubAllGlobals()
})

describe("Folder page", () => {
  it("shows the folder with its observations and saved searches", async () => {
    folderPage("/f/f1")
    expect(
      await screen.findByRole("heading", { name: "Payments", level: 1 })
    ).toBeInTheDocument()
    expect(screen.queryByText(/Created by/)).toBeNull()
    expect(screen.queryByText(/\d+ dashboards?\./)).toBeNull()
    expect(
      await screen.findByRole("link", { name: "Slow checkout" })
    ).toHaveAttribute("href", "/o/o1")
    expect(
      await screen.findByRole("link", { name: "Checkout errors" })
    ).toBeInTheDocument()
    expect(screen.getByText(/1 of 1 saved search\b/)).toBeInTheDocument()
    expect(document.title).toBe("Payments - Observebase")
  })

  it("sorts the folder's dashboards by last updated and offers no folder grouping", async () => {
    const { user } = folderPage("/f/f1", {
      "GET /dashboards": {
        dashboards: [
          fixture(componentSchemas.DashboardListItem, {
            id: "d1",
            title: "Checkout",
            folder: { id: "f1", title: "Payments" },
          }),
        ],
        next_cursor: null,
        total_count: 1,
      },
    })
    await screen.findByText("Checkout")
    await user.click(screen.getByRole("button", { name: "Sort: last updated" }))
    expect(
      await screen.findByRole("menuitemradio", { name: "Last updated" })
    ).toHaveAttribute("aria-checked", "true")
    expect(
      screen.queryByRole("menuitemradio", { name: "By folder" })
    ).toBeNull()
  })

  it("pages the folder's observations by offset", async () => {
    const calls: URLSearchParams[] = []
    const { user } = folderPage("/f/f1", {
      "GET /observations": (request: { search: URLSearchParams }) => {
        calls.push(request.search)
        const second = request.search.get("offset") === "50"
        return {
          observations: [
            second
              ? { ...observation, id: "o51", title: "Page two" }
              : observation,
          ],
          next_cursor: null,
          total_count: 120,
        }
      },
    })
    await screen.findByText("1-50 of 120 observations")
    const listing = calls.find((call) => call.get("folder_id") === "f1")
    expect(listing?.get("limit")).toBe("50")
    const enabledNext = screen
      .getAllByRole("button", { name: "Next page" })
      .find((button) => button.getAttribute("aria-disabled") !== "true")
    await user.click(must(enabledNext))
    expect(
      await screen.findByRole("link", { name: "Page two" })
    ).toBeInTheDocument()
    expect(screen.getByText("51-100 of 120 observations")).toBeInTheDocument()
    expect(
      calls.some(
        (call) => call.get("folder_id") === "f1" && call.get("offset") === "50"
      )
    ).toBe(true)
  })

  it("says when the folder does not exist", async () => {
    folderPage("/f/f1", { "GET /folders/f1": problem(404, "not_found") })
    expect(
      await screen.findByRole("heading", { name: "Folder not found" })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Back to dashboards" })
    ).toHaveAttribute("href", "/dashboards")
  })

  it("offers a retry when the folder cannot be loaded", async () => {
    folderPage("/f/f1", { "GET /folders/f1": problem(500, "internal") })
    expect(
      await screen.findByText("Could not load this folder")
    ).toBeInTheDocument()
  })

  it("opens and closes the settings panel", async () => {
    const { user, router } = folderPage("/f/f1")
    await user.click(
      await screen.findByRole("button", { name: "Folder settings" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Folder settings",
    })
    expect(router.state.location.search).toMatchObject({ settings: "1" })
    await user.click(within(panel).getByRole("button", { name: "Close" }))
    await waitFor(() =>
      expect(
        screen.queryByRole("complementary", { name: "Folder settings" })
      ).not.toBeInTheDocument()
    )
  })
})

describe("Folder settings", () => {
  it("renames the folder and refuses an empty or taken name", async () => {
    const { user, calls } = folderPage(undefined, {
      "PATCH /folders/f1": (request: { body: { title: string } }) =>
        request.body.title === "Billing"
          ? problem(409, "folder_exists")
          : { ...folder, title: request.body.title },
    })
    const panel = await screen.findByRole("complementary", {
      name: "Folder settings",
    })
    const name = await within(panel).findByLabelText("Folder name")
    const rename = within(panel).getByRole("button", { name: "Rename" })
    expect(rename).toBeDisabled()
    await user.clear(name)
    await user.type(name, "Billing")
    await user.click(rename)
    expect(
      await screen.findByText(
        'Could not rename the folder to "Billing". A folder with this name already exists.'
      )
    ).toBeInTheDocument()
    expect(name).toHaveValue("Billing")
    await user.clear(name)
    await user.type(name, "Payments EU")
    await user.click(rename)
    expect(await screen.findByText("Folder renamed")).toBeInTheDocument()
    expect(calls("PATCH", "/folders/f1").map((call) => call.body)).toEqual([
      { title: "Billing" },
      { title: "Payments EU" },
    ])
  })

  it("shows the new name before the server answers and puts the old one back when that fails", async () => {
    let answer = () => {}
    const { user } = folderPage(undefined, {
      "GET /folders": { folders: [folder] },
      "PATCH /folders/f1": () =>
        new Promise((resolve) => {
          answer = () => resolve(problem(500, "internal"))
        }),
    })
    const name = await screen.findByLabelText("Folder name")
    await user.type(name, " EU")
    await user.click(screen.getByRole("button", { name: "Rename" }))
    expect(
      await screen.findByRole("heading", { name: "Payments EU", level: 1 })
    ).toBeInTheDocument()
    expect(screen.queryByText("Folder renamed")).toBeNull()
    await user.type(name, " 2")
    answer()
    expect(
      await screen.findByText(/^Could not rename the folder to "Payments EU"\./)
    ).toBeInTheDocument()
    expect(
      await screen.findByRole("heading", { name: "Payments", level: 1 })
    ).toBeInTheDocument()
    expect(name).toHaveValue("Payments EU 2")
  })

  it("follows a rename made elsewhere until the user types", async () => {
    let title = "Payments"
    const { user, queryClient } = folderPage(undefined, {
      "GET /folders/f1": () => ({ ...folder, title }),
    })
    const name = await screen.findByLabelText("Folder name")
    title = "Billing"
    await queryClient.invalidateQueries()
    await waitFor(() => expect(name).toHaveValue("Billing"))
    expect(screen.getByRole("button", { name: "Rename" })).toBeDisabled()
    await user.type(name, " EU")
    title = "Invoices"
    await queryClient.invalidateQueries()
    expect(
      await screen.findByRole("heading", { name: "Invoices", level: 1 })
    ).toBeInTheDocument()
    expect(name).toHaveValue("Billing EU")
  })

  it("lists who can see the folder and changes a level", async () => {
    const { user, calls } = folderPage(undefined, {
      "PUT /folders/f1/permissions": {
        restricted: true,
        admins_only: false,
        entries: [grace],
      },
    })
    const list = await screen.findByRole("list", {
      name: "Users and groups with access",
    })
    expect(
      within(list).getByText("grace@example.com, Viewer on this server")
    ).toBeInTheDocument()
    expect(within(list).getByText("Group, 1 user")).toBeInTheDocument()
    expect(within(list).getByText("Admin, always")).toBeInTheDocument()
    await user.click(
      within(list).getByRole("combobox", { name: "Access for sre" })
    )
    await user.click(await screen.findByRole("option", { name: "Comment" }))
    await waitFor(() =>
      expect(calls("PUT", "/folders/f1/permissions")).toHaveLength(1)
    )
    expect(calls("PUT", "/folders/f1/permissions")[0]?.body).toEqual({
      entries: [
        { user_id: "u2", level: "edit" },
        { group: "sre", level: "comment" },
      ],
    })
    expect(await screen.findByText("Access updated")).toBeInTheDocument()
  })

  it("removes an entry", async () => {
    const { user, calls } = folderPage(undefined, {
      "PUT /folders/f1/permissions": {
        restricted: true,
        admins_only: false,
        entries: [sre],
      },
    })
    await user.click(
      await screen.findByRole("button", { name: "Remove Grace Hopper" })
    )
    await waitFor(() =>
      expect(calls("PUT", "/folders/f1/permissions")[0]?.body).toEqual({
        entries: [{ group: "sre", level: "view" }],
      })
    )
  })

  it("asks before removing the last entry, since that opens the folder", async () => {
    const { user, calls } = folderPage(undefined, {
      "GET /folders/f1/permissions": {
        restricted: true,
        admins_only: false,
        entries: [grace],
      },
      "PUT /folders/f1/permissions": {
        restricted: false,
        admins_only: false,
        entries: [],
      },
    })
    await user.click(
      await screen.findByRole("button", { name: "Remove Grace Hopper" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Remove the 1 user or group?",
      description: "This folder then opens to everyone, by role.",
    })
    expect(calls("PUT", "/folders/f1/permissions")).toHaveLength(0)
    await user.click(
      within(dialog).getByRole("button", { name: "Remove everyone" })
    )
    await waitFor(() =>
      expect(calls("PUT", "/folders/f1/permissions")[0]?.body).toEqual({
        entries: [],
        admins_only: false,
      })
    )
  })

  it("adds a user by email and explains one who has not signed in", async () => {
    const { user, calls } = folderPage(undefined, {
      "PUT /folders/f1/permissions": problem(400, "unknown_user"),
    })
    const input = await screen.findByRole("combobox", {
      name: "Add a user or group",
    })
    await user.type(input, "@nope{Escape}")
    await user.click(screen.getByRole("button", { name: "Add" }))
    expect(
      screen.getByText("Enter a full email address, like name@example.com.")
    ).toBeInTheDocument()
    await user.clear(input)
    await user.type(input, "Kay@Example.com{Escape}")
    await user.click(screen.getByRole("button", { name: "Add" }))
    expect(
      await screen.findByText(
        "kay@example.com has not signed in yet. They need to sign in once before you can add them."
      )
    ).toBeInTheDocument()
    expect(calls("PUT", "/folders/f1/permissions")[0]?.body).toEqual({
      entries: [
        { user_id: "u2", level: "edit" },
        { group: "sre", level: "view" },
        { email: "kay@example.com", level: "view" },
      ],
    })
  })

  it("asks before removing everyone and opening the folder", async () => {
    const { user, calls } = folderPage(undefined, {
      "PUT /folders/f1/permissions": {
        restricted: false,
        admins_only: false,
        entries: [],
      },
    })
    await user.click(
      await screen.findByRole("radio", { name: /Everyone, by role/ })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Remove all 2 users and groups?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Remove everyone" })
    )
    await waitFor(() =>
      expect(calls("PUT", "/folders/f1/permissions")[0]?.body).toEqual({
        entries: [],
        admins_only: false,
      })
    )
  })

  it("asks before making the folder Admins only", async () => {
    const { user, calls } = folderPage(undefined, {
      "PUT /folders/f1/permissions": problem(500, "internal", "boom"),
    })
    await user.click(await screen.findByRole("radio", { name: /Admins only/ }))
    const dialog = await screen.findByRole("alertdialog", {
      name: "Make this folder Admins only?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Make Admins only" })
    )
    expect(await within(dialog).findByText("Boom.")).toBeInTheDocument()
    expect(calls("PUT", "/folders/f1/permissions")[0]?.body).toEqual({
      entries: [],
      admins_only: true,
    })
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
  })

  it("offers to open an Admins-only folder", async () => {
    const { user } = folderPage(undefined, {
      "GET /folders/f1/permissions": {
        restricted: true,
        admins_only: true,
        entries: [],
      },
    })
    const everyone = await screen.findByRole("radio", {
      name: /Everyone, by role/,
    })
    expect(screen.getByRole("radio", { name: /Admins only/ })).toBeChecked()
    await user.click(everyone)
    expect(
      await screen.findByRole("alertdialog", {
        name: "Open this folder to everyone?",
      })
    ).toBeInTheDocument()
  })

  it("says that an Admins-only folder stays so until someone is listed", async () => {
    const { user } = folderPage(undefined, {
      "GET /folders/f1/permissions": {
        restricted: true,
        admins_only: true,
        entries: [],
      },
    })
    await user.click(
      await screen.findByRole("radio", {
        name: /Only the users and groups below/,
      })
    )
    expect(
      await screen.findByText(
        "Nobody is listed yet, so this folder is still Admins only."
      )
    ).toBeInTheDocument()
  })

  it("lists users only after choosing to restrict an open folder", async () => {
    const { user } = folderPage(undefined, {
      "GET /folders/f1/permissions": {
        restricted: false,
        admins_only: false,
        entries: [],
      },
    })
    await user.click(
      await screen.findByRole("radio", {
        name: /Only the users and groups below/,
      })
    )
    expect(
      await screen.findByText(
        "Nobody is listed yet, so this folder is still open to everyone, by role."
      )
    ).toBeInTheDocument()
    await user.click(screen.getByRole("radio", { name: /Everyone, by role/ }))
    await waitFor(() =>
      expect(screen.queryByText(/Nobody is listed/)).not.toBeInTheDocument()
    )
  })

  it("shows access read-only to someone who cannot change it", async () => {
    folderPage(
      undefined,
      {
        "GET /folders/f1": { ...folder, allowed_actions: [], level: "edit" },
      },
      "editor"
    )
    expect(await screen.findByText("Your access: Edit")).toBeInTheDocument()
    expect(
      await screen.findByText("Only the users and groups below")
    ).toBeInTheDocument()
    expect(screen.queryByRole("radio")).not.toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Delete folder" })
    ).not.toBeInTheDocument()
  })

  it.each(["general", "personal"] as const)(
    "offers no settings in the %s folder",
    async (kind) => {
      folderPage(undefined, { "GET /folders/f1": { ...folder, kind } })
      expect(
        await screen.findByRole("heading", { name: "Folder settings" })
      ).toBeInTheDocument()
      expect(screen.queryByRole("radio")).not.toBeInTheDocument()
      expect(
        screen.queryByRole("button", { name: "Delete folder" })
      ).not.toBeInTheDocument()
    }
  )

  it("deletes an empty folder and goes back to dashboards", async () => {
    const { user, router, calls } = folderPage(undefined, {
      "DELETE /folders/f1": null,
    })
    await user.click(
      await screen.findByRole("button", { name: "Delete folder" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete Payments?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Delete folder" })
    )
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/dashboards")
    )
    expect(calls("DELETE", "/folders/f1")).toHaveLength(1)
  })

  it("explains why a folder cannot be deleted", async () => {
    const { user } = folderPage(undefined, {
      "DELETE /folders/f1": problem(409, "folder_not_empty"),
    })
    await user.click(
      await screen.findByRole("button", { name: "Delete folder" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Delete folder" })
    )
    expect(
      await within(dialog).findByText(
        /still holds dashboards, observations, answers or saved searches.*trash/
      )
    ).toBeInTheDocument()
  })

  it("keeps a folder with dashboards from being deleted", async () => {
    const { user } = folderPage(undefined, {
      "GET /folders/f1": { ...folder, dashboard_count: 1 },
    })
    const remove = await screen.findByRole("button", { name: "Delete folder" })
    expect(remove).toHaveAttribute("aria-disabled", "true")
    remove.focus()
    expect(remove).toHaveFocus()
    await user.keyboard("{Enter}")
    expect(screen.queryByRole("alertdialog")).toBeNull()
    expect(remove).toHaveAccessibleDescription(
      "Move or delete the 1 dashboard in it first."
    )
  })
})
