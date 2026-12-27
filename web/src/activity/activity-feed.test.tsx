import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Annotation } from "@/annotations/queries"
import type { Message, Thread } from "@/comments/thread-queries"
import type { Answer } from "@/answers/queries"
import type { VersionMeta } from "@/history/use-version-history"
import type { ProposalSummary } from "@/proposals/queries"
import type { RequestSummary } from "@/observebase/queries"
import type { Revision } from "@/revisions/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { problem, serveApi, type Routes } from "@/test/api-routes"
import { me, renderAuthed } from "@/test/authed-render"
import { must } from "@/test/must"

import { ActivityFeed } from "./activity-feed"

const today = new Date()
const at = (minutes: number) =>
  new Date(today.getTime() - minutes * 60_000).toISOString()

const specJson = {
  specVersion: "0",
  title: "Checkout",
  panels: [
    {
      id: "p1",
      type: "stat",
      title: "Errors",
      gridPos: { x: 0, y: 0, w: 6, h: 4 },
      datasource: "ch",
      queries: [{ query: "SELECT 1" }],
    },
    {
      id: "p2",
      type: "stat",
      title: "",
      gridPos: { x: 6, y: 0, w: 6, h: 4 },
      datasource: "ch",
      queries: [{ query: "SELECT 2" }],
    },
  ],
}

const author = { kind: "user" as const, id: "u2", name: "Grace" }
const mine = { kind: "user" as const, id: me.id, name: me.name }
const actor = {
  ...author,
  label: "Grace",
  origin: null,
  client: null,
  run_id: null,
}

function dashboard(
  permissions: Partial<{ comment: boolean; edit: boolean }> = {},
  extra: { provisioned?: boolean; managed_by?: "file" | "workspace" } = {}
) {
  return fixture(componentSchemas.DashboardWithVersion, {
    dashboard: {
      id: "d1",
      title: "Checkout",
      folder: { id: "f1", title: "Payments", general: false, personal: false },
      permissions: {
        comment: true,
        edit: true,
        manage: false,
        create: false,
        ...permissions,
      },
      provisioned: extra.provisioned ?? false,
      managed_by: extra.managed_by ?? "workspace",
    },
    version: {
      version: 5,
      spec: specJson,
      unverified: {
        panels: [
          { panel_id: "p1", issues: [{ message: "no data" }] },
          { panel_id: "gone", issues: [] },
        ],
        variables: [],
      },
    },
  })
}

function thread(partial: Partially<Thread>): Thread {
  return fixture(componentSchemas.Thread, {
    id: "t1",
    target: { kind: "dashboard", id: "d1" },
    dashboard_id: "d1",
    unread: false,
    status: "open",
    panel_id: null,
    revision: null,
    agent: null,
    agent_off: false,
    allowed_actions: ["reply", "resolve"],
    anchor: null,
    block_id: null,
    created_at: at(50),
    ...partial,
  })
}

function message(partial: Partially<Message>): Message {
  return fixture(componentSchemas.Message, {
    id: "m1",
    thread_id: "t1",
    body: "Errors look high",
    actor,
    created_at: at(50),
    edited_at: null,
    reply_to: null,
    block_id: null,
    mentions: [],
    ...partial,
  })
}

function revision(partial: Partially<Revision>): Revision {
  return fixture(componentSchemas.Revision, {
    id: "r1",
    dashboard_id: "d1",
    comment_id: null,
    panel_id: null,
    base_version: 3,
    prompt: "Add a latency panel",
    status: "succeeded",
    result_kind: "version",
    result_version: null,
    error: null,
    redacted: false,
    requested_by: author,
    created_at: at(40),
    started_at: at(40),
    finished_at: at(38),
    ...partial,
  })
}

function version(n: number, partial: Partially<VersionMeta> = {}): VersionMeta {
  return fixture(componentSchemas.VersionMeta, {
    version: n,
    summary: `Change ${String(n)}`,
    actor,
    author,
    agent_request_id: null,
    merged_proposal_id: null,
    created_at: at(30 - n),
    ...partial,
  })
}

