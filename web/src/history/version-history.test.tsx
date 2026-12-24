import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { Dashboard } from "@/spec"
import { must } from "@/test/must"
import {
  envelopeFixture,
  fakeServer,
  json,
  problem,
  renderRoute,
  session,
} from "@/test/dashboard-app"

function specAt(version: number): Dashboard {
  return {
    specVersion: "0",
    title: "Checkout",
    time: { from: "now-1h", to: "now" },
    panels: [
      {
        id: "s1",
        type: "stat",
        title: version > 2 ? "Errors" : "Failures",
        gridPos: { x: 0, y: 0, w: 12, h: 4 },
        datasource: "ch",
        queries: [{ query: "SELECT 1" }],
      },
      ...(version > 2
        ? [
            {
              id: "s9",
              type: "stat" as const,
              title: "New",
              gridPos: { x: 0, y: 4, w: 6, h: 4 },
              datasource: "ch",
              queries: [{ query: "SELECT 9" }],
            },
          ]
        : []),
    ],
  }
}

function meta(version: number, partial: object = {}) {
  return {
    version,
    parent_version: version > 1 ? version - 1 : null,
    summary: `Change ${version}`,
    author: { kind: "user", id: "u1", name: "Ada" },
    created_at: "2026-11-02T10:00:00Z",
    actor: { kind: "user", id: "u1", name: "Ada", label: "Ada" },
    ...partial,
  }
}

const changes = [
  { op: "replace", path: "/title", from: "Shop", to: "Checkout" },
  { op: "replace", path: "/panels/s1/title", from: "Failures", to: "Errors" },
  {
    op: "replace",
    path: "/panels/s1/queries",
    from: [{ query: "SELECT 0" }],
    to: [
      { query: "SELECT 1", hide: true },
      { ref: "B", query: "SELECT 2", interval: "1m" },
    ],
  },
  {
    op: "add",
    path: "/panels/s9",
    to: {
      id: "s9",
      type: "stat",
      title: "New",
      gridPos: { x: 0, y: 4, w: 6, h: 4 },
      queries: [{ query: "SELECT 9" }],
    },
  },
  { op: "remove", path: "/panels/gone/description", from: "x".repeat(2100) },
  { op: "reorder", path: "/panels", from: ["s9", "s1"], to: ["s1", "s9"] },
  { op: "add", path: "/variables/env", to: { name: "env", type: "custom" } },
]

function history(
  routes: Parameters<typeof fakeServer>[0] = {},
  url = "/d/dash1/versions"
) {
  const server = fakeServer({
    "GET /auth/session": session("editor"),
    "GET /dashboards/{id}": envelopeFixture(specAt(3), { version: 3 }),
    "GET /dashboards/{id}/versions": {
      versions: [
        meta(3),
        meta(2, { restored_from: 1, agent_request_id: "r1" }),
        meta(1),
      ],
      next_cursor: null,
      total_count: 3,
    },
    "GET /dashboards/{id}/versions/{v}": (_, [, version]) =>
      envelopeFixture(specAt(Number(version)), { version: Number(version) }),
    "GET /dashboards/{id}/diff": (request) => {
      const params = new URLSearchParams(request.search)
      return {
        from: Number(params.get("from")),
        to: Number(params.get("to")),
        changes,
      }
    },
    ...routes,
  })
  return { ...renderRoute(url), server }
}

