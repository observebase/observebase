import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { observebaseKeys } from "@/api/keys"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { Toaster } from "@/components/ui/sonner"
import { useCanvasTool } from "@/dashboards/canvas-tools"
import {
  ActionsHost,
  created,
  editor,
  fakeApi,
  problem,
  renderSignedIn,
} from "@/test/signed-in"

import showPanelResult from "@/mcp-panel/fixtures/show-panel-result.json"

import { ObservationPage } from "./observation-page"
import type { Block, Observation } from "./queries"

const actor = {
  kind: "user" as const,
  id: editor.id,
  name: editor.name,
  origin: "web" as const,
  run_id: null,
  client: null,
  label: editor.name,
}

function block(patch: Partially<Block> = {}): Block {
  return fixture(componentSchemas.ObservationBlock, {
    id: "b1",
    observation_id: "o1",
    kind: "text",
    state: "live",
    position: 0,
    width: "full",
    height: null,
    version: 1,
    body: { markdown: "Checkout latency **doubled** after the deploy." },
    created_by: actor,
    agent_text: false,
    allowed_actions: ["update", "remove"],
    ...patch,
  })
}

function observation(patch: Partially<Observation> = {}): Observation {
  return fixture(componentSchemas.Observation, {
    id: "o1",
    folder_id: "f1",
    title: "Checkout slowed down",
    state: "open",
    summary: null,
    from: null,
    to: null,
    thread_id: null,
    run_id: null,
    dashboard_id: null,
    pinned: false,
    can_pin: false,
    message_count: 0,
    created_by: actor,
    allowed_actions: ["update", "move", "delete", "resolve"],
    blocks: [block()],
    ...patch,
  })
}

function envelope(
  patch: Partially<Observation> = {},
  permissions = { comment: true, edit: true, manage: false, create: true }
) {
  return fixture(componentSchemas.ObservationEnvelope, {
    observation: observation(patch),
    folder: { id: "f1", title: "Payments", general: false, personal: false },
    permissions,
  })
}

function routes(extra: Record<string, unknown> = {}) {
  return {
    "GET /observations/o1": envelope(),
    "GET /observations/o1/rcas": { rcas: [] },
    "GET /threads": {
      threads: [],
      messages: [],
      next_cursor: null,
      can_comment: true,
    },
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    ...extra,
  }
}

function page() {
  return (
    <ActionsHost>
      <ObservationPage
        observationId="o1"
        onThreadChange={vi.fn()}
        rca={{ open: false, onOpenChange: vi.fn() }}
      />
    </ActionsHost>
  )
}

const shown = showPanelResult.structuredContent

const panelBlock = block({
  id: "p1",
  kind: "panel",
  body: { panel: { ...shown.panel, datasource: "prom" } },
  allowed_actions: ["update", "remove"],
})

const datasources = {
  datasources: [
    fixture(componentSchemas.DatasourceStatus, {
      uid: "prom",
      type: "prometheus",
      name: "Prometheus",
    }),
  ],
}

function withToaster() {
  return (
    <>
      <Toaster />
      {page()}
    </>
  )
}

function blockRoutes(blocks: Block[], extra: Record<string, unknown> = {}) {
  return routes({
    "GET /observations/o1": envelope({ blocks }),
    "GET /datasources": datasources,
    "GET /blocks/p1/data": componentSchemas.PanelData.parse(shown.data),
    ...extra,
  })
}

async function openPanelMenu(
  user: { click: (element: Element) => Promise<void> },
  title = shown.title
) {
  await user.click(
    await screen.findByRole("button", { name: `Panel menu: ${title}` })
  )
}

class SeenObserver {
  private readonly callback: IntersectionObserverCallback
  constructor(callback: IntersectionObserverCallback) {
    this.callback = callback
  }
  observe(target: Element) {
    this.callback(
      [{ isIntersecting: true, target } as IntersectionObserverEntry],
      this as unknown as IntersectionObserver
    )
  }
  unobserve() {}
  disconnect() {}
}

vi.stubGlobal("IntersectionObserver", SeenObserver)

