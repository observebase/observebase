import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"

import { alertStatus, parseAlertsSearch } from "./alert-view"

const diskId = "0a1b2c3d-0000-4000-8000-0000000000a1"
const cartId = "0a1b2c3d-0000-4000-8000-0000000000a2"

function alert(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.Alert, {
    id: diskId,
    title: "DiskFull",
    summary: "The disk of db-1 is 95% full",
    state: "firing",
    severity: "critical",
    service: "postgres",
    labels: { alertname: "DiskFull", instance: "db-1" },
    annotations: { description: "<b>Free some space</b>" },
    url: "https://prometheus.example.com/graph",
    source: {
      kind: "service_account",
      id: "0a1b2c3d-0000-4000-8000-0000000000d1",
      name: "alertmanager",
    },
    started_at: "2026-12-10T10:00:00Z",
    ended_at: null,
    received_at: "2026-12-10T10:05:00Z",
    count: 3,
    recovery: null,
    ...patch,
  })
}

function page(alerts = [alert()], total = alerts.length) {
  return fixture(componentSchemas.AlertList, {
    alerts,
    next_cursor: null,
    total_count: total,
  })
}

function verdicts(given: Record<string, unknown>[] = []) {
  return fixture(componentSchemas.AlertVerdictList, { verdicts: given })
}

function app(
  url = "/alerts",
  routes: Routes = {},
  role: "viewer" | "admin" = "viewer"
) {
  return renderApp(url, {
    principal: asRole(role),
    routes: {
      "GET /alerts": page(),
      [`GET /alerts/${diskId}/verdicts`]: verdicts(),
      ...routes,
    },
  })
}

describe("Alerts page", () => {
  it("lists firing alerts with their summary, severity and service", async () => {
    const { calls } = app()
    const grid = await screen.findByRole("grid", { name: "Alerts" })
    const link = within(grid).getByRole("link", { name: "DiskFull" })
    expect(link).toHaveAttribute("href", `/alerts/${diskId}`)
    const row = link.closest('[role="row"]')
    expect(row).toHaveTextContent("The disk of db-1 is 95% full")
    expect(row).toHaveTextContent("Firing")
    expect(row).toHaveTextContent("critical")
    expect(row).toHaveTextContent("postgres")
    expect(calls("GET", "/alerts")[0]?.search.get("state")).toBe("firing")
  })

  it("filters by state and asks for every state under All", async () => {
    const { user, calls, router } = app()
    await user.click(await screen.findByRole("tab", { name: "Resolved" }))
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ state: "resolved" })
    )
    await user.click(screen.getByRole("tab", { name: "All" }))
    await waitFor(() =>
      expect(
        calls("GET", "/alerts").map((call) => call.search.get("state"))
      ).toEqual(["firing", "resolved", null])
    )
  })

  it("turns to a numbered page, and back to the first on another state", async () => {
    const { user, calls, router } = app("/alerts", {
      "GET /alerts": (request: { search: URLSearchParams }) =>
        request.search.get("offset") === "50"
          ? page([alert({ id: cartId, title: "SlowCarts" })], 51)
          : page([alert()], 51),
    })
    expect(await screen.findByText("1-50 of 51 alerts")).toBeInTheDocument()
    await user.click(screen.getByRole("link", { name: "Next page" }))
    expect(
      await screen.findByRole("link", { name: "SlowCarts" })
    ).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: "DiskFull" })).toBeNull()
    expect(router.state.location.searchStr).toBe("?page=2")
    expect(calls("GET", "/alerts").at(-1)?.search.get("limit")).toBe("50")
    await user.click(screen.getByRole("tab", { name: "Resolved" }))
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ state: "resolved" })
    )
  })

  it("does not show the alerts of one state under another while it loads", async () => {
    const { user } = app("/alerts", {
      "GET /alerts": (request: { search: URLSearchParams }) =>
        request.search.get("state") === "firing"
          ? page()
          : new Promise<Response>(() => undefined),
    })
    await screen.findByRole("link", { name: "DiskFull" })
    await user.click(screen.getByRole("tab", { name: "Resolved" }))
    await waitFor(() =>
      expect(screen.queryByRole("link", { name: "DiskFull" })).toBeNull()
    )
    expect(screen.queryByText("No resolved alerts.")).toBeNull()
  })

  it("says that nothing fires", async () => {
    app("/alerts", { "GET /alerts": page([]) })
    expect(await screen.findByText("No alerts are firing.")).toBeInTheDocument()
  })

  it("offers a retry when the alerts cannot be loaded", async () => {
    app("/alerts", { "GET /alerts": problem(500, "internal") })
    expect(await screen.findByText("Could not load alerts")).toBeInTheDocument()
  })

  it.each([
    ["admin", /create a service account with the Commenter role/],
    ["viewer", /Ask an Admin for the key/],
  ] as const)("tells a %s how to connect Alertmanager", async (role, text) => {
    const { user } = app("/alerts", {}, role)
    await user.click(
      await screen.findByRole("button", { name: "Connect Alertmanager" })
    )
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(
      screen.getByRole("region", { name: "Alertmanager configuration" })
    ).toHaveTextContent("/api/v1/alerts")
  })
})