describe("the version history page", () => {
  it("groups the changes between the two latest versions", async () => {
    const { server } = history()
    const crumbs = await screen.findByRole("navigation", {
      name: "Breadcrumb",
    })
    expect(
      within(crumbs).getByRole("heading", { name: "Versions" })
    ).toBeInTheDocument()
    expect(
      await within(crumbs).findByRole("link", { name: "Checkout" })
    ).toBeInTheDocument()
    expect(
      await screen.findByRole("heading", { name: "Changes from v2 to v3" })
    ).toBeInTheDocument()
    const settings = await screen.findByRole("region", {
      name: "Dashboard settings",
    })
    expect(within(settings).getByText("title")).toBeInTheDocument()
    expect(within(settings).getByText("panel order")).toBeInTheDocument()
    const panel = screen.getByRole("region", { name: 'Panel "Errors"' })
    expect(within(panel).getAllByText("Query A")).toHaveLength(2)
    expect(within(panel).getByText("Query B")).toBeInTheDocument()
    expect(within(panel).getByText("hidden")).toBeInTheDocument()
    expect(within(panel).getByText("interval: 1m")).toBeInTheDocument()
    expect(
      screen.getByRole("region", { name: 'Panel "New"' })
    ).toHaveTextContent("New · stat")
    expect(
      screen.getByRole("region", { name: 'Variable "env"' })
    ).toBeInTheDocument()
    expect(server.calls("GET", "/dashboards/dash1/diff")[0]?.search).toBe(
      "?from=2&to=3"
    )
  })

  it("pages the versions by offset and keeps the page in the address", async () => {
    const { server, router, user } = history(
      {
        "GET /dashboards/{id}/versions": (request) => ({
          versions: [
            meta(
              Number(new URLSearchParams(request.search).get("offset") ?? 0) + 1
            ),
          ],
          next_cursor: null,
          total_count: 130,
        }),
      },
      "/d/dash1/versions?page=2"
    )
    await screen.findByText("51-100 of 130 versions")
    expect(
      server
        .calls("GET", "/dashboards/dash1/versions")
        .some((call) => call.search.includes("offset=50"))
    ).toBe(true)
    await user.click(screen.getByRole("link", { name: "Next page" }))
    await screen.findByText("101-130 of 130 versions")
    expect(router.state.location.search).toMatchObject({ page: "3" })
    expect(screen.getByRole("link", { name: "Next page" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
  })

  it("asks for the versions once and offers the latest ones to compare", async () => {
    const { server, user } = history()
    await screen.findByText("1-3 of 3 versions")
    expect(server.calls("GET", "/dashboards/dash1/versions")).toHaveLength(1)
    await user.click(screen.getByRole("combobox", { name: "From" }))
    expect(
      (await screen.findAllByRole("option")).map((option) => option.textContent)
    ).toEqual(["v3", "v2", "v1", "Empty dashboard"])
  })

  it("says when a page has no versions and links to the last one", async () => {
    history(
      {
        "GET /dashboards/{id}/versions": {
          versions: [],
          next_cursor: null,
          total_count: 3,
        },
      },
      "/d/dash1/versions?page=9"
    )
    expect(await screen.findByText("Page 9 has no rows.")).toBeVisible()
    expect(screen.getByRole("link", { name: "Go to page 1" })).toBeVisible()
  })

  it("says so when a version has no summary", async () => {
    history({
      "GET /dashboards/{id}/versions": {
        versions: [meta(3, { summary: "" }), meta(2), meta(1)],
        next_cursor: null,
        total_count: 3,
      },
    })
    expect(await screen.findByText("No summary")).toBeInTheDocument()
  })

  it("shows a long value only after asking, and JSON on demand", async () => {
    const { user } = history()
    const removed = await screen.findByRole("region", { name: 'Panel "gone"' })
    expect(within(removed).getByText(/x+\.\.\./)).toBeInTheDocument()
    await user.click(within(removed).getByRole("button", { name: "Show all" }))
    expect(within(removed).getByText("x".repeat(2100))).toBeInTheDocument()
    const added = screen.getByRole("region", { name: 'Panel "New"' })
    await user.click(within(added).getByRole("button", { name: "Show JSON" }))
    expect(within(added).getByText(/"gridPos"/)).toBeInTheDocument()
  })

  it("shows a panel moved into a row as moved, with both panel values", async () => {
    const s1 = {
      id: "s1",
      type: "stat",
      title: "Errors",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      datasource: "ch",
      queries: [{ query: "SELECT 1" }],
    }
    const { user } = history({
      "GET /dashboards/{id}/diff": {
        from: 2,
        to: 3,
        changes: [
          { op: "remove", path: "/panels/s1", from: s1 },
          {
            op: "add",
            path: "/panels/r",
            to: {
              id: "r",
              type: "row",
              title: "Details",
              gridPos: { x: 0, y: 0, w: 24, h: 1 },
              panels: [{ ...s1, gridPos: { x: 0, y: 1, w: 12, h: 4 } }],
            },
          },
        ],
      },
    })
    const panel = await screen.findByRole("region", { name: 'Panel "Errors"' })
    expect(within(panel).getByText("Moved")).toBeInTheDocument()
    expect(within(panel).queryByText("Removed")).toBeNull()
    expect(within(panel).getByText("No row")).toBeInTheDocument()
    expect(within(panel).getByText('Row "r"')).toBeInTheDocument()
    const [before] = within(panel).getAllByRole("button", { name: "Show JSON" })
    expect(
      within(panel).getAllByRole("button", { name: "Show JSON" })
    ).toHaveLength(2)
    await user.click(must(before))
    expect(within(panel).getByText(/"x": 0,\s+"y": 0/)).toBeInTheDocument()
  })

  it("compares other versions picked in the selects", async () => {
    const { user, router } = history()
    await screen.findByRole("heading", { name: "Changes from v2 to v3" })
    await user.click(screen.getByRole("combobox", { name: "From" }))
    await user.click(
      await screen.findByRole("option", { name: "Empty dashboard" })
    )
    expect(
      await screen.findByRole("heading", {
        name: "Changes from an empty dashboard to v3",
      })
    ).toBeInTheDocument()
    expect(router.state.location.search).toMatchObject({ from: "0", to: "3" })
    await user.click(screen.getByRole("combobox", { name: "To" }))
    await user.click(await screen.findByRole("option", { name: "v1" }))
    await user.click(screen.getByRole("combobox", { name: "From" }))
    await user.click(await screen.findByRole("option", { name: "v2" }))
    expect(
      await screen.findByText("Pick an older version on the left.")
    ).toBeInTheDocument()
  })

  it("says when a compared version does not exist and retries other failures", async () => {
    let failures = 0
    history({
      "GET /dashboards/{id}/diff": () =>
        failures++ === 0
          ? problem(500, "internal")
          : json({ from: 2, to: 3, changes: [] }),
    })
    const retry = await screen.findByRole("button", { name: "Retry" })
    expect(screen.getByText("Could not load the changes")).toBeInTheDocument()
    retry.click()
    await waitFor(() =>
      expect(screen.queryByText("Could not load the changes")).toBeNull()
    )
  })

  it("says one of the versions does not exist on a 404", async () => {
    history({ "GET /dashboards/{id}/diff": problem(404, "not_found") })
    expect(
      await screen.findByText("One of these versions does not exist.")
    ).toBeInTheDocument()
  })

  it("restores a version and returns to the dashboard", async () => {
    const restored = {
      ...envelopeFixture(specAt(1), { version: 4 }),
      outcome: "created",
    }
    const { server, user, router } = history({
      "POST /dashboards/{id}/versions/{v}/restore": json(restored, 201),
    })
    await user.click(
      await screen.findByRole("button", { name: "Restore version 1" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Restore version 1?",
    })
    await user.click(within(dialog).getByRole("button", { name: "Restore" }))
    await waitFor(() =>
      expect(router.state.location.pathname).toMatch(/^\/d\/dash1\//)
    )
    expect(
      server.calls("POST", "/dashboards/dash1/versions/1/restore")[0]?.body
    ).toEqual({ parent_version: 3 })
  })

  it("restores on top of a version saved meanwhile", async () => {
    let attempts = 0
    const { server, user } = history({
      "POST /dashboards/{id}/versions/{v}/restore": () =>
        attempts++ === 0
          ? problem(409, "version_conflict", { latest_version: 5 })
          : problem(422, "invalid_spec"),
    })
    await user.click(
      await screen.findByRole("button", { name: "Restore version 1" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(within(dialog).getByRole("button", { name: "Restore" }))
    expect(
      await within(dialog).findByText("Version 5 was saved meanwhile.")
    ).toBeInTheDocument()
    await user.click(
      within(dialog).getByRole("button", {
        name: "Restore on top of version 5",
      })
    )
    expect(
      await within(dialog).findByText("This version cannot be restored.")
    ).toBeInTheDocument()
    expect(
      server.calls("POST", "/dashboards/dash1/versions/1/restore")[1]?.body
    ).toEqual({ parent_version: 5 })
  })
})
