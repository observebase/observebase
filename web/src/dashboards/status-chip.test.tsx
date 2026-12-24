import { useState } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { HealthItem, HealthProblem } from "@/health/health-labels"
import type { VersionMeta } from "@/history/use-version-history"
import { fixture, type Partially } from "@/test/api-fixtures"
import { renderRouted, type AppRoutes } from "@/test/app-router"

import type { LiveStatus } from "./live/use-dashboard-events"
import { StatusChip } from "./status-chip"

function problem(patch: Partial<HealthProblem>): HealthProblem {
  return {
    kind: "query_failed",
    panel_id: null,
    panel_title: null,
    variable: null,
    code: null,
    message: null,
    ...patch,
  }
}

function health(patch: Partially<HealthItem> = {}): HealthItem {
  return fixture(componentSchemas.HealthItem, {
    id: "d1",
    title: "D1",
    can_edit: true,
    state: "failing",
    checked_version: 3,
    checked_at: "2026-12-01T10:00:00Z",
    skipped: null,
    repair: null,
    problems: [],
    ...patch,
  })
}

function meta(version: number, summary: string): VersionMeta {
  return fixture(componentSchemas.VersionMeta, {
    version,
    summary,
    created_at: "2026-12-01T10:00:00Z",
  })
}

const failing = problem({
  panel_id: "p1",
  panel_title: "Latency",
  message: "bad query",
})
const failingToo = problem({
  panel_id: "p3",
  panel_title: "Traffic",
  message: "bad query",
})
const empty = problem({
  kind: "no_data",
  panel_id: "p2",
  panel_title: "Errors",
})

const versions = [
  meta(3, "Renamed Latency"),
  meta(2, "Added Errors"),
  meta(1, "Built"),
]

type Mount = {
  item?: HealthItem | null
  agent?: boolean
  version?: number
  pinned?: boolean
  editing?: boolean
  status?: LiveStatus
  url?: string
}

function routes(item: HealthItem | null, agent: boolean): AppRoutes {
  return {
    "GET /dashboard-health": {
      dashboards: item === null ? [] : [item],
      next_cursor: null,
      summary: null,
      job: { running: false },
    },
    "GET /agent": { available: agent },
    "POST /dashboard-health/repairs": {
      queued: [{ dashboard_id: "d1", request_id: "r1" }],
      skipped: [],
    },
    "GET /dashboards/d1/versions": { versions, next_cursor: null },
  }
}

function chip({
  version = 3,
  pinned = false,
  editing = false,
  status = "live",
}: Mount) {
  return (
    <StatusChip
      dashboardId="d1"
      version={version}
      latest={3}
      current={
        versions.find((each) => each.version === version) ?? meta(version, "")
      }
      pinned={pinned}
      editing={editing}
      status={status}
      back={undefined}
    />
  )
}

function mount(options: Mount = {}) {
  const app = renderRouted(chip(options), {
    routes: routes(options.item ?? null, options.agent ?? true),
    url: options.url ?? "/d/d1",
  })
  return app
}

