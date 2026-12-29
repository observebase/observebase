import { act, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"
import { openMenu } from "@/test/menus"

const dashboardId = "0a1b2c3d-0000-4000-8000-0000000000a1"
const observationId = "0a1b2c3d-0000-4000-8000-0000000000b1"
const rcaId = "0a1b2c3d-0000-4000-8000-0000000000c1"
const rcaObservationId = "0a1b2c3d-0000-4000-8000-0000000000c2"

const deletedBy = {
  kind: "user" as const,
  id: "0a1b2c3d-0000-4000-8000-0000000000d1",
  name: "Grace Hopper",
  origin: "web" as const,
  client: null,
  run_id: null,
  label: "Grace Hopper",
  acting_for: null,
  agent: null,
}

function item(patch: Record<string, unknown>) {
  return fixture(componentSchemas.TrashItem, {
    folder: {
      id: "0a1b2c3d-0000-4000-8000-0000000000f1",
      title: "Payments",
      general: false,
      personal: false,
    },
    observation_id: null,
    revision: null,
    deleted_at: "2026-12-10T10:00:00Z",
    deleted_by: deletedBy,
    purge_at: "2027-01-09T10:00:00Z",
    ...patch,
  })
}

const items = [
  item({ kind: "dashboard", id: dashboardId, title: "Checkout" }),
  item({ kind: "observation", id: observationId, title: "Slow carts" }),
  item({
    kind: "rca",
    id: rcaId,
    title: "Payment timeouts",
    observation_id: rcaObservationId,
    revision: 2,
  }),
]

function trashList(list = items, total = list.length) {
  return fixture(componentSchemas.TrashList, {
    items: list,
    next_cursor: null,
    total_count: total,
  })
}

function app(url = "/trash", routes: Routes = {}) {
  return renderApp(url, {
    principal: asRole("editor"),
    routes: { "GET /trash": trashList(), ...routes },
  })
}

describe("Trash page", () => {
  it("lists each item with its kind, folder, who deleted it, when, and when it goes for good", async () => {
    app()
    const grid = await screen.findByRole("grid", { name: "Trash" })
    const row = within(grid).getByText("Checkout").closest('[role="row"]')
    expect(row).not.toBeNull()
    expect(row).toHaveTextContent("Dashboard")
    expect(row).toHaveTextContent("Payments")
    expect(row).toHaveTextContent("Grace Hopper")
    expect(
      within(grid).getByText("Payment timeouts, revision 2")
    ).toBeInTheDocument()
    expect(
      grid.querySelector('time[datetime="2027-01-09T10:00:00Z"]')
    ).not.toBeNull()
  })

  it("reads the trash again on every visit, so what was just deleted is there", async () => {
    const { calls, router } = app()
    await screen.findByRole("grid", { name: "Trash" })
    await act(() => router.navigate({ to: "/dashboards" }))
    await waitFor(() =>
      expect(screen.queryByRole("grid", { name: "Trash" })).toBeNull()
    )
    await act(() => router.navigate({ to: "/trash" }))
    await waitFor(() => expect(calls("GET", "/trash")).toHaveLength(2))
  })

  it("filters by kind and pages through the API's own parameters", async () => {
    const { user, calls, router } = app("/trash?page=2")
    await screen.findByRole("grid", { name: "Trash" })
    const first = calls("GET", "/trash")[0]
    expect(first?.search.get("limit")).toBe("50")
    expect(first?.search.get("offset")).toBe("50")
    expect(first?.search.get("kind")).toBeNull()
    await user.click(screen.getByRole("combobox", { name: "Kind" }))
    await user.click(
      await screen.findByRole("option", { name: "Kind: observations" })
    )
    await waitFor(() => {
      expect(router.state.location.search).toEqual({ kind: "observation" })
    })
    await waitFor(() => {
      const last = calls("GET", "/trash").at(-1)
      expect(last?.search.get("kind")).toBe("observation")
      expect(last?.search.get("offset")).toBe("0")
    })
  })

  it("restores each kind through its own route", async () => {
    const { user, calls } = app("/trash", {
      [`POST /dashboards/${dashboardId}/restore`]: {},
      [`POST /observations/${observationId}/restore`]: {},
      [`POST /observations/${rcaObservationId}/rcas/2/restore`]: {},
    })
    const grid = await screen.findByRole("grid", { name: "Trash" })
    await user.click(
      within(grid).getByRole("button", { name: "Restore Checkout" })
    )
    await user.click(
      within(grid).getByRole("button", { name: "Restore Slow carts" })
    )
    await user.click(
      within(grid).getByRole("button", {
        name: "Restore Payment timeouts, revision 2",
      })
    )
    await waitFor(() => {
      expect(calls("POST", `/dashboards/${dashboardId}/restore`)).toHaveLength(
        1
      )
      expect(
        calls("POST", `/observations/${observationId}/restore`)
      ).toHaveLength(1)
      expect(
        calls("POST", `/observations/${rcaObservationId}/rcas/2/restore`)
      ).toHaveLength(1)
    })
  })

  it("says why a restore failed", async () => {
    const { user } = app("/trash", {
      [`POST /observations/${rcaObservationId}/rcas/2/restore`]: problem(
        409,
        "rca_limit"
      ),
    })
    const grid = await screen.findByRole("grid", { name: "Trash" })
    await user.click(
      within(grid).getByRole("button", {
        name: "Restore Payment timeouts, revision 2",
      })
    )
    expect(
      await screen.findByText(/This observation already keeps 50 RCA revisions/)
    ).toBeInTheDocument()
  })

  it.each([
    [
      "Checkout",
      "dashboard",
      dashboardId,
      "Its versions and comments are deleted for good. Its agent runs and their cost are kept.",
    ],
    [
      "Slow carts",
      "observation",
      observationId,
      "Its blocks and RCA revisions are deleted for good. Its runs and their cost are kept.",
    ],
  ])(
    "deletes %s permanently after a confirmation that says what goes and what stays",
    async (title, kind, id, text) => {
      const { user, calls } = app("/trash", {
        [`DELETE /trash/${kind}/${id}`]: null,
      })
      const grid = await screen.findByRole("grid", { name: "Trash" })
      await user.click(
        within(grid).getByRole("button", { name: `More for ${title}` })
      )
      await user.click(
        await screen.findByRole("menuitem", { name: "Delete permanently" })
      )
      const dialog = await screen.findByRole("alertdialog")
      expect(dialog).toHaveTextContent(text)
      expect(calls("DELETE", `/trash/${kind}/${id}`)).toHaveLength(0)
      await user.click(
        within(dialog).getByRole("button", { name: "Delete permanently" })
      )
      await waitFor(() => {
        expect(calls("DELETE", `/trash/${kind}/${id}`)).toHaveLength(1)
        expect(screen.queryByRole("alertdialog")).toBeNull()
      })
    }
  )

  it("says the trash is empty and that deletes wait there to be restored", async () => {
    app("/trash", { "GET /trash": trashList([]) })
    expect(await screen.findByText("The trash is empty.")).toBeInTheDocument()
    expect(
      screen.getByText(/waits here until the server deletes it for good/)
    ).toBeInTheDocument()
  })

  it("names the kind that is empty under a filter", async () => {
    app("/trash?kind=rca", { "GET /trash": trashList([]) })
    expect(
      await screen.findByText("No deleted RCA revisions.")
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Clear filters" })).toBeNull()
  })

  it("offers a retry when the trash cannot be loaded", async () => {
    app("/trash", { "GET /trash": problem(500, "internal") })
    expect(
      await screen.findByText("Could not load the trash")
    ).toBeInTheDocument()
  })

  it("is reachable from the sidebar and the dashboards list", async () => {
    const { user } = app("/dashboards")
    expect(await screen.findByRole("link", { name: "Trash" })).toHaveAttribute(
      "href",
      "/trash"
    )
    await openMenu(user)
    expect(screen.getByRole("menuitem", { name: "Trash" })).toHaveAttribute(
      "href",
      "/trash"
    )
  })
})
