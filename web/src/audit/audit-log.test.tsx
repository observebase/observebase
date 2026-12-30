import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { EditorView } from "@codemirror/view"
import { toast } from "sonner"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  appAdmin,
  appEditor,
  appProblem,
  renderApp,
  type AppRequest,
  type AppRoutes,
} from "@/test/app-router"

import { FakeStream, refusedStream } from "./stream-fake"
import type { AuditEvent } from "./stream"
import { must } from "@/panels/must"

const ids = {
  first: "0b6a2f4e-7c8d-4e9f-a0b1-c2d3e4f5a601",
  second: "0b6a2f4e-7c8d-4e9f-a0b1-c2d3e4f5a602",
  third: "0b6a2f4e-7c8d-4e9f-a0b1-c2d3e4f5a603",
  live: "0b6a2f4e-7c8d-4e9f-a0b1-c2d3e4f5a604",
}

function event(id: string, patch: Partially<AuditEvent> = {}): AuditEvent {
  return fixture(componentSchemas.AuditEvent, {
    id,
    occurred_at: "2026-12-01T10:00:00Z",
    action: "dashboard.update",
    outcome: "success",
    actor_kind: "user",
    actor_id: "u1",
    actor_name: "Ada",
    origin: "web",
    ...patch,
  })
}

const first = event(ids.first, {
  action: "dashboard.update",
  target_kind: "dashboard",
  target_id: "d1",
  target_name: "API",
  request_id: "req1",
  run_id: "run1",
  data: { panels: 2 },
})
const second = event(ids.second, {
  action: "auth.sign_in",
  outcome: "denied",
  actor_name: "Bob",
  actor_id: "u2",
  reason: "bad password",
})
const third = event(ids.third, {
  action: "datasource.query",
  outcome: "failed",
  origin: "mcp",
  origin_client: "Claude",
})

function eventsPage(events: AuditEvent[], total = events.length) {
  return {
    events,
    next_cursor: null,
    total_count: total,
    form: "kql",
    since: "",
    until: "",
    warnings: [],
  }
}

function manyEvents(count: number): AuditEvent[] {
  return Array.from({ length: count }, (_, index) =>
    event(
      `0b6a2f4e-7c8d-4e9f-a0b1-c2d3e4f5${index.toString(16).padStart(4, "0")}`,
      {
        action: `action.${index}`,
      }
    )
  )
}

const hundredTwenty = manyEvents(120)

function byOffset({ search }: AppRequest) {
  const limit = Number(search.get("limit"))
  const offset = Number(search.get("offset"))
  return eventsPage(
    hundredTwenty.slice(offset, offset + limit),
    hundredTwenty.length
  )
}

function auditRoutes(extra: AppRoutes = {}): AppRoutes {
  return {
    "GET /audit/events": () => eventsPage([first, second, third]),
    "GET /audit/histogram": {
      step_ms: 3_600_000,
      total: 3,
      buckets: [
        { time: "2026-12-01T08:00:00Z", count: 1 },
        { time: "2026-12-01T09:00:00Z", count: 0 },
        { time: "2026-12-01T10:00:00Z", count: 2 },
      ],
      form: "kql",
      since: "",
      until: "",
      warnings: [],
    },
    "GET /audit/facets": ({ search }: AppRequest) => ({
      field: search.get("field"),
      values:
        search.get("field") === "actor_name"
          ? [
              { value: "Ada", count: 2 },
              { value: "Bob", count: 1 },
            ]
          : search.get("field") === "outcome"
            ? []
            : [{ value: "web", count: 3 }],
      form: "kql",
      since: "",
      until: "",
      warnings: [],
    }),
    "GET /audit/fields": {
      fields: [
        {
          name: "actor_name",
          aliases: ["actor"],
          type: "text",
          description: "",
          values: [],
        },
      ],
    },
    [`GET /audit/events/${ids.first}`]: {
      event: first,
      same_request: [first, second],
      same_run: [first],
    },
    [`GET /audit/events/${ids.second}`]: {
      event: second,
      same_request: [],
      same_run: [],
    },
    ...extra,
  }
}

