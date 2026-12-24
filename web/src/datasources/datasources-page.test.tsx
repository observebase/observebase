import { act, screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  appAdmin,
  appProblem,
  renderApp,
  type AppRoutes,
} from "@/test/app-router"
import { emitActivity } from "@/test/emit-activity"
import { pageOf } from "@/test/paged"

import type { DatasourceConfig } from "./draft"
import type { MCPSource, MCPTool } from "./mcp-sources/queries"
import type { DatasourceStatus } from "./queries"

function status(patch: Partially<DatasourceStatus>): DatasourceStatus {
  return fixture(componentSchemas.DatasourceStatus, {
    source: "file",
    healthy: true,
    health_state: "healthy",
    audience: "everyone",
    dashboard_count: 0,
    ...patch,
  })
}

function mcpSource(patch: Partially<MCPSource>): MCPSource {
  return fixture(componentSchemas.MCPSource, {
    uid: "docs",
    name: "Docs",
    description: "Runbooks",
    url: "https://mcp.example.com/mcp",
    audience: "everyone",
    secret_header: null,
    secret_set: false,
    provisioned: false,
    state: "ready",
    failure: null,
    tools: { approved: 1, offered: 1, changed: 0, gone: 0, refused: 0 },
    ...patch,
  })
}

function mcpTool(patch: Partially<MCPTool>): MCPTool {
  return fixture(componentSchemas.MCPSourceTool, {
    name: "search",
    description: "Finds pages",
    state: "offered",
    refusal: null,
    seen: null,
    read_only: true,
    ...patch,
  })
}

const prom = status({
  uid: "prom",
  type: "prometheus",
  name: "Prometheus",
  dashboard_count: 3,
})
const search = status({
  uid: "es",
  type: "elasticsearch",
  name: "Search",
  source: "app",
  audience: "admins",
  healthy: false,
  health_state: "failing",
  message: "401 Unauthorized",
  failure_kind: "credentials",
})
const clicks = status({
  uid: "ch",
  type: "clickhouse",
  name: "ch",
  source: "app",
})

const searchConfig: DatasourceConfig = fixture(
  componentSchemas.DatasourceConfig,
  {
    uid: "es",
    type: "elasticsearch",
    name: "Search",
    audience: "admins",
    address: "https://es:9200",
    username: "reader",
    index: "logs-*",
    secrets_set: ["password", "api_key", "header:X-Org"],
  }
)

afterEach(() => {
  vi.useRealTimers()
  toast.dismiss()
})

function page(routes: AppRoutes = {}, path = "/datasources") {
  return renderApp(path, {
    principal: appAdmin,
    routes: {
      "GET /datasources": {
        datasources: [prom, search, clicks],
        next_cursor: null,
        total_count: 3,
      },
      "GET /datasources/es/access-requests": { items: [] },
      "GET /datasources/es/config": searchConfig,
      "GET /datasources/ch/config": fixture(componentSchemas.DatasourceConfig, {
        uid: "ch",
        type: "clickhouse",
        name: "ch",
        address: "ch:9000",
        secrets_set: [],
      }),
      "GET /mcp-sources": {
        mcp_sources: [],
        next_cursor: null,
        total_count: 0,
      },
      ...routes,
    },
  })
}

async function rowOf(uid: string) {
  const grid = await screen.findByRole("grid", { name: "Datasources" })
  await within(grid).findByText(uid)
  const row = grid.querySelector(`[data-uid="${uid}"]`)
  if (!(row instanceof HTMLElement)) throw new Error(`no row ${uid}`)
  return within(row)
}

async function panelTitled(title: string) {
  return within(await screen.findByRole("complementary", { name: title }))
}

