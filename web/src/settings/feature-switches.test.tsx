import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { everythingOffered, type ServerOffers } from "@/api/me"
import { componentSchemas } from "@/api/schema.zod.gen"
import { FirstSetup } from "@/scope/first-setup"
import { AgentOffNote } from "@/chat/no-agent-note"
import { RcaPanel } from "@/rca/rca-panel"
import { SharePane } from "@/share/share-pane"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { asRole, renderApp, renderPage, type Routes } from "@/test/web-app"

import type { SettingEntry } from "./workspace-settings"

type Feature = "public_links" | "mcp_server" | "webhooks" | "mcp_sources"

const instance = fixture(componentSchemas.Instance, {
  public_url: "https://observebase.example.com",
  mcp_url: "https://observebase.example.com/mcp",
})

function meWith(offers: Partial<ServerOffers>, role: "admin" | "editor") {
  return fixture(componentSchemas.Me, {
    ...asRole(role),
    ...everythingOffered,
    ...offers,
  })
}

function open(
  url: string,
  offers: Partial<ServerOffers> = {},
  routes: Routes = {},
  role: "admin" | "editor" = "admin"
) {
  return renderApp(url, {
    principal: asRole(role),
    routes: {
      "GET /me": meWith(offers, role),
      "GET /instance": instance,
      "GET /mcp-sources": pageOf("mcp_sources", []),
      "GET /datasources": pageOf("datasources", []),
      ...routes,
    },
  })
}