async function openChip(app: ReturnType<typeof mount>, name: string | RegExp) {
  await app.user.click(await screen.findByRole("button", { name }))
  return screen.findByRole("menu")
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("the status chip", () => {
  it("names the version in words with a live dot when all is fine", async () => {
    mount({ item: health({ state: "healthy" }) })
    const button = await screen.findByRole("button", {
      name: "Version 3. Live. Choose a version",
    })
    expect(within(button).getByText("Version 3")).toHaveClass(
      "group-data-[version=short]/top-row:hidden"
    )
    expect(within(button).getByText("v3")).toHaveClass(
      "hidden group-data-[version=short]/top-row:inline"
    )
    expect(button).toHaveAttribute("data-mark", "live")
    expect(button).not.toHaveAttribute("title")
  })

  it("shows the error icon with the count in its tooltip, never in the row, when queries fail", async () => {
    mount({ item: health({ problems: [failing, failingToo, empty] }) })
    const button = await screen.findByRole("button", {
      name: "Version 3. 2 queries failing. Choose a version",
    })
    await waitFor(() => expect(button).toHaveAttribute("data-mark", "failing"))
    expect(button).toHaveAttribute("title", "2 queries failing")
    expect(within(button).getByText("Version 3")).toBeInTheDocument()
    expect(button).not.toHaveTextContent("failing")
  })

  it("lets failing queries win the mark while reconnecting and names both", async () => {
    mount({ item: health({ problems: [failing] }), status: "reconnecting" })
    const button = await screen.findByRole("button", {
      name: "Version 3. 1 query failing. Reconnecting to live updates. Choose a version",
    })
    expect(button).toHaveAttribute("data-mark", "failing")
    expect(button).toHaveTextContent(/^Reconnecting$/)
  })

  it("announces a lost and a restored connection", async () => {
    function Connection() {
      const [status, setStatus] = useState<LiveStatus>("live")
      return (
        <>
          <button type="button" onClick={() => setStatus("reconnecting")}>
            Lose
          </button>
          <button type="button" onClick={() => setStatus("live")}>
            Restore
          </button>
          {chip({ status })}
        </>
      )
    }
    const app = renderRouted(<Connection />, {
      routes: routes(health({ state: "healthy" }), true),
      url: "/d/d1",
    })
    await screen.findByRole("button", { name: /^Version 3/ })
    await app.user.click(screen.getByRole("button", { name: "Lose" }))
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Reconnecting to live updates"
    )
    expect(
      screen.getByRole("button", { name: /Reconnecting/ })
    ).toHaveAttribute("data-mark", "waiting")
    await app.user.click(screen.getByRole("button", { name: "Restore" }))
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Live updates restored"
    )
  })

  it("outlines an older version and offers Back to latest", async () => {
    const app = mount({ version: 2, pinned: true, url: "/d/d1?version=2" })
    const button = await screen.findByRole("button", {
      name: "Version 2 of 3. Choose a version",
    })
    expect(button).toHaveAttribute("data-mark", "none")
    await app.user.click(screen.getByRole("button", { name: "Back to latest" }))
    await waitFor(() => expect(app.router.state.location.search).toEqual({}))
  })

  it("lists the versions under the status and picks one", async () => {
    const app = mount({ item: health({ state: "healthy" }) })
    const menu = await openChip(app, /^Version 3/)
    expect(within(menu).getByText("Live updates on")).toBeInTheDocument()
    expect(within(menu).getByText("3 saved")).toBeInTheDocument()
    await app.user.click(
      await within(menu).findByRole("menuitemradio", { name: /Added Errors/ })
    )
    await waitFor(() =>
      expect(app.router.state.location.search).toEqual({ version: "2" })
    )
  })

  it("keeps the versions from switching while the layout has changes", async () => {
    const app = mount({ editing: true })
    const menu = await openChip(app, /^Version 3/)
    expect(
      within(menu).getByText(
        "Save or cancel your layout changes to switch versions."
      )
    ).toBeInTheDocument()
    const radio = await within(menu).findByRole("menuitemradio", {
      name: /Added Errors/,
    })
    expect(radio).toHaveAttribute("aria-disabled", "true")
  })

  it("ends with a link to compare versions", async () => {
    const app = mount()
    const menu = await openChip(app, /^Version 3/)
    expect(
      within(menu).getByRole("menuitem", { name: "Compare versions" })
    ).toHaveAttribute("href", "/d/d1/versions")
  })
})

