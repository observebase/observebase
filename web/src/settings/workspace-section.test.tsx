import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"

import { edition } from "@/edition"

import { workspaceSettingsQuery, type SettingEntry } from "./workspace-settings"

function entry(
  key: SettingEntry["key"],
  value: string,
  source: SettingEntry["source"] = "default",
  environment: string | null = null
): SettingEntry {
  return { key, value, default: value, source, environment }
}

const acme = fixture(componentSchemas.WorkspaceSettings, {
  slug: "acme",
  name: "Acme production",
  settings: [
    entry("activity_retention", "2160h", "workspace"),
    entry("agent_run_timeout", "0"),
    entry("agent_run_max_cost_usd", "2", "workspace"),
    entry("agent_daily_max_cost_usd", "50", "workspace"),
    entry("agent_run_max_model_calls", "0"),
  ],
  limits: { datasources: 0, agent_runs_per_day: 0, daily_spend_usd: 100 },
  can_change_limits: true,
})

function open(
  routes: Routes = {},
  section: "general" | "agents-and-models" = "agents-and-models",
  role: "admin" | "editor" = "admin"
) {
  return renderApp(`/settings#${section}`, {
    principal: asRole(role),
    routes: {
      "GET /workspace/settings": acme,
      "GET /model-providers": { environment: null, providers: [] },
      "GET /grants": { grants: [], next_cursor: null },
      ...routes,
    },
  })
}

vi.mock("@/edition", () => ({ edition: { namesWorkspace: true } }))

afterEach(() => {
  vi.unstubAllGlobals()
  edition.namesWorkspace = true
})

