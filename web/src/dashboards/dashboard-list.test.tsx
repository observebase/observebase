import { screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it } from "vitest"

import {
  envelopeFixture,
  fakeServer,
  json,
  problem,
  renderRoute,
  session,
  type Sent,
} from "@/test/dashboard-app"

const folders = {
  folders: [
    {
      id: "f1",
      title: "Payments",
      permissions: { create: true, edit: true },
      allowed_actions: ["create_in", "move_into"],
      dashboard_count: 2,
    },
    {
      id: "f2",
      title: "Search",
      permissions: { create: true, edit: true },
      allowed_actions: ["create_in", "move_into"],
      dashboard_count: 1,
    },
  ],
}

function item(id: string, title: string, folder: "f1" | "f2") {
  return {
    id,
    title,
    tags: ["web"],
    latest_version: 2,
    created_at: "2026-11-01T10:00:00Z",
    updated_at: "2026-11-02T10:00:00Z",
    updated_by: { kind: "user", id: "u1", name: "Ada" },
    creator: {
      author: { kind: "user", id: "u1", name: "Ada" },
      via: "direct",
      actor: { kind: "user", id: "u1", name: "Ada", label: "Ada" },
    },
    datasource_uids: ["ch"],
    open_comment_count: 1,
    view_count: 4,
    folder: {
      id: folder,
      title: folder === "f1" ? "Payments" : "Search",
      general: false,
      personal: false,
    },
    permissions: { comment: true, edit: true, manage: false, create: true },
    can_delete: true,
    can_annotate: true,
    managed_by: "workspace",
  }
}

const listed = [
  item("d1", "Checkout", "f1"),
  item("d2", "Refunds", "f1"),
  item("d3", "Query latency", "f2"),
]

function list(
  routes: Parameters<typeof fakeServer>[0] = {},
  url = "/dashboards"
) {
  const server = fakeServer({
    "GET /auth/session": session("editor"),
    "GET /folders": folders,
    "GET /dashboards": (request: Sent) => {
      const params = new URLSearchParams(request.search)
      const q = params.get("q")
      const dashboards =
        q === null ? listed : listed.filter((entry) => entry.title.includes(q))
      return { dashboards, next_cursor: null, total_count: dashboards.length }
    },
    "GET /dashboards/tags": { tags: [{ name: "web", count: 3 }] },
    ...routes,
  })
  return { ...renderRoute(url), server }
}

async function deleteCheckout(
  user: ReturnType<typeof list>["user"],
  confirm = true
) {
  await user.click(
    await screen.findByRole("button", { name: "More for Checkout" })
  )
  await user.click(
    await screen.findByRole("menuitem", { name: "Delete dashboard..." })
  )
  const dialog = await screen.findByRole("alertdialog", {
    name: "Delete Checkout?",
  })
  if (confirm) {
    await user.click(
      within(dialog).getByRole("button", { name: "Delete dashboard" })
    )
  }
  return dialog
}

function lastList(server: ReturnType<typeof fakeServer>) {
  return new URLSearchParams(server.calls("GET", "/dashboards").at(-1)?.search)
}

afterEach(() => {
  toast.dismiss()
})

