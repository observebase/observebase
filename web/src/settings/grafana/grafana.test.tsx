import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/errors"
import { dashboardKeys, folderKeys } from "@/api/keys"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { problem, renderApp, type Routes } from "@/test/web-app"

import {
  connectionPatch,
  connectionProblems,
  grafanaProblemText,
  trimConnection,
  type ConnectionInput,
} from "./connection-problems"
import {
  mappingToSend,
  openMatches,
  prefilledMapping,
  supported,
  unsupported,
} from "./mapping"
import { groupResults, summaryText } from "./results"
import { pageOf } from "@/test/paged"

type Connection = ReturnType<typeof componentSchemas.GrafanaConnection.parse>
type Sync = ReturnType<typeof componentSchemas.GrafanaImport.parse>
type Result = ReturnType<typeof componentSchemas.GrafanaImportResult.parse>
type Datasource = ReturnType<typeof componentSchemas.GrafanaDatasource.parse>

function connection(overrides: Partial<Connection> = {}) {
  return fixture(componentSchemas.GrafanaConnection, {
    id: "c1",
    name: "Production",
    url: "https://grafana.example.com",
    last_test: null,
    last_sync: null,
    ...overrides,
  })
}

const tested = (ok: boolean, message: string) => ({
  at: "2026-12-04T11:00:00Z",
  ok,
  message,
})

function datasource(overrides: Partial<Datasource>) {
  return fixture(componentSchemas.GrafanaDatasource, {
    uid: "g-prom",
    name: "Prometheus",
    type: "prometheus",
    kind: "prometheus",
    candidates: [],
    matched_uid: null,
    ...overrides,
  })
}

function result(overrides: Partial<Result>) {
  return fixture(componentSchemas.GrafanaImportResult, {
    uid: "u1",
    title: "Checkout",
    outcome: "imported",
    dashboard_id: null,
    unverified_panels: 0,
    placeholder_panels: 0,
    error: null,
    ...overrides,
  })
}

function sync(overrides: Partial<Sync> = {}) {
  return fixture(componentSchemas.GrafanaImport, {
    id: "s1",
    connection_id: "c1",
    status: "finished",
    state: "finished",
    total: 4,
    done: 4,
    failed: 1,
    skipped: 1,
    error: null,
    allowed_actions: [],
    results: [],
    ...overrides,
  })
}

const ok = (body: unknown, status = 200) => Response.json(body, { status })

function grafanaPage(routes: Routes = {}, url = "/settings#grafana") {
  return renderApp(url, {
    routes: {
      "GET /grafana": pageOf("connections", [connection()]),
      ...routes,
    },
  })
}