describe("Workspace settings", () => {
  it("shows the name and retention under General", async () => {
    open({}, "general")
    expect(await screen.findByLabelText("Name")).toHaveValue("Acme production")
    expect(screen.getByLabelText("Activity log")).toHaveValue("90")
    expect(screen.queryByLabelText("Spend a day")).not.toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled()
    expect(screen.getByRole("button", { name: "Discard" })).toBeDisabled()
  })

  it("leaves the name out of an edition that names no workspace", async () => {
    delete edition.namesWorkspace
    open({}, "general")
    expect(await screen.findByLabelText("Activity log")).toHaveValue("90")
    expect(screen.queryByLabelText("Name")).not.toBeInTheDocument()
    expect(screen.queryByText("Workspace")).not.toBeInTheDocument()
  })

  it("shows the agent limits", async () => {
    open()
    expect(await screen.findByLabelText("Spend a day")).toHaveValue("50")
    expect(screen.getByLabelText("Spend a run")).toHaveValue("2")
    expect(screen.getByLabelText("Run time limit")).toHaveValue("")
    expect(screen.queryByLabelText("Name")).not.toBeInTheDocument()
  })

  it("is listed only for an Admin", async () => {
    open({}, "general", "editor")
    const nav = await screen.findByRole("navigation", {
      name: "Settings sections",
    })
    expect(
      within(nav).queryByRole("link", { name: "General" })
    ).not.toBeInTheDocument()
  })

  it("renames the workspace from General", async () => {
    const { user, calls } = open(
      { "PATCH /workspace": { ...acme, name: "Acme prod" } },
      "general"
    )
    const name = await screen.findByLabelText("Name")
    await user.clear(name)
    await user.type(name, "Acme prod")
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    await waitFor(() => expect(calls("PATCH", "/workspace")).toHaveLength(1))
    expect(calls("PATCH", "/workspace")[0]?.body).toEqual({ name: "Acme prod" })
    expect(calls("PATCH", "/workspace/settings")).toHaveLength(0)
    expect(await screen.findByText("Saved the settings")).toBeInTheDocument()
  })

  it("sends only the limits that changed", async () => {
    const { user, calls } = open({ "PATCH /workspace/settings": acme })
    const spend = await screen.findByLabelText("Spend a day")
    await user.clear(spend)
    await user.type(spend, "75")
    await user.clear(screen.getByLabelText("Run time limit"))
    await user.type(screen.getByLabelText("Run time limit"), "30")
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    await waitFor(() =>
      expect(calls("PATCH", "/workspace/settings")).toHaveLength(1)
    )
    expect(calls("PATCH", "/workspace")).toHaveLength(0)
    expect(calls("PATCH", "/workspace/settings")[0]?.body).toEqual({
      settings: {
        agent_daily_max_cost_usd: "75",
        agent_run_timeout: "30m",
      },
    })
    expect(
      await screen.findByText("Saved the agent limits")
    ).toBeInTheDocument()
  })

  it("sends null for a field that was emptied", async () => {
    const { user, calls } = open({ "PATCH /workspace/settings": acme })
    await user.clear(await screen.findByLabelText("Spend a run"))
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    await waitFor(() =>
      expect(calls("PATCH", "/workspace/settings")).toHaveLength(1)
    )
    expect(calls("PATCH", "/workspace/settings")[0]?.body).toEqual({
      settings: { agent_run_max_cost_usd: null },
    })
    expect(calls("PATCH", "/workspace")).toHaveLength(0)
  })

  it("refuses a daily spend above the limit before sending", async () => {
    const { user, calls } = open()
    const spend = await screen.findByLabelText("Spend a day")
    await user.clear(spend)
    await user.type(spend, "150")
    expect(
      await screen.findByText(
        "At most $100, the limit that is set for the daily spend."
      )
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    expect(calls("PATCH", "/workspace/settings")).toHaveLength(0)
  })

  it("discards an edit", async () => {
    const { user } = open({}, "general")
    const name = await screen.findByLabelText("Name")
    await user.type(name, " two")
    expect(name).toHaveValue("Acme production two")
    await user.click(screen.getByRole("button", { name: "Discard" }))
    expect(name).toHaveValue("Acme production")
  })

  it("asks before leaving the section with an unsaved edit", async () => {
    const { user } = open({}, "general")
    const retention = await screen.findByLabelText("Activity log")
    await user.clear(retention)
    await user.type(retention, "30")
    await user.click(screen.getByRole("link", { name: "Sign-in" }))
    const ask = await screen.findByRole("alertdialog")
    expect(ask).toHaveTextContent("Discard changes to the settings?")
    await user.click(within(ask).getByRole("button", { name: "Keep editing" }))
    expect(screen.getByLabelText("Activity log")).toHaveValue("30")
  })

  it("shows a setting from the environment read only", async () => {
    open({
      "GET /workspace/settings": {
        ...acme,
        settings: [
          entry(
            "agent_daily_max_cost_usd",
            "20",
            "environment",
            "OBSERVEBASE_AGENT_DAILY_MAX_COST_USD"
          ),
          ...acme.settings.filter(
            (each) => each.key !== "agent_daily_max_cost_usd"
          ),
        ],
      },
    })
    const spend = await screen.findByLabelText("Spend a day")
    expect(spend).toBeDisabled()
    expect(spend).toHaveValue("20")
    expect(
      screen.getAllByText("Set by the server").length
    ).toBeGreaterThanOrEqual(1)
    expect(
      screen.getByText("OBSERVEBASE_AGENT_DAILY_MAX_COST_USD")
    ).toBeInTheDocument()
  })

  it("says why a save was refused and keeps the edit", async () => {
    const { user } = open({
      "PATCH /workspace/settings": problem(
        422,
        "over_limit",
        "Above the limit"
      ),
    })
    const spend = await screen.findByLabelText("Spend a run")
    await user.clear(spend)
    await user.type(spend, "3")
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    expect(
      await screen.findByText(
        "The daily spend is above the limit that is set for it."
      )
    ).toBeInTheDocument()
    expect(spend).toHaveValue("3")
  })

  it("saves General when a hidden agent limit is over the Superuser's cap", async () => {
    const { user, calls } = open(
      {
        "GET /workspace/settings": {
          ...acme,
          limits: { ...acme.limits, daily_spend_usd: 40 },
        },
        "PATCH /workspace": { ...acme, name: "Acme prod" },
      },
      "general"
    )
    const name = await screen.findByLabelText("Name")
    await user.clear(name)
    await user.type(name, "Acme prod")
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    await waitFor(() => expect(calls("PATCH", "/workspace")).toHaveLength(1))
    expect(calls("PATCH", "/workspace/settings")).toHaveLength(0)
  })

  it("never sends the name from the agent limits after someone renames the workspace", async () => {
    const { user, calls, queryClient } = open({
      "PATCH /workspace/settings": acme,
    })
    const spend = await screen.findByLabelText("Spend a day")
    await user.clear(spend)
    await user.type(spend, "75")
    queryClient.setQueryData(workspaceSettingsQuery().queryKey, {
      ...acme,
      name: "Acme prod",
    })
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    await waitFor(() =>
      expect(calls("PATCH", "/workspace/settings")).toHaveLength(1)
    )
    expect(calls("PATCH", "/workspace")).toHaveLength(0)
  })

  it("never sends a name that the edition does not show", async () => {
    delete edition.namesWorkspace
    const { user, calls, queryClient } = open(
      { "PATCH /workspace/settings": acme },
      "general"
    )
    const retention = await screen.findByLabelText("Activity log")
    await user.clear(retention)
    await user.type(retention, "30")
    queryClient.setQueryData(workspaceSettingsQuery().queryKey, {
      ...acme,
      name: "Acme prod",
    })
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    await waitFor(() =>
      expect(calls("PATCH", "/workspace/settings")).toHaveLength(1)
    )
    expect(calls("PATCH", "/workspace")).toHaveLength(0)
  })

  it("renames only after the settings were saved", async () => {
    const { user, calls } = open(
      {
        "PATCH /workspace": { ...acme, name: "Acme prod" },
        "PATCH /workspace/settings": problem(422, "over_limit", "Above"),
      },
      "general"
    )
    const name = await screen.findByLabelText("Name")
    await user.clear(name)
    await user.type(name, "Acme prod")
    const retention = screen.getByLabelText("Activity log")
    await user.clear(retention)
    await user.type(retention, "30")
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    await screen.findByText(
      "The daily spend is above the limit that is set for it."
    )
    expect(calls("PATCH", "/workspace")).toHaveLength(0)
  })

  it("says when the settings cannot be loaded", async () => {
    open({ "GET /workspace/settings": problem(500, "internal", "Down") })
    expect(
      await screen.findByText("Could not load the settings")
    ).toBeInTheDocument()
  })
})
