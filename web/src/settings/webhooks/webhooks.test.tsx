import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { emitActivity } from "@/test/emit-activity"
import { must } from "@/test/must"
import { ada, problem, renderApp, type Routes } from "@/test/web-app"

import {
  allEventTypes,
  eventTypeGroups,
  eventTypeLabel,
  eventTypeSummary,
  groupCountText,
  openGroupPrefixes,
  toggleEventType,
  toggleGroup,
} from "./event-types"
import {
  deliverySummary,
  errorText,
  outcomeTone,
  webhookStatus,
} from "./status"
import {
  disabledReasonText,
  isDomainNotAllowed,
  trimWebhook,
  webhookProblems,
  webhookProblemText,
  type WebhookInput,
  type WebhookProblems,
} from "./webhook-problems"
import { pageOf } from "@/test/paged"

const grace = {
  kind: "user" as const,
  name: "Grace Hopper",
  origin: "web" as const,
  run_id: null,
  id: "0a1b2c3d-0000-4000-8000-000000000002",
  label: "Grace Hopper",
  client: "web" as const,
  acting_for: null,
  agent: null,
}

function webhook(
  overrides: Partial<ReturnType<typeof componentSchemas.Webhook.parse>> = {}
) {
  return fixture(componentSchemas.Webhook, {
    id: "w1",
    name: "Failed runs",
    url: "https://hooks.example.com/runs",
    format: "generic",
    event_types: ["run.failed"],
    allow_private: false,
    owner: { ...grace, id: ada.id, label: "Ada Lovelace" },
    enabled: true,
    state: "sending",
    disabled_reason: null,
    disabled_at: null,
    consecutive_failures: 0,
    next_attempt_at: "2026-12-04T12:00:00Z",
    waiting_events: null,
    ...overrides,
  })
}

function delivery(
  overrides: Partial<
    ReturnType<typeof componentSchemas.WebhookDelivery.parse>
  > = {}
) {
  return fixture(componentSchemas.WebhookDelivery, {
    id: "a1",
    event_type: "run.failed",
    attempted_at: "2026-12-04T11:00:00Z",
    duration_ms: 42,
    status_code: 200,
    outcome: "delivered",
    error_code: null,
    ...overrides,
  })
}

const ok = (body: unknown) => Response.json(body, { status: 200 })

function webhooksPage(routes: Routes = {}) {
  return renderApp("/settings#webhooks", {
    routes: { "GET /webhooks": pageOf("webhooks", [webhook()]), ...routes },
  })
}

async function rowOf(name: string) {
  const grid = await screen.findByRole("grid", { name: "Webhooks" })
  const cell = await within(grid).findByText(name)
  return must(cell.closest<HTMLElement>("[role=row]") ?? undefined)
}

async function chooseFromMenu(
  user: ReturnType<typeof webhooksPage>["user"],
  name: string,
  item: string
) {
  await user.click(
    await screen.findByRole("button", { name: `More for ${name}` })
  )
  await user.click(await screen.findByRole("menuitem", { name: item }))
}

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe("event types", () => {
  it("groups every event type by what it is about", () => {
    expect(eventTypeGroups.flatMap((group) => group.types)).toEqual(
      allEventTypes
    )
    expect(eventTypeGroups[0]).toMatchObject({
      prefix: "dashboard",
      label: "Dashboards",
    })
    expect(eventTypeLabel("run.failed")).toBe("Run failed")
    expect(eventTypeLabel("future.thing")).toBe("future.thing")
  })

  it("turns types and whole groups on and off in list order", () => {
    const runs = must(eventTypeGroups.find((group) => group.prefix === "run"))
    const some = toggleEventType(["run.failed"], "dashboard.created", true)
    expect(some).toEqual(["dashboard.created", "run.failed"])
    expect(toggleEventType(some, "run.failed", false)).toEqual([
      "dashboard.created",
    ])
    const all = toggleGroup(["run.failed"], runs, true)
    expect(all).toEqual(runs.types)
    expect(groupCountText(["run.failed"], runs)).toBe(
      `1 of ${runs.types.length}`
    )
    expect(toggleGroup(all, runs, false)).toEqual([])
    expect(openGroupPrefixes(["run.failed", "user.removed"])).toEqual([
      "run",
      "user",
    ])
  })

  it.each([
    [allEventTypes, "All events"],
    [["run.failed"], "Run failed"],
    [["run.failed", "run.succeeded"], "Run failed, Run succeeded"],
    [["run.failed", "run.succeeded", "run.queued"], "3 event types"],
  ] as const)("summarizes %j as %s", (types, text) => {
    expect(eventTypeSummary(types)).toBe(text)
  })
})