describe("a panel block", () => {
  it("draws live data and names its datasource and window", async () => {
    const api = fakeApi(blockRoutes([panelBlock]))
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByText("Prometheus, Last hour, live")).toBeVisible()
    await waitFor(() =>
      expect(api.sent("GET", "/blocks/p1/data")).toHaveLength(1)
    )
    expect(api.sent("GET", "/blocks/p1/data")[0]?.search.get("from")).toBe(
      "now-1h"
    )
  })

  it("pins to the window shown and follows the page again", async () => {
    const pinned = block({
      ...panelBlock,
      body: {
        ...panelBlock.body,
        from: "2026-11-25T10:00:00Z",
        to: "2026-11-25T11:00:00Z",
      },
    })
    const api = fakeApi(
      blockRoutes([panelBlock], { "PATCH /blocks/p1": { block: pinned } })
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await openPanelMenu(user)
    await user.click(
      await screen.findByRole("menuitem", { name: "Pin to this window" })
    )
    await waitFor(() => expect(api.sent("PATCH", "/blocks/p1")).toHaveLength(1))
    expect(api.sent("PATCH", "/blocks/p1")[0]?.body).toMatchObject({
      version: 1,
      body: {
        from: expect.any(String) as string,
        to: expect.any(String) as string,
      },
    })
  })

  it("follows the page after being pinned", async () => {
    const pinned = block({
      ...panelBlock,
      body: {
        ...panelBlock.body,
        from: "2026-11-25T10:00:00Z",
        to: "2026-11-25T11:00:00Z",
      },
    })
    const api = fakeApi(
      blockRoutes([pinned], {
        "PATCH /blocks/p1": problem(
          409,
          "invalid_transition",
          "block is not live"
        ),
      })
    )
    const { user } = await renderSignedIn(withToaster(), { url: "/o/o1" })
    expect(await screen.findByText(/, Pinned to /)).toBeVisible()
    await openPanelMenu(user)
    expect(
      screen.queryByRole("menuitem", { name: "Pin to this window" })
    ).toBeNull()
    await user.click(
      await screen.findByRole("menuitem", { name: "Follow the page" })
    )
    expect(await screen.findByText("Block is not live.")).toBeInTheDocument()
    expect(api.sent("PATCH", "/blocks/p1")[0]?.body).toEqual({
      version: 1,
      follow_page: true,
    })
  })

  it("shows a block whose panel cannot be read", async () => {
    fakeApi(
      blockRoutes([
        block({ id: "p1", kind: "panel", body: { panel: "broken" } }),
      ])
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(
      await screen.findByText("This block could not be read.")
    ).toBeVisible()
  })

  it("shows the stored value of a free-entry variable", async () => {
    const withVariable = block({
      ...panelBlock,
      body: {
        panel: {
          ...shown.panel,
          datasource: "prom",
          queries: [{ query: 'up{job="$job"}' }],
        },
        variables: [{ name: "job", type: "textbox", default: "api" }],
      },
    })
    fakeApi(blockRoutes([withVariable]))
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByText("api")).toBeVisible()
  })

  it("keeps the block's actions in the panel's own menu", async () => {
    fakeApi(
      blockRoutes([{ ...panelBlock, allowed_actions: ["update", "remove"] }])
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click(await screen.findByRole("button", { name: /^Panel menu/ }))
    expect(
      await screen.findByRole("menuitem", { name: "Delete block" })
    ).toBeVisible()
    expect(screen.queryByRole("button", { name: /^Actions for / })).toBeNull()
  })

  it("keeps a separate button for a panel that could not be read", async () => {
    fakeApi(
      blockRoutes([
        block({ ...panelBlock, body: {}, allowed_actions: ["remove"] }),
      ])
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(
      await screen.findByRole("button", { name: /^Actions for / })
    ).toBeInTheDocument()
  })

  it("freezes the panel as a snapshot below it", async () => {
    const api = fakeApi(
      blockRoutes([panelBlock], {
        "POST /observations/o1/blocks": created({
          block: block({ id: "s9", kind: "snapshot", position: 1 }),
        }),
      })
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click(await screen.findByRole("button", { name: /^Panel menu/ }))
    await user.click(
      await screen.findByRole("menuitem", { name: "Freeze as snapshot" })
    )
    await waitFor(() =>
      expect(api.sent("POST", "/observations/o1/blocks")[0]?.body).toEqual({
        kind: "snapshot",
        from_block_id: "p1",
        position: 1,
      })
    )
  })

  it("makes a dashboard from the panel", async () => {
    const api = fakeApi(
      blockRoutes([panelBlock], {
        "POST /blocks/p1/dashboard": created(
          fixture(componentSchemas.DashboardWithVersion, {
            dashboard: { id: "d9", title: "Requests" },
          })
        ),
      })
    )
    const { user, router } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click(await screen.findByRole("button", { name: /^Panel menu/ }))
    await user.click(
      await screen.findByRole("menuitem", { name: "Make a dashboard" })
    )
    await waitFor(() =>
      expect(router.state.location.pathname).toMatch(/^\/d\/d9/)
    )
    expect(api.sent("POST", "/blocks/p1/dashboard")).toHaveLength(1)
  })

  it("makes a dashboard from every live panel on the page", async () => {
    fakeApi(
      blockRoutes([panelBlock], {
        "POST /observations/o1/dashboard": problem(
          403,
          "forbidden",
          "no folder to save in"
        ),
      })
    )
    const { user } = await renderSignedIn(withToaster(), { url: "/o/o1" })
    await user.click(
      await screen.findByRole("button", { name: "More actions" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Make a dashboard" })
    )
    expect(await screen.findByText(/no folder to save in/i)).toBeInTheDocument()
  })
})

describe("a snapshot block", () => {
  const snapshot = fixture(componentSchemas.Snapshot, {
    id: "snap1",
    observation_id: "o1",
    panel: { ...shown.panel },
    data: componentSchemas.PanelData.parse(shown.data),
    time_from: "2026-11-25T10:00:00Z",
    time_to: "2026-11-25T11:00:00Z",
  })

  it("draws the frozen data with its window", async () => {
    fakeApi(
      blockRoutes(
        [block({ id: "s1", kind: "snapshot", body: { snapshot_id: "snap1" } })],
        { "GET /snapshots/snap1": snapshot }
      )
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(
      await screen.findByText(
        /^Frozen, 2026-11-25 \d\d:00 to 2026-11-25 \d\d:00/
      )
    ).toBeVisible()
  })

  it.each([
    ["no snapshot id", {}, "This block could not be read."],
    [
      "a snapshot that could not load",
      { snapshot_id: "snap1" },
      /server fell over/i,
    ],
  ])("explains %s", async (_, body, text) => {
    fakeApi(
      blockRoutes([block({ id: "s1", kind: "snapshot", body })], {
        "GET /snapshots/snap1": problem(500, "internal", "server fell over"),
      })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByText(text)).toBeVisible()
  })
})

describe("a run block", () => {
  function run(patch: object) {
    return fixture(componentSchemas.AgentRequest, {
      id: "r1",
      kind: "investigate",
      steps: [],
      allowed_actions: [],
      can_cancel: false,
      created_at: "2026-11-25T10:00:00Z",
      ...patch,
    })
  }

  const runBlock = block({
    id: "rb",
    kind: "run",
    position: 1,
    run_id: "r1",
    created_by: { ...actor, run_id: "r1" },
    body: { run_id: "r1", cites: ["b1", "p1"] },
  })

  it("folds a finished run and cites the blocks it wrote", async () => {
    fakeApi(
      blockRoutes([block(), runBlock, { ...panelBlock, position: 2 }], {
        "GET /runs/r1": {
          request: run({
            state: "succeeded",
            status: "succeeded",
            finished_at: "2026-11-25T10:05:00Z",
          }),
        },
      })
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    const section = await screen.findByRole("region", {
      name: "Observer run",
    })
    expect(within(section).getByText("Observer finished")).toBeVisible()
    await user.click(
      within(section).getByRole("button", { name: "Run details" })
    )
    await user.click(
      within(section).getByRole("button", { name: "Conclusion" })
    )
    expect(screen.getByRole("textbox", { name: "Page" })).toHaveFocus()
    expect(
      within(section).getByRole("button", { name: shown.title })
    ).toBeVisible()
  })

  it("keeps a finished run's header controls clear of the block's own toolbar", async () => {
    fakeApi(
      blockRoutes([runBlock], {
        "GET /runs/r1": {
          request: run({
            state: "failed",
            status: "failed",
            finished_at: "2026-11-25T10:05:00Z",
          }),
        },
      })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    const section = await screen.findByRole("region", {
      name: "Observer run",
    })
    const link = await within(section).findByRole("link", {
      name: "View the run",
    })
    expect(link.parentElement).toHaveClass("pr-16")
  })

  it("shows the answer of a finished run that cites no block", async () => {
    fakeApi(
      blockRoutes([{ ...runBlock, body: { run_id: "r1", cites: [] } }], {
        "GET /runs/r1": {
          request: run({
            state: "succeeded",
            status: "succeeded",
            finished_at: "2026-11-25T10:05:00Z",
          }),
        },
        "GET /runs/r1/answer": fixture(componentSchemas.FindingEnvelope, {
          finding: fixture(componentSchemas.Finding, {
            id: "r1",
            agent_request_id: "r1",
            root_cause: {
              component: "checkout",
              kind: "deploy",
              summary: "Checkout is slow",
            },
            evidence: [],
          }),
        }),
      })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    const section = await screen.findByRole("region", {
      name: "Observer run",
    })
    expect(
      await within(section).findByLabelText("Saved answer")
    ).toHaveTextContent("Checkout is slow")
  })

  it("shows the answer of a run that finishes after the page opened", async () => {
    let state = "running"
    let answered = false
    fakeApi(
      blockRoutes([{ ...runBlock, body: { run_id: "r1", cites: [] } }], {
        "GET /runs/r1": () => ({
          request: run(
            state === "running"
              ? { state: "running", status: "running", finished_at: null }
              : {
                  state: "succeeded",
                  status: "succeeded",
                  finished_at: "2026-11-25T10:05:00Z",
                }
          ),
        }),
        "GET /runs/r1/answer": () =>
          answered
            ? fixture(componentSchemas.FindingEnvelope, {
                finding: fixture(componentSchemas.Finding, {
                  id: "r1",
                  agent_request_id: "r1",
                  root_cause: {
                    component: "checkout",
                    kind: "deploy",
                    summary: "Checkout is slow",
                  },
                  evidence: [],
                }),
              })
            : problem(404, "not_found"),
      })
    )
    const { queryClient } = await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByText("Observer is working")).toBeVisible()
    state = "succeeded"
    answered = true
    await queryClient.invalidateQueries({
      queryKey: observebaseKeys.request("r1"),
    })
    const section = await screen.findByRole("region", {
      name: "Observer run",
    })
    const answer = await within(section).findByLabelText("Saved answer")
    expect(answer).toHaveTextContent("Checkout is slow")
    expect(answer.closest(".rounded-card")).toBe(section)
  })

  it("names the custom agent whose answer a person proposed", async () => {
    fakeApi(
      blockRoutes(
        [
          {
            ...runBlock,
            state: "requested",
            created_by: { ...actor, acting_for: null, agent: null },
            body: { run_id: "r1", cites: [] },
          },
        ],
        {
          "GET /runs/r1": {
            request: run({
              state: "succeeded",
              status: "succeeded",
              finished_at: "2026-11-25T10:05:00Z",
            }),
          },
          "GET /runs/r1/answer": {
            finding: fixture(componentSchemas.Finding, {
              title: "Checkout is slow",
              markdown: "The gateway is slow.",
              agent_request_id: "r1",
              evidence: [],
              actor: {
                ...actor,
                run_id: "r1",
                label: "Checkout watcher",
                agent: {
                  kind: "custom",
                  name: "Checkout watcher",
                  client: null,
                },
              },
            }),
          },
        }
      )
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByText("Checkout watcher finished")).toBeVisible()
    expect(screen.getByText("proposes from their chat")).toBeVisible()
    expect(screen.queryByText("Observer finished")).toBeNull()
  })

  it("shows no answer for a finished run that saved none", async () => {
    fakeApi(
      blockRoutes([{ ...runBlock, body: { run_id: "r1", cites: [] } }], {
        "GET /runs/r1": {
          request: run({
            state: "succeeded",
            status: "succeeded",
            finished_at: "2026-11-25T10:05:00Z",
          }),
        },
        "GET /runs/r1/answer": problem(404, "not_found"),
      })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByText("Observer finished")).toBeVisible()
    expect(screen.queryByLabelText("Saved answer")).toBeNull()
  })

  it("shows the answer it holds when its run cannot be read", async () => {
    fakeApi(
      blockRoutes([{ ...runBlock, body: { run_id: "r1", cites: [] } }], {
        "GET /runs/r1": problem(404, "not_found"),
        "GET /runs/r1/answer": fixture(componentSchemas.FindingEnvelope, {
          finding: fixture(componentSchemas.Finding, {
            id: "r1",
            agent_request_id: "r1",
            root_cause: {
              component: "checkout",
              kind: "deploy",
              summary: "Checkout is slow",
            },
            evidence: [],
          }),
        }),
      })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByLabelText("Saved answer")).toHaveTextContent(
      "Checkout is slow"
    )
    expect(screen.queryByText("This run is no longer available.")).toBeNull()
    expect(screen.queryByRole("region", { name: "Observer run" })).toBeNull()
  })

  it("shows only the answer of one saved without a run of its own", async () => {
    fakeApi(
      blockRoutes([{ ...runBlock, body: { run_id: "r1", cites: [] } }], {
        "GET /runs/r1": {
          request: run({
            state: "succeeded",
            status: "succeeded",
            finished_at: "2026-11-25T10:05:00Z",
          }),
        },
        "GET /runs/r1/answer": fixture(componentSchemas.FindingEnvelope, {
          finding: fixture(componentSchemas.Finding, {
            id: "r1",
            agent_request_id: null,
            root_cause: {
              component: "checkout",
              kind: "deploy",
              summary: "Checkout is slow",
            },
            evidence: [],
          }),
        }),
      })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByLabelText("Saved answer")).toHaveTextContent(
      "Checkout is slow"
    )
    expect(screen.queryByText("Observer finished")).toBeNull()
  })

  it("shows a run that cites blocks without asking for its answer", async () => {
    const api = fakeApi(
      blockRoutes([runBlock], {
        "GET /runs/r1": {
          request: run({
            state: "succeeded",
            status: "succeeded",
            finished_at: "2026-11-25T10:05:00Z",
          }),
        },
      })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByText("Observer finished")).toBeVisible()
    expect(screen.queryByLabelText("Saved answer")).toBeNull()
    expect(api.sent("GET", "/runs/r1/answer")).toHaveLength(0)
  })

  it.each([
    [
      { state: "running", status: "running", finished_at: null },
      "Observer is working",
    ],
    [
      {
        state: "failed",
        status: "failed",
        finished_at: "2026-11-25T10:05:00Z",
        error: "model refused",
      },
      "Observer could not finish",
    ],
    [
      {
        state: "canceled",
        status: "failed",
        finished_at: "2026-11-25T10:05:00Z",
      },
      "Observer stopped",
    ],
  ])("heads a run in state %o", async (patch, heading) => {
    fakeApi(
      blockRoutes([runBlock], { "GET /runs/r1": { request: run(patch) } })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByText(heading)).toBeVisible()
  })

  it.each([
    [
      "a run that is gone",
      problem(404, "not_found"),
      "This run is no longer available.",
    ],
    [
      "a run that could not load",
      problem(500, "internal"),
      "Could not load this run.",
    ],
  ])("explains %s", async (_, answer, text) => {
    fakeApi(blockRoutes([runBlock], { "GET /runs/r1": answer }))
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByText(text)).toBeVisible()
  })

  it("says a run block without a run is unavailable", async () => {
    fakeApi(blockRoutes([block({ ...runBlock, run_id: null, body: {} })]))
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(
      await screen.findByText("This run is no longer available.")
    ).toBeVisible()
  })
})

const commenter = {
  comment: true,
  edit: false,
  manage: false,
  create: false,
}

async function bar() {
  return within(await screen.findByRole("toolbar", { name: "Add to the page" }))
}

describe("suggesting blocks", () => {
  function suggesting(extra: Record<string, unknown> = {}) {
    return routes({
      "GET /observations/o1": envelope(
        { state: "resolved", allowed_actions: [] },
        commenter
      ),
      ...extra,
    })
  }

  it("starts a comment from a block's menu without offering to remove it", async () => {
    fakeApi({
      ...suggesting(),
      "GET /observations/o1": envelope(
        {
          allowed_actions: [],
          blocks: [
            block({
              id: "s1",
              kind: "snapshot",
              body: {},
              allowed_actions: [],
            }),
          ],
        },
        commenter
      ),
    })
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click(
      await screen.findByRole("button", { name: "Block actions" })
    )
    const comment = await screen.findByRole("menuitem", { name: "Comment" })
    expect(screen.queryByRole("menuitem", { name: "Delete block" })).toBeNull()
    fireEvent.click(comment)
    expect(useCanvasTool.getState().draft).toMatchObject({
      ownerId: "s1",
      tool: "comment",
    })
    act(() => useCanvasTool.getState().close())
  })

  it("suggests text and reports a suggestion that failed", async () => {
    let calls = 0
    const api = fakeApi(
      suggesting({
        "POST /observations/o1/blocks": () =>
          ++calls === 1
            ? problem(502, "bad_gateway")
            : created({
                block: block({ id: "b9", position: 1, state: "requested" }),
              }),
      })
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click((await bar()).getByRole("button", { name: "Text" }))
    expect(
      screen.getByText(/A block you suggest waits for an editor/)
    ).toBeVisible()
    await user.type(
      screen.getByRole("textbox", { name: "Suggested text" }),
      "A note"
    )
    await user.keyboard("{Control>}{Enter}{/Control}")
    expect(await screen.findByText(/datasource is unavailable/)).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Suggest" }))
    await waitFor(() =>
      expect(
        screen.queryByRole("textbox", { name: "Suggested text" })
      ).toBeNull()
    )
    expect(api.sent("POST", "/observations/o1/blocks").at(-1)?.body).toEqual({
      kind: "text",
      body: { markdown: "A note" },
    })
  })

  it("keeps the text when closed with Escape, and drops it on Cancel", async () => {
    fakeApi(suggesting())
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    const text = (await bar()).getByRole("button", { name: "Text" })
    await user.click(text)
    await user.type(
      screen.getByRole("textbox", { name: "Suggested text" }),
      "Draft{Escape}"
    )
    await user.click(text)
    expect(screen.getByRole("textbox", { name: "Suggested text" })).toHaveValue(
      "Draft"
    )
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    await user.click(text)
    expect(screen.getByRole("textbox", { name: "Suggested text" })).toHaveValue(
      ""
    )
  })
})

describe("adding blocks", () => {
  it("opens a data page to gather evidence for the observation", async () => {
    fakeApi(blockRoutes([block()]))
    const { user, router } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click((await bar()).getByRole("button", { name: "Logs" }))
    await waitFor(() => expect(router.state.location.pathname).toBe("/logs"))
    expect(router.state.location.search).toEqual({ observation: "o1" })
  })

  it("freezes a chosen panel from the snapshot menu", async () => {
    const api = fakeApi(
      blockRoutes([panelBlock], {
        "POST /observations/o1/blocks": problem(429, "too_many_requests"),
      })
    )
    const { user } = await renderSignedIn(withToaster(), { url: "/o/o1" })
    await user.click((await bar()).getByRole("button", { name: "Panel" }))
    await user.click(await screen.findByRole("menuitem", { name: /^Snapshot/ }))
    fireEvent.click(await screen.findByRole("menuitem", { name: shown.title }))
    expect(
      await screen.findByText("Too many requests right now. Try again shortly.")
    ).toBeInTheDocument()
    expect(api.sent("POST", "/observations/o1/blocks")[0]?.body).toMatchObject({
      kind: "snapshot",
      from_block_id: "p1",
      position: 1,
    })
  })

  it("copies a panel from a dashboard", async () => {
    const api = fakeApi(
      blockRoutes([block()], {
        "GET /dashboards": {
          dashboards: [
            fixture(componentSchemas.DashboardListItem, {
              id: "d1",
              title: "Checkout",
              folder: { id: "f1", title: "Payments" },
            }),
          ],
          next_cursor: null,
          total_count: 1,
        },
        "GET /dashboards/d1": fixture(componentSchemas.DashboardWithVersion, {
          dashboard: { id: "d1", title: "Checkout" },
          version: {
            spec: {
              specVersion: "0",
              title: "Checkout",
              panels: [
                {
                  ...shown.panel,
                  id: "p7",
                  gridPos: { x: 0, y: 0, w: 12, h: 8 },
                },
              ],
            },
          },
        }),
        "POST /observations/o1/blocks": created({
          block: block({ id: "b9", position: 1 }),
        }),
      })
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click((await bar()).getByRole("button", { name: "Panel" }))
    await user.click(
      await screen.findByRole("menuitem", { name: /^From a dashboard/ })
    )
    const picker = await screen.findByRole("complementary", {
      name: "Add a panel",
    })
    await user.click(
      within(picker).getByRole("combobox", { name: "Dashboard" })
    )
    await user.click(await screen.findByRole("option", { name: /Checkout/ }))
    await user.click(
      await within(picker).findByRole("combobox", { name: "Panel" })
    )
    await user.click(
      await screen.findByRole("option", { name: new RegExp(shown.title) })
    )
    await user.click(within(picker).getByRole("button", { name: "Add" }))
    await waitFor(() =>
      expect(api.sent("POST", "/observations/o1/blocks")).toHaveLength(1)
    )
    expect(api.sent("POST", "/observations/o1/blocks")[0]?.body).toMatchObject({
      kind: "panel",
      body: { panel: { title: shown.title } },
    })
  })
})

describe("moving an observation", () => {
  const folders = {
    folders: [
      fixture(componentSchemas.Folder, {
        id: "f1",
        title: "Payments",
        allowed_actions: ["move_into"],
      }),
      fixture(componentSchemas.Folder, {
        id: "f2",
        title: "Incidents",
        allowed_actions: ["move_into"],
      }),
    ],
  }

  it("moves to another folder, explaining why the choice is narrow", async () => {
    let calls = 0
    const api = fakeApi(
      routes({
        "GET /observations/o1": {
          ...envelope(),
          confined: { reason: "run_in_flight" },
        },
        "GET /folders": folders,
        "POST /observations/o1/move": () =>
          ++calls === 1
            ? problem(403, "forbidden", "not allowed there")
            : envelope({ folder_id: "f2" }),
      })
    )
    const { user } = await renderSignedIn(withToaster(), { url: "/o/o1" })
    await user.click(
      await screen.findByRole("button", { name: "More actions" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Move to folder" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Move to folder",
    })
    expect(within(panel).getByText(/has not finished/)).toBeVisible()
    await user.click(within(panel).getByRole("combobox", { name: "Folder" }))
    expect(screen.queryByRole("option", { name: "Payments" })).toBeNull()
    await user.click(await screen.findByRole("option", { name: "Incidents" }))
    await user.click(within(panel).getByRole("button", { name: "Move" }))
    expect(await within(panel).findByText("Not allowed there.")).toBeVisible()
    await user.click(within(panel).getByRole("button", { name: "Move" }))
    expect(await screen.findByText("Moved to Incidents")).toBeInTheDocument()
    expect(api.sent("POST", "/observations/o1/move").at(-1)?.body).toEqual({
      folder_id: "f2",
    })
  })
})

describe("the block editor", () => {
  it("opens a panel block for editing and closes again", async () => {
    fakeApi(blockRoutes([panelBlock]))
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await openPanelMenu(user)
    await user.click(
      await screen.findByRole("menuitem", { name: "Edit panel" })
    )
    expect(
      await screen.findByRole("heading", { name: `Edit ${shown.title}` })
    ).toBeVisible()
    fireEvent.click(screen.getByRole("button", { name: "Close panel editor" }))
    await waitFor(() =>
      expect(
        screen.queryByRole("heading", { name: `Edit ${shown.title}` })
      ).toBeNull()
    )
  })

  it("starts a new query block", async () => {
    fakeApi(blockRoutes([block()]))
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click((await bar()).getByRole("button", { name: "Panel" }))
    await user.click(
      await screen.findByRole("menuitem", { name: /^New query/ })
    )
    expect(
      await screen.findByRole("heading", { name: "New query" })
    ).toBeVisible()
  })
})