function proposal(partial: Partially<ProposalSummary>): ProposalSummary {
  return fixture(componentSchemas.ProposalSummary, {
    id: "pr1",
    dashboard_id: "d1",
    state: "open",
    title: "Tidy the layout",
    actor: { ...actor, name: "Lin", label: "Lin" },
    closed_by: null,
    merged_version: null,
    created_at: at(20),
    ...partial,
  })
}

const annotationEntry: Annotation = fixture(componentSchemas.Annotation, {
  id: "a1",
  dashboard_id: "d1",
  panel_id: "p1",
  text: "Deploy 42",
  tags: ["deploy", "api"],
  created_by: null,
  created_by_name: null,
  actor: null,
  created_at: at(10),
})

const finding: Answer = fixture(componentSchemas.Finding, {
  id: "f1",
  created_at: at(5),
})

const importRecord = fixture(componentSchemas.ImportRecord, {
  dashboard_id: "d1",
  created_at: at(60),
  actor,
  created_by: author,
  report: {
    counts: {
      total: 3,
      imported: 1,
      partial: 0,
      placeholder: 0,
      unverified: 2,
    },
    panels: [
      {
        panel_id: "p9",
        title: "Old panel",
        status: "partial",
        reasons: ["Uses a transform"],
      },
    ],
    notes: [],
  },
})

function routes(overrides: Routes = {}): Routes {
  return {
    "GET /dashboards/d1": dashboard(),
    "GET /dashboards/d1/revisions": { revisions: [], next_cursor: null },
    "GET /dashboards/d1/versions": { versions: [], next_cursor: null },
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /imports": { imports: [], next_cursor: null },
    "GET /activity": { activity: [], next_cursor: null },
    "GET /annotations": { annotations: [], next_cursor: null },
    "GET /dashboards/d1/proposals": { proposals: [], next_cursor: null },
    "GET /runs": { requests: [], next_cursor: null, summary: null },
    "GET /threads": {
      threads: [],
      messages: [],
      next_cursor: null,
      can_comment: true,
    },
    "GET /mentionable": { users: [] },
    ...overrides,
  }
}

type FeedProps = Partial<Parameters<typeof ActivityFeed>[0]>