describe("webhook status", () => {
  it.each([
    [
      {
        state: "disabled",
        disabled_reason: "manual",
        consecutive_failures: 0,
        waiting_events: null,
      },
      {
        tone: "none",
        label: "Disabled",
        detail: "Turned off by an Admin",
        waiting: null,
      },
    ],
    [
      {
        state: "disabled",
        disabled_reason: "gone",
        consecutive_failures: 0,
        waiting_events: { count: 3, more: true },
      },
      {
        tone: "critical",
        label: "Disabled",
        detail: "The receiver answered 410 Gone",
        waiting: "3 or more events waiting",
      },
    ],
    [
      {
        state: "retrying",
        disabled_reason: null,
        consecutive_failures: 1,
        waiting_events: { count: 1, more: false },
      },
      {
        tone: "warning",
        label: "Retrying",
        detail: "1 attempt in a row failed",
        waiting: "1 event waiting",
      },
    ],
    [
      {
        state: "retrying",
        disabled_reason: null,
        consecutive_failures: 4,
        waiting_events: { count: 0, more: false },
      },
      {
        tone: "warning",
        label: "Retrying",
        detail: "4 attempts in a row failed",
        waiting: null,
      },
    ],
    [
      {
        state: "retrying",
        disabled_reason: null,
        consecutive_failures: 2,
        waiting_events: { count: 5, more: false },
      },
      {
        tone: "warning",
        label: "Retrying",
        detail: "2 attempts in a row failed",
        waiting: "5 events waiting",
      },
    ],
    [
      {
        state: "sending",
        disabled_reason: null,
        consecutive_failures: 0,
        waiting_events: null,
      },
      { tone: "ok", label: "Sending", detail: null, waiting: null },
    ],
  ] as const)("describes %j", (state, status) => {
    expect(webhookStatus(state)).toEqual(status)
  })

  it.each([
    [null, "Disabled"],
    ["failing", "50 attempts in a row failed"],
    ["owner", "Its owner is gone or no longer an Admin"],
    ["secret_unreadable", "The signing secret cannot be read; rotate it"],
    ["unknown", "Disabled"],
  ])("explains the disabled reason %s", (reason, text) => {
    expect(disabledReasonText(reason)).toBe(text)
  })

  it.each([
    [null, "-"],
    ["blocked_address", "The address resolves to a private address"],
    ["expired", "The event was more than 24 hours old"],
    ["new_code", "new_code"],
  ])("explains the delivery error %s", (code, text) => {
    expect(errorText(code)).toBe(text)
  })

  it.each([
    ["delivered", "ok"],
    ["skipped", "warning"],
    ["failed", "critical"],
  ] as const)("colors a %s attempt %s", (outcome, tone) => {
    expect(outcomeTone(outcome)).toBe(tone)
  })

  it.each([
    [
      {
        outcome: "delivered",
        status_code: 204,
        duration_ms: 12,
        error_code: null,
      },
      "Delivered: status 204, 12 ms",
    ],
    [
      {
        outcome: "failed",
        status_code: null,
        duration_ms: 3000,
        error_code: "unreachable",
      },
      "Not delivered: The receiver could not be reached (3000 ms)",
    ],
    [
      {
        outcome: "failed",
        status_code: 500,
        duration_ms: 8,
        error_code: "status",
      },
      "Not delivered: The receiver answered with an error status (status 500, 8 ms)",
    ],
  ] as const)("summarizes an attempt", (attempt, text) => {
    expect(deliverySummary(attempt)).toBe(text)
  })
})

