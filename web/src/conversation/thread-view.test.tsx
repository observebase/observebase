import { screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Message, ThreadWithMessages } from "@/comments/thread-queries"
import type { Answer } from "@/answers/queries"
import showPanelResult from "@/mcp-panel/fixtures/show-panel-result.json"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { created, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import type { AgentGate } from "./delivery"
import { useRevisionsAsked } from "./revisions-asked"
import { ThreadAnswer } from "./thread-answer"
import { ThreadView } from "./thread-view"
import { pageOf } from "@/test/paged"
import { observerActor, runQuestion } from "@/test/run-question"

const at = "2026-11-25T14:00:00Z"
const target = "dashboard:d1"
const allowed: AgentGate = { kind: "allowed" }

const evidence = {
  ...showPanelResult.structuredContent.panel,
  id: "E1",
  title: "Checkout errors",
}

function actor(patch: Partially<Message["actor"]> = {}) {
  return fixture(componentSchemas.Actor, {
    kind: "user",
    id: "u1",
    name: "Ada",
    origin: "web",
    client: null,
    run_id: null,
    label: "Ada",
    ...patch,
  })
}

function message(patch: Partially<Message> = {}): Message {
  return fixture(componentSchemas.Message, {
    id: "m1",
    thread_id: "t1",
    body: "Why is checkout slow?",
    actor: actor(),
    created_at: at,
    updated_at: at,
    edited_at: null,
    mentions: [],
    can_edit: false,
    can_delete: false,
    block_id: null,
    reply_to: null,
    ...patch,
  })
}

function finding(patch: Partially<Answer> = {}): Answer {
  return fixture(componentSchemas.Finding, {
    id: "f1",
    agent_request_id: "r1",
    observation_id: null,
    title: "Checkout errors",
    markdown: "Checkout fails since the deploy.",
    from: "2026-11-25T14:00:00Z",
    to: "2026-11-25T15:00:00Z",
    suggested_change: null,
    ...patch,
  })
}

function entry(
  messages: Message[],
  patch: Partially<ThreadWithMessages["thread"]> = {}
): ThreadWithMessages {
  return {
    thread: fixture(componentSchemas.Thread, {
      id: "t1",
      target: { kind: "dashboard", id: "d1" },
      dashboard_id: "d1",
      panel_id: null,
      status: "open",
      allowed_actions: ["reply", "resolve"],
      unread: false,
      resolved_actor: null,
      resolved_by_version: null,
      agent: { kind: "builtin", state: "following", id: null, asking: false },
      agent_off: false,
      ...patch,
    }),
    messages,
  }
}

function request(patch: Partially<ObservebaseRequest> = {}) {
  return {
    request: fixture(componentSchemas.AgentRequest, {
      id: "r2",
      title: "Looking at checkout",
      status: "running",
      state: "running",
      can_cancel: true,
      steps: [],
      usage: null,
      trigger: "user",
      ...patch,
    }),
  }
}

const reply = message({
  id: "m2",
  body: "It is the deploy.",
  actor: actor({ id: "u2", name: "Grace", label: "Grace" }),
})

function view(
  thread: ThreadWithMessages,
  props: {
    gate?: AgentGate
    onReplyHere?: () => void
    panelTitle?: string
  } = {}
) {
  return renderSignedIn(
    <ThreadView
      entry={thread}
      target={target}
      panelTitle={props.panelTitle ?? null}
      gate={props.gate ?? allowed}
      clientName="Claude"
      onReplyHere={props.onReplyHere ?? (() => undefined)}
    />
  )
}

beforeEach(() => {
  useRevisionsAsked.setState({ findingIds: new Set() })
})

describe("ThreadView", () => {
  it("shows the question and replies and resolves the thread", async () => {
    const resolved = entry([message(), reply], { status: "resolved" }).thread
    const api = fakeApi({ "POST /threads/t1/resolve": { thread: resolved } })
    const onReplyHere = vi.fn()
    const { user } = await view(entry([message(), reply]), { onReplyHere })

    expect(screen.getByText("Why is checkout slow?")).toBeVisible()
    expect(screen.getByText("It is the deploy.")).toBeInTheDocument()
    expect(screen.getByText("Open")).toBeVisible()

    await user.click(screen.getByRole("button", { name: "Reply" }))
    expect(onReplyHere).toHaveBeenCalledOnce()

    await user.click(screen.getByRole("button", { name: "Resolve" }))
    await waitFor(() =>
      expect(api.sent("POST", "/threads/t1/resolve")).toHaveLength(1)
    )
  })

  it("shows a question of the agent as a card, with the run waiting above it", async () => {
    const question = runQuestion({ run_id: "r2" })
    fakeApi({
      "GET /runs/r2": request({ state: "input_required", question }),
    })
    await view(
      entry([
        message({
          run: { id: "r2", status: "running", assigned_kind: "builtin" },
        }),
        message({
          id: "m2",
          body: "Which one? Answered by nobody",
          actor: { ...observerActor, run_id: "r2" },
          question,
        }),
      ])
    )
    expect(
      await screen.findByRole("group", { name: "Observer asks Waiting on you" })
    ).toBeVisible()
    expect(
      await screen.findByText(/^Observer is waiting for an answer/)
    ).toBeVisible()
    expect(screen.queryByText("Which one? Answered by nobody")).toBeNull()
  })

  it("puts the reader's own messages on the right, and nobody else's", async () => {
    fakeApi({})
    const mine = message({ id: "m3", body: "Rolling it back.", can_edit: true })
    await view(entry([message(), reply, mine]))
    const own = (text: string) => screen.getByText(text).closest("[data-own]")
    expect(own("Why is checkout slow?")).not.toBeNull()
    expect(own("Rolling it back.")).not.toBeNull()
    expect(own("It is the deploy.")).toBeNull()
    expect(
      screen.getByRole("button", { name: "Comment actions" })
    ).toBeInTheDocument()
  })

  it("keeps a thread that someone else started on the left", async () => {
    fakeApi({})
    await view(entry([reply, message()]))
    const own = (text: string) => screen.getByText(text).closest("[data-own]")
    expect(own("It is the deploy.")).toBeNull()
    expect(own("Why is checkout slow?")).not.toBeNull()
  })

  it("folds a resolved thread to its reply count until it is shown", async () => {
    const reopened = entry([message(), reply]).thread
    const api = fakeApi({ "POST /threads/t1/reopen": { thread: reopened } })
    const onReplyHere = vi.fn()
    const { user } = await view(
      entry([message(), reply], {
        status: "resolved",
        allowed_actions: ["reply", "reopen"],
        resolved_by_version: 4,
      }),
      { onReplyHere }
    )

    expect(screen.getByText("Resolved by version 4")).toBeVisible()
    expect(screen.getByText("1 reply")).toBeVisible()
    expect(screen.queryByText("It is the deploy.")).toBeNull()

    await user.click(screen.getByRole("button", { name: "Show thread" }))
    expect(screen.getByText("It is the deploy.")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Hide thread" }))
    expect(screen.getByRole("button", { name: "Show thread" })).toHaveAttribute(
      "aria-expanded",
      "false"
    )

    await user.click(screen.getByRole("button", { name: "Reply" }))
    expect(onReplyHere).toHaveBeenCalledOnce()
    expect(screen.getByRole("button", { name: "Hide thread" })).toBeVisible()

    await user.click(screen.getByRole("button", { name: "Reopen" }))
    await waitFor(() =>
      expect(api.sent("POST", "/threads/t1/reopen")).toHaveLength(1)
    )
  })

  it("marks an unread thread read once when it is touched", async () => {
    const api = fakeApi({ "POST /threads/t1/read": undefined })
    const { user } = await view(entry([message()], { unread: true }))
    await user.click(screen.getByText("Why is checkout slow?"))
    await waitFor(() =>
      expect(api.sent("POST", "/threads/t1/read")).toHaveLength(1)
    )
  })

  it("names the panel a thread sits on", async () => {
    fakeApi({})
    await view(entry([message()], { panel_id: "p1" }), { panelTitle: "Errors" })
    expect(screen.getByText("Errors")).toBeInTheDocument()
  })

  it("says the thread waits for a client without a model", async () => {
    fakeApi({})
    await view(entry([message()]), { gate: { kind: "no-model" } })
    expect(screen.getByText("Open, waiting for Claude")).toBeVisible()
  })

  it("follows the built-in agent's unanswered run and can stop it", async () => {
    const api = fakeApi({
      "GET /runs/r2": request({
        usage: fixture(componentSchemas.AgentUsage, { stage: "test" }),
        steps: [
          fixture(componentSchemas.AgentStep, { status: "ok" }),
          fixture(componentSchemas.AgentStep, { status: "error" }),
        ],
      }),
      "POST /runs/r2/cancel": request({ state: "canceling" }),
    })
    const { user } = await view(
      entry([
        message({
          run: { id: "r2", status: "running", assigned_kind: "builtin" },
        }),
      ])
    )

    expect(await screen.findByText("Looking at checkout")).toBeInTheDocument()
    expect(
      screen.getByRole("img", { name: "Steps: 2 steps, working on the next" })
    ).toBeInTheDocument()
    expect(screen.getByRole("status")).toHaveTextContent(
      "Observer is working on it · View the run"
    )
    expect(screen.getByRole("link", { name: "View the run" })).toHaveAttribute(
      "href",
      "/c/r2"
    )
    await user.click(screen.getByRole("button", { name: "Stop" }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r2/cancel")).toHaveLength(1)
    )
  })

  it("says a connected agent was asked without reading its run", async () => {
    const api = fakeApi({})
    await view(
      entry([
        message({
          run: { id: "r2", status: "running", assigned_kind: "mcp" },
          mentions: [
            fixture(componentSchemas.Mention, {
              kind: "mcp",
              id: "g1",
              name: "Claude",
            }),
          ],
        }),
      ])
    )
    expect(screen.getByRole("status")).toHaveTextContent("Claude was asked")
    expect(api.requests).toEqual([])
  })

  it("renders an agent reply as its answer, with the run behind it", async () => {
    const api = fakeApi({
      "GET /runs/r1": request({
        id: "r1",
        status: "succeeded",
        state: "succeeded",
        can_cancel: false,
        steps: [fixture(componentSchemas.AgentStep, {})],
        started_at: "2026-11-25T14:00:00Z",
        finished_at: "2026-11-25T14:00:04Z",
      }),
      "GET /datasources": pageOf("datasources", []),
      "GET /runs/f1/answer/panels/E1/data":
        showPanelResult.structuredContent.data,
    })
    const { user } = await view(
      entry([
        message(),
        message({
          id: "m2",
          body: "Answered.",
          actor: actor({ run_id: "r1", label: "Observer" }),
          answer: {
            finding: finding({
              evidence: [evidence],
              claims: [
                {
                  text: "Errors rose after the deploy.",
                  figures: [],
                  evidence: ["E1"],
                  inferred: false,
                },
                {
                  text: "It may be the cache.",
                  figures: [],
                  evidence: [],
                  inferred: true,
                },
              ],
            }),
            can_save: true,
            run: null,
          },
        }),
      ])
    )

    expect(screen.queryByText("Answered.")).toBeNull()
    expect(screen.getByText("Errors rose after the deploy.")).toBeVisible()
    expect(screen.getByText("Inferred")).toBeVisible()
    expect(await screen.findByText("1 step · 4s")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Open chat" })).toHaveAttribute(
      "href",
      "/c/r1"
    )
    expect(
      screen.getByRole("button", { name: "Create observation" })
    ).toBeVisible()

    await waitFor(() =>
      expect(api.sent("GET", "/runs/f1/answer/panels/E1/data")).toHaveLength(1)
    )
    const openEvidence = screen.getByRole("list", { name: "Evidence" })
    const fold = within(openEvidence).getByRole("button", {
      expanded: true,
    })
    await user.click(fold)
    expect(fold).toHaveAttribute("aria-expanded", "false")
    const chip = screen.getByRole("button", { name: /^Evidence 1/ })
    await user.click(chip)
    expect(chip).toHaveAttribute("aria-pressed", "true")
    expect(fold).toHaveAttribute("aria-expanded", "true")
  })

  it.each([
    [
      created(
        fixture(componentSchemas.ThreadSent, {
          thread: entry([]).thread,
          message: message({ id: "m9" }),
          to: "agent",
          replayed: false,
        })
      ),
      null,
    ],
    [problem(409, "already_applied"), null],
    [problem(429, "too_many_runs", "too many runs"), "Too many runs."],
  ])(
    "asks the thread's agent to apply a suggested change %#",
    async (answer, refusal) => {
      const api = fakeApi({
        "GET /dashboards/d1": fixture(componentSchemas.DashboardWithVersion, {
          dashboard: {
            id: "d1",
            provisioned: false,
            permissions: {
              comment: true,
              edit: true,
              manage: false,
              create: false,
            },
          },
        }),
        "POST /threads/t1/apply": answer,
      })
      const { user } = await view(
        entry([
          message(),
          message({
            id: "m2",
            actor: actor({
              kind: "service_account",
              run_id: null,
              label: "Claude",
            }),
            answer: {
              finding: finding({ suggested_change: "Add a latency panel" }),
              can_save: false,
              run: { calls: 2, assigned_kind: "mcp", tools: [] },
            },
          }),
        ])
      )

      expect(
        screen.getByText("Suggested change: Add a latency panel")
      ).toBeVisible()
      expect(screen.getByText("2 MCP calls · connected agent")).toBeVisible()
      expect(screen.queryByRole("link", { name: "Open chat" })).toBeNull()
      await user.click(
        await screen.findByRole("button", { name: "Revise the dashboard" })
      )
      if (refusal === null) {
        expect(
          await screen.findByRole("button", { name: "Revision asked for" })
        ).toHaveAttribute("aria-disabled", "true")
      } else {
        expect(await screen.findByRole("alert")).toHaveTextContent(refusal)
      }
      expect(api.sent("POST", "/threads/t1/apply")[0]?.body).toEqual({
        finding_id: "f1",
      })
    }
  )
})

describe("ThreadAnswer", () => {
  const revise = (onRevise: () => Promise<boolean | string>) => ({
    onRevise,
    pending: false,
    blocked: null,
    dashboardId: "d1",
  })

  function dashboard(provisioned: boolean, edit: boolean) {
    return fixture(componentSchemas.DashboardWithVersion, {
      dashboard: {
        id: "d1",
        provisioned,
        permissions: { comment: edit, edit, manage: false, create: false },
      },
    })
  }

  it("lists the MCP tools the run read through and what it checked", async () => {
    fakeApi({})
    await renderSignedIn(
      <ThreadAnswer
        finding={finding({
          checked: ["prom"],
          checked_datasources: [{ uid: "prom", name: "Prometheus" }],
          not_checked: [],
        })}
        requestId="r1"
        run={undefined}
        summary={{
          calls: 3,
          assigned_kind: "service_account",
          tools: [{ name: "search", source: "github" }],
        }}
        openable={false}
        canSave={false}
      />
    )
    expect(screen.getByText("3 MCP calls · service account")).toBeVisible()
    expect(screen.getByText("Read through MCP: search (github)")).toBeVisible()
    expect(screen.getByText(/Checked Prometheus/)).toBeVisible()
  })

  it("shows the refusal when a revision cannot be asked for", async () => {
    fakeApi({ "GET /dashboards/d1": dashboard(false, true) })
    const { user } = await renderSignedIn(
      <ThreadAnswer
        finding={finding({ suggested_change: "Add a panel" })}
        requestId="r1"
        run={undefined}
        openable={false}
        canSave={false}
        revise={revise(() => Promise.resolve("The agent is busy."))}
      />
    )
    await user.click(
      screen.getByRole("button", { name: "Revise the dashboard" })
    )
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The agent is busy."
    )
    expect(
      screen.getByRole("button", { name: "Revise the dashboard" })
    ).toBeEnabled()
  })

  it("explains why a blocked revision waits", async () => {
    fakeApi({ "GET /dashboards/d1": dashboard(false, true) })
    await renderSignedIn(
      <ThreadAnswer
        finding={finding({ suggested_change: "Add a panel" })}
        requestId="r1"
        run={undefined}
        openable={false}
        canSave={false}
        revise={{
          ...revise(() => Promise.resolve(true)),
          blocked: "Agent off",
        }}
      />
    )
    expect(screen.getByText("Agent off")).toBeVisible()
    expect(
      screen.getByRole("button", { name: "Revise the dashboard" })
    ).toHaveAttribute("aria-disabled", "true")
  })

  it.each([
    [true, true],
    [false, false],
  ])(
    "offers a copy instead of a revision on a dashboard nobody can change (starter %s)",
    async (provisioned, offersCopy) => {
      fakeApi({ "GET /dashboards/d1": dashboard(provisioned, false) })
      await renderSignedIn(
        <ThreadAnswer
          finding={finding({ suggested_change: "Add a panel" })}
          requestId="r1"
          run={undefined}
          openable={false}
          canSave={false}
          revise={revise(() => Promise.resolve(true))}
        />
      )
      await waitFor(() =>
        expect(
          screen.queryByRole("button", { name: "Revise the dashboard" })
        ).toBeNull()
      )
      expect(screen.queryByText(/starter dashboard/) !== null).toBe(offersCopy)
    }
  )

  it("renders agent markdown as text, never as HTML", async () => {
    fakeApi({})
    await renderSignedIn(
      <ThreadAnswer
        finding={finding({
          markdown: 'Look <img src="x" onerror="alert(1)"> `rate()`',
        })}
        requestId="r1"
        run={undefined}
        openable={false}
        canSave={false}
      />
    )
    const card = await screen.findByText("rate()")
    expect(card.tagName).toBe("CODE")
    expect(document.querySelector("img")).toBeNull()
    expect(within(card.parentElement ?? card).queryByRole("img")).toBeNull()
  })

  it("reports a refused observation", async () => {
    fakeApi({ "POST /runs/r1/observation": problem(403, "forbidden") })
    const { user } = await renderSignedIn(
      <ThreadAnswer
        finding={finding()}
        requestId="r1"
        run={undefined}
        openable={false}
        canSave
      />
    )
    await user.click(screen.getByRole("button", { name: "Create observation" }))
    await waitFor(() =>
      expect(
        screen.getByRole("button", { name: "Create observation" })
      ).toBeEnabled()
    )
  })
})