describe("the dashboard list", () => {
  it("groups dashboards under their folders", async () => {
    list()
    expect(await screen.findByText("Checkout")).toBeInTheDocument()
    expect(screen.getByText("Refunds")).toBeInTheDocument()
    expect(screen.getByText("Query latency")).toBeInTheDocument()
    expect(screen.getAllByText("Payments").length).toBeGreaterThan(0)
    expect(screen.getAllByText("Search").length).toBeGreaterThan(0)
  })

  it("writes a large view count with thousands separators", async () => {
    list({
      "GET /dashboards": {
        dashboards: [{ ...item("d1", "Checkout", "f1"), view_count: 12345678 }],
        next_cursor: null,
        total_count: 1,
      },
    })
    expect(await screen.findByText("12,345,678")).toBeInTheDocument()
  })

  it("filters by the typed title or description", async () => {
    const { server, user, router } = list()
    await screen.findByText("Checkout")
    await user.type(
      screen.getByPlaceholderText("Filter by title or description"),
      "Ref"
    )
    await waitFor(() => expect(lastList(server).get("q")).toBe("Ref"))
    await waitFor(() => expect(screen.queryByText("Checkout")).toBeNull())
    expect(router.state.location.search).toMatchObject({ q: "Ref" })
  })

  it("offers only the filters the repair queue honours", async () => {
    list(
      {
        "GET /agent": { available: true },
        "GET /repairs": { dashboards: [], next_cursor: null, total_count: 0 },
      },
      "/dashboards?kind=imported"
    )
    expect(
      await screen.findByText(
        "No imported dashboard has failing panels or placeholders."
      )
    ).toBeInTheDocument()
    expect(screen.getByRole("button", { name: /^Folder:/ })).toBeVisible()
    expect(screen.getByRole("button", { name: /^Problem:/ })).toBeVisible()
    expect(
      screen.queryByPlaceholderText("Filter by title or description")
    ).toBeNull()
    expect(screen.queryByRole("button", { name: /^Made by:/ })).toBeNull()
    expect(screen.queryByRole("button", { name: /^Datasource:/ })).toBeNull()
    expect(screen.queryByRole("button", { name: /^Tags:/ })).toBeNull()
  })

  it("says no dashboard matches the filters", async () => {
    const { user } = list()
    await screen.findByText("Checkout")
    await user.type(
      screen.getByPlaceholderText("Filter by title or description"),
      "zzz"
    )
    expect(
      await screen.findByText("No dashboards match these filters.")
    ).toBeInTheDocument()
  })

  it.each([
    ["Sort: by folder", "Name", "order", "name"],
    ["Made by: anyone", "Me", "made_by", "me"],
  ])("sends the %s choice %s", async (trigger, choice, key, value) => {
    const { server, user } = list()
    await screen.findByText("Checkout")
    await user.click(
      screen.getByRole("button", {
        name: new RegExp(`^${trigger.split(":")[0]}`),
      })
    )
    await user.click(await screen.findByRole("menuitemradio", { name: choice }))
    await waitFor(() => expect(lastList(server).get(key)).toBe(value))
  })

  it("moves the selected dashboards to another folder", async () => {
    const { server, user } = list({
      "PATCH /dashboards/{id}": (_, [id]) =>
        envelopeFixture(
          {
            specVersion: "0",
            title: "x",
            time: { from: "now-1h", to: "now" },
            panels: [],
          },
          { id }
        ),
    })
    await user.click(
      await screen.findByRole("checkbox", { name: "Select Checkout" })
    )
    await user.click(screen.getByRole("checkbox", { name: "Select Refunds" }))
    const bar = await screen.findByRole("region", {
      name: "Selected dashboards",
    })
    expect(
      within(bar).getByRole("button", { name: /^Move/ })
    ).toHaveAccessibleDescription("Choose a folder first")
    expect(
      screen
        .getByRole("textbox", { name: "Filter dashboards" })
        .closest("[inert]")
    ).not.toBeNull()
    await user.click(within(bar).getByRole("combobox"))
    await user.click(await screen.findByRole("option", { name: "Search" }))
    await user.click(within(bar).getByRole("button", { name: /^Move/ }))
    await waitFor(() =>
      expect(
        server.calls("PATCH", /^\/api\/v1\/dashboards\/d\d$/)
      ).toHaveLength(2)
    )
    expect(server.calls("PATCH", "/dashboards/d1")[0]?.body).toEqual({
      folder_id: "f2",
    })
  })

  describe("bulk move on a folder's own page", () => {
    function inPayments(routes: Parameters<typeof list>[0] = {}) {
      let shown = listed.slice(0, 2)
      return list(
        {
          "GET /folders/{id}": folders.folders[0] ?? null,
          "GET /dashboards": () => ({
            dashboards: shown,
            next_cursor: null,
            total_count: shown.length,
          }),
          "PATCH /dashboards/{id}": (_, [id]) => {
            if (id === "d2") return problem(403, "forbidden")
            shown = shown.filter((entry) => entry.id !== id)
            return envelopeFixture(
              {
                specVersion: "0",
                title: "Checkout",
                time: { from: "now-1h", to: "now" },
                panels: [],
              },
              { id }
            )
          },
          ...routes,
        },
        "/f/f1"
      )
    }

    async function moveToSearch(
      { user }: ReturnType<typeof list>,
      ...titles: string[]
    ) {
      for (const title of titles) {
        await user.click(
          await screen.findByRole("checkbox", { name: `Select ${title}` })
        )
      }
      const bar = await screen.findByRole("region", {
        name: "Selected dashboards",
      })
      await user.click(within(bar).getByRole("combobox"))
      const offered = (await screen.findAllByRole("option")).map(
        (option) => option.textContent
      )
      await user.click(screen.getByRole("option", { name: "Search" }))
      await user.click(within(bar).getByRole("button", { name: /^Move/ }))
      return offered
    }

    it("offers the other folders and moves there", async () => {
      const app = inPayments()
      expect(await moveToSearch(app, "Checkout")).toEqual(["Search"])
      expect(
        await screen.findByText("Moved 1 dashboard to Search")
      ).toBeInTheDocument()
      expect(app.server.calls("PATCH", "/dashboards/d1")[0]?.body).toEqual({
        folder_id: "f2",
      })
      expect(screen.queryByRole("link", { name: "Checkout" })).toBeNull()
      expect(screen.getByRole("link", { name: "Refunds" })).toBeInTheDocument()
    })

    it("brings back a dashboard whose move fails, still selected", async () => {
      const app = inPayments()
      await moveToSearch(app, "Checkout", "Refunds")
      expect(
        await screen.findByText(
          /^Moved 1 of 2 dashboards to Search\. Could not move Refunds \(/
        )
      ).toBeInTheDocument()
      expect(
        await screen.findByRole("checkbox", { name: "Select Refunds" })
      ).toBeChecked()
      expect(screen.queryByRole("link", { name: "Checkout" })).toBeNull()
    })

    it("offers no selection when this is the only folder to move into", async () => {
      inPayments({
        "GET /folders": {
          folders: [
            folders.folders[0],
            { ...folders.folders[1], allowed_actions: ["create_in"] },
          ],
        },
      })
      expect(
        await screen.findByRole("button", { name: "More for Checkout" })
      ).toBeInTheDocument()
      expect(screen.queryByRole("checkbox")).toBeNull()
    })
  })

  it("creates a blank dashboard and opens it", async () => {
    const created = envelopeFixture(
      {
        specVersion: "0",
        title: "Fresh",
        time: { from: "now-1h", to: "now" },
        panels: [],
      },
      { id: "d9", version: 1 }
    )
    const { server, user, router } = list({
      "POST /dashboards": json(created, 201),
    })
    await user.click(
      await screen.findByRole("button", { name: /Create dashboard/ })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Blank dashboard" })
    )
    const dialog = await screen.findByRole("dialog", {
      name: "Blank dashboard",
    })
    await user.type(within(dialog).getByLabelText("Title"), "Fresh")
    await user.click(within(dialog).getByRole("button", { name: /^Create/ }))
    await waitFor(() =>
      expect(router.state.location.pathname).toMatch(/^\/d\/d9/)
    )
    expect(server.calls("POST", "/dashboards")[0]?.body).toMatchObject({
      spec: { title: "Fresh" },
    })
  })

  it("opens the Grafana import from the create menu", async () => {
    const { user, router } = list({})
    await user.click(
      await screen.findByRole("button", { name: /Create dashboard/ })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Import from Grafana" })
    )
    await waitFor(() => expect(router.state.location.pathname).toBe("/import"))
  })

  it("offers no folder section when the dashboard can only stay where it is", async () => {
    const { user } = list({
      "GET /folders": {
        folders: [
          {
            ...folders.folders[0],
            allowed_actions: ["create_in"],
          },
          {
            ...folders.folders[1],
            allowed_actions: ["create_in"],
          },
        ],
      },
    })
    await user.click(
      await screen.findByRole("button", { name: "More for Checkout" })
    )
    expect(
      await screen.findByRole("menuitem", { name: "Delete dashboard..." })
    ).toBeInTheDocument()
    expect(screen.queryByRole("menuitemradio")).toBeNull()
    expect(screen.queryByText("Move to folder")).toBeNull()
  })

  it("moves one dashboard from its row menu and says when that fails", async () => {
    let attempts = 0
    const { server, user } = list({
      "PATCH /dashboards/{id}": (_, [id]) =>
        attempts++ === 0
          ? envelopeFixture(
              {
                specVersion: "0",
                title: "Checkout",
                time: { from: "now-1h", to: "now" },
                panels: [],
              },
              { id }
            )
          : problem(403, "forbidden"),
    })
    for (const expected of ["Moved to Search", "Could not move Checkout."]) {
      await user.click(
        await screen.findByRole("button", { name: "More for Checkout" })
      )
      await user.click(
        await screen.findByRole("menuitemradio", { name: "Search" })
      )
      expect(
        (await screen.findAllByText(new RegExp(`^${expected}`))).length
      ).toBeGreaterThan(0)
    }
    expect(server.calls("PATCH", "/dashboards/d1")[0]?.body).toEqual({
      folder_id: "f2",
    })
  })

  it("shows a moved dashboard in its new folder before the server answers and puts it back when that fails", async () => {
    let answer = () => {}
    const { user } = list({
      "PATCH /dashboards/{id}": () =>
        new Promise<Response>((resolve) => {
          answer = () => resolve(problem(403, "forbidden"))
        }),
    })
    const counts = () =>
      screen.getAllByText(/^\d dashboards?$/).map((node) => node.textContent)
    await user.click(
      await screen.findByRole("button", { name: "More for Checkout" })
    )
    expect(counts()).toEqual(["2 dashboards", "1 dashboard"])
    await user.click(
      await screen.findByRole("menuitemradio", { name: "Search" })
    )
    await waitFor(() =>
      expect(counts()).toEqual(["1 dashboard", "2 dashboards"])
    )
    expect(screen.queryByText("Moved to Search")).toBeNull()
    answer()
    expect(
      await screen.findByText(/^Could not move Checkout\./)
    ).toBeInTheDocument()
    expect(counts()).toEqual(["2 dashboards", "1 dashboard"])
  })

  it("takes a moved dashboard off the page of its old folder at once", async () => {
    let answer = () => {}
    const { user } = list(
      {
        "GET /folders/{id}": folders.folders[0] ?? null,
        "GET /dashboards": () => ({
          dashboards: listed.slice(0, 1),
          next_cursor: null,
          total_count: 1,
        }),
        "PATCH /dashboards/{id}": () =>
          new Promise<Response>((resolve) => {
            answer = () => resolve(problem(403, "forbidden"))
          }),
      },
      "/f/f1"
    )
    await user.click(
      await screen.findByRole("button", { name: "More for Checkout" })
    )
    await user.click(
      await screen.findByRole("menuitemradio", { name: "Search" })
    )
    await waitFor(() =>
      expect(screen.queryByRole("link", { name: "Checkout" })).toBeNull()
    )
    answer()
    expect(
      await screen.findByRole("link", { name: "Checkout" })
    ).toBeInTheDocument()
  })

  it.each([
    [null, "Moved Checkout to the trash"],
    [problem(404, "not_found"), "Checkout was already deleted"],
  ])("deletes a dashboard from its row menu %#", async (answer, toast) => {
    const { server, user } = list({ "DELETE /dashboards/{id}": answer })
    await deleteCheckout(user)
    expect(await screen.findByText(toast)).toBeInTheDocument()
    expect(server.calls("DELETE", "/dashboards/d1")).toHaveLength(1)
  })

  it("reloads the pins when a dashboard goes to the trash", async () => {
    const { server, user } = list({
      "GET /stars": { items: [] },
      "DELETE /dashboards/{id}": null,
    })
    await screen.findByRole("button", { name: "More for Checkout" })
    const before = server.calls("GET", "/stars").length
    await deleteCheckout(user)
    expect(
      await screen.findByText("Moved Checkout to the trash")
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(server.calls("GET", "/stars").length).toBeGreaterThan(before)
    )
  })

  it("says a deleted dashboard goes to the trash and undoes it", async () => {
    const { server, user } = list({
      "DELETE /dashboards/{id}": null,
      "POST /dashboards/{id}/restore": (_, [id]) =>
        envelopeFixture(
          {
            specVersion: "0",
            title: "Checkout",
            time: { from: "now-1h", to: "now" },
            panels: [],
          },
          { id }
        ),
    })
    const dialog = await deleteCheckout(user, false)
    expect(within(dialog).getByText(/moves to the trash/)).toBeInTheDocument()
    await user.click(
      within(dialog).getByRole("button", { name: "Delete dashboard" })
    )
    await user.click(await screen.findByRole("button", { name: "Undo" }))
    expect(await screen.findByText("Restored Checkout")).toBeInTheDocument()
    expect(server.calls("POST", "/dashboards/d1/restore")).toHaveLength(1)
  })

  it("says when an undo cannot restore the dashboard", async () => {
    const { user } = list({
      "DELETE /dashboards/{id}": null,
      "POST /dashboards/{id}/restore": problem(403, "forbidden"),
    })
    await deleteCheckout(user)
    await user.click(await screen.findByRole("button", { name: "Undo" }))
    expect(
      await screen.findByText(/^Checkout could not be restored/)
    ).toBeInTheDocument()
  })

  it("keeps the delete dialog open with the reason when deleting fails", async () => {
    const { user } = list({
      "DELETE /dashboards/{id}": problem(403, "forbidden"),
    })
    await user.click(
      await screen.findByRole("button", { name: "More for Checkout" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Delete dashboard..." })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete Checkout?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Delete dashboard" })
    )
    await waitFor(() =>
      expect(within(dialog).getByRole("alert")).toBeInTheDocument()
    )
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  })

  it("pages through a long list", async () => {
    const many = Array.from({ length: 50 }, (_, index) =>
      item(`p${index}`, `Dash ${index}`, "f1")
    )
    const { server, user } = list({
      "GET /dashboards": {
        dashboards: many,
        next_cursor: null,
        total_count: 120,
      },
    })
    await screen.findByText("Dash 0")
    await user.click(screen.getByRole("link", { name: "Next page" }))
    await waitFor(() => expect(lastList(server).get("offset")).toBe("50"))
  })

  it("asks for the page size the address names", async () => {
    const many = Array.from({ length: 3 }, (_, index) =>
      item(`p${index}`, `Dash ${index}`, "f1")
    )
    const { server } = list(
      {
        "GET /dashboards": {
          dashboards: many,
          next_cursor: null,
          total_count: 3,
        },
      },
      "/dashboards?page_size=250"
    )
    await screen.findByText("Dash 0")
    expect(lastList(server).get("limit")).toBe("250")
    expect(screen.getByText("1-3 of 3 dashboards")).toBeInTheDocument()
  })
})