function renderFeed(props: FeedProps = {}) {
  const onScopeChange = vi.fn()
  const onSelectPanel = vi.fn()
  const onOpenDiscussion = vi.fn()
  const onAskToFix = vi.fn()
  const view = renderAuthed(
    <ActivityFeed
      dashboardId="d1"
      pinned={false}
      layoutEditing={false}
      scopePanelId={null}
      onScopeChange={onScopeChange}
      onSelectPanel={onSelectPanel}
      onOpenDiscussion={onOpenDiscussion}
      onAskToFix={onAskToFix}
      back={undefined}
      {...props}
    />,
    { path: "/d/$dashboardId/{-$slug}", url: "/d/d1" }
  )
  return { ...view, onScopeChange, onSelectPanel, onOpenDiscussion, onAskToFix }
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("ActivityFeed", () => {
  it("names the user and the client of an annotation made over MCP", async () => {
    serveApi(
      routes({
        "GET /annotations": {
          annotations: [
            {
              ...annotationEntry,
              created_by: "u1",
              created_by_name: "Ada",
              actor: fixture(componentSchemas.Actor, {
                kind: "user",
                id: "u1",
                name: "Ada",
                label: "Ada",
                origin: "mcp",
                client: "Cursor",
                run_id: null,
                acting_for: { kind: "user", id: "u1", name: "Ada" },
                agent: { kind: "mcp", name: "Cursor", client: "Cursor" },
              }),
            },
          ],
          next_cursor: null,
        },
      })
    )
    renderFeed()
    const list = await screen.findByRole("list", { name: "Activity" })
    await within(list).findByText("Deploy 42")
    expect(
      within(list).getByRole("button", { name: /^Ada\s*,\s*Via Cursor$/ })
    ).toBeInTheDocument()
  })

  it("lists requests, versions, proposals, annotations, findings and the import in time order", async () => {
    serveApi(
      routes({
        "GET /threads": {
          threads: [thread({})],
          messages: [message({})],
          next_cursor: null,
          can_comment: true,
        },
        "GET /dashboards/d1/revisions": {
          revisions: [
            revision({ result_version: 4, panel_id: "p1" }),
            revision({
              id: "r2",
              status: "failed",
              error: "datasource timed out",
              panel_id: "gone",
              created_at: at(39),
            }),
            revision({
              id: "r3",
              status: "succeeded",
              result_kind: "none",
              redacted: true,
              created_at: at(38),
            }),
          ],
          next_cursor: null,
        },
        "GET /dashboards/d1/versions": {
          versions: [
            version(4, { merged_proposal_id: "pr2", agent_request_id: "r1" }),
          ],
          next_cursor: null,
        },
        "GET /dashboards/d1/proposals": ({ url }: Request) =>
          new URL(url).searchParams.get("state") === "merged"
            ? {
                proposals: [
                  proposal({
                    id: "pr2",
                    state: "merged",
                    closed_by: { kind: "user", id: "u1", name: "Ada" },
                  }),
                ],
                next_cursor: null,
              }
            : { proposals: [proposal({})], next_cursor: null },
        "GET /annotations": {
          annotations: [annotationEntry],
          next_cursor: null,
        },
        "GET /activity": {
          activity: [
            fixture(componentSchemas.ActivityEvent, {
              type: "finding.created",
              target: { kind: "finding", id: "row-f1" },
              dashboard_id: "d1",
              data: { agent_request_id: finding.id },
            }),
          ],
          next_cursor: null,
        },
        [`GET /runs/${finding.id}/answer`]: fixture(
          componentSchemas.FindingEnvelope,
          { finding }
        ),
        "GET /imports": {
          imports: [fixture(componentSchemas.ImportMeta, {})],
          next_cursor: null,
        },
        "GET /dashboards/d1/import": importRecord,
      })
    )
    const { onSelectPanel, user } = renderFeed()
    const list = await screen.findByRole("list", { name: "Activity" })
    await within(list).findByText("Deploy 42")
    await within(list).findByText("1 imported, 2 unverified", { exact: false })
    const items = within(list)
      .getAllByRole("listitem")
      .filter((item) => !item.hasAttribute("data-day"))
    expect(items[0]).toHaveTextContent("imported this dashboard from Grafana")
    expect(within(list).queryByText("Errors look high")).not.toBeInTheDocument()
    expect(within(list).getByText("Saved as version 4")).toBeInTheDocument()
    expect(
      within(list).getByText("asked the agent on a removed panel")
    ).toBeInTheDocument()
    expect(
      within(list).getByText(
        "The agent could not finish: datasource timed out."
      )
    ).toBeInTheDocument()
    expect(
      within(list).getByText("Asked in a private chat")
    ).toBeInTheDocument()
    expect(
      within(list).getByText("Finished, nothing changed")
    ).toBeInTheDocument()
    expect(
      within(list).getByText("Proposed by Lin, merged by Ada")
    ).toBeInTheDocument()
    expect(
      within(list).getByRole("link", {
        name: "Agent run details for version 4, opens in a new tab",
      })
    ).toHaveAttribute("href", "/c/r1")
    expect(within(list).getByText("Tidy the layout")).toBeInTheDocument()
    expect(within(list).getByText("deploy, api")).toBeInTheDocument()
    expect(within(list).getByText("Someone")).toBeInTheDocument()
    expect(within(list).getAllByText(/^Took /).length).toBeGreaterThan(0)

    await user.click(
      within(list).getAllByRole("button", { name: "Errors" })[0]!
    )
    expect(onSelectPanel).toHaveBeenCalledWith("p1")

    expect(within(list).getByText("no data")).toBeInTheDocument()
    expect(within(list).getByText("gone")).toBeInTheDocument()
    const report = within(list).getByRole("button", { name: "Show the report" })
    await user.click(report)
    expect(within(list).getByText("Old panel")).toBeVisible()
    expect(within(list).getByText("Uses a transform")).toBeInTheDocument()
    await user.click(
      within(list).getByRole("button", { name: "Hide the report" })
    )
    expect(within(list).queryByText("Old panel")).not.toBeInTheDocument()
  })

  it("asks to fix an unverified panel", async () => {
    serveApi(
      routes({
        "GET /imports": {
          imports: [fixture(componentSchemas.ImportMeta, {})],
          next_cursor: null,
        },
        "GET /dashboards/d1/import": importRecord,
      })
    )
    const { user, onAskToFix } = renderFeed()
    const fix = await screen.findAllByRole("button", {
      name: "Ask the agent to fix",
    })
    await user.click(fix[0]!)
    expect(onAskToFix).toHaveBeenCalledWith("p1", "Errors")
  })

  it("shows only the unverified panels of the panel in scope", async () => {
    serveApi(
      routes({
        "GET /imports": {
          imports: [fixture(componentSchemas.ImportMeta, {})],
          next_cursor: null,
        },
        "GET /dashboards/d1/import": {
          ...importRecord,
          report: {
            ...importRecord.report,
            counts: { ...importRecord.report.counts, unverified: 1 },
          },
        },
        "GET /dashboards/d1": {
          ...dashboard(),
          version: {
            ...dashboard().version,
            unverified: { panels: [], variables: [] },
          },
        },
      })
    )
    renderFeed()
    expect(
      await screen.findByText("No panel is unverified in the latest version.")
    ).toBeInTheDocument()
  })

  it("scopes to a panel", async () => {
    serveApi(routes())
    const { user, onScopeChange } = renderFeed()
    await user.click(await screen.findByRole("combobox", { name: "Panel" }))
    await user.click(
      await screen.findByRole("option", { name: "Untitled panel" })
    )
    expect(onScopeChange).toHaveBeenLastCalledWith("p2")
    await user.click(screen.getByRole("combobox", { name: "Panel" }))
    await user.click(await screen.findByRole("option", { name: "All panels" }))
    expect(onScopeChange).toHaveBeenLastCalledWith(null)
  })

  it("has no comment filter and no composer", async () => {
    serveApi(routes())
    renderFeed()
    expect(await screen.findByText("No activity yet.")).toBeInTheDocument()
    expect(
      screen.queryByRole("combobox", { name: "Show" })
    ).not.toBeInTheDocument()
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument()
  })

  it("leaves comment threads to the Discussion tab and links to the unread ones", async () => {
    serveApi(
      routes({
        "GET /threads": {
          threads: [
            thread({ unread: true }),
            thread({ id: "t2", unread: true, created_at: at(45) }),
            thread({ id: "t3", unread: false, created_at: at(44) }),
          ],
          messages: [
            message({}),
            message({ id: "m2", thread_id: "t2", body: "Also this" }),
          ],
          next_cursor: null,
          can_comment: true,
        },
      })
    )
    const { user, onOpenDiscussion } = renderFeed()
    const link = await screen.findByRole("button", {
      name: "2 new in Discussion",
    })
    expect(screen.queryByText("Errors look high")).not.toBeInTheDocument()
    expect(screen.queryByText("Also this")).not.toBeInTheDocument()
    await user.click(link)
    expect(onOpenDiscussion).toHaveBeenCalledOnce()
  })

  it("shows no Discussion link when no thread is unread", async () => {
    serveApi(
      routes({
        "GET /threads": {
          threads: [thread({})],
          messages: [message({})],
          next_cursor: null,
          can_comment: true,
        },
      })
    )
    renderFeed()
    expect(await screen.findByText("No activity yet.")).toBeInTheDocument()
    expect(screen.queryByText(/new in Discussion/)).not.toBeInTheDocument()
  })

  it("retries when the history cannot load", async () => {
    let fail = true
    serveApi(
      routes({
        "GET /dashboards/d1/versions": () =>
          fail ? problem(500, "internal") : { versions: [], next_cursor: null },
      })
    )
    const { user } = renderFeed()
    const alert = await screen.findByRole("alert", {}, { timeout: 4000 })
    expect(alert).toHaveTextContent("Could not load activity.")
    fail = false
    await user.click(within(alert).getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("No activity yet.")).toBeInTheDocument()
  })

  it("shows more saved answers on request and leaves out one that is gone", async () => {
    const saved = (id: string) =>
      fixture(componentSchemas.ActivityEvent, {
        type: "finding.created",
        target: { kind: "finding", id },
        dashboard_id: "d1",
        data: { agent_request_id: id },
        created_at: at(5),
      })
    const answered = (id: string, summary: string) =>
      fixture(componentSchemas.FindingEnvelope, {
        finding: {
          ...finding,
          id,
          root_cause: { component: "checkout", kind: "deploy", summary },
          created_at: at(5),
        },
      })
    serveApi(
      routes({
        "GET /activity": ({ url }: Request) =>
          new URL(url).searchParams.get("cursor") === null
            ? { activity: [saved("a1")], next_cursor: "c2" }
            : { activity: [saved("a2"), saved("a3")], next_cursor: null },
        "GET /runs/a1/answer": answered("a1", "First cause"),
        "GET /runs/a2/answer": problem(404, "not_found"),
        "GET /runs/a3/answer": answered("a3", "Third cause"),
      })
    )
    const { user } = renderFeed()
    const list = await screen.findByRole("list", { name: "Activity" })
    expect(await within(list).findByText("First cause")).toBeInTheDocument()
    expect(within(list).queryByText("Third cause")).not.toBeInTheDocument()
    await user.click(await screen.findByRole("button", { name: "Show more" }))
    expect(await within(list).findByText("Third cause")).toBeInTheDocument()
    expect(within(list).getByText("First cause")).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Show more" })
    ).not.toBeInTheDocument()
  })

  it("shows no answer older than the newest version page edge until Show more", async () => {
    const answered = (id: string, minutes: number) => ({
      row: fixture(componentSchemas.ActivityEvent, {
        type: "finding.created",
        target: { kind: "finding", id },
        dashboard_id: "d1",
        data: { agent_request_id: id },
        created_at: at(minutes),
      }),
      answer: fixture(componentSchemas.FindingEnvelope, {
        finding: {
          ...finding,
          id,
          root_cause: {
            component: "checkout",
            kind: "deploy",
            summary: `Cause of ${id}`,
          },
          created_at: at(minutes),
        },
      }),
    })
    const [a1, a2, a3] = [
      answered("a1", 5),
      answered("a2", 15),
      answered("a3", 100),
    ] as const
    serveApi(
      routes({
        "GET /dashboards/d1/versions": ({ url }: Request) =>
          new URL(url).searchParams.get("cursor") === null
            ? {
                versions: [
                  version(5, { created_at: at(10) }),
                  version(4, { created_at: at(20) }),
                ],
                next_cursor: "c2",
              }
            : {
                versions: [version(3, { created_at: at(200) })],
                next_cursor: null,
              },
        "GET /activity": {
          activity: [a1.row, a2.row, a3.row],
          next_cursor: null,
        },
        "GET /runs/a1/answer": a1.answer,
        "GET /runs/a2/answer": a2.answer,
        "GET /runs/a3/answer": a3.answer,
      })
    )
    const { user } = renderFeed()
    const list = await screen.findByRole("list", { name: "Activity" })
    expect(await within(list).findByText("Cause of a2")).toBeInTheDocument()
    expect(within(list).getByText("Cause of a1")).toBeInTheDocument()
    expect(within(list).queryByText("Cause of a3")).not.toBeInTheDocument()
    await user.click(await screen.findByRole("button", { name: "Show more" }))
    expect(await within(list).findByText("Cause of a3")).toBeInTheDocument()
    expect(within(list).getByText("Version 3")).toBeInTheDocument()
  })

  it("loads older versions on request and reports a failure", async () => {
    let older = "ok"
    const { calls } = serveApi(
      routes({
        "GET /dashboards/d1/versions": ({ url }: Request) => {
          const cursor = new URL(url).searchParams.get("cursor")
          if (cursor === null) {
            return { versions: [version(5)], next_cursor: "c2" }
          }
          if (older === "fail") return problem(500, "internal", "Server broke")
          return { versions: [version(4)], next_cursor: "c3" }
        },
      })
    )
    const { user } = renderFeed()
    const load = await screen.findByRole("button", {
      name: "Show more",
    })
    await user.click(load)
    const link = await screen.findByText("Version 4")
    await waitFor(() => expect(link.closest("a")).toHaveFocus())
    older = "fail"
    await user.click(load)
    expect(
      await screen.findByText(/Could not load more activity/)
    ).toBeInTheDocument()
    expect(calls("GET", "/dashboards/d1/versions").length).toBeGreaterThan(2)
  })
})

