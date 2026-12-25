import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"

import {
  conditionText,
  emptyRule,
  formOfRule,
  ruleStatus,
  saveOfForm,
  watchedText,
} from "./rule-view"

const ruleId = "0a1b2c3d-0000-4000-8000-0000000000b1"
const dashboardId = "0a1b2c3d-0000-4000-8000-0000000000b2"
const signalSource = { datasource_uid: "prom", signal: "error_rate" as const }
const panelSource = {
  dashboard_id: dashboardId,
  panel_id: "errors",
  window_seconds: 900,
}

function rule(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.AlertRule, {
    id: ruleId,
    name: "Checkout errors",
    kind: "service_signal",
    source: { ...signalSource, service: "checkout" },
    comparison: "above",
    threshold: 5,
    hold_seconds: 300,
    interval_seconds: 60,
    severity: "critical",
    state: "active",
    status: "firing",
    problem: null,
    series: [],
    ...patch,
  })
}

function app(
  rules = [rule()],
  role: "viewer" | "editor" = "editor",
  routes: Routes = {}
) {
  return renderApp("/alerts/rules", {
    principal: asRole(role),
    routes: {
      "GET /alert-rules": fixture(componentSchemas.AlertRuleList, {
        alert_rules: rules,
      }),
      ...routes,
    },
  })
}

describe("Alert rules page", () => {
  it("shows what each rule watches and why a check failed", async () => {
    app(
      [
        rule(),
        rule({
          id: dashboardId,
          name: "Error logs",
          kind: "panel",
          source: panelSource,
          hold_seconds: 0,
          status: "error",
          problem: "source_unreadable",
        }),
      ],
      "viewer"
    )
    const grid = await screen.findByRole("grid", { name: "Alert rules" })
    const first = within(grid)
      .getByText("Checkout errors")
      .closest('[role="row"]')
    expect(first).toHaveTextContent(
      "Error rate of checkout above 5% for 5 minutes"
    )
    expect(first).toHaveTextContent("Firing")
    const second = within(grid).getByText("Error logs").closest('[role="row"]')
    expect(second).toHaveTextContent("Dashboard panel above 5")
    expect(second).toHaveTextContent("no longer open to everyone")
    expect(
      within(grid).getByRole("link", { name: "Dashboard panel" })
    ).toHaveAttribute("href", `/d/${dashboardId}`)
    expect(screen.queryByRole("button", { name: "New rule" })).toBeNull()
    expect(screen.queryByRole("button", { name: /^Edit/ })).toBeNull()
  })

  it("creates a rule and shows why the server refused it", async () => {
    let refuse = true
    const { user, calls } = app([], "editor", {
      "GET /datasources": fixture(componentSchemas.DatasourceList, {
        datasources: [{ uid: "prom", name: "Prometheus", type: "prometheus" }],
      }),
      "POST /alert-rules": () =>
        refuse
          ? problem(422, "invalid_alert_rule", "not everyone can read it")
          : Response.json(rule(), { status: 201 }),
    })
    await screen.findByText("No alert rules yet.")
    await user.click(screen.getByRole("button", { name: "New rule" }))
    const create = screen.getByRole("button", { name: "Create rule" })
    await user.click(create)
    expect(screen.getByRole("alert")).toHaveTextContent("Give the rule a name.")
    await user.type(screen.getByRole("textbox", { name: "Name" }), "Errors")
    await user.click(screen.getByRole("combobox", { name: "Datasource" }))
    await user.click(await screen.findByRole("option", { name: "Prometheus" }))
    await user.type(screen.getByRole("textbox", { name: "Threshold" }), "5")
    await user.click(create)
    expect(await screen.findByRole("alert")).toHaveTextContent(
      /not everyone can read it/i
    )
    refuse = false
    await user.click(create)
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Create rule" })).toBeNull()
    )
    expect(calls("POST", "/alert-rules")[1]?.body).toEqual({
      name: "Errors",
      kind: "service_signal",
      source: signalSource,
      comparison: "above",
      threshold: 5,
      hold_seconds: 300,
      severity: "",
    })
  })

  it("pauses a rule without changing what it watches", async () => {
    const { user, calls } = app(undefined, "editor", {
      "PATCH /alert-rules/{id}": rule({ state: "paused" }),
    })
    await user.click(
      await screen.findByRole("button", { name: "Edit Checkout errors" })
    )
    await user.click(screen.getByRole("switch", { name: "Check this rule" }))
    await user.click(screen.getByRole("button", { name: "Save changes" }))
    await waitFor(() =>
      expect(calls("PATCH", `/alert-rules/${ruleId}`)[0]?.body).toEqual({
        name: "Checkout errors",
        threshold: 5,
        hold_seconds: 300,
        severity: "critical",
        state: "paused",
      })
    )
  })

  it("deletes a rule after a confirmation", async () => {
    const { user, calls } = app(undefined, "editor", {
      "DELETE /alert-rules/{id}": () => new Response(null, { status: 204 }),
    })
    await user.click(
      await screen.findByRole("button", { name: "Delete Checkout errors" })
    )
    expect(calls("DELETE", `/alert-rules/${ruleId}`)).toHaveLength(0)
    await user.click(screen.getByRole("button", { name: "Delete rule" }))
    await waitFor(() =>
      expect(calls("DELETE", `/alert-rules/${ruleId}`)).toHaveLength(1)
    )
  })
})

describe("alert rule form", () => {
  const filled = {
    ...emptyRule,
    name: " Errors ",
    datasourceUid: "prom",
    threshold: "5",
  }

  it("names what is missing", () => {
    for (const [patch, message] of [
      [{ name: " " }, "Give the rule a name."],
      [{ datasourceUid: "" }, "Pick a datasource to read from."],
      [{ comparison: "below" }, "Name the service."],
      [{ kind: "panel" }, "Pick a dashboard and a panel."],
      [{ threshold: "high" }, "Give the threshold as a number."],
      [{ holdMinutes: "361" }, "in minutes from 0 to 360"],
    ] as const) {
      expect(saveOfForm({ ...filled, ...patch }, null)).toContain(message)
    }
  })

  it("sends the panel that was picked", () => {
    const form = { ...filled, kind: "panel" as const }
    expect(
      saveOfForm({ ...form, dashboardId, panelId: "errors" }, null)
    ).toMatchObject({
      body: {
        name: "Errors",
        kind: "panel",
        source: { dashboard_id: dashboardId, panel_id: "errors" },
      },
    })
  })

  it("sends the comparison of a saved rule only when it changed", () => {
    const saved = rule()
    const form = formOfRule(saved)
    expect(saveOfForm(form, saved)).not.toHaveProperty("body.comparison")
    expect(saveOfForm({ ...form, comparison: "below" }, saved)).toHaveProperty(
      "body.comparison",
      "below"
    )
  })

  it("describes a rule in words", () => {
    expect(watchedText(rule({ source: signalSource }))).toBe(
      "Error rate of every service"
    )
    expect(conditionText(rule({ hold_seconds: 0 }))).toBe("above 5%")
    expect(ruleStatus(rule({ state: "paused" })).label).toBe("Paused")
  })
})