async function chooseFromMenu(
  user: ReturnType<typeof grafanaPage>["user"],
  name: string,
  item: string
) {
  await user.click(
    await screen.findByRole("button", { name: `More for ${name}` })
  )
  await user.click(await screen.findByRole("menuitem", { name: item }))
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("connection problems", () => {
  const valid: ConnectionInput = {
    name: " Production ",
    url: " https://grafana.example.com ",
    token: " glsa_x ",
  }

  it("trims and accepts a complete connection", () => {
    expect(trimConnection(valid)).toEqual({
      name: "Production",
      url: "https://grafana.example.com",
      token: "glsa_x",
    })
    expect(connectionProblems(valid)).toEqual({})
  })

  it.each([
    [{ name: "" }, undefined, { name: "Enter a name." }],
    [
      { name: "x".repeat(101) },
      undefined,
      { name: "The name can be at most 100 characters." },
    ],
    [{ url: "" }, undefined, { url: "Enter the Grafana URL." }],
    [{ token: "" }, undefined, { token: "Enter a service account token." }],
    [
      { token: "t".repeat(4097) },
      undefined,
      { token: "The token can be at most 4096 characters." },
    ],
    [
      { token: "" },
      { name: "Production", url: "https://grafana.example.com" },
      {},
    ],
    [
      { token: "" },
      { name: "Production", url: "https://old.example.com" },
      {
        token: "Enter the token again: a new URL never reuses the stored one.",
      },
    ],
  ])("checks %j against %j", (change, stored, problems) => {
    expect(connectionProblems({ ...valid, ...change }, stored)).toEqual(
      problems
    )
  })

  it.each([
    [{ ...valid, token: "" }, {}],
    [
      { ...valid, name: "Prod" },
      { name: "Prod", token: "glsa_x" },
    ],
    [
      { ...valid, url: "https://new.example.com" },
      { url: "https://new.example.com", token: "glsa_x" },
    ],
  ])("sends only what changed from %j", (input, patch) => {
    expect(
      connectionPatch(input, {
        name: "Production",
        url: "https://grafana.example.com",
      })
    ).toEqual(patch)
  })

  it("explains a missing secret key and passes other answers through", () => {
    expect(
      grafanaProblemText(new ApiError(409, "secret_key_missing", "x"))
    ).toBe("Set OBSERVEBASE_SECRET_KEY on the server and restart.")
    expect(
      grafanaProblemText(
        new ApiError(409, "unreachable", "Grafana did not answer")
      )
    ).toBe("Grafana did not answer")
    expect(grafanaProblemText(new TypeError("Failed to fetch"))).not.toBe("")
  })

  it("keeps the route out of an unreadable answer", () => {
    const text = grafanaProblemText(
      new ApiError(
        502,
        "unexpected_response",
        "Unexpected response from GET /grafana"
      )
    )
    expect(text).not.toContain("/grafana")
    expect(text).toMatch(/does not understand/)
  })
})

describe("datasource mapping", () => {
  const list = [
    datasource({ uid: "a", candidates: ["prom-1"], matched_uid: "prom-1" }),
    datasource({ uid: "b", candidates: ["prom-1", "prom-2"] }),
    datasource({ uid: "c", candidates: [] }),
    datasource({ uid: "d", kind: null, type: "graphite" }),
  ]

  it("splits the datasources Observebase queries from the others", () => {
    expect(supported(list).map((item) => item.uid)).toEqual(["a", "b", "c"])
    expect(unsupported(list).map((item) => item.uid)).toEqual(["d"])
  })

  it("prefills matches and sends only picks that change them", () => {
    expect(prefilledMapping(list)).toEqual({ a: "prom-1" })
    expect(
      mappingToSend(list, { a: "prom-1", b: "prom-2", c: "x", d: "y" })
    ).toEqual({ b: "prom-2" })
    expect(mappingToSend(list, { b: "elsewhere" })).toEqual({})
  })

  it("counts datasources that still need a match", () => {
    expect(openMatches(list, prefilledMapping(list))).toBe(1)
    expect(openMatches(list, { b: "prom-2" })).toBe(0)
    expect(openMatches(list, { b: "not-a-candidate" })).toBe(1)
  })
})

describe("import results", () => {
  it("groups results by what needs attention", () => {
    const groups = groupResults([
      result({ uid: "f", outcome: "failed" }),
      result({ uid: "s", outcome: "skipped" }),
      result({ uid: "r", outcome: "updated", placeholder_panels: 1 }),
      result({ uid: "u", outcome: "imported", unverified_panels: 2 }),
      result({ uid: "i", outcome: "imported" }),
    ])
    expect(groups.failed.map((item) => item.uid)).toEqual(["f"])
    expect(groups.skipped.map((item) => item.uid)).toEqual(["s"])
    expect(groups.needsRepair.map((item) => item.uid)).toEqual(["r", "u"])
    expect(groups.imported.map((item) => item.uid)).toEqual(["i"])
  })

  it("summarizes a finished import", () => {
    expect(summaryText({ done: 10, failed: 2, skipped: 3 })).toBe(
      "5 imported, 2 failed, 3 skipped"
    )
  })
})

describe("Grafana settings", () => {
  it("says when there are no connections yet", async () => {
    grafanaPage({ "GET /grafana": pageOf("connections", []) })
    expect(await screen.findByText("No connections yet.")).toBeInTheDocument()
  })

  it("offers to retry when the connections fail to load", async () => {
    let fail = true
    const { user } = grafanaPage({
      "GET /grafana": () =>
        fail ? problem(500, "secret_key_missing") : pageOf("connections", []),
    })
    expect(
      await screen.findByText("Could not load the Grafana connections")
    ).toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("No connections yet.")).toBeInTheDocument()
  })

  it("pages the connections by offset with the numbered pager", async () => {
    const { user, calls } = grafanaPage({
      "GET /grafana": (request: { search: URLSearchParams }) =>
        pageOf(
          "connections",
          [
            request.search.get("offset") === "0"
              ? connection({ id: "c1", name: "Production" })
              : connection({ id: "c2", name: "Staging" }),
          ],
          120
        ),
    })
    expect(await screen.findByText("Production")).toBeInTheDocument()
    expect(screen.getByText("1-50 of 120 connections")).toBeInTheDocument()
    expect(calls("GET", "/grafana")[0]?.search.get("limit")).toBe("50")
    await user.click(screen.getByRole("button", { name: "Next page" }))
    expect(await screen.findByText("Staging")).toBeInTheDocument()
    expect(screen.getByText("51-100 of 120 connections")).toBeInTheDocument()
    expect(
      calls("GET", "/grafana").some(
        (call) => call.search.get("offset") === "50"
      )
    ).toBe(true)
    await user.click(screen.getByRole("combobox", { name: "Rows per page" }))
    await user.click(
      await screen.findByRole("option", { name: "100 per page" })
    )
    expect(
      await screen.findByText("1-100 of 120 connections")
    ).toBeInTheDocument()
  })

  it("shows each connection's last test and import", async () => {
    grafanaPage({
      "GET /grafana": pageOf("connections", [
        connection({ last_test: tested(true, "Connected as viewer") }),
        connection({
          id: "c2",
          name: "Staging",
          last_test: tested(false, "Token refused"),
          last_sync: fixture(componentSchemas.GrafanaImportSummary, {
            done: 10,
            failed: 1,
            skipped: 2,
            finished_at: "2026-12-04T10:00:00Z",
          }),
        }),
      ]),
    })
    const grid = await screen.findByRole("grid", {
      name: "Grafana connections",
    })
    expect(
      await within(grid).findByText("Connected as viewer")
    ).toBeInTheDocument()
    expect(within(grid).getByText("Token refused")).toBeInTheDocument()
    expect(within(grid).getByText("Never")).toBeInTheDocument()
    expect(
      within(grid).getByText("7 imported, 1 failed, 2 skipped")
    ).toBeInTheDocument()
  })

  it("adds a connection and reports its first test", async () => {
    const { user, calls } = grafanaPage({
      "POST /grafana": connection({ id: "c9", name: "Ops" }),
      "POST /grafana/c9/test": ok(
        connection({
          id: "c9",
          name: "Ops",
          last_test: tested(true, "Connected."),
        })
      ),
    })
    await user.click(
      await screen.findByRole("button", { name: "Add connection" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Add a connection",
    })
    await user.click(
      within(panel).getByRole("button", { name: "Add connection" })
    )
    expect(within(panel).getByText("Enter a name.")).toBeInTheDocument()
    await waitFor(() =>
      expect(within(panel).getByLabelText("Name")).toHaveFocus()
    )
    expect(
      within(panel).getByText("Enter a service account token.")
    ).toBeInTheDocument()
    await user.type(within(panel).getByLabelText("Name"), "Ops")
    await user.type(
      within(panel).getByLabelText("Grafana URL"),
      "https://grafana.example.com"
    )
    await user.type(
      within(panel).getByLabelText("Service account token"),
      "glsa_secret"
    )
    await user.click(
      within(panel).getByRole("button", { name: "Add connection" })
    )
    expect(await screen.findByText("Added Ops. Connected.")).toBeInTheDocument()
    expect(calls("POST", "/grafana")[0]?.body).toEqual({
      name: "Ops",
      url: "https://grafana.example.com",
      token: "glsa_secret",
    })
    await waitFor(() => {
      expect(
        screen.queryByRole("complementary", { name: "Add a connection" })
      ).not.toBeInTheDocument()
    })
  })

  it.each([
    [
      ok(
        connection({
          id: "c9",
          name: "Ops",
          last_test: tested(false, "Token refused"),
        })
      ),
      "Added Ops, but the test failed: Token refused",
    ],
    [problem(500, "internal"), "Added Ops, but it could not be tested yet."],
  ])(
    "warns when the new connection does not pass its test",
    async (answer, text) => {
      const { user } = grafanaPage({
        "POST /grafana": connection({ id: "c9", name: "Ops" }),
        "POST /grafana/c9/test": answer,
      })
      await user.click(
        await screen.findByRole("button", { name: "Add connection" })
      )
      const panel = await screen.findByRole("complementary", {
        name: "Add a connection",
      })
      await user.type(within(panel).getByLabelText("Name"), "Ops")
      await user.type(
        within(panel).getByLabelText("Grafana URL"),
        "https://grafana.example.com"
      )
      await user.type(
        within(panel).getByLabelText("Service account token"),
        "glsa_secret"
      )
      await user.click(
        within(panel).getByRole("button", { name: "Add connection" })
      )
      expect(await screen.findByText(text)).toBeInTheDocument()
    }
  )

  it("shows why a connection could not be added", async () => {
    const { user } = grafanaPage({
      "POST /grafana": problem(409, "secret_key_missing"),
    })
    await user.click(
      await screen.findByRole("button", { name: "Add connection" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Add a connection",
    })
    await user.type(within(panel).getByLabelText("Name"), "Ops")
    await user.type(
      within(panel).getByLabelText("Grafana URL"),
      "https://grafana.example.com"
    )
    await user.type(
      within(panel).getByLabelText("Service account token"),
      "glsa_secret"
    )
    await user.click(
      within(panel).getByRole("button", { name: "Add connection" })
    )
    expect(
      await within(panel).findByText(
        "Set OBSERVEBASE_SECRET_KEY on the server and restart."
      )
    ).toBeInTheDocument()
    await user.click(within(panel).getByRole("button", { name: "Cancel" }))
    await waitFor(() => {
      expect(
        screen.queryByRole("complementary", { name: "Add a connection" })
      ).not.toBeInTheDocument()
    })
  })

  it("edits a connection, keeping the stored token", async () => {
    const { user, calls } = grafanaPage({
      "PATCH /grafana/c1": connection({ name: "Prod" }),
      "POST /grafana/c1/test": ok(
        connection({ name: "Prod", last_test: tested(true, "Connected.") })
      ),
    })
    await chooseFromMenu(user, "Production", "Edit")
    const panel = await screen.findByRole("complementary", {
      name: "Edit Production",
    })
    const name = within(panel).getByLabelText("Name")
    await user.clear(name)
    await user.type(name, "Prod")
    await user.click(
      within(panel).getByRole("button", { name: "Save connection" })
    )
    expect(
      await screen.findByText("Saved Prod. Connected.")
    ).toBeInTheDocument()
    expect(calls("PATCH", "/grafana/c1")[0]?.body).toEqual({ name: "Prod" })
  })

  it("closes an unchanged edit without saving", async () => {
    const { user, calls } = grafanaPage()
    await chooseFromMenu(user, "Production", "Edit")
    const panel = await screen.findByRole("complementary", {
      name: "Edit Production",
    })
    await user.click(
      within(panel).getByRole("button", { name: "Save connection" })
    )
    await waitFor(() => {
      expect(
        screen.queryByRole("complementary", { name: "Edit Production" })
      ).not.toBeInTheDocument()
    })
    expect(calls("PATCH", "/grafana/c1")).toHaveLength(0)
  })

  it("asks for the token again when the URL changes", async () => {
    const { user } = grafanaPage()
    await chooseFromMenu(user, "Production", "Edit")
    const panel = await screen.findByRole("complementary", {
      name: "Edit Production",
    })
    const url = within(panel).getByLabelText("Grafana URL")
    await user.clear(url)
    await user.type(url, "https://other.example.com")
    await user.click(
      within(panel).getByRole("button", { name: "Save connection" })
    )
    expect(
      within(panel).getByText(
        "Enter the token again: a new URL never reuses the stored one."
      )
    ).toBeInTheDocument()
  })

  it("tests a connection and shows the new result in its row", async () => {
    const { user } = grafanaPage({
      "POST /grafana/c1/test": ok(
        connection({ last_test: tested(true, "Connected again") })
      ),
    })
    await user.click(
      await screen.findByRole("button", { name: "Test Production" })
    )
    expect(await screen.findByText("Connected again")).toBeInTheDocument()
  })

  it("says why a test could not run", async () => {
    const { user } = grafanaPage({
      "POST /grafana/c1/test": problem(
        409,
        "unreachable",
        "Grafana did not answer"
      ),
    })
    await user.click(
      await screen.findByRole("button", { name: "Test Production" })
    )
    expect(
      await screen.findByText("Grafana did not answer")
    ).toBeInTheDocument()
  })

  it("deletes a connection after confirming", async () => {
    const { user, calls } = grafanaPage({ "DELETE /grafana/c1": null })
    await chooseFromMenu(user, "Production", "Delete")
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete Production?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Delete connection" })
    )
    expect(await screen.findByText("Deleted Production")).toBeInTheDocument()
    expect(calls("DELETE", "/grafana/c1")).toHaveLength(1)
  })

  it("keeps the delete dialog open with the reason when it fails", async () => {
    const { user } = grafanaPage({
      "DELETE /grafana/c1": problem(500, "internal", "Could not delete"),
    })
    await chooseFromMenu(user, "Production", "Delete")
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Delete connection" })
    )
    expect(
      await within(dialog).findByText("Could not delete")
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    })
  })
})