describe("datasources page", () => {
  it("titles the MCP sources address after its own crumb", async () => {
    page({}, "/datasources/mcp-sources")
    expect(
      await screen.findByRole("heading", { level: 1, name: "MCP sources" })
    ).toBeInTheDocument()
  })

  it("lists each datasource with its type, health, use and the actions its source allows", async () => {
    page()
    const promRow = await rowOf("prom")
    expect(promRow.getByText("From file")).toBeInTheDocument()
    expect(promRow.getByText("3 dashboards")).toBeInTheDocument()
    expect(
      promRow.getByRole("link", { name: "Explore metrics in Prometheus" })
    ).toHaveAttribute("href", "/explore/metrics/prom")
    expect(
      promRow.queryByRole("button", { name: /^Edit/ })
    ).not.toBeInTheDocument()

    const esRow = await rowOf("es")
    expect(esRow.getByText("Unavailable: 401 Unauthorized")).toBeInTheDocument()
    expect(
      esRow.getByText("Check the username, password or token.")
    ).toBeInTheDocument()
    expect(
      esRow.getByRole("button", { name: "Edit Search" })
    ).toBeInTheDocument()
    expect(
      esRow.getByRole("button", { name: "Remove Search" })
    ).toBeInTheDocument()

    const chRow = await rowOf("ch")
    expect(chRow.getByText("ClickHouse, read only")).toBeInTheDocument()
    expect(
      chRow.getByRole("link", { name: "Explore logs in ch" })
    ).toBeInTheDocument()
    expect(
      chRow.getByRole("link", { name: "Search traces in ch" })
    ).toBeInTheDocument()
  })

  it.each([
    [true, "Prometheus: Healthy"],
    [false, "Prometheus: Unavailable: refused"],
  ])("rechecks a datasource and reports healthy %s", async (healthy, text) => {
    const { user, sent } = page({
      "POST /datasources/prom/recheck": {
        ...prom,
        healthy,
        message: "refused",
      },
    })
    await user.click(
      (await rowOf("prom")).getByRole("button", { name: "Recheck Prometheus" })
    )
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(sent("POST", "/datasources/prom/recheck")).toHaveLength(1)
  })

  it("reads the table again when a datasource changes", async () => {
    let name = "Old metrics"
    page({
      "GET /datasources": () => ({
        datasources: [{ ...prom, name }],
        next_cursor: null,
        total_count: 1,
      }),
    })
    const grid = await screen.findByRole("grid", { name: "Datasources" })
    await within(grid).findByText("Old metrics")
    name = "New metrics"
    emitActivity("datasource.updated")
    expect(await within(grid).findByText("New metrics")).toBeInTheDocument()
  })

  it.each([
    ["15 seconds while one is unhealthy", search, 15_000],
    ["2 minutes while all are healthy", prom, 120_000],
  ])("reads the table every %s", async (_, datasource, everyMs) => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { requests } = page({
      "GET /datasources": pageOf("datasources", [
        { ...datasource, name: "Shared" },
      ]),
    })
    const grid = await screen.findByRole("grid", { name: "Datasources" })
    await within(grid).findByText("Shared")
    const reads = () =>
      requests.filter(
        ({ path, search }) => path === "/datasources" && search.has("offset")
      ).length
    const before = reads()
    await act(() => vi.advanceTimersByTimeAsync(everyMs - 5_000))
    expect(reads()).toBe(before)
    await act(() => vi.advanceTimersByTimeAsync(5_000))
    expect(reads()).toBe(before + 1)
  })

  it("says when there are no datasources, and offers a retry when the list fails", async () => {
    let fail = true
    const { user } = page({
      "GET /datasources": () =>
        fail
          ? appProblem(500, "internal", "database down")
          : { datasources: [], next_cursor: null, total_count: 0 },
    })
    expect(
      await screen.findByText("Could not load datasources")
    ).toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole("button", { name: /Retry|Try again/ }))
    expect(
      await screen.findByText("No datasources added yet")
    ).toBeInTheDocument()
  })

  it("offers to add the first datasource, with the docs, when there are none", async () => {
    const { user } = page({
      "GET /datasources": {
        datasources: [],
        next_cursor: null,
        total_count: 0,
      },
    })
    expect(
      await screen.findByRole("link", {
        name: "Read about this in the docs (opens in a new tab)",
      })
    ).toHaveAttribute(
      "href",
      "https://docs.observebase.com/connect/datasources-in-the-app"
    )
    await user.click(screen.getByRole("button", { name: "Add a datasource" }))
    await panelTitled("Add a source")
  })

  it("still offers the first datasource above the built-in audit trail, and stops once one is added", async () => {
    const audit = status({
      uid: "observebase-audit",
      name: "Audit trail",
      source: "builtin",
    })
    const { unmount } = page({
      "GET /datasources": pageOf("datasources", [audit]),
    })
    expect(
      await screen.findByText("No datasources added yet")
    ).toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "Add a datasource" })
    ).toBeInTheDocument()
    expect(await screen.findByText("Audit trail")).toBeInTheDocument()
    unmount()
    page({
      "GET /datasources": pageOf("datasources", [
        audit,
        status({ uid: "prom", name: "Prometheus" }),
      ]),
    })
    expect(await screen.findByText("Audit trail")).toBeInTheDocument()
    expect(screen.queryByText("No datasources added yet")).toBeNull()
  })

  describe("paging", () => {
    const every = Array.from({ length: 120 }, (_, index) =>
      status({ uid: `ds${index}`, name: `Source ${index}` })
    )

    function paged(request: { search: URLSearchParams }) {
      const limit = Number(request.search.get("limit"))
      const offset = Number(request.search.get("offset") ?? 0)
      return {
        datasources: every.slice(offset, offset + limit),
        next_cursor: null,
        total_count: every.length,
      }
    }

    it("asks for the page and page size in the address and links to the next page", async () => {
      const app = renderApp("/datasources?page=2&page_size=100", {
        principal: appAdmin,
        routes: {
          "GET /datasources": paged,
          "GET /mcp-sources": {
            mcp_sources: [],
            next_cursor: null,
            total_count: 0,
          },
        },
      })
      await rowOf("ds100")
      const asked = app
        .sent("GET", "/datasources")
        .map((request) => Object.fromEntries(request.search))
      expect(asked).toContainEqual({ limit: "100", offset: "100" })
      expect(screen.getByText("101-120 of 120 datasources")).toBeInTheDocument()
      expect(
        screen.getByRole("link", { name: "Previous page" })
      ).toHaveAttribute("href", "/datasources?page_size=100")
    })

    it("moves to the next page by click and by keyboard and changes the page size", async () => {
      const app = renderApp("/datasources", {
        principal: appAdmin,
        routes: {
          "GET /datasources": paged,
          "GET /mcp-sources": {
            mcp_sources: [],
            next_cursor: null,
            total_count: 0,
          },
        },
      })
      await rowOf("ds0")
      expect(screen.getByText("1-50 of 120 datasources")).toBeInTheDocument()
      await app.user.click(screen.getByRole("link", { name: "Next page" }))
      await rowOf("ds50")
      expect(app.router.state.location.search).toEqual({ page: "2" })
      screen.getByRole("link", { name: "Page 3" }).focus()
      await app.user.keyboard("{Enter}")
      await rowOf("ds100")
      expect(screen.getByText("101-120 of 120 datasources")).toBeInTheDocument()
      await app.user.click(
        screen.getByRole("combobox", { name: "Rows per page" })
      )
      await app.user.click(
        await screen.findByRole("option", { name: "100 per page" })
      )
      await rowOf("ds0")
      expect(app.router.state.location.search).toEqual({ page_size: "100" })
    })

    it("says when the page is past the end", async () => {
      renderApp("/datasources?page=9", {
        principal: appAdmin,
        routes: {
          "GET /datasources": paged,
          "GET /mcp-sources": {
            mcp_sources: [],
            next_cursor: null,
            total_count: 0,
          },
        },
      })
      expect(await screen.findByText("Page 9 has no rows.")).toBeVisible()
      expect(screen.getByRole("link", { name: "Go to page 3" })).toBeVisible()
    })
  })

  describe("credentials never reach the browser", () => {
    it("shows that a credential is set without showing it, and sends none back unless typed", async () => {
      const { user, sent } = page({ "PATCH /datasources/es": searchConfig })
      await user.click(
        (await rowOf("es")).getByRole("button", { name: "Edit Search" })
      )
      const panel = await panelTitled("Edit Search")
      const password = await panel.findByLabelText("Password")
      expect(password).toHaveValue("")
      expect(password).toHaveAttribute("placeholder", "Unchanged")
      expect(panel.getByLabelText("API key")).toHaveValue("")
      expect(panel.getAllByText("Set")).toHaveLength(3)
      expect(panel.getByText("X-Org")).toBeInTheDocument()
      expect(panel.getByLabelText("Bearer token")).not.toHaveAttribute(
        "placeholder",
        "Unchanged"
      )

      await user.clear(panel.getByLabelText("Name"))
      await user.type(panel.getByLabelText("Name"), "Search prod")
      await user.click(screen.getByRole("button", { name: "Save changes" }))
      expect(await screen.findByText("Saved Search")).toBeInTheDocument()
      const [patch] = sent("PATCH", "/datasources/es")
      expect(patch?.body).toMatchObject({
        name: "Search prod",
        username: "reader",
        index: "logs-*",
      })
      expect(patch?.body).not.toHaveProperty("secrets")
      expect(patch?.body).not.toHaveProperty("clear_secrets")
    })

    it("replaces a typed credential and clears the ones marked to clear", async () => {
      const { user, sent } = page({ "PATCH /datasources/es": searchConfig })
      await user.click(
        (await rowOf("es")).getByRole("button", { name: "Edit Search" })
      )
      const panel = await panelTitled("Edit Search")
      await user.type(await panel.findByLabelText("Bearer token"), "new-token")
      await user.click(panel.getByRole("button", { name: "Clear password" }))
      expect(panel.getByLabelText("Password")).toBeDisabled()
      await user.click(
        panel.getByRole("button", { name: "Clear header X-Org" })
      )
      expect(panel.getByText("Removed on save")).toBeInTheDocument()
      await user.click(panel.getByRole("button", { name: "Clear api key" }))
      await user.click(panel.getByRole("button", { name: "Keep api key" }))
      await user.click(screen.getByRole("button", { name: "Save changes" }))
      await screen.findByText("Saved Search")
      expect(sent("PATCH", "/datasources/es")[0]?.body).toMatchObject({
        secrets: { bearer_token: "new-token" },
        clear_secrets: ["password", "header:X-Org"],
      })
    })
  })

  it("asks before throwing away an edit, and closes at once when nothing changed", async () => {
    const { user } = page()
    const edit = async () => {
      await user.click(
        (await rowOf("es")).getByRole("button", { name: "Edit Search" })
      )
      return panelTitled("Edit Search")
    }
    let panel = await edit()
    await user.click(panel.getByRole("button", { name: "Cancel" }))
    await waitFor(() =>
      expect(
        screen.queryByRole("complementary", { name: "Edit Search" })
      ).not.toBeInTheDocument()
    )
    panel = await edit()
    await user.type(panel.getByLabelText("Name"), " two")
    await user.keyboard("{Escape}")
    const ask = await screen.findByRole("alertdialog")
    expect(ask).toHaveTextContent("Discard changes to Search?")
    await user.click(within(ask).getByRole("button", { name: "Keep editing" }))
    expect(panel.getByLabelText("Name")).toHaveValue("Search two")
    await user.click(panel.getByRole("button", { name: "Cancel" }))
    await user.click(await screen.findByRole("button", { name: "Discard" }))
    await waitFor(() =>
      expect(
        screen.queryByRole("complementary", { name: "Edit Search" })
      ).not.toBeInTheDocument()
    )
  })

  it("asks before another panel replaces an edited one", async () => {
    const { user } = page()
    await user.click(
      (await rowOf("es")).getByRole("button", { name: "Edit Search" })
    )
    const panel = await panelTitled("Edit Search")
    await user.type(panel.getByLabelText("Name"), " two")
    await user.click(screen.getByRole("button", { name: "Add source" }))
    const ask = await screen.findByRole("alertdialog")
    expect(ask).toHaveTextContent("Discard changes to Search?")
    await user.click(within(ask).getByRole("button", { name: "Keep editing" }))
    expect(panel.getByLabelText("Name")).toHaveValue("Search two")
    await user.click(screen.getByRole("button", { name: "Add source" }))
    await user.click(await screen.findByRole("button", { name: "Discard" }))
    expect(await panelTitled("Add a source")).toBeDefined()
  })

  it("explains why a datasource's settings could not load", async () => {
    const { user } = page({
      "GET /datasources/es/config": appProblem(500, "internal", "vault sealed"),
    })
    await user.click(
      (await rowOf("es")).getByRole("button", { name: "Edit Search" })
    )
    const panel = await panelTitled("Edit datasource")
    expect(
      await panel.findByText("Could not load this datasource")
    ).toBeInTheDocument()
    await user.click(panel.getByRole("button", { name: "Cancel" }))
    expect(
      screen.queryByRole("complementary", { name: "Edit datasource" })
    ).not.toBeInTheDocument()
  })

  it("adds a datasource after checking the form and testing the connection", async () => {
    const { user, sent } = page({
      "POST /datasources/test": { healthy: true },
      "POST /datasources": fixture(componentSchemas.DatasourceConfig, {
        uid: "loki",
        type: "loki",
        name: "Loki",
        secrets_set: ["bearer_token"],
      }),
    })
    await user.click(await screen.findByRole("button", { name: "Add source" }))
    const panel = await panelTitled("Add a source")
    await user.click(screen.getByRole("button", { name: "Add datasource" }))
    expect(panel.getByText("Choose a type.")).toBeInTheDocument()
    expect(sent("POST", "/datasources")).toHaveLength(0)
    await waitFor(() =>
      expect(panel.getByRole("combobox", { name: "Type" })).toHaveFocus()
    )

    await user.click(panel.getByRole("combobox", { name: "Type" }))
    await user.click(await screen.findByRole("option", { name: "Loki" }))
    expect(panel.queryByText("Choose a type.")).not.toBeInTheDocument()
    expect(panel.getByText("Enter an id.")).toBeInTheDocument()
    await user.type(panel.getByLabelText("Id"), "loki")
    await user.type(panel.getByLabelText("Name"), "Team Loki")
    await user.type(panel.getByLabelText("Address"), "https://loki:3100")
    await user.type(panel.getByLabelText("Tenant"), "team-a")
    await user.type(panel.getByLabelText("Bearer token"), "s3cret")
    await user.click(panel.getByRole("button", { name: "Add header" }))
    await user.type(panel.getByLabelText("Header 1 name"), "X-Scope")
    await user.type(panel.getByLabelText("Header 1 value"), "a")
    await user.click(screen.getByRole("button", { name: "Test connection" }))
    expect(
      await panel.findByText(/Connected\. Save to keep these settings\./)
    ).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Add datasource" }))
    expect(await screen.findByText("Added Team Loki")).toBeInTheDocument()
    expect(sent("POST", "/datasources")[0]?.body).toMatchObject({
      uid: "loki",
      type: "loki",
      tenant_id: "team-a",
      address: "https://loki:3100",
      secrets: { bearer_token: "s3cret", headers: { "X-Scope": "a" } },
    })
  })

  it.each<[string, Response | object, RegExp]>([
    [
      "an unhealthy answer",
      {
        healthy: false,
        message: "connection refused",
        failure_kind: "transient",
      },
      /connection refused/,
    ],
    [
      "a refused test",
      appProblem(400, "invalid_datasource", "bad address"),
      /./,
    ],
  ])(
    "shows the outcome of %s from a connection test",
    async (_, answer, text) => {
      const { user } = page({ "POST /datasources/test": answer })
      await user.click(
        (await rowOf("ch")).getByRole("button", { name: "Edit ch" })
      )
      const panel = await panelTitled("Edit ch")
      await user.click(screen.getByRole("button", { name: "Test connection" }))
      expect(await panel.findAllByText(text)).not.toHaveLength(0)
    }
  )

  it("puts the server's problems with a save next to their fields", async () => {
    const { user } = page({
      "PATCH /datasources/es": Response.json(
        {
          error: "invalid",
          code: "invalid_datasource",
          fields: [
            { field: "index", message: "No such index." },
            { field: "uid", message: "odd" },
          ],
        },
        { status: 400 }
      ),
    })
    await user.click(
      (await rowOf("es")).getByRole("button", { name: "Edit Search" })
    )
    const panel = await panelTitled("Edit Search")
    await panel.findByLabelText("Password")
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    expect(await panel.findByText("No such index.")).toBeInTheDocument()
    expect(panel.getByText("uid: odd")).toBeInTheDocument()
  })

  it("removes a datasource after confirming", async () => {
    const { user, sent } = page({ "DELETE /datasources/ch": undefined })
    await user.click(
      (await rowOf("ch")).getByRole("button", { name: "Remove ch" })
    )
    const dialog = within(
      await screen.findByRole("alertdialog", { name: "Remove ch?" })
    )
    await user.click(dialog.getByRole("button", { name: "Remove" }))
    expect(await screen.findByText("Removed ch")).toBeInTheDocument()
    expect(sent("DELETE", "/datasources/ch")).toHaveLength(1)
  })

  it("lists what still uses a datasource instead of removing it", async () => {
    const { user } = page({
      "DELETE /datasources/ch": Response.json(
        {
          error: "in use",
          code: "datasource_in_use",
          used_by: [{ kind: "dashboard", id: "d1", title: "Checkout" }],
          hidden: 2,
        },
        { status: 409 }
      ),
    })
    await user.click(
      (await rowOf("ch")).getByRole("button", { name: "Remove ch" })
    )
    const dialog = within(
      await screen.findByRole("alertdialog", { name: "Remove ch?" })
    )
    await user.click(dialog.getByRole("button", { name: "Remove" }))
    expect(
      await dialog.findByRole("link", { name: "Dashboard: Checkout" })
    ).toBeInTheDocument()
    expect(
      dialog.getByText("2 more in folders you cannot see")
    ).toBeInTheDocument()
    await user.click(dialog.getByRole("button", { name: "Close" }))
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
  })

  describe("access requests", () => {
    const request = {
      id: "22222222-2222-4222-8222-222222222222",
      datasource_uid: "es",
      requested_by: { name: "Grace" },
      reason: "incident 42",
      created_at: "2026-12-01T00:00:00Z",
    }

    it("opens a datasource to everyone only after a second confirmation", async () => {
      const { user, sent } = page({
        "GET /datasources/es/access-requests": { items: [request] },
        [`POST /datasource-access-requests/${request.id}/grant`]: {},
      })
      const section = within(
        await screen.findByRole("region", { name: "Access requests" })
      )
      expect(await section.findByText(/incident 42/)).toBeInTheDocument()
      expect(section.getByText("Grace")).toBeInTheDocument()
      await user.click(section.getByRole("button", { name: "Grant" }))
      expect(
        section.getByText(
          "Granting makes Search readable by everyone, not only this user."
        )
      ).toBeInTheDocument()
      await user.click(section.getByRole("button", { name: "Cancel" }))
      await user.click(section.getByRole("button", { name: "Grant" }))
      await user.click(
        section.getByRole("button", { name: "Open to everyone" })
      )
      expect(
        await section.findAllByText("Everyone can read Search now.")
      ).not.toHaveLength(0)
      expect(
        sent("POST", `/datasource-access-requests/${request.id}/grant`)
      ).toHaveLength(1)
    })

    it.each<[string, Response | object, string]>([
      ["declines", {}, "Declined. Search stays readable by Admins only."],
      [
        "reports an already decided request",
        appProblem(409, "request_decided"),
        "Someone already decided this request.",
      ],
    ])("%s", async (_, answer, text) => {
      const { user } = page({
        "GET /datasources/es/access-requests": { items: [request] },
        [`POST /datasource-access-requests/${request.id}/decline`]: answer,
      })
      const section = within(
        await screen.findByRole("region", { name: "Access requests" })
      )
      await user.click(await section.findByRole("button", { name: "Decline" }))
      expect(await section.findAllByText(text)).not.toHaveLength(0)
    })
  })

  describe("MCP sources", () => {
    const docs = mcpSource({ secret_header: "Authorization", secret_set: true })
    const tools = [
      mcpTool({
        name: "search",
        read_only: true,
        allowed_actions: ["approve"],
      }),
      mcpTool({
        name: "write_page",
        read_only: false,
        state: "approved",
        allowed_actions: ["revoke"],
      }),
      mcpTool({
        name: "fetch",
        state: "changed",
        allowed_actions: ["approve", "revoke"],
        seen: {
          description: "Fetches a page",
          read_only: true,
          hash: "h2",
          input_schema: {},
        },
      }),
    ]

    it("says when there are none and offers to add one", async () => {
      const { user } = page()
      expect(await screen.findByText("No MCP sources yet")).toBeInTheDocument()
      await user.click(screen.getByRole("button", { name: "Add MCP source" }))
      expect(await panelTitled("Add an MCP server")).toBeDefined()
    })

    it("pages the sources by offset with the numbered pager", async () => {
      const { user, sent } = page({
        "GET /mcp-sources": (request: { search: URLSearchParams }) => ({
          mcp_sources: [
            request.search.get("offset") === "0"
              ? docs
              : mcpSource({ uid: "wiki", name: "Wiki" }),
          ],
          next_cursor: null,
          total_count: 120,
        }),
      })
      expect(await screen.findByText("Docs")).toBeInTheDocument()
      expect(screen.getByText("1-50 of 120 MCP sources")).toBeInTheDocument()
      expect(sent("GET", "/mcp-sources")[0]?.search.get("limit")).toBe("50")
      const pager = within(screen.getByRole("region", { name: "MCP sources" }))
      await user.click(pager.getByRole("button", { name: "Next page" }))
      expect(await screen.findByText("Wiki")).toBeInTheDocument()
      expect(screen.getByText("51-100 of 120 MCP sources")).toBeInTheDocument()
      expect(sent("GET", "/mcp-sources")[1]?.search.get("offset")).toBe("50")
      await user.click(pager.getByRole("combobox", { name: "Rows per page" }))
      await user.click(
        await screen.findByRole("option", { name: "100 per page" })
      )
      expect(
        await screen.findByText("1-100 of 120 MCP sources")
      ).toBeInTheDocument()
    })

    it("lists sources, discovers tools and approves or revokes them", async () => {
      const { user, sent } = page({
        "GET /mcp-sources": {
          mcp_sources: [docs],
          next_cursor: null,
          total_count: 1,
        },
        "GET /mcp-sources/docs/tools": { tools },
        "POST /mcp-sources/docs/discover": {
          source: docs,
          tally: { found: 3, new: 1, changed: 1 },
        },
        "POST /mcp-sources/docs/tools/approve-read-only": {
          approved: [tools[0]],
        },
        "POST /mcp-sources/docs/tools/write_page/revoke": {
          ...tools[1],
          state: "offered",
        },
        "POST /mcp-sources/docs/tools/fetch/approve": {
          ...tools[2],
          state: "approved",
        },
      })
      const grid = within(
        await screen.findByRole("grid", { name: "MCP sources" })
      )
      expect(await grid.findByText("Runbooks")).toBeInTheDocument()
      await user.click(
        grid.getByRole("button", { name: "Discover the tools of Docs" })
      )
      expect(
        await screen.findByText(
          "Docs: found 3 tools, 1 new, 1 changed and stopped"
        )
      ).toBeInTheDocument()
      const toggle = grid.getByRole("button", { name: "Tools of Docs" })
      expect(toggle).toHaveAttribute("aria-expanded", "true")

      expect(await grid.findByText("write_page")).toBeInTheDocument()
      await user.click(
        grid.getByRole("button", { name: "Approve all read-only" })
      )
      expect(await screen.findByText("Approved 1 tool")).toBeInTheDocument()
      await user.click(grid.getByRole("button", { name: "Revoke write_page" }))
      await user.click(
        grid.getByRole("button", { name: "Approve the new fetch" })
      )
      expect(
        sent("POST", "/mcp-sources/docs/tools/write_page/revoke")
      ).toHaveLength(1)
      expect(
        sent("POST", "/mcp-sources/docs/tools/fetch/approve")
      ).toHaveLength(1)

      await user.click(toggle)
      expect(toggle).toHaveAttribute("aria-expanded", "false")
    })

    it("reports a discovery that could not reach the server", async () => {
      const { user } = page({
        "GET /mcp-sources": {
          mcp_sources: [docs],
          next_cursor: null,
          total_count: 1,
        },
        "POST /mcp-sources/docs/discover": {
          source: { ...docs, state: "unreachable", failure: "timeout" },
          tally: { found: 0, new: 0, changed: 0 },
        },
      })
      const grid = within(
        await screen.findByRole("grid", { name: "MCP sources" })
      )
      await user.click(
        await grid.findByRole("button", { name: "Discover the tools of Docs" })
      )
      expect(
        await screen.findByText("Docs: The server did not answer in time")
      ).toBeInTheDocument()
    })

    it("adds an MCP server picked as the type of a new source", async () => {
      const { user, sent } = page({
        "POST /mcp-sources": mcpSource({ uid: "wiki", name: "Wiki" }),
      })
      await user.click(
        await screen.findByRole("button", { name: "Add source" })
      )
      const first = await panelTitled("Add a source")
      await user.click(first.getByRole("combobox", { name: "Type" }))
      await user.click(
        await screen.findByRole("option", { name: "MCP server" })
      )
      const panel = await panelTitled("Add an MCP server")
      await user.type(panel.getByLabelText("Id"), "wiki")
      await user.type(
        panel.getByLabelText("Address"),
        "https://wiki.example.com/mcp"
      )
      await user.type(panel.getByLabelText("Secret"), "tok")
      await user.click(panel.getByRole("button", { name: "Add source" }))
      expect(
        panel.getByText(/^Enter the header that carries the secret/)
      ).toBeInTheDocument()
      await user.type(panel.getByLabelText("Secret header"), "Authorization")
      await user.click(panel.getByRole("button", { name: "Add source" }))
      expect(await screen.findByText("Added wiki")).toBeInTheDocument()
      expect(sent("POST", "/mcp-sources")[0]?.body).toEqual({
        uid: "wiki",
        url: "https://wiki.example.com/mcp",
        audience: "everyone",
        secret: "tok",
        secret_header: "Authorization",
      })
    })

    it("never shows a stored secret and can remove it", async () => {
      const { user, sent } = page({
        "GET /mcp-sources": {
          mcp_sources: [docs],
          next_cursor: null,
          total_count: 1,
        },
        "PATCH /mcp-sources/docs": docs,
      })
      const grid = within(
        await screen.findByRole("grid", { name: "MCP sources" })
      )
      await user.click(await grid.findByRole("button", { name: "Edit Docs" }))
      const panel = await panelTitled("Edit Docs")
      expect(panel.getByLabelText("Secret")).toHaveValue("")
      expect(panel.getByText("A secret is stored")).toBeInTheDocument()
      await user.click(
        panel.getByRole("checkbox", { name: "Remove the stored secret" })
      )
      expect(panel.getByLabelText("Secret")).toBeDisabled()
      await user.click(panel.getByRole("button", { name: "Save changes" }))
      await screen.findByRole("grid", { name: "MCP sources" })
      expect(sent("PATCH", "/mcp-sources/docs")[0]?.body).toEqual({
        clear_secret: true,
      })
    })

    it("shows why a source could not be saved", async () => {
      const { user } = page({
        "GET /mcp-sources": {
          mcp_sources: [docs],
          next_cursor: null,
          total_count: 1,
        },
        "PATCH /mcp-sources/docs": appProblem(
          409,
          "outbound_domain_not_allowed"
        ),
      })
      const grid = within(
        await screen.findByRole("grid", { name: "MCP sources" })
      )
      await user.click(await grid.findByRole("button", { name: "Edit Docs" }))
      const panel = await panelTitled("Edit Docs")
      await user.clear(panel.getByLabelText("Name"))
      await user.type(panel.getByLabelText("Name"), "Docs 2")
      await user.click(panel.getByRole("button", { name: "Save changes" }))
      expect(
        await panel.findByRole("link", { name: "Outbound access" })
      ).toBeInTheDocument()
    })

    it("asks before Cancel discards an edited source", async () => {
      const { user } = page({
        "GET /mcp-sources": {
          mcp_sources: [docs],
          next_cursor: null,
          total_count: 1,
        },
      })
      const grid = within(
        await screen.findByRole("grid", { name: "MCP sources" })
      )
      await user.click(await grid.findByRole("button", { name: "Edit Docs" }))
      const panel = await panelTitled("Edit Docs")
      await user.type(panel.getByLabelText("Name"), " two")
      await user.click(panel.getByRole("button", { name: "Cancel" }))
      const ask = await screen.findByRole("alertdialog")
      expect(ask).toHaveTextContent("Discard changes to Docs?")
      await user.click(
        within(ask).getByRole("button", { name: "Keep editing" })
      )
      expect(panel.getByLabelText("Name")).toHaveValue("Docs two")
      await user.click(panel.getByRole("button", { name: "Cancel" }))
      await user.click(await screen.findByRole("button", { name: "Discard" }))
      await waitFor(() =>
        expect(
          screen.queryByRole("complementary", { name: "Edit Docs" })
        ).not.toBeInTheDocument()
      )
    })

    it("removes a source after confirming", async () => {
      const { user, sent } = page({
        "GET /mcp-sources": {
          mcp_sources: [docs],
          next_cursor: null,
          total_count: 1,
        },
        "DELETE /mcp-sources/docs": undefined,
      })
      const grid = within(
        await screen.findByRole("grid", { name: "MCP sources" })
      )
      await user.click(await grid.findByRole("button", { name: "Remove Docs" }))
      const dialog = within(
        await screen.findByRole("alertdialog", { name: "Remove Docs?" })
      )
      await user.click(dialog.getByRole("button", { name: "Remove source" }))
      expect(await screen.findByText("Removed Docs")).toBeInTheDocument()
      expect(sent("DELETE", "/mcp-sources/docs")).toHaveLength(1)
    })
  })
})
