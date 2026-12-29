import { useState } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  appAdmin,
  appProblem,
  appViewer,
  renderRouted,
  type AppRoutes,
} from "@/test/app-router"
import { MoreActions } from "@/components/more-actions"
import { openMenu, pickAction } from "@/test/menus"

import { HealthCell } from "./health-cell"
import type { HealthItem, HealthProblem } from "./health-labels"
import {
  HealthCheckItem,
  ListHealthSummary,
  useListHealth,
} from "./list-health-header"
import { ListHealthProvider } from "./list-health"
import { PanelHealthBadge } from "./panel-health-badge"
import { useRecordView } from "./record-view"
import { usePanelHealth } from "./use-dashboard-health"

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

function item(id: string, patch: Partially<HealthItem> = {}): HealthItem {
  return fixture(componentSchemas.HealthItem, {
    id,
    title: id.toUpperCase(),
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

function healthRoutes(items: HealthItem[], extra: AppRoutes = {}): AppRoutes {
  return {
    "GET /dashboard-health": {
      dashboards: items,
      next_cursor: null,
      summary: null,
      job: { running: false },
    },
    "GET /agent": { available: true },
    "POST /dashboard-health/repairs": {
      queued: [{ dashboard_id: "d1", request_id: "r1" }],
      skipped: [],
    },
    ...extra,
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("HealthCell", () => {
  const items = [
    item("d1", { problems: [failing, failingToo, empty] }),
    item("d2", { state: "healthy" }),
    item("d3", { state: "outdated", problems: [failing] }),
    item("d4", { skipped: "depends_on_viewer", state: "skipped" }),
    item("d5", {
      state: "outdated",
      problems: [problem({ kind: "duplicate_title" })],
      repair: { outcome: "queued" },
    }),
  ]

  function mount(extra: AppRoutes = {}) {
    return renderRouted(
      <ListHealthProvider ids={items.map((value) => value.id)}>
        {items.map((value) => (
          <HealthCell
            key={value.id}
            dashboardId={value.id}
            title={value.title}
          />
        ))}
        <HealthCell dashboardId="missing" title="Missing" />
      </ListHealthProvider>,
      { routes: healthRoutes(items, extra) }
    )
  }

  it("asks for every listed dashboard's health in one request", async () => {
    const app = mount()
    await screen.findByRole("button", { name: /Health of D2/ })
    const [request] = app.sent("GET", "/dashboard-health")
    expect(request?.search.getAll("dashboard_id")).toEqual([
      "d1",
      "d2",
      "d3",
      "d4",
      "d5",
    ])
    expect(request?.search.get("limit")).toBe("5")
  })

  it("summarises each dashboard's state in its label", async () => {
    mount()
    expect(
      await screen.findByRole("button", {
        name: "Health of D1: Query fails and 1 more problem",
      })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "Health of D2: Queries OK" })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "Health of D3: Recheck pending" })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("button", {
        name: "Health of D5: Duplicate title, Recheck pending, Repair queued",
      })
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /D4|Missing/ })).toBeNull()
  })

  it("lists grouped problems and requests a repair", async () => {
    const success = vi.spyOn(toast, "success")
    const app = mount()
    await app.user.click(
      await screen.findByRole("button", { name: /Health of D1/ })
    )
    const dialog = await screen.findByRole("dialog")
    expect(within(dialog).getByText("2 panels")).toBeInTheDocument()
    expect(within(dialog).getByText("Bad query.")).toBeInTheDocument()
    expect(
      within(dialog).getByText("No data in the last 7 days.")
    ).toBeInTheDocument()
    await app.user.click(
      within(dialog).getByRole("button", { name: "Show panels" })
    )
    expect(within(dialog).getByText("Traffic")).toBeVisible()
    await app.user.click(
      within(dialog).getByRole("button", { name: "Hide panels" })
    )

    await app.user.click(within(dialog).getByRole("button", { name: "Repair" }))
    await waitFor(() =>
      expect(success).toHaveBeenCalledWith(
        expect.stringMatching(/^Repair queued/)
      )
    )
    expect(app.sent("POST", "/dashboard-health/repairs")[0]?.body).toEqual({
      dashboard_ids: ["d1"],
    })
  })

  it("reports a refused repair", async () => {
    const failed = vi.spyOn(toast, "error")
    const app = mount({
      "POST /dashboard-health/repairs": appProblem(
        503,
        "agent_unavailable",
        "the agent is down"
      ),
    })
    await app.user.click(
      await screen.findByRole("button", { name: /Health of D1/ })
    )
    await app.user.click(
      within(await screen.findByRole("dialog")).getByRole("button", {
        name: "Repair",
      })
    )
    await waitFor(() =>
      expect(failed).toHaveBeenCalledWith("The agent is down.")
    )
  })

  it("explains a healthy dashboard and a pending recheck", async () => {
    const app = mount()
    await app.user.click(
      await screen.findByRole("button", { name: "Health of D2: Queries OK" })
    )
    expect(await screen.findByText("No problems found")).toBeInTheDocument()
    expect(screen.getByText(/on version 3/)).toBeInTheDocument()
    await app.user.keyboard("{Escape}")
    await app.user.click(
      screen.getByRole("button", { name: "Health of D3: Recheck pending" })
    )
    expect(await screen.findByText(/waiting for a recheck/)).toBeInTheDocument()
    expect(screen.getByText(/before the latest version/)).toBeInTheDocument()
  })
})