describe("Alert page", () => {
  it("shows an alert with its labels and annotations as plain text", async () => {
    app(`/alerts/${diskId}`, { [`GET /alerts/${diskId}`]: alert() })
    expect(
      await screen.findByText("The disk of db-1 is 95% full")
    ).toBeInTheDocument()
    expect(screen.getByRole("region", { name: "Labels" })).toHaveTextContent(
      "instancedb-1"
    )
    expect(
      screen.getByRole("region", { name: "Annotations" })
    ).toHaveTextContent("<b>Free some space</b>")
    expect(
      screen.getByRole("link", { name: /Open in the alerting tool/ })
    ).toHaveAttribute("href", "https://prometheus.example.com/graph")
    expect(screen.getByText("prometheus.example.com")).toBeInTheDocument()
  })

  it.each([
    ["pending", "Due"],
    ["recovered", "Recovered"],
    ["not_recovered", "Not recovered"],
    ["unknown", "Unknown"],
  ])("shows a recovery check that is %s", async (result, label) => {
    app(`/alerts/${diskId}`, {
      [`GET /alerts/${diskId}`]: alert({
        state: "resolved",
        ended_at: "2026-12-10T11:00:00Z",
        recovery: { result, at: "2026-12-10T11:10:00Z" },
      }),
    })
    const term = await screen.findByText("Recovery check")
    expect(term.nextElementSibling).toHaveTextContent(new RegExp(`^${label} `))
  })

  it("shows what each run decided, with a link to its finding", async () => {
    const observationId = "0a1b2c3d-0000-4000-8000-0000000000b1"
    app(`/alerts/${diskId}`, {
      [`GET /alerts/${diskId}`]: alert(),
      [`GET /alerts/${diskId}/verdicts`]: verdicts([
        {
          verdict: "act_later",
          reason: "The disk fills in nine days.",
          run_id: "0a1b2c3d-0000-4000-8000-0000000000c1",
          observation_id: observationId,
          agent_name: "Disk watcher",
          created_at: "2026-12-10T10:06:00Z",
        },
      ]),
    })
    const section = await screen.findByRole("region", { name: "Verdicts" })
    expect(section).toHaveTextContent("Act later")
    expect(section).toHaveTextContent("The disk fills in nine days.")
    expect(
      within(section).getByRole("link", { name: "Disk watcher" })
    ).toHaveAttribute("href", `/o/${observationId}`)
  })

  it("offers a retry when the verdicts cannot be loaded", async () => {
    app(`/alerts/${diskId}`, {
      [`GET /alerts/${diskId}`]: alert(),
      [`GET /alerts/${diskId}/verdicts`]: problem(500, "internal"),
    })
    expect(
      await screen.findByText("Could not load the verdicts")
    ).toBeInTheDocument()
  })

  it("draws no link for an address that is not a web page", async () => {
    app(`/alerts/${diskId}`, {
      [`GET /alerts/${diskId}`]: alert({ url: "javascript:alert(1)" }),
    })
    await screen.findByText("The disk of db-1 is 95% full")
    expect(
      screen.queryByRole("link", { name: /Open in the alerting tool/ })
    ).toBeNull()
  })

  it("links the service and only web addresses among the annotations", async () => {
    const runbook = "https://wiki.example.com/disk-full"
    app(`/alerts/${diskId}`, {
      [`GET /alerts/${diskId}`]: alert({
        annotations: {
          runbook_url: runbook,
          script: "javascript:alert(1)",
          path: "/runbooks/disk",
          advice: `${runbook} says how`,
        },
      }),
    })
    expect(
      await screen.findByRole("link", { name: "postgres" })
    ).toHaveAttribute("href", "/services?q=postgres")
    const annotations = screen.getByRole("region", { name: "Annotations" })
    const links = within(annotations).getAllByRole("link")
    expect(links.map((link) => link.getAttribute("href"))).toEqual([runbook])
  })

  it.each([
    ["alert_rule", 1],
    ["service_account", 0],
  ])("links the panel in an alert of a %s %i times", async (kind, times) => {
    app(`/alerts/${diskId}`, {
      [`GET /alerts/${diskId}`]: alert({
        source: { kind, id: diskId, name: "Errors" },
        annotations: { dashboard_id: cartId, panel_id: "p1" },
        url: null,
      }),
    })
    await screen.findByText("The disk of db-1 is 95% full")
    const links = screen.queryAllByRole("link", { name: "Open dashboard" })
    expect(links.map((link) => link.getAttribute("href"))).toEqual(
      Array.from({ length: times }, () => `/d/${cartId}?panel=p1`)
    )
  })

  it("says when an alert is gone", async () => {
    app(`/alerts/${diskId}`, {
      [`GET /alerts/${diskId}`]: problem(404, "not_found"),
    })
    expect(await screen.findByText("Alert not found")).toBeInTheDocument()
  })
})

describe("alertStatus", () => {
  it.each([
    ["firing", "critical", "critical"],
    ["firing", "warning", "warning"],
    ["firing", null, "warning"],
    ["resolved", "critical", "ok"],
  ] as const)("draws a %s %s alert as %s", (state, severity, tone) => {
    expect(alertStatus({ state, severity }).tone).toBe(tone)
  })
})

describe("parseAlertsSearch", () => {
  it.each([
    [{ state: "resolved" }, "resolved"],
    [{ state: "all" }, "all"],
    [{ state: "firing" }, undefined],
    [{ state: "nope" }, undefined],
  ])("reads %o", (search, state) => {
    expect(parseAlertsSearch(search)).toEqual({ state })
  })
})