describe("webhook problems", () => {
  const valid: WebhookInput = {
    name: "  Failed runs ",
    url: " https://hooks.example.com/runs ",
    format: "generic",
    events: ["run.failed"],
    allowPrivate: false,
  }

  it("trims and accepts a complete webhook", () => {
    expect(trimWebhook(valid)).toEqual({
      ...valid,
      name: "Failed runs",
      url: "https://hooks.example.com/runs",
    })
    expect(webhookProblems(valid)).toEqual({})
  })

  it("takes plain http and any port only once private addresses are allowed", () => {
    const url = "http://hooks.corp.example:8080/x"
    expect(webhookProblems({ ...valid, url, allowPrivate: true })).toEqual({})
    expect(webhookProblems({ ...valid, url })).toEqual({
      url: "The address must start with https://.",
    })
  })

  it.each([
    [{ name: " " }, { name: "Enter a name." }],
    [
      { name: "x".repeat(101) },
      { name: "The name can be at most 100 characters." },
    ],
    [{ url: "" }, { url: "Enter the address that receives the events." }],
    [
      { url: "https://hooks.example.com:8443/x" },
      { url: "The address must use port 443." },
    ],
    [
      { url: "https://u:p@hooks.example.com/x" },
      { url: "The address cannot hold a user name or password." },
    ],
    [
      { url: "https://hooks.example.com/x#top" },
      { url: "The address cannot end with a # fragment." },
    ],
    [{ events: [] }, { events: "Choose at least one event." }],
  ] satisfies [Partial<WebhookInput>, WebhookProblems][])(
    "refuses %j",
    (change, problems) => {
      expect(webhookProblems({ ...valid, ...change })).toEqual(problems)
    }
  )

  it.each([
    [
      "secret_key_missing",
      "Set OBSERVEBASE_SECRET_KEY on the server and restart.",
    ],
    ["too_many_webhooks", "At most 20 webhooks can exist. Delete one first."],
    [
      "nothing_to_skip",
      "This webhook is no longer holding an event back, so there is nothing to skip.",
    ],
    [
      "webhook_busy",
      "The webhook is sending right now. Try again in a few seconds.",
    ],
    ["something_else", "Server says no"],
  ])("explains the %s answer", (code, text) => {
    expect(webhookProblemText(new ApiError(409, code, "Server says no"))).toBe(
      text
    )
  })

  it("explains an unreadable secret and spots a refused domain", () => {
    expect(
      webhookProblemText(new ApiError(409, "secret_unreadable", "x"))
    ).toMatch(/Rotate the secret/)
    expect(
      isDomainNotAllowed(new ApiError(400, "outbound_domain_not_allowed", "x"))
    ).toBe(true)
    expect(isDomainNotAllowed(new Error("x"))).toBe(false)
    expect(webhookProblemText(new TypeError("Failed to fetch"))).not.toBe("")
  })
})