function entries(
  values: Partial<Record<Feature, "on" | "off">>,
  source: SettingEntry["source"] = "default"
) {
  const all = {
    public_links: "on",
    mcp_server: "on",
    webhooks: "on",
    mcp_sources: "on",
    ...values,
  }
  return fixture(componentSchemas.WorkspaceSettings, {
    settings: Object.entries(all).map(([key, value]) => ({
      key: key as Feature,
      value,
      default: "on",
      source,
      environment: `OBSERVEBASE_${key.toUpperCase()}`,
    })),
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("the feature switches", () => {
  const features = () => screen.findByRole("region", { name: "Features" })

  it.each([
    ["Public links", "public_links"],
    ["MCP server", "mcp_server"],
    ["Webhooks", "webhooks"],
    ["MCP sources", "mcp_sources"],
  ] as const)("turns %s off and on again", async (label, key) => {
    let value: "on" | "off" = "on"
    const { user, calls } = open(
      "/settings",
      {},
      {
        "GET /workspace/settings": () => entries({ [key]: value }, "workspace"),
        "PATCH /workspace/settings": () => {
          value = value === "on" ? "off" : "on"
          return entries({ [key]: value }, "workspace")
        },
      }
    )
    const toggle = within(await features()).getByRole("switch", { name: label })
    await waitFor(() => expect(toggle).toBeChecked())
    await user.click(toggle)
    await waitFor(() => expect(toggle).not.toBeChecked())
    await waitFor(() => expect(calls("GET", "/me")).toHaveLength(2))
    await user.click(toggle)
    await waitFor(() => expect(toggle).toBeChecked())
    await waitFor(() =>
      expect(
        calls("PATCH", "/workspace/settings").map((call) => call.body)
      ).toEqual([{ settings: { [key]: "off" } }, { settings: { [key]: "on" } }])
    )
  })

  it("locks the switches the environment sets and names each variable", async () => {
    open(
      "/settings",
      { webhooks: false },
      {
        "GET /workspace/settings": entries({ webhooks: "off" }, "environment"),
      }
    )
    const card = await features()
    expect(
      await within(card).findByText("OBSERVEBASE_WEBHOOKS=off")
    ).toBeVisible()
    for (const toggle of within(card).getAllByRole("switch")) {
      expect(toggle).toHaveAttribute("aria-disabled", "true")
    }
  })
})

describe("webhooks off", () => {
  it("leaves the section out and says it is turned off", async () => {
    open("/settings#webhooks", { webhooks: false })
    expect(
      await screen.findByText(
        "That section is turned off for this workspace. Showing General."
      )
    ).toBeVisible()
    const nav = screen.getByRole("navigation", { name: "Settings sections" })
    expect(within(nav).queryByRole("link", { name: "Webhooks" })).toBeNull()
    expect(within(nav).getByRole("link", { name: "Grafana" })).toBeVisible()
  })
})

describe("MCP sources off", () => {
  it.each([true, false])("on the Datasources page, on: %s", async (on) => {
    const { user } = open("/datasources", { mcp_sources: on })
    await waitFor(() =>
      expect(
        screen.queryAllByText("MCP sources", { selector: "h2" })
      ).toHaveLength(on ? 1 : 0)
    )
    await user.click(await screen.findByRole("button", { name: "Add source" }))
    await user.click(await screen.findByRole("combobox", { name: "Type" }))
    expect(
      await screen.findByRole("option", { name: "Prometheus" })
    ).toBeVisible()
    expect(
      screen.queryAllByRole("option", { name: "MCP server" })
    ).toHaveLength(on ? 1 : 0)
  })

  it.each([
    [true, "/datasources/mcp-sources"],
    [false, "/datasources"],
  ])("opens the MCP sources address, on: %s", async (on, path) => {
    const { router } = open("/datasources/mcp-sources", { mcp_sources: on })
    await screen.findByRole("button", { name: "Add source" })
    await waitFor(() => expect(router.state.location.pathname).toBe(path))
  })
})

describe("the MCP server", () => {
  it.each([true, false])("on Preferences, on: %s", async (on) => {
    open("/preferences", { mcp_server: on })
    expect(
      await screen.findByRole("heading", { name: "Appearance", level: 2 })
    ).toBeVisible()
    await waitFor(() =>
      expect(
        screen.queryAllByRole("heading", { name: "Connected agents", level: 2 })
      ).toHaveLength(on ? 1 : 0)
    )
  })

  it.each([true, false])("on About this server, on: %s", async (on) => {
    open("/settings#about", { mcp_server: on })
    expect(
      await screen.findByText("https://observebase.example.com")
    ).toBeVisible()
    await waitFor(() =>
      expect(screen.queryAllByText("MCP URL")).toHaveLength(on ? 1 : 0)
    )
  })

  it("offers only an A2A agent to connect while it is off, to an Admin", async () => {
    const { user } = open("/agents", { mcp_server: false })
    await user.click(
      await screen.findByRole("button", { name: "Connect an agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Connect an agent",
    })
    expect(within(panel).queryByRole("tab")).toBeNull()
    expect(
      within(panel).getByRole("button", { name: "Add agent" })
    ).toBeVisible()
  })

  it.each([true, false])(
    "offers an Editor a connection, on: %s",
    async (on) => {
      open("/agents?connect=1", { mcp_server: on }, {}, "editor")
      expect(
        await screen.findByRole("heading", { name: "Agent Studio", level: 1 })
      ).toBeInTheDocument()
      if (on) {
        expect(
          await screen.findByRole("tab", { name: "MCP client" })
        ).toBeVisible()
        return
      }
      await waitFor(() =>
        expect(
          screen.queryByRole("button", { name: "Connect an agent" })
        ).toBeNull()
      )
      expect(
        screen.queryByRole("complementary", { name: "Connect an agent" })
      ).toBeNull()
    }
  )

  it.each([true, false])(
    "is linked from the setup cards and the agent-off note, on: %s",
    async (on) => {
      const { calls } = renderPage(
        <>
          <FirstSetup />
          <AgentOffNote />
        </>,
        { routes: { "GET /me": meWith({ mcp_server: on }, "admin") } }
      )
      await screen.findByText("Add a datasource", { selector: "span" })
      await waitFor(() => expect(calls("GET", "/me")).toHaveLength(1))
      await waitFor(() =>
        expect(
          screen.queryAllByRole("link", { name: "Connect an agent" })
        ).toHaveLength(on ? 2 : 0)
      )
    }
  )

  it.each([true, false])("on the keys page, on: %s", async (on) => {
    const { user } = open("/keys", { mcp_server: on })
    await user.click(await screen.findByText("Connect a client"))
    expect(
      await screen.findByRole("tab", { name: "observebase CLI" })
    ).toHaveAttribute("aria-selected", String(!on))
    expect(screen.queryAllByRole("tab", { name: "Claude Code" })).toHaveLength(
      on ? 1 : 0
    )
  })

  it.each([true, false])(
    "lists everyone's connected agents, on: %s",
    async (on) => {
      open(
        "/settings#agents-and-models",
        { mcp_server: on },
        {
          "GET /model-providers": { environment: null, providers: [] },
          "GET /grants": {
            grants: [
              fixture(componentSchemas.ConnectedAgent, {
                id: "g1",
                client: { name: "Claude Code", redirect_host: "localhost" },
                user: { name: "Grace Hopper", email: "grace@example.com" },
              }),
            ],
            next_cursor: null,
            total_count: 1,
          },
        }
      )
      expect(
        await screen.findByRole("region", { name: "Built-in agent" })
      ).toBeVisible()
      await waitFor(() =>
        expect(
          screen.queryAllByRole("grid", { name: "Everyone's connected agents" })
        ).toHaveLength(on ? 1 : 0)
      )
    }
  )
})

describe("public links", () => {
  const folder = "33333333-3333-4333-8333-333333333333"
  const dashboard = "11111111-1111-4111-8111-111111111111"

  it.each([true, false])("in the Share panel, on: %s", async (on) => {
    renderPage(
      <SharePane
        dashboardId={dashboard}
        spec={{
          specVersion: "0",
          title: "Checkout",
          time: { from: "now-1h", to: "now" },
          panels: [],
        }}
        search={{ vars: {} }}
        folder={{
          id: folder,
          title: "Payments",
          general: false,
          personal: false,
        }}
        canManage
      />,
      { routes: { "GET /me": meWith({ public_links: on }, "admin") } }
    )
    expect(
      await screen.findByRole("textbox", { name: "Dashboard link" })
    ).toBeVisible()
    await waitFor(() =>
      expect(screen.queryAllByText("Public links")).toHaveLength(on ? 1 : 0)
    )
  })

  it.each([true, false])("beside an RCA revision, on: %s", async (on) => {
    const { user } = renderPage(
      <RcaPanel
        observation={fixture(componentSchemas.Observation, {
          id: "o1",
          title: "Checkout outage",
          allowed_actions: ["publish"],
        })}
        onClose={vi.fn()}
        trigger={{ current: null }}
        personal={false}
      />,
      {
        routes: {
          "GET /me": meWith({ public_links: on }, "admin"),
          "GET /observations/o1/rcas": {
            rcas: [
              fixture(componentSchemas.ObservationRCASummary, {
                id: "rca1",
                revision: 1,
                title: "Checkout outage",
                state: "shared",
                allowed_actions: ["share"],
              }),
            ],
          },
          "GET /observations/o1/rcas/1/public-links": { public_links: [] },
        },
      }
    )
    await user.click(await screen.findByRole("button", { name: /^Revision 1/ }))
    expect(
      await screen.findByRole("link", { name: "Open revision 1" })
    ).toBeVisible()
    await waitFor(() =>
      expect(
        screen.queryAllByRole("region", { name: "Public links of revision 1" })
      ).toHaveLength(on ? 1 : 0)
    )
  })
})
