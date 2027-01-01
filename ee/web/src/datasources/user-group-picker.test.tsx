import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { pickAction } from "@/test/menus"
import { problem, renderApp, type Routes } from "@/test/web-app"

const payments = {
  id: "0a1b2c3d-0000-4000-8000-0000000000b1",
  name: "Payments",
}
const search = { id: "0a1b2c3d-0000-4000-8000-0000000000b2", name: "Search" }
const path = "/datasources/orders/user-groups"

const config = fixture(componentSchemas.DatasourceConfig, {
  uid: "orders",
  type: "prometheus",
  name: "Orders",
  audience: "admins",
  address: "https://prometheus.example",
  secrets_set: [],
})

async function edit(routes: Routes = {}) {
  const app = renderApp("/datasources", {
    routes: {
      "GET /instance": { workspace_mode: "single" },
      "GET /datasources": {
        datasources: [
          fixture(componentSchemas.DatasourceStatus, {
            uid: "orders",
            type: "prometheus",
            name: "Orders",
            source: "app",
            audience: "admins",
            healthy: true,
            health_state: "healthy",
          }),
        ],
        next_cursor: null,
        total_count: 1,
      },
      "GET /datasources/orders/config": config,
      "GET /datasources/orders/access-requests": { items: [] },
      "GET /mcp-sources": {
        mcp_sources: [],
        next_cursor: null,
        total_count: 0,
      },
      "GET /teams": {
        teams: [payments, search].map((group) => ({
          ...group,
          created_by: "Ada Lovelace",
          created_at: "2027-03-01T09:00:00Z",
          members: [],
        })),
        next_cursor: null,
        total_count: 2,
      },
      "PATCH /datasources/orders": config,
      [`GET ${path}`]: { user_groups: [payments] },
      [`PUT ${path}`]: { user_groups: [search] },
      ...routes,
    },
  })
  await pickAction(app.user, "Edit", "More actions for Orders")
  const panel = within(
    await screen.findByRole("complementary", { name: "Edit Orders" })
  )
  await panel.findByLabelText("Address")
  const saved = () =>
    app.sent
      .filter((request) => request.method === "PUT" && request.path === path)
      .map((request) => request.body)
  const save = () =>
    app.user.click(panel.getByRole("button", { name: "Save changes" }))
  return { ...app, panel, save, saved }
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe("the user groups of an Admins only datasource", () => {
  it("are named by no more than a label in the list", async () => {
    await edit()
    const row = screen.getByRole("row", { name: /Orders/ })
    expect(await within(row).findByText("User groups")).toBeInTheDocument()
    expect(row).not.toHaveTextContent("Admins only")
    expect(row).not.toHaveTextContent("Payments")
  })

  it.each([
    ["none is chosen", { user_groups: [] }],
    ["the license does not cover them", () => problem(404, "not_found")],
  ])("leave the list saying Admins only when %s", async (_, answer) => {
    const { sent } = await edit({ [`GET ${path}`]: answer })
    await waitFor(() =>
      expect(sent.some((request) => request.path === path)).toBe(true)
    )
    const row = screen.getByRole("row", { name: /Orders/ })
    expect(within(row).getByText("Admins only")).toBeInTheDocument()
  })

  it("are saved with the datasource when they changed", async () => {
    const { panel, user, save, saved } = await edit()
    const chosen = await panel.findByRole("checkbox", { name: "Payments" })
    expect(chosen).toBeChecked()
    await user.click(chosen)
    await user.click(panel.getByRole("checkbox", { name: "Search" }))
    await save()
    await waitFor(() =>
      expect(saved()).toEqual([{ user_group_ids: [search.id] }])
    )
  })

  it("are left alone when nothing about them changed", async () => {
    const { panel, user, save, sent, saved } = await edit()
    const chosen = await panel.findByRole("checkbox", { name: "Payments" })
    await user.click(chosen)
    await user.click(chosen)
    await save()
    await waitFor(() =>
      expect(sent.some((request) => request.method === "PATCH")).toBe(true)
    )
    expect(saved()).toEqual([])
  })

  it("are not offered or saved when everyone can use the datasource", async () => {
    const { panel, user, save, sent, saved } = await edit()
    await user.click(await panel.findByRole("checkbox", { name: "Search" }))
    await user.click(panel.getByRole("radio", { name: "Everyone" }))
    expect(panel.queryByRole("checkbox", { name: "Search" })).toBeNull()
    await save()
    await waitFor(() =>
      expect(sent.some((request) => request.method === "PATCH")).toBe(true)
    )
    expect(saved()).toEqual([])
  })

  it("say why they were not saved and keep the panel open", async () => {
    const { panel, user, save, sent } = await edit({
      [`PUT ${path}`]: () =>
        problem(409, "license_read_only", "The license ended"),
    })
    const lists = () =>
      sent.filter((request) => request.path === "/datasources").length
    const before = lists()
    await user.click(await panel.findByRole("checkbox", { name: "Search" }))
    await save()
    expect(await panel.findByText("The license ended.")).toBeInTheDocument()
    expect(panel.getByRole("checkbox", { name: "Search" })).toBeChecked()
    await waitFor(() => expect(lists()).toBeGreaterThan(before))
  })

  it("are not shown when the license does not cover them", async () => {
    const { panel, sent } = await edit({
      [`GET ${path}`]: () => problem(404, "not_found"),
    })
    await waitFor(() =>
      expect(sent.some((request) => request.path === path)).toBe(true)
    )
    await waitFor(() =>
      expect(
        panel.queryByRole("group", { name: "User groups that can also use it" })
      ).toBeNull()
    )
  })
})