describe("PanelHealthBadge", () => {
  it("names the worst problem and lists them all for an editor", async () => {
    const onRepair = vi.fn()
    const value = item("d1", { problems: [failing, empty] })
    const app = renderRouted(
      <PanelHealthBadge
        title="Latency"
        problems={[empty, failing]}
        item={value}
        agentAvailable
        pending={false}
        onRepair={onRepair}
        blockedReason={null}
      />
    )
    await app.user.click(
      await screen.findByRole("button", {
        name: "Latency: Query fails. Bad query.",
      })
    )
    const dialog = await screen.findByRole("dialog")
    expect(within(dialog).getByText("No data")).toBeInTheDocument()
    await app.user.click(within(dialog).getByRole("button", { name: "Repair" }))
    expect(onRepair).toHaveBeenCalledOnce()
  })

  it("offers a viewer no repair and nothing without problems", async () => {
    const value = item("d1", { can_edit: false })
    const props = {
      item: value,
      agentAvailable: true,
      pending: false,
      onRepair: vi.fn(),
      blockedReason: null,
    }
    const app = renderRouted(
      <>
        <PanelHealthBadge
          title="Errors"
          problems={[problem({ kind: "duplicate_title" })]}
          {...props}
        />
        <PanelHealthBadge title="None" problems={[]} {...props} />
      </>
    )
    await app.user.click(
      await screen.findByRole("button", { name: "Errors: Duplicate title." })
    )
    await screen.findByRole("dialog")
    expect(screen.queryByRole("button", { name: "Repair" })).toBeNull()
    expect(screen.queryByRole("button", { name: /^None/ })).toBeNull()
  })
})

function ListHealthHeader({ folderId }: { folderId: string | null }) {
  const health = useListHealth(folderId)
  return (
    <>
      <MoreActions>
        <HealthCheckItem health={health} />
      </MoreActions>
      <ListHealthSummary health={health} />
    </>
  )
}