describe("the status chip's health", () => {
  it("says the queries are fine and when they were checked", async () => {
    const app = mount({ item: health({ state: "healthy" }) })
    const menu = await openChip(app, /^Version 3/)
    expect(await within(menu).findByText("Queries OK")).toBeInTheDocument()
    expect(within(menu).getByText(/^Checked/)).toBeInTheDocument()
  })

  it("lists the problems with their panels and repairs them all", async () => {
    const app = mount({ item: health({ problems: [failing, empty] }) })
    const menu = await openChip(app, /1 query failing/)
    expect(within(menu).getByText("Query fails")).toBeInTheDocument()
    expect(within(menu).getByText("Latency")).toBeInTheDocument()
    expect(within(menu).getByText("No data")).toBeInTheDocument()
    await app.user.click(
      within(menu).getByRole("menuitem", { name: "Repair all" })
    )
    await waitFor(() =>
      expect(app.sent("POST", "/dashboard-health/repairs")).toHaveLength(1)
    )
  })

  it("reads the status to a screen reader as the menu's description, without its actions", async () => {
    const app = mount({ item: health({ problems: [failing, empty] }) })
    const menu = await openChip(app, /1 query failing/)
    expect(menu).toHaveAccessibleDescription(/Live updates on/)
    expect(menu).toHaveAccessibleDescription(/Query fails\s*Latency/)
    expect(menu).toHaveAccessibleDescription(/No data\s*Errors/)
    expect(menu).toHaveAccessibleDescription(/Checked/)
    expect(menu).not.toHaveAccessibleDescription(/Repair all/)
  })

  it("stays open on Repair and shows it pending, then queued", async () => {
    let finish = () => {}
    const answered = new Promise<void>((resolve) => {
      finish = resolve
    })
    const app = renderRouted(chip({}), {
      routes: {
        ...routes(null, true),
        "GET /dashboard-health": () => ({
          dashboards: [
            health({
              problems: [failing],
              repair:
                app.sent("POST", "/dashboard-health/repairs").length > 0
                  ? { outcome: "queued" }
                  : null,
            }),
          ],
          next_cursor: null,
          summary: null,
          job: { running: false },
        }),
        "POST /dashboard-health/repairs": async () => {
          await answered
          return {
            queued: [{ dashboard_id: "d1", request_id: "r1" }],
            skipped: [],
          }
        },
      },
      url: "/d/d1",
    })
    const menu = await openChip(app, /1 query failing/)
    await app.user.click(
      await within(menu).findByRole("menuitem", { name: /^Repair/ })
    )
    expect(screen.getByRole("menu")).toBe(menu)
    await waitFor(() =>
      expect(
        within(menu).getByRole("menuitem", { name: /^Repair/ })
      ).toHaveAttribute("aria-busy", "true")
    )
    finish()
    expect(await within(menu).findByText("Repair queued")).toBeInTheDocument()
    expect(screen.getByRole("menu")).toBe(menu)
  })

  it("names every panel of a problem on one line", async () => {
    const app = mount({ item: health({ problems: [failing, failingToo] }) })
    const menu = await openChip(app, /2 queries failing/)
    expect(within(menu).getByText("Latency · Traffic")).toBeInTheDocument()
  })

  it("keeps Repair disabled with the reason when no agent is configured", async () => {
    const app = mount({ item: health({ problems: [failing] }), agent: false })
    const menu = await openChip(app, /1 query failing/)
    const repair = await within(menu).findByRole("menuitem", {
      name: /^Repair/,
    })
    await waitFor(() =>
      expect(repair).toHaveAttribute("title", "No agent is configured")
    )
    expect(repair).toHaveAttribute("aria-disabled", "true")
    expect(repair).toHaveAccessibleDescription("No agent is configured")
  })

  it("passes on why the dashboard cannot be repaired right now", async () => {
    const app = mount({ item: health({ problems: [failing] }), editing: true })
    const menu = await openChip(app, /1 query failing/)
    expect(
      await within(menu).findByRole("menuitem", { name: /^Repair/ })
    ).toHaveAttribute("title", "finish the layout first")
  })

  it.each([
    [
      "an outdated dashboard with no problems",
      health({ state: "outdated", problems: [failing] }),
      /waiting for a recheck/,
    ],
    [
      "a dashboard being repaired",
      health({ problems: [failing], repair: { outcome: "running" } }),
      "Repairing",
    ],
    [
      "an outdated dashboard being repaired",
      health({
        state: "outdated",
        problems: [failing],
        repair: { outcome: "running" },
      }),
      "Repairing",
    ],
    [
      "an outdated dashboard with a remaining problem",
      health({
        state: "outdated",
        problems: [problem({ kind: "duplicate_title" })],
      }),
      "Duplicate title",
    ],
    [
      "a repaired dashboard with a link to its changes",
      health({
        problems: [failing],
        repair: { outcome: "repaired", version: 4 },
      }),
      "See changes",
    ],
    [
      "a failed repair with its error",
      health({
        problems: [failing],
        repair: { outcome: "failed", error: "agent gave up" },
      }),
      "Agent gave up.",
    ],
    [
      "a proposed repair",
      health({ problems: [failing], repair: { outcome: "proposed" } }),
      "Repair proposed",
    ],
  ])("shows %s in its status", async (_name, value, text) => {
    const app = mount({ item: value })
    const menu = await openChip(app, /^(Version 3|Reconnecting)/)
    expect(await within(menu).findByText(text)).toBeInTheDocument()
  })

  it("keeps the chip's dot and shows no health before the check", async () => {
    const app = mount({ item: health({ checked_at: null, problems: [] }) })
    await waitFor(() =>
      expect(app.sent("GET", "/dashboard-health")).toHaveLength(1)
    )
    const menu = await openChip(app, "Version 3. Live. Choose a version")
    expect(within(menu).queryByText("Queries OK")).toBeNull()
    expect(within(menu).queryByText(/^Checked/)).toBeNull()
  })
})
