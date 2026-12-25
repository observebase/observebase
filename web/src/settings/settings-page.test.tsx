import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { preferencesRoute } from "@/test/preferences"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"

const instance = fixture(componentSchemas.Instance, {
  public_url: "https://observebase.example.com",
  mcp_url: "https://observebase.example.com/mcp",
  oidc_issuer_url: "https://id.example.com",
  oidc_provider_name: "Okta",
  allowed_email_domains: ["example.com", " example.com ", "corp.example"],
  any_email_domain: false,
  session_ttl_seconds: 7 * 86400,
  version: "1.2.3",
})

const agentInfo = fixture(componentSchemas.AgentInfo, {
  available: true,
  provider: "anthropic",
  model: "claude-opus",
  effort: "xhigh",
  daily_max_cost_usd: 20,
  today_cost_usd: 1.25,
})

function grant(id: string, name: string | null, user = "Ada Lovelace") {
  return fixture(componentSchemas.ConnectedAgent, {
    id,
    client: { name, redirect_host: "localhost:3000" },
    user: { name: user, email: "someone@example.com" },
    mode: "direct",
    last_used_at: null,
  })
}

function settings(
  url: string,
  routes: Routes = {},
  role: "admin" | "editor" | "viewer" = "admin"
) {
  return renderApp(url, {
    principal: asRole(role),
    routes: {
      "GET /instance": instance,
      "GET /agent": agentInfo,
      ...routes,
    },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

const modelProviders = { environment: null, providers: [] }

describe("Settings page", () => {
  it("opens an Admin on General with no You or Workspace group", async () => {
    settings("/settings")
    expect(
      await screen.findByRole("heading", { name: "Settings", level: 1 })
    ).toBeInTheDocument()
    expect(
      await screen.findByRole("heading", { name: "General", level: 2 })
    ).toBeInTheDocument()
    expect(document.title).toBe("Settings - Observebase")
    const nav = screen.getByRole("navigation", { name: "Settings sections" })
    expect(within(nav).getByRole("link", { name: "General" })).toHaveAttribute(
      "aria-current",
      "page"
    )
    expect(
      within(nav)
        .getAllByRole("group")
        .map((g) => g.textContent)
    ).toEqual(["IntegrationsGrafanaWebhooksNotifications"])
  })

  it("shows the server's addresses under About this server", async () => {
    settings("/settings#about", {}, "viewer")
    expect(
      await screen.findByText("https://observebase.example.com/mcp")
    ).toBeInTheDocument()
    expect(screen.getByText("1.2.3")).toBeInTheDocument()
    expect(screen.queryByText("claude-opus")).not.toBeInTheDocument()
  })

  it.each([
    ["sign-in", "Sign-in", "Sign-in policy"],
    ["webhooks", "Webhooks", "Endpoints"],
    ["notifications", "Notifications", "Mail server"],
  ])(
    "gives the #%s card a title of its own under the section heading",
    async (hash, section, card) => {
      settings(`/settings#${hash}`)
      expect(
        await screen.findByRole("heading", { level: 2, name: section })
      ).toBeInTheDocument()
      expect(
        await screen.findByRole("heading", { level: 3, name: card })
      ).toBeInTheDocument()
      expect(
        screen.queryByRole("heading", { level: 3, name: section })
      ).not.toBeInTheDocument()
    }
  )

  it.each([
    ["viewer", 0],
    ["admin", 1],
  ] as const)(
    "shows a %s the variable that sets a server setting %i times",
    async (role, count) => {
      settings("/settings#about", {}, role)
      expect(
        await screen.findByText("https://observebase.example.com/mcp")
      ).toBeInTheDocument()
      expect(screen.queryAllByText("OBSERVEBASE_PUBLIC_URL")).toHaveLength(
        count
      )
    }
  )

  it("says when the server's addresses cannot be loaded", async () => {
    settings("/settings#about", {
      "GET /instance": problem(500, "internal", "Down"),
    })
    expect(
      await screen.findByText("Could not load the server settings")
    ).toBeInTheDocument()
  })

  describe("Agents and models", () => {
    const workspace = (
      source: "environment" | "workspace" | "default",
      environment: string | null
    ) =>
      fixture(componentSchemas.WorkspaceSettings, {
        settings: [
          {
            key: "agent_daily_max_cost_usd",
            value: "20",
            default: "0",
            source,
            environment,
          },
        ],
      })

    const environment = {
      environment: {
        provider: "anthropic",
        host: null,
        typed_models: ["claude-opus"],
        model_list: { models: [], hidden: [], fetched_at: null, error: null },
        models: [],
      },
      providers: [],
    }

    it("shows the server provider once with the agent's model and spend", async () => {
      settings("/settings#agents-and-models", {
        "GET /model-providers": environment,
        "GET /workspace/settings": workspace("workspace", null),
        "GET /grants": { grants: [], next_cursor: null },
      })
      expect(
        await screen.findByRole("heading", { name: "Agents and models" })
      ).toBeInTheDocument()
      expect(await screen.findByText("Anthropic")).toBeInTheDocument()
      expect(await screen.findAllByText("claude-opus")).not.toHaveLength(0)
      expect(screen.getByText("Extra high")).toBeInTheDocument()
      expect(
        screen.getByText("$1.25 of $20.00 since midnight UTC")
      ).toBeInTheDocument()
      expect(
        screen.getAllByRole("heading", { name: "Model providers" })
      ).toHaveLength(1)
      expect(
        await screen.findByRole("form", { name: "Agent limits" })
      ).toBeInTheDocument()
      expect(
        screen.queryByRole("textbox", { name: "Name" })
      ).not.toBeInTheDocument()
      expect(
        screen.getByRole("link", { name: "Open API keys" })
      ).toHaveAttribute("href", "/keys")
    })

    it("says when the agent settings cannot be loaded", async () => {
      settings("/settings#agents-and-models", {
        "GET /model-providers": environment,
        "GET /agent": problem(500, "internal", "Down"),
        "GET /grants": { grants: [], next_cursor: null },
      })
      expect(
        await screen.findByText("Could not load the agent settings")
      ).toBeInTheDocument()
    })

    it("names the environment variable when it sets the daily limit", async () => {
      settings("/settings#agents-and-models", {
        "GET /model-providers": modelProviders,
        "GET /workspace/settings": workspace(
          "environment",
          "OBSERVEBASE_AGENT_DAILY_MAX_COST_USD"
        ),
        "GET /grants": { grants: [], next_cursor: null },
      })
      expect(
        await screen.findByText("OBSERVEBASE_AGENT_DAILY_MAX_COST_USD")
      ).toBeInTheDocument()
    })
  })

  it("shows who can sign in", async () => {
    settings("/settings#sign-in")
    expect(await screen.findByText("Okta")).toBeInTheDocument()
    expect(screen.getByText("https://id.example.com")).toBeInTheDocument()
    expect(screen.getByText("example.com, corp.example")).toBeInTheDocument()
    expect(screen.getByText("7 days")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Open Users" })).toHaveAttribute(
      "href",
      "/users"
    )
  })

  it("shows an open sign-in to a member without the Users link", async () => {
    settings(
      "/settings#sign-in",
      {
        "GET /instance": {
          ...instance,
          oidc_provider_name: " ",
          any_email_domain: true,
        },
      },
      "viewer"
    )
    expect(await screen.findByText("Any domain")).toBeInTheDocument()
    expect(screen.getByText("Not set")).toBeInTheDocument()
    expect(
      screen.queryByRole("link", { name: "Open Users" })
    ).not.toBeInTheDocument()
  })

  it("says that a server without OIDC has no issuer", async () => {
    settings("/settings#sign-in", {
      "GET /instance": { ...instance, oidc_issuer_url: "" },
    })
    expect(await screen.findByText("Okta")).toBeInTheDocument()
    expect(screen.getByText("Not set")).toBeInTheDocument()
  })

  it("says when the sign-in settings cannot be loaded", async () => {
    settings("/settings#sign-in", { "GET /instance": problem(500, "internal") })
    expect(
      await screen.findByText("Could not load the sign-in settings")
    ).toBeInTheDocument()
  })

  it.each([
    [
      "admin",
      "nonsense",
      'Settings has no section named "nonsense". Showing General.',
    ],
    [
      "viewer",
      "webhooks",
      "Only Admins can open that section. Showing Sign-in.",
    ],
  ] as const)("as %s explains what #%s shows", async (role, hash, text) => {
    settings(`/settings#${hash}`, {}, role)
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it.each([
    ["viewer", ["Sign-in", "About this server"]],
    ["editor", ["Sign-in", "Outbound access", "About this server"]],
    [
      "admin",
      [
        "General",
        "Sign-in",
        "Agents and models",
        "Outbound access",
        "Grafana",
        "Webhooks",
        "Notifications",
        "About this server",
      ],
    ],
  ] as const)("lists the sections a %s can open", async (role, labels) => {
    settings("/settings", {}, role)
    const nav = await screen.findByRole("navigation", {
      name: "Settings sections",
    })
    expect(
      within(nav)
        .getAllByRole("link")
        .map((link) => link.textContent)
    ).toEqual(labels)
  })

  it("moves between sections from the nav and the section picker", async () => {
    const { user, router } = settings("/settings")
    const nav = await screen.findByRole("navigation", {
      name: "Settings sections",
    })
    await user.click(within(nav).getByRole("link", { name: "Sign-in" }))
    await waitFor(() => {
      expect(router.state.location.hash).toBe("sign-in")
    })
    await user.click(screen.getByRole("combobox", { name: "Settings section" }))
    await user.click(
      await screen.findByRole("option", { name: "About this server" })
    )
    await waitFor(() => {
      expect(router.state.location.hash).toBe("about")
    })
    expect(await screen.findByText("1.2.3")).toBeInTheDocument()
  })
})

describe("Preferences page", () => {
  it("holds appearance, home dashboard and connected agents for every role", async () => {
    settings("/preferences", {}, "viewer")
    expect(
      await screen.findByRole("heading", { name: "Preferences", level: 1 })
    ).toBeInTheDocument()
    for (const name of ["Appearance", "Home dashboard", "Connected agents"]) {
      expect(
        await screen.findByRole("heading", { name, level: 2 })
      ).toBeInTheDocument()
    }
    expect(document.title).toBe("Preferences - Observebase")
  })
})

describe("Appearance", () => {
  it("keeps the theme in this browser and the time zone on the server", async () => {
    const { user, calls } = settings("/preferences#appearance", {
      "PATCH /me/preferences": preferencesRoute(),
    })
    const themes = await screen.findByRole("radiogroup", { name: "Theme" })
    expect(within(themes).getByRole("radio", { name: "Dark" })).toBeChecked()
    await user.click(within(themes).getByRole("radio", { name: "Light" }))
    await waitFor(() => {
      expect(within(themes).getByRole("radio", { name: "Light" })).toBeChecked()
    })
    expect(document.documentElement).not.toHaveClass("dark")
    expect(localStorage.getItem("observebase-theme")).toBe("light")
    const zone = screen.getByRole("combobox", { name: "Time zone" })
    await user.click(zone)
    await user.clear(zone)
    await user.type(zone, "Tokyo")
    await user.click(await screen.findByRole("option", { name: "Asia/Tokyo" }))
    await waitFor(() => {
      expect(calls("PATCH", "/me/preferences")[0]?.body).toEqual({
        time_zone: "Asia/Tokyo",
      })
    })
    expect(zone).toHaveValue("Asia/Tokyo")
    expect(JSON.stringify(localStorage)).not.toContain("Asia/Tokyo")
    await user.clear(zone)
    await user.type(zone, "Browser")
    await user.click(
      await screen.findByRole("option", { name: "Browser time" })
    )
    await waitFor(() => {
      expect(calls("PATCH", "/me/preferences")[1]?.body).toEqual({
        time_zone: null,
      })
    })
  })

  it("says when no time zone matches", async () => {
    const { user } = settings("/preferences#appearance")
    const zone = await screen.findByRole("combobox", { name: "Time zone" })
    await user.clear(zone)
    await user.type(zone, "Atlantis")
    expect(await screen.findByText("No time zones found")).toBeInTheDocument()
  })
})

describe("Home dashboard", () => {
  it("names the chosen dashboard and clears it", async () => {
    const { user, calls } = settings("/preferences#home-dashboard", {
      "GET /me/home-dashboard": {
        status: "ok",
        dashboard: {
          id: "d1",
          title: "Checkout",
          folder_id: "f1",
          folder_title: "Payments",
        },
        set_at: "2026-12-01T00:00:00Z",
      },
      "DELETE /me/home-dashboard": null,
    })
    expect(
      await screen.findByRole("link", { name: "Checkout" })
    ).toHaveAttribute("href", "/d/d1/checkout")
    expect(screen.getByText(/in Payments/)).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Clear" }))
    await waitFor(() => {
      expect(calls("DELETE", "/me/home-dashboard")).toHaveLength(1)
    })
  })

  it("chooses one from the dashboards the user can view", async () => {
    const { user, calls } = settings("/preferences#home-dashboard", {
      "GET /me/home-dashboard": {
        status: "none",
        dashboard: null,
        set_at: null,
      },
      "GET /dashboards": {
        dashboards: [
          { id: "d1", title: "Checkout" },
          { id: "d2", title: "Payments" },
        ].map((item) => fixture(componentSchemas.DashboardListItem, item)),
      },
      "PUT /me/home-dashboard": {
        status: "ok",
        dashboard: {
          id: "d2",
          title: "Payments",
          folder_id: "f1",
          folder_title: "General",
        },
        set_at: "2026-12-01T00:00:00Z",
      },
    })
    const picker = await screen.findByRole("combobox", {
      name: "Home dashboard",
    })
    expect(screen.queryByRole("button", { name: "Clear" })).toBeNull()
    await user.click(picker)
    await user.type(picker, "pay")
    await user.click(await screen.findByRole("option", { name: "Payments" }))
    expect(
      await screen.findByRole("link", { name: "Payments" })
    ).toHaveAttribute("href", "/d/d2/payments")
    expect(calls("PUT", "/me/home-dashboard")).toHaveLength(1)
    expect(screen.getByRole("button", { name: "Clear" })).toBeInTheDocument()
  })

  it("says when the home dashboard can no longer be viewed", async () => {
    settings("/preferences#home-dashboard", {
      "GET /me/home-dashboard": {
        status: "unreadable",
        dashboard: null,
        set_at: null,
      },
    })
    expect(
      await screen.findByText("You can no longer view the dashboard")
    ).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Clear" })).toBeInTheDocument()
  })

  it("says when the home dashboard cannot be loaded", async () => {
    settings("/preferences#home-dashboard", {
      "GET /me/home-dashboard": problem(500, "internal"),
    })
    expect(
      await screen.findByText("Could not load your home dashboard")
    ).toBeInTheDocument()
  })
})

describe("Connected agents", () => {
  it("lists the user's agents with their mode and disconnects one", async () => {
    const { user, calls } = settings("/preferences#connected-agents", {
      "GET /me/grants": {
        grants: [grant("g1", "Claude Code"), grant("g2", null)],
        next_cursor: null,
        total_count: 2,
      },
      "DELETE /me/grants/g1": null,
    })
    const grid = await screen.findByRole("grid", {
      name: "Your connected agents",
    })
    expect(within(grid).getByText("Claude Code")).toBeInTheDocument()
    expect(within(grid).getByText("Unnamed MCP client")).toBeInTheDocument()
    expect(within(grid).getAllByText("Not used yet")).toHaveLength(2)
    expect(
      within(grid).getByRole("combobox", { name: "Mode for Claude Code" })
    ).toBeInTheDocument()
    expect(screen.getByText("Connect another")).toBeInTheDocument()
    expect(
      await screen.findByText(
        "claude mcp add --transport http observebase https://observebase.example.com/mcp"
      )
    ).toBeInTheDocument()
    await user.click(
      within(grid).getByRole("button", { name: "Disconnect Claude Code" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Disconnect Claude Code?",
    })
    await user.click(within(dialog).getByRole("button", { name: "Disconnect" }))
    expect(
      await screen.findByText("Disconnected Claude Code")
    ).toBeInTheDocument()
    expect(calls("DELETE", "/me/grants/g1")).toHaveLength(1)
  })

  it("closes the disconnect quietly when the agent was already gone", async () => {
    const { user } = settings("/preferences#connected-agents", {
      "GET /me/grants": {
        grants: [grant("g1", "Claude Code")],
        next_cursor: null,
        total_count: 1,
      },
      "DELETE /me/grants/g1": problem(404, "not_found"),
    })
    const grid = await screen.findByRole("grid", {
      name: "Your connected agents",
    })
    await user.click(
      within(grid).getByRole("button", { name: "Disconnect Claude Code" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(within(dialog).getByRole("button", { name: "Disconnect" }))
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    })
  })

  it("keeps the disconnect open with the problem when it fails", async () => {
    const { user } = settings("/preferences#connected-agents", {
      "GET /me/grants": {
        grants: [grant("g1", "Claude Code")],
        next_cursor: null,
        total_count: 1,
      },
      "DELETE /me/grants/g1": problem(500, "internal", "Store down"),
    })
    const grid = await screen.findByRole("grid", {
      name: "Your connected agents",
    })
    await user.click(
      within(grid).getByRole("button", { name: "Disconnect Claude Code" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(within(dialog).getByRole("button", { name: "Disconnect" }))
    expect(await within(dialog).findByText(/Store down/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    })
  })

  it("changes an agent's mode and says when that fails", async () => {
    const { user, calls } = settings("/preferences#connected-agents", {
      "GET /me/grants": {
        grants: [grant("g1", "Claude Code")],
        next_cursor: null,
        total_count: 1,
      },
      "PATCH /me/grants/g1": problem(500, "internal", "Store down"),
    })
    await user.click(
      await screen.findByRole("combobox", { name: "Mode for Claude Code" })
    )
    await user.click(await screen.findByRole("option", { name: /Propose/ }))
    expect(await screen.findByText(/Store down/)).toBeInTheDocument()
    expect(calls("PATCH", "/me/grants/g1")[0]?.body).toEqual({
      mode: "propose",
    })
  })

  it("updates the listed mode when the change is saved", async () => {
    let mode: "direct" | "propose" = "direct"
    const { user } = settings("/preferences#connected-agents", {
      "GET /me/grants": () => ({
        grants: [{ ...grant("g1", "Claude Code"), mode }],
        next_cursor: null,
        total_count: 1,
      }),
      "PATCH /me/grants/g1": () => {
        mode = "propose"
        return { ...grant("g1", "Claude Code"), mode }
      },
    })
    const select = await screen.findByRole("combobox", {
      name: "Mode for Claude Code",
    })
    await user.click(select)
    await user.click(await screen.findByRole("option", { name: /Propose/ }))
    await waitFor(() => {
      expect(
        screen.getByRole("combobox", { name: "Mode for Claude Code" })
      ).toHaveTextContent("Propose")
    })
  })

  it("prompts to connect when there are no agents", async () => {
    settings("/preferences#connected-agents", {
      "GET /me/grants": { grants: [], next_cursor: null, total_count: 0 },
    })
    expect(await screen.findByText("No agents connected.")).toBeInTheDocument()
    expect(screen.getByText("Connect an agent")).toBeInTheDocument()
  })

  it("pages the user's agents by offset", async () => {
    const { user, calls } = settings("/preferences#connected-agents", {
      "GET /me/grants": (request: { search: URLSearchParams }) => ({
        grants: [
          request.search.get("offset") === "0"
            ? grant("g1", "Claude Code")
            : grant("g2", "Cursor"),
        ],
        next_cursor: null,
        total_count: 120,
      }),
    })
    await screen.findByText("1-50 of 120 agents")
    expect(calls("GET", "/me/grants")[0]?.search.get("limit")).toBe("50")
    await user.click(screen.getByRole("button", { name: "Next page" }))
    expect(await screen.findByText("Cursor")).toBeInTheDocument()
    expect(screen.getByText("51-100 of 120 agents")).toBeInTheDocument()
    expect(calls("GET", "/me/grants")[1]?.search.get("offset")).toBe("50")
    await user.click(screen.getByRole("combobox", { name: "Rows per page" }))
    await user.click(
      await screen.findByRole("option", { name: "100 per page" })
    )
    expect(await screen.findByText("1-100 of 120 agents")).toBeInTheDocument()
  })

  it("says when the agents cannot be loaded", async () => {
    settings("/preferences#connected-agents", {
      "GET /me/grants": problem(500, "internal"),
    })
    expect(
      await screen.findByText("Could not load connected agents")
    ).toBeInTheDocument()
  })
})

describe("Agent access", () => {
  it("lists everyone's agents for an Admin to disconnect", async () => {
    const { user, calls } = settings("/settings#agents-and-models", {
      "GET /model-providers": modelProviders,
      "GET /grants": {
        grants: [grant("g1", "Claude Code", "Grace Hopper")],
        next_cursor: null,
        total_count: 1,
      },
      "DELETE /grants/g1": null,
    })
    const grid = await screen.findByRole("grid", {
      name: "Everyone's connected agents",
    })
    expect(
      within(grid).getByText("Grace Hopper (someone@example.com)")
    ).toBeInTheDocument()
    expect(within(grid).getByText("Direct")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Open API keys" })).toHaveAttribute(
      "href",
      "/keys"
    )
    await user.click(
      within(grid).getByRole("button", {
        name: "Disconnect Claude Code of Grace Hopper",
      })
    )
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Disconnect",
      })
    )
    await waitFor(() => {
      expect(calls("DELETE", "/grants/g1")).toHaveLength(1)
    })
  })

  it.each([
    [{ grants: [], next_cursor: null, total_count: 0 }, "No agents connected."],
    [problem(500, "internal"), "Could not load everyone's connected agents"],
  ])("says what everyone's agents hold", async (answer, text) => {
    settings("/settings#agents-and-models", {
      "GET /model-providers": modelProviders,
      "GET /grants": answer,
    })
    expect(await screen.findByText(text)).toBeInTheDocument()
  })
})

describe("Settings with the built-in agent off", () => {
  const off = {
    "GET /me": fixture(componentSchemas.Me, {
      ...asRole("admin"),
      builtin_agent: false,
      studio: false,
      mcp_server: true,
    }),
    "GET /grants": {
      grants: [grant("g1", "Claude Code", "Grace Hopper")],
      next_cursor: null,
      total_count: 1,
    },
  }

  it("shows Agents without providers, models or limits", async () => {
    settings("/settings#agents-and-models", off)
    expect(
      await screen.findByRole("heading", { name: "Agents", level: 2 })
    ).toBeInTheDocument()
    const nav = screen.getByRole("navigation", { name: "Settings sections" })
    expect(
      await within(nav).findByRole("link", { name: "Agents" })
    ).toHaveAttribute("aria-current", "page")
    expect(
      within(nav).queryByRole("link", { name: "Agents and models" })
    ).not.toBeInTheDocument()
    expect(
      await screen.findByRole("grid", { name: "Everyone's connected agents" })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Add a provider" })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole("heading", { name: "Model providers" })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole("form", { name: "Agent limits" })
    ).not.toBeInTheDocument()
    const limits = await screen.findByRole("form", { name: "Run limits" })
    expect(
      within(limits)
        .getAllByRole("textbox")
        .map((box) => box.getAttribute("aria-label"))
    ).toEqual(["Run time limit"])
    expect(
      within(limits).queryByRole("textbox", {
        name: "Model calls a run",
      })
    ).not.toBeInTheDocument()
  })

  const builtinEntry = (
    value: "on" | "off",
    source: "environment" | "workspace" | "default",
    environment: string | null
  ) =>
    fixture(componentSchemas.WorkspaceSettings, {
      settings: [
        { key: "builtin_agent", value, default: "on", source, environment },
      ],
    })

  it("shows the built-in agent as off, read only, and set by the environment", async () => {
    settings("/settings#agents-and-models", {
      ...off,
      "GET /workspace/settings": builtinEntry(
        "off",
        "environment",
        "OBSERVEBASE_BUILTIN_AGENT"
      ),
    })
    await screen.findByRole("heading", { name: "Agents", level: 2 })
    const card = await screen.findByRole("region", { name: "Built-in agent" })
    const toggle = within(card).getByRole("switch", {
      name: "Observer and custom agents",
    })
    expect(
      await within(card).findByText("OBSERVEBASE_BUILTIN_AGENT=off")
    ).toBeInTheDocument()
    expect(toggle).toHaveAttribute("aria-disabled", "true")
    expect(toggle).not.toBeChecked()
  })

  it("lets an Admin turn the built-in agent back on for the workspace", async () => {
    const { user, calls } = settings("/settings#agents-and-models", {
      ...off,
      "GET /workspace/settings": builtinEntry("off", "workspace", null),
      "PATCH /workspace/settings": builtinEntry("on", "workspace", null),
    })
    await screen.findByRole("heading", { name: "Agents", level: 2 })
    const card = await screen.findByRole("region", { name: "Built-in agent" })
    const toggle = within(card).getByRole("switch", {
      name: "Observer and custom agents",
    })
    await waitFor(() =>
      expect(toggle).not.toHaveAttribute("aria-disabled", "true")
    )
    expect(toggle).not.toBeChecked()
    await user.click(toggle)
    await waitFor(() =>
      expect(calls("PATCH", "/workspace/settings")).toHaveLength(1)
    )
    expect(calls("PATCH", "/workspace/settings")[0]?.body).toEqual({
      settings: { builtin_agent: "on" },
    })
  })

  it("lets an Admin turn the built-in agent off from Agents and models", async () => {
    const { user, calls } = settings("/settings#agents-and-models", {
      "GET /model-providers": modelProviders,
      "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
      "GET /workspace/settings": builtinEntry("on", "default", null),
      "PATCH /workspace/settings": builtinEntry("off", "workspace", null),
    })
    const card = await screen.findByRole("region", { name: "Built-in agent" })
    const toggle = within(card).getByRole("switch", {
      name: "Observer and custom agents",
    })
    await waitFor(() => expect(toggle).toBeChecked())
    await user.click(toggle)
    await waitFor(() =>
      expect(calls("PATCH", "/workspace/settings")).toHaveLength(1)
    )
    expect(calls("PATCH", "/workspace/settings")[0]?.body).toEqual({
      settings: { builtin_agent: "off" },
    })
  })

  type SwitchKey =
    | "builtin_agent"
    | "private_chat_connected_agents"
    | "private_chat_service_accounts"
    | "private_chat_a2a_agents"
  const switchEntries = (
    entries: [
      SwitchKey,
      "on" | "off",
      "environment" | "workspace" | "default",
      string | null,
    ][]
  ) =>
    fixture(componentSchemas.WorkspaceSettings, {
      settings: entries.map(([key, value, source, environment]) => ({
        key,
        value,
        default: "on",
        source,
        environment,
      })),
    })

  it("names the environment that sets the built-in agent on", async () => {
    settings("/settings#agents-and-models", {
      "GET /model-providers": modelProviders,
      "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
      "GET /workspace/settings": switchEntries([
        ["builtin_agent", "on", "environment", "OBSERVEBASE_BUILTIN_AGENT"],
      ]),
    })
    const card = await screen.findByRole("region", { name: "Built-in agent" })
    expect(
      await within(card).findByText("OBSERVEBASE_BUILTIN_AGENT=on")
    ).toBeInTheDocument()
    expect(card).toHaveTextContent("Allowed by")
  })

  it("shows no chip while the built-in agent comes from the default", async () => {
    settings("/settings#agents-and-models", {
      "GET /model-providers": modelProviders,
      "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
      "GET /workspace/settings": switchEntries([
        ["builtin_agent", "on", "default", "OBSERVEBASE_BUILTIN_AGENT"],
      ]),
    })
    const card = await screen.findByRole("region", { name: "Built-in agent" })
    const toggle = within(card).getByRole("switch", {
      name: "Observer and custom agents",
    })
    await waitFor(() => expect(toggle).toBeChecked())
    expect(card).not.toHaveTextContent("OBSERVEBASE_BUILTIN_AGENT")
    expect(toggle).not.toHaveAttribute("aria-disabled", "true")
  })

  it("flips a switch at once and puts it back when the save fails", async () => {
    let refuse: () => void = () => undefined
    const held = new Promise<void>((resolve) => {
      refuse = resolve
    })
    const { user } = settings("/settings#agents-and-models", {
      "GET /model-providers": modelProviders,
      "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
      "GET /workspace/settings": switchEntries([
        ["builtin_agent", "on", "default", "OBSERVEBASE_BUILTIN_AGENT"],
      ]),
      "PATCH /workspace/settings": async () => {
        await held
        return problem(500, "internal", "Down")
      },
    })
    const card = await screen.findByRole("region", { name: "Built-in agent" })
    const toggle = within(card).getByRole("switch", {
      name: "Observer and custom agents",
    })
    await waitFor(() => expect(toggle).toBeChecked())
    await user.click(toggle)
    await waitFor(() => expect(toggle).not.toBeChecked())
    refuse()
    await waitFor(() => expect(toggle).toBeChecked())
  })

  it("puts back only the switch whose save failed", async () => {
    let refuse: () => void = () => undefined
    const held = new Promise<void>((resolve) => {
      refuse = resolve
    })
    let accounts: "on" | "off" = "on"
    const entries = () =>
      switchEntries([
        ["private_chat_connected_agents", "on", "default", null],
        ["private_chat_service_accounts", accounts, "default", null],
        ["private_chat_a2a_agents", "on", "default", null],
      ])
    const { user } = settings("/settings#agents-and-models", {
      "GET /model-providers": modelProviders,
      "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
      "GET /workspace/settings": entries,
      "PATCH /workspace/settings": async ({ body }: { body: unknown }) => {
        if (JSON.stringify(body).includes("private_chat_connected_agents")) {
          await held
          return problem(500, "internal", "Down")
        }
        accounts = "off"
        return entries()
      },
    })
    const card = await screen.findByRole("region", {
      name: "Who may answer a private chat",
    })
    const connected = within(card).getByRole("switch", {
      name: "Connected agents",
    })
    const keys = within(card).getByRole("switch", {
      name: "Service accounts that take runs",
    })
    await waitFor(() => expect(connected).toBeChecked())
    await user.click(connected)
    await waitFor(() => expect(connected).not.toBeChecked())
    await user.click(keys)
    await waitFor(() => expect(keys).not.toBeChecked())
    refuse()
    await waitFor(() => expect(connected).toBeChecked())
    expect(keys).not.toBeChecked()
  })

  it("says when the settings cannot be loaded instead of showing switches", async () => {
    settings("/settings#agents-and-models", {
      "GET /model-providers": modelProviders,
      "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
      "GET /workspace/settings": problem(500, "internal", "Down"),
    })
    const card = await screen.findByRole("region", {
      name: "Who may answer a private chat",
    })
    expect(
      await within(card).findByText("Could not load settings")
    ).toBeInTheDocument()
    expect(within(card).queryByRole("switch")).not.toBeInTheDocument()
  })

  it("says the environment turned the built-in agent off", async () => {
    settings("/settings#agents-and-models", {
      ...off,
      "GET /workspace/settings": builtinEntry(
        "off",
        "environment",
        "OBSERVEBASE_BUILTIN_AGENT"
      ),
    })
    await screen.findByRole("heading", { name: "Agents", level: 2 })
    const card = await screen.findByRole("region", { name: "Built-in agent" })
    await within(card).findByText("OBSERVEBASE_BUILTIN_AGENT=off")
    expect(card).toHaveTextContent("Turned off by")
  })

  describe("who may answer a private chat", () => {
    const labels = [
      "Connected agents",
      "Service accounts that take runs",
      "A2A agents",
    ]
    const all = (
      a2a: "on" | "off",
      source: "environment" | "workspace" | "default"
    ) =>
      switchEntries([
        ["builtin_agent", "on", "default", "OBSERVEBASE_BUILTIN_AGENT"],
        [
          "private_chat_connected_agents",
          "on",
          "default",
          "OBSERVEBASE_PRIVATE_CHAT_CONNECTED_AGENTS",
        ],
        [
          "private_chat_service_accounts",
          "on",
          "default",
          "OBSERVEBASE_PRIVATE_CHAT_SERVICE_ACCOUNTS",
        ],
        [
          "private_chat_a2a_agents",
          a2a,
          source,
          "OBSERVEBASE_PRIVATE_CHAT_A2A_AGENTS",
        ],
      ])

    it("shows the three switches, on by default", async () => {
      settings("/settings#agents-and-models", {
        "GET /model-providers": modelProviders,
        "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
        "GET /workspace/settings": all("on", "default"),
      })
      const card = await screen.findByRole("region", {
        name: "Who may answer a private chat",
      })
      for (const label of labels) {
        await waitFor(() =>
          expect(
            within(card).getByRole("switch", { name: label })
          ).toBeChecked()
        )
      }
    })

    it("saves one switch without touching the others", async () => {
      const { user, calls } = settings("/settings#agents-and-models", {
        "GET /model-providers": modelProviders,
        "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
        "GET /workspace/settings": all("on", "default"),
        "PATCH /workspace/settings": all("off", "workspace"),
      })
      const card = await screen.findByRole("region", {
        name: "Who may answer a private chat",
      })
      const toggle = within(card).getByRole("switch", { name: "A2A agents" })
      await waitFor(() => expect(toggle).toBeChecked())
      await user.click(toggle)
      await waitFor(() =>
        expect(calls("PATCH", "/workspace/settings")).toHaveLength(1)
      )
      expect(calls("PATCH", "/workspace/settings")[0]?.body).toEqual({
        settings: { private_chat_a2a_agents: "off" },
      })
    })

    it("locks a switch the environment sets and names the variable", async () => {
      settings("/settings#agents-and-models", {
        "GET /model-providers": modelProviders,
        "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
        "GET /workspace/settings": all("off", "environment"),
      })
      const card = await screen.findByRole("region", {
        name: "Who may answer a private chat",
      })
      expect(
        await within(card).findByText("OBSERVEBASE_PRIVATE_CHAT_A2A_AGENTS=off")
      ).toBeInTheDocument()
      const locked = within(card).getByRole("switch", { name: "A2A agents" })
      expect(locked).not.toBeChecked()
      expect(locked).toHaveAttribute("aria-disabled", "true")
      expect(
        within(card).getByRole("switch", { name: "Connected agents" })
      ).not.toHaveAttribute("aria-disabled", "true")
    })

    it("stays on Agents while the built-in agent is off", async () => {
      settings("/settings#agents-and-models", {
        ...off,
        "GET /workspace/settings": all("on", "default"),
      })
      await screen.findByRole("heading", { name: "Agents", level: 2 })
      const card = await screen.findByRole("region", {
        name: "Who may answer a private chat",
      })
      expect(
        within(card)
          .getAllByRole("switch")
          .map((one) => one.getAttribute("aria-label"))
      ).toEqual(labels)
    })
  })

  it("draws the model providers as one card with a count and Add a provider", async () => {
    settings("/settings#agents-and-models", {
      "GET /model-providers": { environment: null, providers: [] },
      "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
    })
    const card = await screen.findByRole("region", { name: "Model providers" })
    expect(await within(card).findByText("0 providers, 0 models")).toBeVisible()
    expect(
      within(card).getByRole("button", { name: "Add a provider" })
    ).toBeInTheDocument()
  })

  it("keeps Agents and models when the built-in agent is on", async () => {
    settings("/settings#agents-and-models", {
      "GET /model-providers": modelProviders,
      "GET /grants": { grants: [], next_cursor: null, total_count: 0 },
    })
    expect(
      await screen.findByRole("heading", { name: "Agents and models" })
    ).toBeInTheDocument()
    expect(
      await screen.findByRole("button", { name: "Add a provider" })
    ).toBeInTheDocument()
  })
})

describe("Outbound access", () => {
  const domains = {
    managed_by: "settings" as const,
    domains: [
      fixture(componentSchemas.OutboundDomain, {
        domain: "news.example.com",
        from_connection: false,
        used_by: [{ kind: "webhook", name: "Pager" }],
        added_at: "2026-12-01T00:00:00Z",
        added_by: "Grace Hopper",
      }),
      fixture(componentSchemas.OutboundDomain, {
        domain: "*.grafana.net",
        from_connection: true,
        used_by: [],
        added_at: "2026-12-01T00:00:00Z",
      }),
    ],
  }

  it("lists allowed domains with where they came from", async () => {
    settings("/settings#outbound-access", { "GET /outbound-domains": domains })
    expect(await screen.findByText("news.example.com")).toBeInTheDocument()
    expect(
      screen.getByText(/Only news\.example\.com - Added by Grace Hopper ·$/)
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        /Subdomains of grafana\.net - Added for a connection or datasource/
      )
    ).toBeInTheDocument()
  })

  it("allows a domain", async () => {
    const { user, calls } = settings("/settings#outbound-access", {
      "GET /outbound-domains": domains,
      "POST /outbound-domains": domains.domains[0],
    })
    const input = await screen.findByRole("textbox", { name: "Domain" })
    const allow = screen.getByRole("button", { name: "Allow domain" })
    expect(allow).toBeDisabled()
    await user.type(input, "https://example.com")
    expect(
      screen.getByText("Enter a domain, not a URL: example.com")
    ).toBeInTheDocument()
    expect(input).toHaveAttribute("aria-invalid", "true")
    await user.clear(input)
    await user.type(input, "a b")
    expect(
      screen.getByText(
        "Enter only the domain name, like example.com or *.example.com."
      )
    ).toBeInTheDocument()
    await user.clear(input)
    await user.type(input, " feeds.example.com {Enter}")
    await waitFor(() => {
      expect(calls("POST", "/outbound-domains")[0]?.body).toEqual({
        domain: "feeds.example.com",
      })
    })
    await waitFor(() => {
      expect(input).toHaveValue("")
    })
  })

  it("says why a domain cannot be allowed", async () => {
    const { user } = settings("/settings#outbound-access", {
      "GET /outbound-domains": domains,
      "POST /outbound-domains": problem(409, "domain_exists"),
    })
    await user.type(
      await screen.findByRole("textbox", { name: "Domain" }),
      "news.example.com"
    )
    await user.click(screen.getByRole("button", { name: "Allow domain" }))
    expect(
      await screen.findByText("That domain is already allowed.")
    ).toBeInTheDocument()
  })

  it("removes a domain after naming what loses it", async () => {
    const { user, calls } = settings("/settings#outbound-access", {
      "GET /outbound-domains": domains,
      "DELETE /outbound-domains/news.example.com": null,
    })
    await user.click(
      await screen.findByRole("button", { name: "Remove news.example.com" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Stop allowing news.example.com?",
    })
    expect(
      within(dialog).getByText("Used by Webhook Pager")
    ).toBeInTheDocument()
    await waitFor(() => {
      expect(
        within(dialog).getByRole("button", { name: "Remove domain" })
      ).not.toHaveAttribute("aria-disabled", "true")
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Remove domain" })
    )
    expect(
      await screen.findByText("Removed news.example.com")
    ).toBeInTheDocument()
    expect(calls("DELETE", "/outbound-domains/news.example.com")).toHaveLength(
      1
    )
  })

  it("says when a removal fails", async () => {
    const { user } = settings("/settings#outbound-access", {
      "GET /outbound-domains": domains,
      "DELETE /outbound-domains/news.example.com": problem(404, "not_found"),
    })
    await user.click(
      await screen.findByRole("button", { name: "Remove news.example.com" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await waitFor(() => {
      expect(
        within(dialog).getByRole("button", { name: "Remove domain" })
      ).not.toHaveAttribute("aria-disabled", "true")
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Remove domain" })
    )
    expect(
      await screen.findByText("That domain was already removed.")
    ).toBeInTheDocument()
  })

  it.each([
    [
      "admin",
      { managed_by: "config" as const, domains: [] },
      "Set by OBSERVEBASE_OUTBOUND_DOMAINS",
    ],
    [
      "editor",
      { managed_by: "settings" as const, domains: [] },
      "Only Admins can change outbound access.",
    ],
  ] as const)("locks the list for %s", async (role, list, text) => {
    settings(
      "/settings#outbound-access",
      { "GET /outbound-domains": list },
      role
    )
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(screen.getByText("No domains")).toBeInTheDocument()
    expect(
      screen.queryByRole("textbox", { name: "Domain" })
    ).not.toBeInTheDocument()
  })

  it("says when outbound access cannot be loaded", async () => {
    settings("/settings#outbound-access", {
      "GET /outbound-domains": problem(500, "internal"),
    })
    expect(
      await screen.findByText("Could not load outbound access")
    ).toBeInTheDocument()
  })
})