describe("Grafana import", () => {
  const folders = [
    fixture(componentSchemas.GrafanaFolder, {
      uid: "f1",
      title: "Payments",
      dashboards: 3,
    }),
    fixture(componentSchemas.GrafanaFolder, {
      uid: "f2",
      title: "Platform",
      dashboards: 1,
    }),
  ]
  const datasources = [
    datasource({
      uid: "g-prom",
      name: "Prometheus",
      candidates: ["prom-1", "prom-2"],
    }),
    datasource({
      uid: "g-loki",
      name: "Loki",
      type: "loki",
      kind: "loki",
      candidates: [],
    }),
    datasource({
      uid: "g-graphite",
      name: "Graphite",
      type: "graphite",
      kind: null,
    }),
  ]

  function importPage(routes: Routes = {}, url?: string) {
    return grafanaPage(
      {
        "GET /grafana/c1/folders": pageOf("folders", folders),
        "GET /grafana/c1/datasources": datasources,
        ...routes,
      },
      url
    )
  }

  it("imports chosen folders with a datasource match and follows the progress", async () => {
    const { user, calls, router } = importPage({
      "POST /grafana/c1/imports": ok(
        sync({ status: "running", state: "running", total: 0, done: 0 }),
        202
      ),
      "GET /grafana/c1/imports/s1": sync({
        results: [
          result({
            uid: "f",
            title: "Broken",
            outcome: "failed",
            error: "Bad JSON",
          }),
          result({
            uid: "r",
            title: "Partly",
            dashboard_id: "d1",
            unverified_panels: 2,
            placeholder_panels: 1,
          }),
          result({ uid: "i", title: "Fine", dashboard_id: "d2" }),
          result({ uid: "s", title: "Same", outcome: "skipped" }),
        ],
      }),
    })
    await user.click(
      await screen.findByRole("button", { name: "Import from Production" })
    )
    expect(
      await screen.findByText("Import from Production")
    ).toBeInTheDocument()
    expect(screen.getByText(/1 datasource with no match/)).toBeInTheDocument()
    expect(screen.getByText("1 datasource not supported")).toBeInTheDocument()
    expect(
      screen.getByRole("radio", { name: "All folders (4 dashboards)" })
    ).toBeChecked()
    await user.click(screen.getByRole("radio", { name: "Choose folders" }))
    expect(
      screen.getByRole("button", { name: "Start import" })
    ).toHaveAttribute("aria-disabled", "true")
    await user.click(screen.getByRole("checkbox", { name: /Payments/ }))
    await user.click(screen.getByRole("checkbox", { name: /Platform/ }))
    await user.click(screen.getByRole("checkbox", { name: /Platform/ }))
    await user.click(
      await screen.findByRole("combobox", { name: "Datasource for Prometheus" })
    )
    await user.click(await screen.findByRole("option", { name: /prom-2/ }))
    expect(
      screen.queryByText(/datasource has no match/)
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Start import" }))
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({
        connection: "c1",
        sync: "s1",
      })
    })
    expect(calls("POST", "/grafana/c1/imports")[0]?.body).toEqual({
      folders: ["f1"],
      mapping: { "g-prom": "prom-2" },
    })
    expect(await screen.findByText("Finished")).toBeInTheDocument()
    expect(screen.getByText("4 of 4 dashboards")).toBeInTheDocument()
    expect(screen.getByText("Bad JSON")).toBeInTheDocument()
    expect(
      screen.getByText("Need repair").closest("h3, summary")
    ).toHaveTextContent("Need repair1")
    expect(screen.getByText("2 unverified, 1 placeholders")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Partly" })).toHaveAttribute(
      "href",
      "/d/d1/partly"
    )
    expect(
      screen.getByRole("link", { name: "Open the repair queue" })
    ).toBeInTheDocument()
    expect(
      screen.getByText("Imported").closest("h3, summary")
    ).toHaveTextContent("Imported1")
    expect(
      screen.getByText("Skipped").closest("h3, summary")
    ).toHaveTextContent("Skipped1")
  })

  it("imports every folder without a mapping when nothing changes", async () => {
    const { user, calls } = importPage({
      "GET /grafana/c1/datasources": [
        datasource({
          uid: "g-prom",
          candidates: ["prom-1"],
          matched_uid: "prom-1",
        }),
      ],
      "POST /grafana/c1/imports": ok(sync(), 202),
      "GET /grafana/c1/imports/s1": sync(),
    })
    await user.click(
      await screen.findByRole("button", { name: "Import from Production" })
    )
    await user.click(
      await screen.findByRole("button", { name: "Start import" })
    )
    await waitFor(() => {
      expect(calls("POST", "/grafana/c1/imports")[0]?.body).toEqual({
        folders: "all",
      })
    })
  })

  it("says when the Grafana has nothing Observebase queries", async () => {
    const { user } = importPage({ "GET /grafana/c1/datasources": [] })
    await user.click(
      await screen.findByRole("button", { name: "Import from Production" })
    )
    expect(
      await screen.findByText("No supported datasources")
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    expect(screen.queryByText("Import from Production")).not.toBeInTheDocument()
  })

  it("shows why the import could not start", async () => {
    const { user } = importPage({
      "POST /grafana/c1/imports": problem(
        409,
        "import_running",
        "An import is running"
      ),
    })
    await user.click(
      await screen.findByRole("button", { name: "Import from Production" })
    )
    await user.click(
      await screen.findByRole("button", { name: "Start import" })
    )
    expect(await screen.findByText("An import is running")).toBeInTheDocument()
  })

  it("lists every folder by following the cursor", async () => {
    const { user, calls } = importPage({
      "GET /grafana/c1/folders": (request: { search: URLSearchParams }) =>
        request.search.get("cursor") === null
          ? {
              folders: [folders[0]],
              next_cursor: "o:1",
              total_count: 2,
            }
          : pageOf("folders", [folders[1]]),
    })
    await user.click(
      await screen.findByRole("button", { name: "Import from Production" })
    )
    await user.click(
      await screen.findByRole("radio", { name: "Choose folders" })
    )
    expect(await screen.findByText("Payments")).toBeInTheDocument()
    expect(screen.getByText("Platform")).toBeInTheDocument()
    expect(
      calls("GET", "/grafana/c1/folders").map((call) =>
        call.search.get("cursor")
      )
    ).toEqual([null, "o:1"])
  })

  it("offers to retry when the Grafana cannot be read", async () => {
    let fail = true
    const { user } = importPage({
      "GET /grafana/c1/folders": () =>
        fail
          ? problem(409, "unreachable", "Grafana did not answer")
          : pageOf("folders", folders),
    })
    await user.click(
      await screen.findByRole("button", { name: "Import from Production" })
    )
    expect(
      await screen.findByText("Could not read this Grafana")
    ).toBeInTheDocument()
    expect(screen.getAllByText("Grafana did not answer")[0]).toBeVisible()
    fail = false
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(
      await screen.findByRole("button", { name: "Start import" })
    ).toBeInTheDocument()
  })

  it("stops a running import", async () => {
    const { user, calls } = grafanaPage(
      {
        "GET /grafana/c1/imports/s1": sync({
          status: "running",
          state: "running",
          total: 0,
          done: 0,
          failed: 0,
          skipped: 0,
          allowed_actions: ["cancel"],
        }),
        "POST /grafana/c1/imports/s1/cancel": ok(
          sync({
            status: "canceled",
            state: "canceled",
            error: "Stopped by Ada",
          })
        ),
      },
      "/settings?connection=c1&sync=s1#grafana"
    )
    expect(await screen.findByText("Importing")).toBeInTheDocument()
    expect(screen.getByText("Listing dashboards")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Stop import" }))
    expect(await screen.findByText("Stopped")).toBeInTheDocument()
    expect(screen.getByText("Stopped by Ada")).toBeInTheDocument()
    expect(calls("POST", "/grafana/c1/imports/s1/cancel")).toHaveLength(1)
  })

  it("refreshes the lists of dashboards and folders once an import finished", async () => {
    let status: "running" | "finished" = "running"
    const { queryClient, user } = grafanaPage(
      {
        "GET /grafana/c1/imports/s1": () =>
          sync({ status, state: status, allowed_actions: ["cancel"] }),
        "POST /grafana/c1/imports/s1/cancel": () => {
          status = "finished"
          return sync()
        },
      },
      "/settings?connection=c1&sync=s1#grafana"
    )
    const lists = [dashboardKeys.filtered({}, 1, 50), folderKeys.list()]
    for (const queryKey of lists) queryClient.setQueryData(queryKey, {})
    const stop = await screen.findByRole("button", { name: "Stop import" })
    const stale = () =>
      lists.map(
        (queryKey) => queryClient.getQueryState(queryKey)?.isInvalidated
      )
    expect(stale()).toEqual([false, false])
    await user.click(stop)
    expect(await screen.findByText("Finished")).toBeInTheDocument()
    await waitFor(() => expect(stale()).toEqual([true, true]))
  })

  it("shows only the status and the reason when no dashboard was listed", async () => {
    grafanaPage(
      {
        "GET /grafana/c1/imports/s1": sync({
          status: "failed",
          state: "failed",
          total: 0,
          done: 0,
          failed: 0,
          skipped: 0,
          error: "Could not list dashboards: Grafana answered 502.",
        }),
      },
      "/settings?connection=c1&sync=s1#grafana"
    )
    expect(await screen.findByText("Failed")).toBeInTheDocument()
    expect(
      screen.getByText("Could not list dashboards: Grafana answered 502.")
    ).toBeInTheDocument()
    expect(screen.queryByText(/of 0 dashboards/)).not.toBeInTheDocument()
    expect(screen.queryByText(/0 failed, 0 skipped/)).not.toBeInTheDocument()
  })

  it("says why Start import is dimmed until a folder is ticked", async () => {
    const { user } = importPage()
    await user.click(
      await screen.findByRole("button", { name: "Import from Production" })
    )
    await user.click(
      await screen.findByRole("radio", { name: "Choose folders" })
    )
    const start = screen.getByRole("button", { name: "Start import" })
    expect(start).toHaveAccessibleDescription("Pick a folder")
    await user.click(screen.getByRole("checkbox", { name: /Payments/ }))
    expect(start).not.toHaveAccessibleDescription("Pick a folder")
    expect(screen.queryByText("Pick a folder")).toBeNull()
  })

  it("says why an import could not be stopped", async () => {
    const { user } = grafanaPage(
      {
        "GET /grafana/c1/imports/s1": sync({
          status: "running",
          state: "running",
          allowed_actions: ["cancel"],
        }),
        "POST /grafana/c1/imports/s1/cancel": problem(
          409,
          "not_running",
          "The import already ended"
        ),
      },
      "/settings?connection=c1&sync=s1#grafana"
    )
    await user.click(await screen.findByRole("button", { name: "Stop import" }))
    expect(
      await screen.findByText("The import already ended")
    ).toBeInTheDocument()
  })

  it.each([
    [problem(404, "not_found"), /no longer tracked/],
    [problem(500, "internal", "Broken"), /Could not load the import/],
  ])("explains an import it cannot show", async (answer, text) => {
    grafanaPage(
      { "GET /grafana/c1/imports/s1": answer },
      "/settings?connection=c1&sync=s1#grafana"
    )
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it("hides the progress while a new import is being set up", async () => {
    const { user } = importPage(
      { "GET /grafana/c1/imports/s1": sync() },
      "/settings?connection=c1&sync=s1#grafana"
    )
    expect(await screen.findByText("Import progress")).toBeInTheDocument()
    await user.click(
      await screen.findByRole("button", { name: "Import from Production" })
    )
    expect(
      await screen.findByRole("button", { name: "Start import" })
    ).toBeInTheDocument()
    expect(screen.queryByText("Import progress")).not.toBeInTheDocument()
  })
})
