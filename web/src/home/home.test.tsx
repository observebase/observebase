import { QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook, screen, waitFor } from "@testing-library/react"
import {
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { InboxItem } from "@/inbox/inbox-item"
import { refreshSession } from "@/lib/auth"
import { fixture, type Partially } from "@/test/api-fixtures"
import { problem, serveApi } from "@/test/api-routes"
import { me, renderAuthed } from "@/test/authed-render"
import { must } from "@/test/must"
import { testQueryClient } from "@/test/render"

import { changeText } from "./change-text"
import { DashboardsSection } from "./dashboards-section"
import {
  forgetHomeChecked,
  homeDashboardHref,
  markHomeChecked,
  useSetHomeDashboard,
} from "./home-dashboard"
import { HomeDashboardNotice } from "./home-dashboard-notice"
import {
  agentMark,
  elapsedText,
  needsYou,
  pickUp,
  runningText,
  workingPlaces,
  workingTarget,
  workingTitle,
  type WorkingRun,
} from "./home-lists"
import { homeRedirect, homeSearch } from "./home-tab"
import { needsYouAction } from "./needs-you-action"
import { listsNoAddedDatasource, listsNoDatasource } from "./no-datasources"
import {
  parseRecent,
  readRecent,
  recordRecent,
  useRecordRecent,
} from "./recent"
import { isEmptySearch, parseHomeQuery, rankResults } from "./search"

const ada = {
  kind: "user" as const,
  id: "u2",
  name: "Ada",
  label: "Ada",
  run_id: null,
}

function inboxItem(partial: Partially<InboxItem>): InboxItem {
  return fixture(componentSchemas.InboxItem, {
    seq: 1,
    type: "thread.mentioned",
    target: { kind: "thread", id: "t1" },
    actor: ada,
    data: {},
    reason: "mention",
    unread: false,
    state: "read",
    target_title: null,
    excerpt: null,
    question: null,
    chat_id: null,
    thread_id: null,
    dashboard_id: null,
    folder_id: null,
    created_at: "2026-12-01T10:00:00Z",
    ...partial,
  })
}

function run(partial: Partial<WorkingRun>): WorkingRun {
  return {
    id: "r1",
    intent: "ask",
    investigation: false,
    state: "running",
    origin: "user",
    created_at: "2026-12-04T10:00:00Z",
    started_at: null,
    mine: false,
    title: null,
    agent: { kind: "builtin", name: "Observer" },
    requested_by: { kind: "user", name: "Ada" },
    dashboard: null,
    observation: null,
    ...partial,
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
  sessionStorage.clear()
})

describe("home helpers", () => {
  it.each([
    ["latency", { q: "latency", tag: [] }],
    ["tag:prod  tag:Prod tag:api slow", { q: "slow", tag: ["prod", "api"] }],
    ["tag:-bad", { q: "tag:-bad", tag: [] }],
    ["tag:prod", { tag: ["prod"] }],
    ["", { tag: [] }],
  ])("parses %j", (text, search) => {
    expect(parseHomeQuery(text)).toEqual(search)
  })

  it("keeps at most ten tags", () => {
    const words = Array.from(
      { length: 12 },
      (_, index) => `tag:t${index}`
    ).join(" ")
    expect(parseHomeQuery(words).tag).toHaveLength(10)
  })

  it("knows an empty search", () => {
    expect(isEmptySearch({ tag: [] })).toBe(true)
    expect(isEmptySearch({ tag: ["a"] })).toBe(false)
    expect(isEmptySearch({ q: "a", tag: [] })).toBe(false)
  })

  it("ranks titles that start with the words first", () => {
    const titles = [
      "The API",
      "Payments",
      "API latency",
      "Rapid",
      "Checkout",
    ].map((title) => ({ title }))
    expect(rankResults(titles, "api").map((item) => item.title)).toEqual([
      "API latency",
      "The API",
      "Rapid",
      "Payments",
      "Checkout",
    ])
    expect(rankResults(titles, undefined)).toEqual(titles)
  })

  it.each([
    ["observe", { tab: "observe" }],
    ["import", {}],
    [undefined, {}],
  ])("keeps only the observe tab in the Home address", (tab, search) => {
    expect(homeSearch(tab)).toEqual(search)
  })

  it.each([
    ["", null],
    ["?tab=observe", null],
    ["?tab=import", "/import"],
    ["?q=x", "/ask?q=x"],
  ])("redirects old Home addresses: %j", (search, to) => {
    expect(homeRedirect(search)).toBe(to)
  })

  it("knows a workspace with no datasource", () => {
    expect(listsNoDatasource(undefined)).toBe(false)
    expect(listsNoDatasource([])).toBe(true)
    expect(listsNoDatasource([{}])).toBe(false)
  })

  it("does not count the built-in audit trail as an added datasource", () => {
    const audit = { uid: "observebase-audit" }
    expect(listsNoAddedDatasource(undefined)).toBe(false)
    expect(listsNoAddedDatasource([])).toBe(true)
    expect(listsNoAddedDatasource([audit])).toBe(true)
    expect(listsNoAddedDatasource([audit, { uid: "prom" }])).toBe(false)
  })

  it.each([
    [{ type: "observation.block_added" }, "u2", "you added a block today"],
    [
      { type: "thread.replied", created_at: "2026-12-03T10:00:00" },
      "u1",
      "Ada wrote in the discussion yesterday",
    ],
    [
      { type: "observation.resolved", created_at: "2026-11-02T10:00:00" },
      "u1",
      "Ada resolved it on Mon, Nov 2",
    ],
    [
      {
        type: "observation.version_restored",
        created_at: "2026-12-04T10:00:00",
      },
      "u1",
      "Ada restored an earlier version today",
    ],
    [
      {
        type: "observation.updated",
        created_at: "nope",
        data: { title: "New", from_title: "Old" },
      },
      "u1",
      "Ada renamed it",
    ],
    [
      {
        type: "observation.updated",
        created_at: "nope",
        data: { title: "Same" },
      },
      "u1",
      "Ada edited it",
    ],
    [{ type: "dashboard.created" }, "u1", null],
  ])("words the latest change %j", (partial, meId, text) => {
    const event = fixture(componentSchemas.ActivityEvent, {
      actor: ada,
      created_at: "2026-12-04T09:00:00",
      ...(partial as Partially<
        typeof componentSchemas.ActivityEvent._zod.output
      >),
    })
    expect(
      changeText(event, meId, new Date("2026-12-04T12:00:00").getTime())
    ).toBe(text)
  })

  it.each([
    [
      { reason: "proposal", target: { kind: "proposal", id: "p" } },
      { kind: "link", label: "Review", to: { to: "/proposals/p" } },
    ],
    [
      { reason: "requested_block", target: { kind: "observation", id: "o" } },
      { kind: "link", label: "Review", to: { to: "/o/o" } },
    ],
    [
      { reason: "reply", target: { kind: "run", id: "r" } },
      { kind: "link", label: "Reply", to: { to: "/c/r" } },
    ],
    [{ reason: "mention" }, null],
    [
      { reason: "repaired", type: "run.succeeded", dashboard_id: "d" },
      { kind: "link", label: "Open", to: { to: "/d/d" } },
    ],
    [
      { reason: "proposal_closed", target: { kind: "proposal", id: "p" } },
      { kind: "link", label: "Open", to: { to: "/proposals/p" } },
    ],
    [
      {
        reason: "access_request",
        target: { kind: "access_request", id: "a" },
        data: { general: true },
      },
      { kind: "link", label: "Change role", to: { to: "/users" } },
    ],
    [
      {
        reason: "access_request",
        target: { kind: "access_request", id: "a" },
        folder_id: "f",
      },
      {
        kind: "link",
        label: "Share",
        to: { to: "/f/f", search: { settings: "1" } },
      },
    ],
    [
      {
        reason: "datasource_access",
        target: { kind: "datasource_access", id: "x" },
      },
      { kind: "decide-access", requestId: "x", name: "this datasource" },
    ],
    [
      {
        reason: "datasource_access",
        target: { kind: "datasource_access", id: "x" },
        target_title: "CH",
      },
      { kind: "decide-access", requestId: "x", name: "CH" },
    ],
    [
      { reason: "run_failed", target: { kind: "run", id: "r" } },
      { kind: "retry", requestId: "r" },
    ],
    [{ reason: "run_failed", target: { kind: "dashboard", id: "d" } }, null],
    [
      {
        reason: "question",
        target: { kind: "run", id: "r" },
        chat_id: "c",
        thread_id: "t",
      },
      { kind: "link", label: "Reply", to: { to: "/chats/c/t/t" } },
    ],
    [
      {
        reason: "custom_agent_wake",
        target: { kind: "custom_agent", id: "a" },
      },
      { kind: "link", label: "Open", to: { to: "/agents/custom/a" } },
    ],
    [
      {
        reason: "custom_agent_finding",
        target: { kind: "custom_agent", id: "a" },
      },
      { kind: "link", label: "Open", to: { to: "/agents/custom/a" } },
    ],
    [{ reason: null }, null],
  ] as const)("offers the next step for %j", (partial, action) => {
    expect(needsYouAction(inboxItem(partial as Partially<InboxItem>))).toEqual(
      action
    )
  })

  it("keeps the first items that need the reader", () => {
    const items = [1, 2, 3, 4].map((seq) =>
      inboxItem({ seq, reason: seq === 2 ? null : "mention" })
    )
    expect(needsYou(items, 2).map((item) => item.seq)).toEqual([1, 3])
  })

  it("merges recent dashboards and observations newest first", () => {
    const entry = (id: string, at: string) => ({ id, title: id, viewed_at: at })
    expect(
      pickUp(
        [entry("d1", "2026-12-01T00:00:00Z")],
        [entry("o1", "2026-12-02T00:00:00Z")],
        5
      ).map((item) => [item.kind, item.id])
    ).toEqual([
      ["observation", "o1"],
      ["dashboard", "d1"],
    ])
  })

  it("describes running work", () => {
    expect(agentMark({ kind: "builtin", name: "Observer" })).not.toEqual(
      agentMark({ kind: "service_account", name: "bot" })
    )
    expect(agentMark({ kind: "a2a", name: "Planner" }).kind).toBe("a2a-agent")
    const onDashboard = run({
      dashboard: { id: "d1", title: "API" },
      observation: { id: "o1", title: "Outage" },
    })
    expect(workingTitle(onDashboard)).toBe("API")
    expect(workingPlaces(onDashboard)).toEqual(["in Outage"])
    expect(workingTarget(onDashboard)).toEqual({
      kind: "dashboard",
      id: "d1",
      title: "API",
    })
    const mine = run({
      mine: true,
      title: "Why slow?",
      dashboard: { id: "d1", title: "API" },
    })
    expect(workingTitle(mine)).toBe("Why slow?")
    expect(workingPlaces(mine)).toEqual(["on API"])
    expect(workingTarget(mine)).toEqual({ kind: "chat", id: "r1" })
    const onObservation = run({ observation: { id: "o1", title: "Outage" } })
    expect(workingTarget(onObservation)).toEqual({
      kind: "observation",
      id: "o1",
    })
    expect(workingTitle(run({}))).toBe("something of yours")
    expect(workingTarget(run({}))).toBeNull()
  })

  it.each([
    [-5, "0 s"],
    [59_000, "59 s"],
    [120_000, "2 min"],
    [3_600_000, "1 h"],
    [5_400_000, "1 h 30 min"],
  ])("shows %i ms as %s", (ms, text) => {
    expect(elapsedText(ms)).toBe(text)
  })

  it("says a run is queued until it starts", () => {
    expect(runningText(run({}), 0)).toBe("Queued")
    expect(
      runningText(
        run({ started_at: "2026-12-04T10:00:00Z" }),
        Date.parse("2026-12-04T10:01:00Z")
      )
    ).toBe("Running, 1 min")
  })
})

describe("recent", () => {
  beforeAll(async () => {
    serveApi({ "GET /auth/session": { authenticated: true, principal: me } })
    await refreshSession()
  })

  it("parses stored entries, dropping bad ones and duplicates", () => {
    const raw = JSON.stringify([
      { id: "a", title: "A", viewed_at: "2026-12-01T00:00:00Z" },
      { id: "a", title: "A again", viewed_at: "2026-12-02T00:00:00Z" },
      { id: "", title: "x", viewed_at: "2026-12-01T00:00:00Z" },
      { id: "b", title: "B", viewed_at: "never" },
    ])
    expect(parseRecent(raw)).toEqual([
      { id: "a", title: "A", viewed_at: "2026-12-01T00:00:00Z" },
    ])
    expect(parseRecent("not json")).toEqual([])
    expect(parseRecent(null)).toEqual([])
  })

  it("records a view first and keeps twenty", () => {
    const list = Array.from({ length: 20 }, (_, index) => ({
      id: `d${index}`,
      title: "",
      viewed_at: "2026-12-01T00:00:00Z",
    }))
    const next = recordRecent(
      list,
      { id: "d5", title: "Five" },
      new Date("2026-12-04T00:00:00Z")
    )
    expect(next[0]).toEqual({
      id: "d5",
      title: "Five",
      viewed_at: "2026-12-04T00:00:00.000Z",
    })
    expect(next).toHaveLength(20)
    expect(next.filter((entry) => entry.id === "d5")).toHaveLength(1)
  })

  it("stores views per signed-in user", () => {
    renderHook(() => useRecordRecent("dashboard", "d1", "Checkout"))
    renderHook(() => useRecordRecent("dashboard", "d2", undefined))
    expect(readRecent("dashboard").map((entry) => entry.id)).toEqual(["d1"])
    expect(localStorage.getItem("observebase-recent-dashboards:u1")).toContain(
      "Checkout"
    )
  })
})

describe("home dashboard", () => {
  beforeEach(() => forgetHomeChecked())

  it("sends a fresh sign-in to the chosen dashboard once", async () => {
    serveApi({
      "GET /me/home-dashboard": {
        status: "ok",
        dashboard: {
          id: "d1",
          title: "API",
          folder_id: "f",
          folder_title: "F",
        },
        set_at: "2026-12-01T00:00:00Z",
      },
    })
    const queryClient = testQueryClient()
    expect(await homeDashboardHref(queryClient, "?tab=observe")).toBeNull()
    expect(await homeDashboardHref(queryClient, "")).toBe("/d/d1")
    expect(await homeDashboardHref(queryClient, "")).toBeNull()
  })

  it.each([
    [{ status: "none", dashboard: null, set_at: null }],
    [problem(500, "internal")],
  ])("stays on Home without a usable choice", async (reply) => {
    serveApi({ "GET /me/home-dashboard": reply })
    expect(await homeDashboardHref(testQueryClient(), "")).toBeNull()
  })

  it("stays on Home after the check was made this session", async () => {
    const api = serveApi({})
    markHomeChecked()
    expect(await homeDashboardHref(testQueryClient(), "")).toBeNull()
    expect(api.sent).toHaveLength(0)
  })

  it("explains an unreadable home dashboard and clears it", async () => {
    const api = serveApi({
      "GET /me/home-dashboard": {
        status: "unreadable",
        dashboard: null,
        set_at: null,
      },
      "DELETE /me/home-dashboard": null,
    })
    const { user } = renderAuthed(<HomeDashboardNotice />)
    expect(await screen.findByText(/can no longer view/)).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Clear it" }))
    await waitFor(() =>
      expect(screen.queryByRole("status")).not.toBeInTheDocument()
    )
    expect(api.calls("DELETE", "/me/home-dashboard")).toHaveLength(1)
  })

  it("sets the home dashboard", async () => {
    const api = serveApi({
      "PUT /me/home-dashboard": { status: "ok", dashboard: null, set_at: null },
    })
    const queryClient = testQueryClient()
    const { result } = renderHook(() => useSetHomeDashboard(), {
      wrapper: ({ children }) => (
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      ),
    })
    await act(() => result.current.mutateAsync("d9"))
    expect(api.calls("PUT", "/me/home-dashboard")[0]?.body).toEqual({
      dashboard_id: "d9",
    })
  })
})

describe("DashboardsSection", () => {
  beforeAll(async () => {
    serveApi({ "GET /auth/session": { authenticated: true, principal: me } })
    await refreshSession()
  })

  const listed = (id: string, title: string) => ({
    id,
    title,
    folder: { id: "f", title: "Payments" },
  })

  it("suggests dashboards to someone with no history and searches by title and tag", async () => {
    const api = serveApi({
      "GET /dashboards": (request: Request) => {
        const search = new URL(request.url).searchParams
        if (search.get("order") === "folder")
          return { dashboards: [listed("d1", "Checkout")] }
        return {
          dashboards: [listed("d2", "The API"), listed("d3", "API latency")],
        }
      },
    })
    const { user, router } = renderAuthed(<DashboardsSection />)
    expect(await screen.findByText("Suggested")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: /Checkout/ })).toHaveAttribute(
      "href",
      "/d/d1/checkout"
    )
    await user.type(
      screen.getByRole("combobox", { name: "Search dashboards" }),
      "tag:prod api"
    )
    const options = await screen.findAllByRole("option")
    expect(options.map((option) => option.textContent)).toEqual([
      "API latencyPayments",
      "The APIPayments",
    ])
    const query = api.calls("GET", "/dashboards").at(-1)?.search ?? ""
    expect(query).toContain("q=api")
    expect(query).toContain("tag=prod")
    await user.click(must(options[0]))
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/d/d3/api-latency")
    )
  })

  it("shows recently viewed dashboards instead of suggestions", async () => {
    localStorage.setItem(
      "observebase-recent-dashboards:u1",
      JSON.stringify([
        { id: "d1", title: "API", viewed_at: "2026-12-03T00:00:00Z" },
      ])
    )
    const api = serveApi({})
    renderAuthed(<DashboardsSection />)
    expect(await screen.findByText("Recently viewed")).toBeInTheDocument()
    expect(api.calls("GET", "/dashboards")).toHaveLength(0)
  })

  it("hides itself in a workspace without dashboards", async () => {
    serveApi({ "GET /dashboards": { dashboards: [] } })
    const { container } = renderAuthed(<DashboardsSection />)
    await waitFor(() => expect(container).toBeEmptyDOMElement())
  })
})