describe("Webhooks settings", () => {
  it("says when there are none yet", async () => {
    renderApp("/settings#webhooks", {
      routes: { "GET /webhooks": pageOf("webhooks", []) },
    })
    expect(await screen.findByText("No webhooks yet.")).toBeInTheDocument()
  })

  it("offers to retry when the list fails to load", async () => {
    let fail = true
    const { user } = renderApp("/settings#webhooks", {
      routes: {
        "GET /webhooks": () =>
          fail ? problem(500, "secret_key_missing") : pageOf("webhooks", []),
      },
    })
    expect(
      await screen.findByText("Could not load the webhooks")
    ).toBeInTheDocument()
    expect(
      screen.getByText("Set OBSERVEBASE_SECRET_KEY on the server and restart.")
    ).toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("No webhooks yet.")).toBeInTheDocument()
  })

  it("pages the webhooks by offset with the numbered pager", async () => {
    const { user, calls } = webhooksPage({
      "GET /webhooks": (request: { search: URLSearchParams }) =>
        pageOf(
          "webhooks",
          [
            request.search.get("offset") === "0"
              ? webhook({ id: "w1", name: "First hook" })
              : webhook({ id: "w2", name: "Second hook" }),
          ],
          120
        ),
    })
    await rowOf("First hook")
    expect(screen.getByText("1-50 of 120 webhooks")).toBeInTheDocument()
    expect(calls("GET", "/webhooks")[0]?.search.get("limit")).toBe("50")
    await user.click(screen.getByRole("button", { name: "Next page" }))
    await rowOf("Second hook")
    expect(screen.getByText("51-100 of 120 webhooks")).toBeInTheDocument()
    expect(
      calls("GET", "/webhooks").some(
        (call) => call.search.get("offset") === "50"
      )
    ).toBe(true)
    await user.click(screen.getByRole("combobox", { name: "Rows per page" }))
    await user.click(
      await screen.findByRole("option", { name: "100 per page" })
    )
    expect(await screen.findByText("1-100 of 120 webhooks")).toBeInTheDocument()
  })

  it("shows each webhook's owner, address, events and state", async () => {
    webhooksPage({
      "GET /webhooks": pageOf("webhooks", [
        webhook({
          name: "Slack alerts",
          format: "slack",
          owner: grace,
          event_types: allEventTypes,
          state: "retrying",
          consecutive_failures: 3,
          waiting_events: { count: 2, more: false },
          next_attempt_at: "2020-01-01T00:00:00Z",
        }),
        webhook({
          id: "w2",
          name: "Paused",
          enabled: false,
          state: "disabled",
          disabled_reason: "manual",
          waiting_events: { count: 4, more: false },
        }),
      ]),
    })
    const slack = await rowOf("Slack alerts")
    expect(within(slack).getByText("Owner: Grace Hopper")).toBeInTheDocument()
    expect(within(slack).getByText("Sends a Slack message")).toBeInTheDocument()
    expect(within(slack).getByText("All events")).toBeInTheDocument()
    expect(
      within(slack).getByText("3 attempts in a row failed")
    ).toBeInTheDocument()
    expect(
      within(slack).getByText(/2 events waiting, next attempt is due now/)
    ).toBeInTheDocument()
    const paused = await rowOf("Paused")
    expect(
      within(paused).getByText("Turned off by an Admin")
    ).toBeInTheDocument()
    expect(within(paused).getByText("4 events waiting")).toBeInTheDocument()
  })

  it("adds a webhook and shows its secret once", async () => {
    const { user, calls } = webhooksPage({
      "POST /webhooks": {
        webhook: webhook({ id: "w9", name: "Deploys" }),
        secret: "whsec_123",
      },
    })
    await user.click(await screen.findByRole("button", { name: "Add webhook" }))
    const panel = await screen.findByRole("complementary", {
      name: "Add a webhook",
    })
    await user.click(within(panel).getByRole("button", { name: "Add webhook" }))
    expect(within(panel).getByText("Enter a name.")).toBeInTheDocument()
    expect(
      within(panel).getByText("Enter the address that receives the events.")
    ).toBeInTheDocument()
    expect(
      within(panel).getByText("Choose at least one event.")
    ).toBeInTheDocument()
    await user.type(within(panel).getByLabelText("Name"), " Deploys ")
    await user.type(
      within(panel).getByLabelText("Address"),
      "https://hooks.example.com/deploys"
    )
    await user.click(
      within(panel).getByRole("radio", { name: /Microsoft Teams/ })
    )
    await user.click(
      within(panel).getByRole("checkbox", {
        name: "Allow private network addresses",
      })
    )
    await user.click(
      within(panel).getByRole("button", { name: "Show Agent runs events" })
    )
    await user.click(
      within(panel).getByRole("checkbox", { name: "Run failed" })
    )
    await user.click(
      within(panel).getByRole("checkbox", { name: "Dashboards" })
    )
    await user.click(within(panel).getByRole("button", { name: "Add webhook" }))
    await waitFor(() => {
      expect(
        screen.queryByRole("complementary", { name: "Add a webhook" })
      ).not.toBeInTheDocument()
    })
    expect(calls("POST", "/webhooks")[0]?.body).toEqual({
      name: "Deploys",
      url: "https://hooks.example.com/deploys",
      format: "teams",
      event_types: [
        "dashboard.created",
        "dashboard.version_created",
        "dashboard.restored",
        "dashboard.moved",
        "dashboard.deleted",
        "dashboard.undeleted",
        "run.failed",
      ],
      allow_private: true,
    })
    expect(
      await screen.findByText("Signing secret for Deploys")
    ).toBeInTheDocument()
    expect(screen.getByText("whsec_123")).toBeInTheDocument()
    expect(screen.getByText("Shown once")).toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "I have copied it" })
    ).toHaveFocus()
    await user.click(screen.getByRole("button", { name: "I have copied it" }))
    expect(screen.queryByText("whsec_123")).not.toBeInTheDocument()
  })

  it("offers to allow a refused domain under the address and keeps the form", async () => {
    const { user, calls } = webhooksPage({
      "POST /webhooks": problem(400, "outbound_domain_not_allowed"),
      "POST /outbound-domains": fixture(componentSchemas.OutboundDomain, {
        domain: "elsewhere.example.com",
      }),
    })
    await user.click(await screen.findByRole("button", { name: "Add webhook" }))
    const panel = await screen.findByRole("complementary", {
      name: "Add a webhook",
    })
    await user.type(within(panel).getByLabelText("Name"), "Hooks")
    await user.type(
      within(panel).getByLabelText("Address"),
      "https://elsewhere.example.com/x"
    )
    await user.click(within(panel).getByRole("checkbox", { name: "Webhooks" }))
    await user.click(within(panel).getByRole("button", { name: "Add webhook" }))
    const allow = await within(panel).findByRole("button", {
      name: "Allow elsewhere.example.com",
    })
    expect(allow).toHaveFocus()
    expect(within(panel).getByLabelText("Address")).toHaveAccessibleDescription(
      /elsewhere\.example\.com is not on the outbound allowlist/
    )
    expect(calls("POST", "/outbound-domains")).toHaveLength(0)
    await user.click(allow)
    await waitFor(() =>
      expect(calls("POST", "/outbound-domains")[0]?.body).toEqual({
        domain: "elsewhere.example.com",
      })
    )
    await waitFor(() =>
      expect(
        within(panel).queryByText(/not on the outbound allowlist/)
      ).not.toBeInTheDocument()
    )
    expect(within(panel).getByLabelText("Name")).toHaveValue("Hooks")
  })

  it("edits a webhook from the row menu", async () => {
    const { user, calls } = webhooksPage({
      "PATCH /webhooks/w1": webhook({ name: "Renamed" }),
    })
    await chooseFromMenu(user, "Failed runs", "Edit")
    const panel = await screen.findByRole("complementary", {
      name: "Edit Failed runs",
    })
    const name = within(panel).getByLabelText("Name")
    expect(name).toHaveValue("Failed runs")
    expect(
      within(panel).getByRole("checkbox", { name: "Run failed" })
    ).toBeChecked()
    await user.clear(name)
    await user.type(name, "Renamed")
    await user.click(
      within(panel).getByRole("button", { name: "Save changes" })
    )
    await waitFor(() => {
      expect(calls("PATCH", "/webhooks/w1")).toHaveLength(1)
    })
    expect(calls("PATCH", "/webhooks/w1")[0]?.body).toMatchObject({
      name: "Renamed",
    })
    await waitFor(() => {
      expect(
        screen.queryByRole("complementary", { name: "Edit Failed runs" })
      ).not.toBeInTheDocument()
    })
  })

  it("shows the server's answer when an edit fails", async () => {
    const { user } = webhooksPage({
      "PATCH /webhooks/w1": problem(500, "internal", "Could not save"),
    })
    await chooseFromMenu(user, "Failed runs", "Edit")
    const panel = await screen.findByRole("complementary", {
      name: "Edit Failed runs",
    })
    await user.click(
      within(panel).getByRole("button", { name: "Save changes" })
    )
    expect(await within(panel).findByText("Could not save")).toBeInTheDocument()
    await user.click(within(panel).getByRole("button", { name: "Cancel" }))
    await waitFor(() => {
      expect(
        screen.queryByRole("complementary", { name: "Edit Failed runs" })
      ).not.toBeInTheDocument()
    })
  })

  it.each([
    [delivery(), "success", "Failed runs: Delivered: status 200, 42 ms"],
    [
      delivery({ outcome: "failed", status_code: 503, error_code: "status" }),
      "error",
      "Failed runs: Not delivered: The receiver answered with an error status (status 503, 42 ms)",
    ],
  ])(
    "tests a webhook and reports the attempt",
    async (attempt, _tone, text) => {
      const { user, calls } = webhooksPage({
        "POST /webhooks/w1/test": ok({ delivery: attempt }),
      })
      await user.click(
        await screen.findByRole("button", { name: "Test Failed runs" })
      )
      expect(await screen.findByText(text)).toBeInTheDocument()
      expect(calls("POST", "/webhooks/w1/test")).toHaveLength(1)
    }
  )

  it("says why a test could not run", async () => {
    const { user } = webhooksPage({
      "POST /webhooks/w1/test": problem(409, "webhook_busy"),
    })
    await user.click(
      await screen.findByRole("button", { name: "Test Failed runs" })
    )
    expect(
      await screen.findByText(
        "The webhook is sending right now. Try again in a few seconds."
      )
    ).toBeInTheDocument()
  })

  it("lists recent attempts under a webhook", async () => {
    const { user } = webhooksPage({
      "GET /webhooks/w1/deliveries": {
        deliveries: [
          delivery(),
          delivery({
            id: "a2",
            outcome: "failed",
            status_code: null,
            error_code: "unreachable",
          }),
        ],
        next_cursor: null,
        total_count: 2,
      },
    })
    await user.click(
      await screen.findByRole("button", { name: "Attempts of Failed runs" })
    )
    const list = await screen.findByRole("list", {
      name: "Recent delivery attempts",
    })
    expect(within(list).getAllByRole("listitem")).toHaveLength(2)
    expect(
      within(list).getByText("The receiver could not be reached")
    ).toBeInTheDocument()
    expect(within(list).getByText(/no answer/)).toBeInTheDocument()
    await user.click(
      screen.getByRole("button", { name: "Attempts of Failed runs" })
    )
    await waitFor(() => {
      expect(
        screen.queryByRole("list", { name: "Recent delivery attempts" })
      ).not.toBeInTheDocument()
    })
  })

  it("reads webhooks and attempts often only while a delivery is due", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let state: "sending" | "retrying" = "sending"
    const { calls } = webhooksPage({
      "GET /webhooks": () => ({
        webhooks: [webhook({ state })],
        next_cursor: null,
        total_count: 1,
      }),
      "GET /webhooks/w1/deliveries": pageOf("deliveries", [delivery()]),
    })
    fireEvent.click(
      await screen.findByRole("button", { name: "Attempts of Failed runs" })
    )
    await screen.findByRole("list", { name: "Recent delivery attempts" })
    const reads = () => [
      calls("GET", "/webhooks").length,
      calls("GET", "/webhooks/w1/deliveries").length,
    ]
    const readsIn = async (ms: number) => {
      const before = reads()
      await act(() => vi.advanceTimersByTimeAsync(ms))
      return reads().map((count, index) => count - (before[index] ?? 0))
    }

    expect(await readsIn(60_000)).toEqual([0, 0])
    emitActivity("dashboard.created")
    expect(await readsIn(30_000)).toEqual([0, 0])

    emitActivity("run.failed")
    expect(await readsIn(29_000)).toEqual([5, 5])
    await readsIn(5_000)
    expect(await readsIn(60_000)).toEqual([0, 0])

    state = "retrying"
    emitActivity("webhook.updated")
    await readsIn(5_000)
    expect(await readsIn(60_000)).toEqual([12, 12])
  })

  it("pages the attempts with the pager and no address change", async () => {
    const everyone = Array.from({ length: 120 }, (_, index) =>
      delivery({ id: `a${index}`, duration_ms: index + 1000 })
    )
    const { user, calls } = webhooksPage({
      "GET /webhooks/w1/deliveries": (request: { search: URLSearchParams }) => {
        const limit = Number(request.search.get("limit"))
        const offset = Number(request.search.get("offset"))
        return {
          deliveries: everyone.slice(offset, offset + limit),
          next_cursor: null,
          total_count: everyone.length,
        }
      },
    })
    await user.click(
      await screen.findByRole("button", { name: "Attempts of Failed runs" })
    )
    const list = await screen.findByRole("list", {
      name: "Recent delivery attempts",
    })
    expect(within(list).getAllByRole("listitem")).toHaveLength(50)
    expect(
      screen.getByText(/1-50 of 120 delivery attempts/)
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Page 3" }))
    expect(
      await screen.findByText(/101-120 of 120 delivery attempts/)
    ).toBeInTheDocument()
    expect(
      calls("GET", "/webhooks/w1/deliveries").at(-1)?.search.get("offset")
    ).toBe("100")
  })

  it("says when there were no attempts or they failed to load", async () => {
    const { user } = webhooksPage({
      "GET /webhooks": pageOf("webhooks", [
        webhook(),
        webhook({ id: "w2", name: "Other" }),
      ]),
      "GET /webhooks/w1/deliveries": {
        deliveries: [],
        next_cursor: null,
        total_count: 0,
      },
      "GET /webhooks/w2/deliveries": problem(500, "internal", "Broken"),
    })
    await user.click(
      await screen.findByRole("button", { name: "Attempts of Failed runs" })
    )
    expect(
      await screen.findByText("No attempts in the last 7 days.")
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Attempts of Other" }))
    expect(
      await screen.findByText("Could not load the delivery attempts")
    ).toBeInTheDocument()
  })

  it("disables and enables a webhook", async () => {
    const { user, calls } = webhooksPage({
      "GET /webhooks": pageOf("webhooks", [
        webhook(),
        webhook({ id: "w2", name: "Off", enabled: false }),
      ]),
      "PATCH /webhooks/w1": webhook({ enabled: false }),
      "PATCH /webhooks/w2": problem(409, "secret_unreadable"),
    })
    await chooseFromMenu(user, "Failed runs", "Disable")
    await waitFor(() => {
      expect(calls("PATCH", "/webhooks/w1")[0]?.body).toEqual({
        enabled: false,
      })
    })
    await chooseFromMenu(user, "Off", "Enable")
    expect(
      await screen.findByText(/signing secret cannot be read/)
    ).toBeInTheDocument()
    expect(calls("PATCH", "/webhooks/w2")[0]?.body).toEqual({ enabled: true })
  })

  it("rotates the secret and shows the new one", async () => {
    const { user, calls } = webhooksPage({
      "POST /webhooks/w1/secret": ok({
        webhook: webhook(),
        secret: "whsec_new",
      }),
    })
    await chooseFromMenu(user, "Failed runs", "Rotate secret")
    const dialog = await screen.findByRole("alertdialog", {
      name: "Rotate the secret of Failed runs?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Rotate secret" })
    )
    expect(await screen.findByText("whsec_new")).toBeInTheDocument()
    expect(calls("POST", "/webhooks/w1/secret")).toHaveLength(1)
  })

  it("skips a stuck event", async () => {
    const { user } = webhooksPage({
      "GET /webhooks": pageOf("webhooks", [
        webhook({ state: "retrying", consecutive_failures: 2 }),
      ]),
      "POST /webhooks/w1/skip": ok({
        skipped: delivery({ outcome: "skipped" }),
      }),
    })
    await chooseFromMenu(user, "Failed runs", "Skip stuck event")
    const dialog = await screen.findByRole("alertdialog", {
      name: "Skip the stuck event of Failed runs?",
    })
    await user.click(within(dialog).getByRole("button", { name: "Skip event" }))
    expect(
      await screen.findByText("Skipped Run failed on Failed runs")
    ).toBeInTheDocument()
  })

  it("keeps the dialog open with the reason when skipping fails", async () => {
    const { user } = webhooksPage({
      "GET /webhooks": pageOf("webhooks", [
        webhook({ state: "retrying", consecutive_failures: 2 }),
      ]),
      "POST /webhooks/w1/skip": problem(409, "nothing_to_skip"),
    })
    await chooseFromMenu(user, "Failed runs", "Skip stuck event")
    const dialog = await screen.findByRole("alertdialog")
    await user.click(within(dialog).getByRole("button", { name: "Skip event" }))
    expect(
      await within(dialog).findByText(/nothing to skip/)
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    })
  })

  it("takes over a webhook someone else owns", async () => {
    const { user, calls } = webhooksPage({
      "GET /webhooks": pageOf("webhooks", [webhook({ owner: grace })]),
      "PATCH /webhooks/w1": webhook(),
    })
    await chooseFromMenu(user, "Failed runs", "Make me the owner")
    const dialog = await screen.findByRole("alertdialog", {
      name: "Make yourself the owner of Failed runs?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Make me the owner" })
    )
    expect(
      await screen.findByText("You now own Failed runs")
    ).toBeInTheDocument()
    expect(calls("PATCH", "/webhooks/w1")[0]?.body).toEqual({ owner: "me" })
  })

  it("does not offer to take over one's own webhook", async () => {
    const { user } = webhooksPage()
    await user.click(
      await screen.findByRole("button", { name: "More for Failed runs" })
    )
    await screen.findByRole("menuitem", { name: "Edit" })
    expect(
      screen.queryByRole("menuitem", { name: "Make me the owner" })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole("menuitem", { name: "Skip stuck event" })
    ).not.toBeInTheDocument()
  })

  it("deletes a webhook after confirming", async () => {
    const { user, calls } = webhooksPage({ "DELETE /webhooks/w1": null })
    await chooseFromMenu(user, "Failed runs", "Delete")
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete Failed runs?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Delete webhook" })
    )
    expect(await screen.findByText("Deleted Failed runs")).toBeInTheDocument()
    expect(calls("DELETE", "/webhooks/w1")).toHaveLength(1)
  })

  it("keeps the dialog open when deleting fails", async () => {
    const { user } = webhooksPage({
      "DELETE /webhooks/w1": problem(500, "internal", "Could not delete"),
    })
    await chooseFromMenu(user, "Failed runs", "Delete")
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Delete webhook" })
    )
    expect(
      await within(dialog).findByText("Could not delete")
    ).toBeInTheDocument()
  })

  it("opens the edit panel from the address", async () => {
    renderApp("/settings?panel=webhook-edit&webhook=w1#webhooks", {
      routes: { "GET /webhooks": pageOf("webhooks", [webhook()]) },
    })
    expect(
      await screen.findByRole("complementary", { name: "Edit Failed runs" })
    ).toBeInTheDocument()
  })
})