function open(url = "/audit", extra: AppRoutes = {}) {
  return renderApp(url, { principal: appAdmin, routes: auditRoutes(extra) })
}

function search(app: { router: { state: { location: { search: unknown } } } }) {
  return app.router.state.location.search as Record<string, string | undefined>
}

async function typeQuery(text: string) {
  const editor = await screen.findByLabelText(/^Audit query/)
  const view = EditorView.findFromDOM(editor)
  if (view === null) throw new Error("no editor")
  act(() => {
    view.dispatch({
      changes: { from: 0, to: view.state.doc.length, insert: text },
    })
  })
}

async function rows() {
  const grid = await screen.findByRole("grid", { name: "Audit events" })
  return within(grid)
}

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("audit log", () => {
  it("is only for Admins", async () => {
    renderApp("/audit", { principal: appEditor, routes: auditRoutes() })
    expect(
      await screen.findByText("Only Admins can open this page.")
    ).toBeInTheDocument()
  })

  it("lists the last day's events with their histogram and facets", async () => {
    const app = open()
    const table = await rows()
    expect(await table.findByText("dashboard.update")).toBeInTheDocument()
    expect(table.getByText("auth.sign_in")).toBeInTheDocument()
    expect(table.getByText("Denied")).toHaveAttribute("title", "bad password")
    expect(screen.getByText("3 events, per hour")).toBeInTheDocument()
    expect(
      within(screen.getByRole("group", { name: "Actor values" })).getByRole(
        "button",
        { name: "Ada 2" }
      )
    ).toBeInTheDocument()
    expect(
      within(screen.getByRole("group", { name: "Outcome values" })).getByText(
        "None"
      )
    ).toBeInTheDocument()
    const [request] = app.sent("GET", "/audit/events")
    expect(request?.search.get("limit")).toBe("50")
    expect(
      Date.parse(request?.search.get("until") ?? "") -
        Date.parse(request?.search.get("since") ?? "")
    ).toBe(86_400_000)
    await app.user.click(screen.getByRole("button", { name: "More actions" }))
    expect(
      await screen.findByRole("menuitem", { name: "Open in Logs" })
    ).toHaveAttribute(
      "href",
      expect.stringMatching(/^\/logs\/observebase-audit\?from=now-24h&to=now/)
    )
  })

  it("says how many events a facet leaves out", async () => {
    open("/audit", {
      "GET /audit/facets": ({ search }: AppRequest) => ({
        field: search.get("field"),
        values:
          search.get("field") === "actor_name"
            ? [{ value: "Ada", count: 2 }]
            : Array.from({ length: 8 }, (_, index) => ({
                value: `action-${index}`,
                count: index === 0 ? 1 : 0,
              })),
        form: "kql",
        since: "",
        until: "",
        warnings: [],
      }),
    })
    const actor = await screen.findByRole("group", { name: "Actor values" })
    expect(await within(actor).findByText("1 with none")).toBeInTheDocument()
    const action = screen.getByRole("group", { name: "Action values" })
    expect(within(action).getByText("Action (top 8)")).toBeInTheDocument()
    expect(within(action).getByText("+2 more")).toBeInTheDocument()
  })

  it("folds the field values under Filters on a phone", async () => {
    const real = window.matchMedia.bind(window)
    vi.spyOn(window, "matchMedia").mockImplementation((query) =>
      Object.defineProperty(real(query), "matches", {
        value: query.includes("max-width"),
      })
    )
    const { user } = open()
    const summary = await screen.findByText("Filters", { selector: "summary" })
    const fold = must(summary.closest("details") ?? undefined)
    expect(fold).not.toHaveAttribute("open")
    expect(
      within(fold).getByRole("group", { name: "Actor values", hidden: true })
    ).toBeInTheDocument()
    await user.click(summary)
    expect(fold).toHaveAttribute("open")
  })

  it("pages the events by offset and keeps the page in the address", async () => {
    const app = open("/audit", { "GET /audit/events": byOffset })
    const table = await rows()
    expect(await table.findByText("action.0")).toBeInTheDocument()
    expect(screen.getByText("1-50 of 120 audit events")).toBeInTheDocument()
    expect(app.sent("GET", "/audit/events")[0]?.search.get("limit")).toBe("50")
    expect(app.sent("GET", "/audit/events")[0]?.search.get("offset")).toBe("0")

    await app.user.click(screen.getByRole("link", { name: "Page 2" }))
    expect(await table.findByText("action.50")).toBeInTheDocument()
    expect(search(app).page).toBe("2")
    expect(screen.getByText("51-100 of 120 audit events")).toBeInTheDocument()
    const sent = app.sent("GET", "/audit/events")
    expect(sent.at(-1)?.search.get("offset")).toBe("50")
    expect(sent.at(-1)?.search.get("since")).toBe(sent[0]?.search.get("since"))
    expect(sent.at(-1)?.search.get("until")).toBe(sent[0]?.search.get("until"))
    expect(sent.at(-1)?.search.has("cursor")).toBe(false)
  })

  it("moves to the next page from the keyboard", async () => {
    const app = open("/audit", { "GET /audit/events": byOffset })
    const table = await rows()
    await table.findByText("action.0")
    screen.getByRole("link", { name: "Next page" }).focus()
    await app.user.keyboard("{Enter}")
    expect(await table.findByText("action.50")).toBeInTheDocument()
    await waitFor(() => expect(search(app).page).toBe("2"))
    screen.getByRole("link", { name: "Next page" }).focus()
    await app.user.keyboard("{Enter}")
    expect(await table.findByText("action.100")).toBeInTheDocument()
    expect(screen.getByText("101-120 of 120 audit events")).toBeInTheDocument()
  })

  it("changes the page size and returns to the first page", async () => {
    const app = open("/audit?page=2", { "GET /audit/events": byOffset })
    const table = await rows()
    await table.findByText("action.50")
    await app.user.click(
      screen.getByRole("combobox", { name: "Rows per page" })
    )
    await app.user.click(
      await screen.findByRole("option", { name: "100 per page" })
    )
    expect(await table.findByText("action.0")).toBeInTheDocument()
    await waitFor(() => expect(search(app)).toEqual({ page_size: "100" }))
    const last = app.sent("GET", "/audit/events").at(-1)
    expect(last?.search.get("limit")).toBe("100")
    expect(last?.search.get("offset")).toBe("0")
    expect(screen.getByText("1-100 of 120 audit events")).toBeInTheDocument()
  })

  it("says a page past the last has no rows and links to the last page", async () => {
    const app = open("/audit?page=9", { "GET /audit/events": byOffset })
    expect(await screen.findByText("Page 9 has no rows.")).toBeInTheDocument()
    await app.user.click(screen.getByRole("link", { name: "Go to page 3" }))
    expect(await (await rows()).findByText("action.100")).toBeInTheDocument()
    await waitFor(() => expect(search(app).page).toBe("3"))
  })

  it("returns to the first page when the query or range changes", async () => {
    const app = open("/audit?page=2&q=outcome%3Afailed", {
      "GET /audit/events": byOffset,
    })
    const table = await rows()
    await table.findByText("action.50")
    await typeQuery("outcome:denied")
    await app.user.click(screen.getByRole("button", { name: "Search" }))
    await waitFor(() => expect(search(app).q).toBe("outcome:denied"))
    expect(search(app).page).toBeUndefined()
  })

  it("follows live only on the first page", async () => {
    const stream = new FakeStream()
    const app = open("/audit?page=2", {
      "GET /audit/events": byOffset,
      "GET /audit/stream": () => stream.response,
    })
    await (await rows()).findByText("action.50")
    expect(screen.getByRole("button", { name: "Live tail" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
    expect(
      screen.getByRole("button", { name: "Live tail" })
    ).toHaveAccessibleDescription("Live tail works on the first page only")
    await app.user.click(screen.getByRole("link", { name: "Page 1" }))
    await waitFor(() => expect(search(app).page).toBeUndefined())
    await app.user.click(screen.getByRole("button", { name: "Live tail" }))
    act(() => stream.frame("ready", {}))
    await waitFor(() =>
      expect(screen.queryByText("Connecting...")).not.toBeInTheDocument()
    )
    await app.user.click(screen.getByRole("link", { name: "Page 2" }))
    expect(
      await screen.findByText(
        /Live tail stopped because you left the first page/
      )
    ).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Live tail" })).toHaveAttribute(
      "aria-pressed",
      "false"
    )
  })

  it("shows an event's fields and related events beside the table", async () => {
    const app = open()
    const table = await rows()
    await app.user.click(await table.findByText("dashboard.update"))
    await waitFor(() => expect(search(app).event).toBe(ids.first))
    const panel = await screen.findByRole("complementary", {
      name: "dashboard.update",
    })
    expect(
      await within(panel).findByRole("link", { name: "API" })
    ).toHaveAttribute("href", "/d/d1/api")
    expect(within(panel).getByText(/"panels": 2/)).toBeInTheDocument()
    const request = within(panel).getByRole("region", {
      name: "Other events in this request",
    })
    expect(within(request).getByText("auth.sign_in")).toBeInTheDocument()
    expect(
      within(panel).getByText("This run recorded nothing else.")
    ).toBeInTheDocument()

    await app.user.click(
      within(request).getByRole("button", { name: "Show in the table" })
    )
    await waitFor(() => expect(search(app).q).toBe('request_id:"req1"'))
  })

  it("filters to the actor or target of an event", async () => {
    const app = open(`/audit?event=${ids.first}`)
    const panel = await screen.findByRole("complementary", {
      name: "dashboard.update",
    })
    await app.user.click(
      await within(panel).findByRole("button", { name: "Filter to actor Ada" })
    )
    await waitFor(() => expect(search(app).q).toBe('actor_id:"u1"'))
    await app.user.click(
      await within(panel).findByRole("button", { name: "Filter to target API" })
    )
    await waitFor(() => expect(search(app).q).toBe('target:"dashboard/d1"'))
  })

  it("steps between events with the arrow keys and closes the panel", async () => {
    const app = open(`/audit?event=${ids.first}`)
    const panel = await screen.findByRole("complementary", {
      name: "dashboard.update",
    })
    await (await rows()).findByText("auth.sign_in")
    fireEvent.keyDown(
      within(panel).getByRole("heading", { name: "dashboard.update" }),
      { key: "ArrowDown" }
    )
    await waitFor(() => expect(search(app).event).toBe(ids.second))
    expect(
      await screen.findByRole("complementary", { name: "auth.sign_in" })
    ).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Close" }))
    await waitFor(() => expect(search(app).event).toBeUndefined())
  })

  it("reports an event that could not load", async () => {
    open(`/audit?event=${ids.third}`, {
      [`GET /audit/events/${ids.third}`]: appProblem(
        500,
        "internal",
        "storage down"
      ),
    })
    expect(
      await screen.findByText("Could not load this event")
    ).toBeInTheDocument()
  })

  it("adds and removes facet terms in the query", async () => {
    const app = open()
    const actors = within(
      await screen.findByRole("group", { name: "Actor values" })
    )
    await app.user.click(await actors.findByRole("button", { name: "Ada 2" }))
    await waitFor(() => expect(search(app).q).toBe('actor_name:"Ada"'))
    expect(
      await actors.findByRole("button", { name: "Ada 2", pressed: true })
    ).toBeInTheDocument()
    await app.user.click(
      actors.getByRole("button", { name: "Leave out actor Ada" })
    )
    await waitFor(() => expect(search(app).q).toBe('not actor_name:"Ada"'))
  })

  it("leaves facets read-only for a Lucene query", async () => {
    open("/audit?q=lucene%3Aaction%3Aauth*")
    const actors = within(
      await screen.findByRole("group", { name: "Actor values" })
    )
    expect(await actors.findByRole("button", { name: "Ada 2" })).toBeDisabled()
  })

  it("searches a typed query after checking it, and marks the part the server rejected", async () => {
    const app = open("/audit", {
      "GET /audit/events": ({ search: params }: AppRequest) =>
        params.get("q") === "action:"
          ? appProblem(422, "query_invalid", "expected a value")
          : eventsPage([first]),
    })
    await (await rows()).findByText("dashboard.update")
    await typeQuery("action:")
    await app.user.click(screen.getByRole("button", { name: "Search" }))
    const alert = await screen.findByText("expected a value")
    expect(alert.closest("[role=alert]")).toBeInTheDocument()
    expect(search(app).q).toBeUndefined()

    await typeQuery("action:dashboard.update")
    fireEvent.keyDown(screen.getByLabelText(/^Audit query/), {
      key: "Enter",
      ctrlKey: true,
    })
    await waitFor(() => expect(search(app).q).toBe("action:dashboard.update"))
    expect(screen.queryByText("expected a value")).toBeNull()
  })

  it("marks the rejected part of a query from the address and blocks export", async () => {
    const app = open("/audit?q=action%3A%3A", {
      "GET /audit/events": Response.json(
        { code: "query_invalid", error: "unexpected colon", start: 7, end: 8 },
        { status: 422 }
      ),
    })
    const alert = (await screen.findByText("unexpected colon")).closest(
      "[role=alert]"
    ) as HTMLElement
    expect(
      within(alert).getByText(":", { selector: "mark" })
    ).toBeInTheDocument()
    expect(screen.queryByRole("grid")).toBeNull()
    await app.user.click(screen.getByRole("button", { name: "More actions" }))
    expect(
      await screen.findByRole("menuitem", { name: "Export as CSV" })
    ).toHaveAttribute("aria-disabled", "true")
  })

  it("explains an empty last day and a filtered empty", async () => {
    const empty = open("/audit", { "GET /audit/events": eventsPage([]) })
    expect(
      await screen.findByText("No audit events in the last 24 hours.")
    ).toBeInTheDocument()
    empty.unmount()

    const app = open("/audit?q=outcome%3Afailed&from=now-7d", {
      "GET /audit/events": eventsPage([]),
    })
    expect(
      await screen.findByText("No audit events match these filters.")
    ).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Clear filters" }))
    await waitFor(() => expect(search(app)).toEqual({}))
  })

  it("reports a time range it cannot search", async () => {
    open("/audit?from=now&to=now-1h")
    expect(
      await screen.findByText("The time range ends before it starts.")
    ).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Live tail" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
    expect(
      screen.getByRole("button", { name: "Live tail" })
    ).toHaveAccessibleDescription("Live tail needs a time range that ends now")
  })

  it("reports a list that could not load and retries", async () => {
    let fail = true
    const app = open("/audit", {
      "GET /audit/events": () =>
        fail
          ? appProblem(500, "internal", "storage down")
          : eventsPage([first]),
    })
    expect(
      await screen.findByText("Could not load the audit log")
    ).toBeInTheDocument()
    fail = false
    await app.user.click(screen.getByRole("button", { name: "Retry" }))
    expect(
      await (await rows()).findByText("dashboard.update")
    ).toBeInTheDocument()
  })

  const dayOfBuckets = `/audit?from=${Date.parse("2026-12-01T00:00:00Z")}&to=${Date.parse("2026-12-01T12:00:00Z")}`

  it("narrows the range to a histogram bar chosen from the keyboard", async () => {
    const app = open(dayOfBuckets)
    const group = await screen.findByRole("group", {
      name: /Audit events per hour/,
    })
    const bars = within(group).getAllByRole("button")
    expect(bars[2]).toHaveAccessibleName(/2 events$/)
    act(() => must(bars[2]).focus())
    expect(await screen.findByRole("tooltip")).toHaveTextContent("2 events")
    await app.user.keyboard("{Shift>}{ArrowLeft}{/Shift}")
    await app.user.keyboard("{Enter}")
    await waitFor(() =>
      expect(search(app).from).toBe("2026-12-01T09:00:00.000Z")
    )
    expect(search(app).to).toBe("2026-12-01T11:00:00.000Z")
  })

  it("narrows the range to a clicked bar", async () => {
    const app = open(dayOfBuckets)
    const group = await screen.findByRole("group", {
      name: /Audit events per hour/,
    })
    vi.spyOn(group, "getBoundingClientRect").mockReturnValue({
      left: 0,
      width: 300,
    } as DOMRect)
    Object.assign(group, {
      setPointerCapture: () => {},
      hasPointerCapture: () => true,
      releasePointerCapture: () => {},
    })
    fireEvent.pointerDown(group, { button: 0, clientX: 10, pointerId: 1 })
    fireEvent.pointerMove(group, { clientX: 10, pointerId: 1 })
    fireEvent.pointerUp(group, { clientX: 10, pointerId: 1 })
    await waitFor(() =>
      expect(search(app).from).toBe("2026-12-01T08:00:00.000Z")
    )
    fireEvent.pointerDown(group, { button: 2, clientX: 10 })
    fireEvent.pointerCancel(group)
    fireEvent.pointerLeave(group)
  })

  it("exports the window and warns when it is past the row limit", async () => {
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(() => {})
    const success = vi.spyOn(toast, "success")
    const app = open("/audit", {
      "GET /audit/histogram": {
        step_ms: 60_000,
        total: 2_000_000,
        buckets: [],
        form: "kql",
        since: "",
        until: "",
        warnings: [],
      },
    })
    await (await rows()).findByText("dashboard.update")
    await app.user.click(screen.getByRole("button", { name: "More actions" }))
    await app.user.click(
      await screen.findByRole("menuitem", {
        name: "Export as CSV",
      })
    )
    await waitFor(() =>
      expect(success).toHaveBeenCalledWith(
        "Download started: the audit log as CSV."
      )
    )
    expect(click.mock.contexts[0]).toHaveProperty(
      "href",
      expect.stringMatching(/\/api\/v1\/audit\/export\?since=.*&format=csv$/)
    )
    expect(
      screen.getByText("2,000,000 events match; the export stops at 1,000,000.")
    ).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Dismiss" }))
    expect(screen.queryByText(/the export stops at/)).toBeNull()
  })

  it("follows new events live until the stream stops it", async () => {
    const stream = new FakeStream()
    const app = open("/audit", { "GET /audit/stream": () => stream.response })
    const table = await rows()
    await table.findByText("dashboard.update")
    await app.user.click(screen.getByRole("button", { name: "Live tail" }))
    expect(await screen.findByText("Connecting...")).toBeInTheDocument()

    act(() => stream.frame("ready", {}))
    await waitFor(() =>
      expect(screen.queryByText("Connecting...")).not.toBeInTheDocument()
    )
    act(() =>
      stream.frame(
        "audit",
        event(ids.live, { action: "run.started", actor_name: "Cy" }),
        "9"
      )
    )
    expect(await table.findByText("run.started")).toBeInTheDocument()
    expect(await screen.findByText("4 events, per hour")).toBeInTheDocument()
    expect(
      within(screen.getByRole("group", { name: "Actor values" })).getByRole(
        "button",
        { name: "Cy 1" }
      )
    ).toBeInTheDocument()

    act(() => stream.frame("forbidden", {}))
    expect(
      await screen.findByText(
        "Live tail stopped: only Admins can follow the audit log."
      )
    ).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Live tail" })).toHaveAttribute(
      "aria-pressed",
      "false"
    )
  })

  it("puts a live event first in the page's reading order", async () => {
    const stream = new FakeStream()
    const app = open("/audit", { "GET /audit/stream": () => stream.response })
    const table = await rows()
    await table.findByText("dashboard.update")
    await app.user.click(screen.getByRole("button", { name: "Live tail" }))
    act(() => stream.frame("ready", {}))
    act(() =>
      stream.frame("audit", event(ids.live, { action: "run.started" }), "9")
    )
    await table.findByText("run.started")
    const actions = table
      .getAllByText(
        /^(run\.started|dashboard\.update|auth\.sign_in|datasource\.query)$/
      )
      .map((cell) => cell.textContent)
    expect(actions[0]).toBe("run.started")
  })

  it("stops following when the server refuses the stream", async () => {
    const app = open("/audit?q=x", {
      "GET /audit/stream": () => refusedStream(429, "too_many_streams"),
    })
    await (await rows()).findByText("dashboard.update")
    await app.user.click(screen.getByRole("button", { name: "Live tail" }))
    expect(
      await screen.findByText(/already follow 5 audit streams/)
    ).toBeInTheDocument()
    expect(app.sent("GET", "/audit/stream")[0]?.search.get("q")).toBe("x")
  })

  it("stops following when the answer is not an event stream", async () => {
    const app = open("/audit", {
      "GET /audit/stream": () =>
        new Response("<html>", { headers: { "content-type": "text/html" } }),
    })
    await (await rows()).findByText("dashboard.update")
    await app.user.click(screen.getByRole("button", { name: "Live tail" }))
    expect(
      await screen.findByText(/answered with text\/html instead/)
    ).toBeInTheDocument()
  })

  it("reloads the list when the stream cannot resume", async () => {
    const streams = [new FakeStream()]
    let calls = 0
    const app = open("/audit", {
      "GET /audit/stream": () => {
        calls += 1
        if (calls === 2) return refusedStream(400, "cursor_expired")
        const next = new FakeStream()
        streams.push(next)
        return calls === 1 ? must(streams[0]).response : next.response
      },
    })
    await (await rows()).findByText("dashboard.update")
    await app.user.click(screen.getByRole("button", { name: "Live tail" }))
    await waitFor(() => expect(calls).toBe(1))
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await act(async () => {
      must(streams[0]).frame("ready", {}, "5")
      must(streams[0]).end()
      await vi.advanceTimersByTimeAsync(0)
    })
    await act(() => vi.advanceTimersByTimeAsync(3_000))
    await waitFor(() => expect(calls).toBe(3))
    act(() => must(streams.at(-1)).frame("ready", {}))
    expect(await screen.findByText(/Live tail restarted/)).toBeInTheDocument()
  })
})

describe("audit folder pages", () => {
  const folders = [{ id: "f9", title: "Audit", audit: true }]

  it("lists the audit folder's observations", async () => {
    renderApp("/audit/observations", {
      principal: appAdmin,
      routes: { "GET /folders": { folders } },
    })
    expect(
      await screen.findByRole("heading", { name: "Observations", level: 1 })
    ).toBeInTheDocument()
  })

  it("lists the audit folder's dashboards", async () => {
    renderApp("/audit/dashboards", {
      principal: appAdmin,
      routes: { "GET /folders": { folders } },
    })
    expect(
      await screen.findByRole("heading", { name: "Dashboards" })
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(document.title).toBe("Audit dashboards - Observebase")
    )
  })

  it("explains a deleted audit folder", async () => {
    renderApp("/audit/observations", {
      principal: appAdmin,
      routes: { "GET /folders": { folders: [] } },
    })
    expect(
      await screen.findByText("The Audit folder was deleted.")
    ).toBeInTheDocument()
  })

  it("reports folders that could not load", async () => {
    renderApp("/audit/dashboards", {
      principal: appAdmin,
      routes: { "GET /folders": appProblem(500, "internal", "down") },
    })
    expect(
      await screen.findByText("Could not load the Audit folder")
    ).toBeInTheDocument()
  })
})