describe("running requests", () => {
  function request(partial: Partially<RequestSummary>): RequestSummary {
    return fixture(componentSchemas.RequestSummary, {
      id: "i1",
      kind: "investigate",
      status: "running",
      state: "running",
      dashboard_id: "d1",
      panel_id: null,
      created_at: at(3),
      started_at: at(3),
      requested_by: mine,
      ...partial,
    })
  }

  function detail(partial: object) {
    return {
      request: fixture(componentSchemas.AgentRequest, {
        id: "i1",
        status: "running",
        state: "running",
        prompt: "Why are errors high?",
        redacted: false,
        requested_by: mine,
        build: null,
        chat_id: "chat1",
        steps: [],
        live_text: null,
        started_at: at(3),
        allowed_actions: ["cancel"],
        ...partial,
      }),
    }
  }

  it.each([
    [{}, "Starting"],
    [
      {
        steps: [
          fixture(componentSchemas.AgentStep, {
            attempt: 1,
            at: at(2),
            phase: "query",
            message: "Querying errors",
          }),
        ],
      },
      "Querying errors, step 1",
    ],
  ])("shows the agent's progress", async (partial, text) => {
    serveApi(
      routes({
        "GET /runs": {
          requests: [request({})],
          next_cursor: null,
          summary: null,
        },
        "GET /runs/i1": detail(partial),
      })
    )
    renderFeed()
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(screen.getByText("is working on it")).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: /of the running agent request/ })
    ).toHaveAttribute("href", "/c/i1")
  })

  it("names the custom agent that is working and shows its mark", async () => {
    serveApi(
      routes({
        "GET /runs": {
          requests: [request({})],
          next_cursor: null,
          summary: null,
        },
        "GET /runs/i1": detail({
          scope: { custom_agent: { id: "ca1", name: "Checkout watcher" } },
        }),
      })
    )
    renderFeed()
    const entry = must(
      (await screen.findByText("Checkout watcher")).closest("li")
    ) as HTMLElement
    expect(entry).toHaveTextContent("is working on it")
    expect(entry.querySelector(".lucide-bot")).not.toBeNull()
    expect(within(entry).queryByText("Observer")).toBeNull()
  })

  it("opens the chat of the requester's own build", async () => {
    serveApi(
      routes({
        "GET /dashboards/d1/revisions": {
          revisions: [
            revision({ id: "i1", status: "queued", requested_by: mine }),
          ],
          next_cursor: null,
        },
        "GET /runs/i1": detail({
          status: "queued",
          state: "queued",
          queue_position: 2,
          build: fixture(componentSchemas.AgentBuildProgress, {}),
        }),
      })
    )
    const { user, router } = renderFeed()
    const open = await screen.findByRole("link", { name: "Open chat" })
    expect(screen.getByText("Sent to the agent")).toBeInTheDocument()
    await user.click(open)
    expect(router.state.location.search).toMatchObject({
      tab: "chat",
      chat: "chat1",
    })
  })

  it("puts the reader's own request on the right, and nobody else's", async () => {
    serveApi(
      routes({
        "GET /dashboards/d1/revisions": {
          revisions: [
            revision({ id: "r1", prompt: "Mine", requested_by: mine }),
            revision({ id: "r2", prompt: "From Grace" }),
            revision({
              id: "r3",
              prompt: "From my client",
              requested_by: mine,
              origin: "mcp",
            }),
          ],
          next_cursor: null,
        },
      })
    )
    renderFeed()
    const own = (text: string) => screen.getByText(text).closest("[data-own]")
    await screen.findByText("Mine")
    expect(own("Mine")).toHaveTextContent("asked the agent")
    expect(own("From Grace")).toBeNull()
    expect(own("From my client")).toBeNull()
  })

  it("links a request that ended in a proposal to it", async () => {
    serveApi(
      routes({
        "GET /dashboards/d1/revisions": {
          revisions: [revision({ result_kind: "proposal" })],
          next_cursor: null,
        },
        "GET /dashboards/d1/proposals": ({ url }: Request) =>
          new URL(url).searchParams.get("run_id") === "r1"
            ? {
                proposals: [proposal({ state: "merged", merged_version: 6 })],
                next_cursor: null,
              }
            : { proposals: [], next_cursor: null },
      })
    )
    renderFeed()
    const link = await screen.findByText("Proposal merged as version 6")
    expect(link.closest("a")).toHaveAttribute("href", "/proposals/pr1")
  })
})