describe("the dashboards list health check", () => {
  const summary = {
    dashboards: 4,
    failing: 2,
    query_failed: 2,
    variable_failed: 0,
    no_data: 0,
    duplicate_titles: 0,
    unopened: 0,
  }

  it("lets an Admin start a run and shows the summary", async () => {
    const success = vi.spyOn(toast, "success")
    const app = renderRouted(<ListHealthHeader folderId="f1" />, {
      principal: appAdmin,
      routes: {
        "GET /dashboard-health": {
          dashboards: [],
          next_cursor: null,
          summary,
          job: {
            running: false,
            last_finished_at: "2026-12-01T09:00:00Z",
            last_outcome: "failed",
          },
        },
        "POST /dashboard-health/run": undefined,
      },
    })
    expect(await screen.findByText("2 dashboards failing")).toBeInTheDocument()
    expect(screen.getByText("Last run failed")).toBeInTheDocument()
    expect(screen.getByText(/Last checked/)).toBeInTheDocument()
    expect(
      app.sent("GET", "/dashboard-health")[0]?.search.get("folder_id")
    ).toBe("f1")
    await pickAction(app.user, /^Check dashboards now/)
    await waitFor(() =>
      expect(success).toHaveBeenCalledWith("Health run started")
    )
  })

  it("reports a run that could not start", async () => {
    const failed = vi.spyOn(toast, "error")
    const app = renderRouted(<ListHealthHeader folderId={null} />, {
      principal: appAdmin,
      routes: {
        "GET /dashboard-health": {
          dashboards: [],
          next_cursor: null,
          summary: null,
          job: { running: false, last_finished_at: null },
        },
        "POST /dashboard-health/run": appProblem(
          403,
          "forbidden_role",
          "admins only"
        ),
      },
    })
    await screen.findByRole("button", { name: "More actions" })
    expect(screen.queryByRole("status")).toBeNull()
    await pickAction(app.user, /^Check dashboards now/)
    await waitFor(() => expect(failed).toHaveBeenCalledWith("Admins only."))
  })

  it("shows an Admin no summary row while everything is healthy", async () => {
    const { user } = renderRouted(<ListHealthHeader folderId={null} />, {
      principal: appAdmin,
      routes: {
        "GET /dashboard-health": {
          dashboards: [],
          next_cursor: null,
          summary: { ...summary, failing: 0, query_failed: 0 },
          job: { running: false, last_finished_at: "2026-12-01T09:00:00Z" },
        },
      },
    })
    await openMenu(user)
    expect(
      await screen.findByRole("menuitem", { name: /Checked/ })
    ).toBeInTheDocument()
    expect(screen.queryByRole("status")).toBeNull()
  })

  it("shows a running check to everyone, and nothing to a viewer when there is no news", async () => {
    const running = renderRouted(<ListHealthHeader folderId={null} />, {
      principal: appViewer,
      routes: {
        "GET /dashboard-health": {
          dashboards: [],
          next_cursor: null,
          summary: null,
          job: { running: true },
        },
      },
    })
    expect(await screen.findByText("Checking now")).toBeInTheDocument()
    await openMenu(running.user)
    expect(screen.queryByRole("menuitem")).toBeNull()
    running.unmount()

    const quiet = renderRouted(<ListHealthHeader folderId={null} />, {
      principal: appViewer,
      routes: {
        "GET /dashboard-health": {
          dashboards: [],
          next_cursor: null,
          summary: null,
          job: { running: false },
        },
      },
    })
    await waitFor(() =>
      expect(quiet.sent("GET", "/dashboard-health")).toHaveLength(1)
    )
    expect(screen.queryByRole("status")).toBeNull()
  })
})

describe("dashboard hooks", () => {
  function PanelHealthList({ version }: { version: number }) {
    const health = usePanelHealth("d1", version, "busy")
    return (
      <ul>
        {[...health].map(([panel, value]) => (
          <li key={panel}>
            {panel}: {value.problems.length} {value.blockedReason}
          </li>
        ))}
      </ul>
    )
  }

  it("hands each panel of the checked version its problems", async () => {
    renderRouted(<PanelHealthList version={3} />, {
      routes: healthRoutes([
        item("d1", {
          problems: [failing, empty, problem({ kind: "unopened" })],
        }),
      ]),
    })
    expect(await screen.findByText("p1: 1 busy")).toBeInTheDocument()
    expect(screen.getByText("p2: 1 busy")).toBeInTheDocument()
  })

  it("hands no panel problems for another version", async () => {
    const app = renderRouted(<PanelHealthList version={2} />, {
      routes: healthRoutes([item("d1", { problems: [failing] })]),
    })
    await waitFor(() =>
      expect(app.sent("GET", "/dashboard-health")).toHaveLength(1)
    )
    expect(screen.queryByRole("listitem")).toBeNull()
  })

  function Viewed({ id }: { id: string }) {
    useRecordView(id)
    const [renders, setRenders] = useState(0)
    return (
      <button type="button" onClick={() => setRenders(renders + 1)}>
        Rendered {renders}
      </button>
    )
  }

  it("records one view per dashboard opened", async () => {
    const app = renderRouted(<Viewed id="d1" />, {
      routes: { "POST /dashboards/d1/views": undefined },
    })
    await waitFor(() =>
      expect(app.sent("POST", "/dashboards/d1/views")).toHaveLength(1)
    )
    await app.user.click(screen.getByRole("button", { name: "Rendered 0" }))
    expect(
      screen.getByRole("button", { name: "Rendered 1" })
    ).toBeInTheDocument()
    expect(app.sent("POST", "/dashboards/d1/views")).toHaveLength(1)
  })
})
