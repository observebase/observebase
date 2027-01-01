import { screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { appAdmin, renderApp, type AppRoutes } from "@/test/app-router"
import { pickAction } from "@/test/menus"

import type { DatasourceConfig } from "./draft"

function config(patch: Partially<DatasourceConfig>): DatasourceConfig {
  return fixture(componentSchemas.DatasourceConfig, {
    uid: "es",
    type: "elasticsearch",
    name: "Search",
    audience: "everyone",
    address: "https://es:9200",
    index: "logs-*",
    secrets_set: [],
    ...patch,
  })
}

async function edit(saved: DatasourceConfig, routes: AppRoutes = {}) {
  const app = renderApp("/datasources", {
    principal: appAdmin,
    routes: {
      "GET /datasources": {
        datasources: [
          fixture(componentSchemas.DatasourceStatus, {
            uid: saved.uid,
            type: saved.type,
            name: saved.name,
            source: "app",
            audience: saved.audience,
            healthy: true,
            health_state: "healthy",
          }),
        ],
        next_cursor: null,
        total_count: 1,
      },
      [`GET /datasources/${saved.uid}/config`]: saved,
      [`GET /datasources/${saved.uid}/access-requests`]: { items: [] },
      [`PATCH /datasources/${saved.uid}`]: saved,
      "GET /mcp-sources": {
        mcp_sources: [],
        next_cursor: null,
        total_count: 0,
      },
      ...routes,
    },
  })
  await pickAction(app.user, "Edit", `More actions for ${saved.name}`)
  const panel = within(
    await screen.findByRole("complementary", { name: `Edit ${saved.name}` })
  )
  await panel.findByLabelText("Address")
  const save = () =>
    app.user.click(screen.getByRole("button", { name: "Save changes" }))
  const saves = () =>
    app
      .sent("PATCH", `/datasources/${saved.uid}`)
      .map((request) => request.body)
  const retype = async (label: string, text: string) => {
    await app.user.clear(panel.getByLabelText(label))
    await app.user.type(panel.getByLabelText(label), text)
  }
  return { ...app, panel, save, saves, retype }
}

function refusal(fields: { field: string; message: string }[]) {
  return Response.json(
    { error: "invalid", code: "invalid_datasource", fields },
    { status: 400 }
  )
}

afterEach(() => {
  toast.dismiss()
})

describe("the settings of a datasource", () => {
  it("saves the advanced settings of a search source", async () => {
    const app = await edit(
      config({ query_language: "lucene", limits: { timeout: "30s" } })
    )
    await app.user.click(
      app.panel.getByRole("button", { name: "Show advanced settings" })
    )
    await app.retype("Max rows", "500")
    await app.retype("Trace id field", " trace.id ")
    await app.retype("Grafana datasource ids", "a, b,")
    await app.user.click(
      app.panel.getByRole("combobox", { name: "Query language" })
    )
    await app.user.click(await screen.findByRole("option", { name: "KQL" }))
    await app.user.click(app.panel.getByRole("radio", { name: "Admins only" }))
    await app.save()
    await waitFor(() => expect(app.saves()).toHaveLength(1))
    expect(app.saves()[0]).toMatchObject({
      query_language: "kql",
      audience: "admins",
      grafana_uids: ["a", "b"],
      limits: { timeout: "30s", max_rows: 500, max_series: 0 },
      fields: { trace_id: "trace.id", message: "" },
    })
  })

  it("saves how to reach ClickHouse", async () => {
    const app = await edit(
      config({
        uid: "ch",
        type: "clickhouse",
        name: "House",
        address: "ch:9000",
        database: "otel",
      })
    )
    await app.retype("Database", "logs")
    await app.user.click(
      app.panel.getByRole("checkbox", { name: "Connect over TLS" })
    )
    await app.save()
    await waitFor(() => expect(app.saves()).toHaveLength(1))
    expect(app.saves()[0]).toMatchObject({ database: "logs", tls: true })
    expect(app.saves()[0]).not.toHaveProperty("index")
  })

  it("opens the advanced settings on a problem the server finds there", async () => {
    const app = await edit(config({}), {
      "PATCH /datasources/es": () =>
        refusal([{ field: "limits.timeout", message: "Not a duration." }]),
    })
    await app.save()
    expect(await app.panel.findByText("Not a duration.")).toBeVisible()
    await app.retype("Query timeout", "10s")
    expect(app.panel.queryByText("Not a duration.")).not.toBeInTheDocument()
    expect(app.panel.getByLabelText("Query timeout")).toBeVisible()
  })

  it("opens the advanced settings on a number that is not one", async () => {
    const app = await edit(config({}))
    await app.user.click(
      app.panel.getByRole("button", { name: "Show advanced settings" })
    )
    await app.retype("Max rows", "many")
    await app.user.click(
      app.panel.getByRole("button", { name: "Hide advanced settings" })
    )
    await app.save()
    const field = app.panel.getByLabelText("Max rows")
    await waitFor(() => expect(field).toHaveFocus())
    expect(field).toBeVisible()
    expect(field).toHaveAccessibleDescription(
      "Max rows must be a whole number, or empty for the default."
    )
    expect(app.saves()).toHaveLength(0)
  })

  it("keeps, replaces and removes request headers", async () => {
    const app = await edit(
      config({ secrets_set: ["header:X-Org", "header:X-Team"] })
    )
    const click = (name: string) =>
      app.user.click(app.panel.getByRole("button", { name }))
    await click("Clear header X-Org")
    await click("Clear header X-Team")
    await click("Keep header X-Team")
    await click("Add header")
    await click("Add header")
    await app.user.type(app.panel.getByLabelText("Header 1 name"), "X-Drop")
    await app.user.type(app.panel.getByLabelText("Header 2 name"), "X-New")
    await click("Remove header 1")
    await app.save()
    expect(app.panel.getByText("Enter the header value.")).toBeVisible()
    expect(app.saves()).toHaveLength(0)
    await app.user.type(app.panel.getByLabelText("Header 1 value"), "v")
    await app.save()
    await waitFor(() => expect(app.saves()).toHaveLength(1))
    expect(app.saves()[0]).toMatchObject({
      secrets: { headers: { "X-New": "v" } },
      clear_secrets: ["header:X-Org"],
    })
  })

  it("names what others can still read before a source turns private", async () => {
    const app = await edit(config({}), {
      "PATCH /datasources/es": () =>
        Response.json(
          {
            error: "held",
            code: "restricted_content",
            items: [
              {
                kind: "saved_search",
                id: "s1",
                title: "Errors",
                folder_id: "f1",
                folder_title: "Team",
              },
            ],
            unlisted: 2,
            hidden: 1,
          },
          { status: 409 }
        ),
    })
    await app.user.click(app.panel.getByRole("radio", { name: "Admins only" }))
    await app.save()
    expect(
      await app.panel.findByRole("link", { name: "Errors" })
    ).toHaveAttribute("href", "/f/f1")
    const items = app.panel
      .getAllByRole("listitem")
      .map((item) => item.textContent)
    expect(items).toEqual([
      "Saved search: Errors, in Team",
      "and 2 more",
      "1 in a personal folder",
    ])
    await app.user.click(app.panel.getByRole("radio", { name: "Everyone" }))
    expect(
      app.panel.queryByRole("link", { name: "Errors" })
    ).not.toBeInTheDocument()
  })
})
