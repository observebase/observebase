import { useState, type ComponentProps, type ReactNode } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { chatKeys } from "@/api/keys"
import { componentSchemas } from "@/api/schema.zod.gen"
import { PhoneHeaderHostContext } from "@/shell/phone-header"
import { TitleHostContext } from "@/shell/top-row-title"
import { fixture } from "@/test/api-fixtures"
import { must } from "@/test/must"
import { pageOf } from "@/test/paged"
import { observerActor, runQuestion } from "@/test/run-question"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { startedThread } from "@/test/started-threads"
import {
  chatReply,
  messagesRoute,
  reply,
  request,
  root,
  routes,
  sharedRoutes,
} from "@/test/thread-fixtures"
import {
  ActionsHost,
  LeadHost,
  fakeApi,
  problem,
  renderSignedIn,
  type SentRequest,
} from "@/test/signed-in"
import { openMenu, pickAction } from "@/test/menus"

import { useRunTarget } from "../run-panel/run-target"
import { ReplyToolsContext } from "../reply-tools"
import { OpenThread } from "./open-thread"
import type { ThreadPlacement } from "./thread-placement"
import { ThreadView } from "./thread-view"

afterEach(() => vi.restoreAllMocks())

function dashboardThreadRoutes(
  thread: Parameters<typeof sharedRoutes>[1] = {}
) {
  return {
    ...sharedRoutes(request(), {
      target: { kind: "dashboard", id: "d1" },
      ...thread,
    }),
    "GET /chats/c1": problem(404, "not_found"),
    "GET /agents": fixture(componentSchemas.AgentsOverview, {
      default_agent_id: "o1",
      agents: [
        fixture(componentSchemas.AgentListItem, {
          id: "o1",
          kind: "builtin",
          name: "Observer",
        }),
      ],
    }),
    "GET /agents/connected": pageOf("connected", []),
    "GET /agents/service-accounts": pageOf("service_accounts", []),
    "POST /threads/m1/messages": fixture(componentSchemas.ThreadSent, {
      to: "everyone",
    }),
  }
}

function Hosts({ children }: { children: ReactNode }) {
  const [title, setTitle] = useState<HTMLElement | null>(null)
  const [phone, setPhone] = useState<HTMLElement | null>(null)
  return (
    <LeadHost>
      <ActionsHost>
        <TitleHostContext value={title}>
          <PhoneHeaderHostContext value={phone}>
            <div ref={setTitle} data-testid="title-host" />
            <div ref={setPhone} data-testid="phone-host" />
            {children}
          </PhoneHeaderHostContext>
        </TitleHostContext>
      </ActionsHost>
    </LeadHost>
  )
}

const place = { kind: "chat", chatId: "c1", threadId: "m1" } as const

const besideTheChat: ThreadPlacement = {
  at: "beside",
  foldsSidebar: false,
  canSwitch: true,
  trace: { beside: false, foldsSidebar: false, insteadOfThread: false },
}

function pane(props: Partial<ComponentProps<typeof OpenThread>> = {}) {
  return (
    <OpenThread
      chatId="c1"
      threadId="m1"
      place={place}
      parentLabel="Checkout incident"
      placement={besideTheChat}
      onClose={() => undefined}
      {...props}
    />
  )
}

const onOpenTrace = vi.fn()
const runLine = /^Investigated for 2 min 10 s/

function answerIn(name: string) {
  return screen.findByRole("article", { name })
}

function centre() {
  return (
    <Hosts>
      <ThreadView
        chatId="c1"
        threadId="m1"
        placement="centre"
        place={place}
        parentLabel="Checkout incident"
        onOpenTrace={onOpenTrace}
      />
    </Hosts>
  )
}

describe("thread in the right pane", () => {
  it("shows the thread's question, answer and replies as plain messages", async () => {
    fakeApi(routes(request()))
    await renderSignedIn(pane())
    expect(
      await screen.findByRole("heading", {
        level: 2,
        name: "payment timed out after its 13:40 deploy",
      })
    ).toBeVisible()
    expect(await screen.findByText("Rolled payment back")).toBeVisible()
    const answer = await answerIn("Observer, 13:41")
    expect(answer).toHaveTextContent("payment started timing out at 13:42")
    for (const label of ["Finding", "High confidence", "Ruled out"]) {
      expect(screen.queryByText(label)).toBeNull()
    }
    expect(screen.queryByRole("tab")).toBeNull()
    expect(
      await screen.findByRole("textbox", { name: "Message" })
    ).toBeVisible()
  })

  it("copies, re-runs and reacts from the toolbar of the thread's answer", async () => {
    const answered = chatMessage({
      id: "m3",
      kind: "run",
      body: "payment timed out",
      run: { id: "r1", kind: "investigate", state: "succeeded" },
      reactions: [{ emoji: "👍", count: 2, mine: false, actors: [] }],
    })
    fakeApi(
      routes(request(), {
        "GET /chats/c1/messages": ({ search }: { search: URLSearchParams }) =>
          search.get("thread_id") === null
            ? chatMessages([root()])
            : chatMessages([chatReply(), answered]),
      })
    )
    await renderSignedIn(pane())
    const answer = within(await answerIn("Observer, 13:41"))
    const toolbar = within(
      await answer.findByRole("toolbar", { name: "Message actions" })
    )
    expect(toolbar.getByRole("button", { name: /^Copy/ })).toBeInTheDocument()
    expect(toolbar.getByRole("button", { name: "Re-run" })).toBeInTheDocument()
    expect(toolbar.getByRole("button", { name: /eact/ })).toBeInTheDocument()
    expect(answer.getByRole("button", { name: /👍/ })).toBeVisible()
  })

  it("opens the trace over the page when there is no room beside the thread", async () => {
    fakeApi(routes(request()))
    const { user } = await renderSignedIn(pane())
    await user.click(await screen.findByRole("button", { name: runLine }))
    const panel = await screen.findByRole("complementary", { name: /^Run:/ })
    expect(await within(panel).findByLabelText("Run summary")).toBeVisible()
    expect(
      within(panel).getByRole("tab", { name: /^Trace/, selected: true })
    ).toBeVisible()
  })

  it("opens the trace in a panel of its own when there is room", async () => {
    fakeApi(routes(request()))
    const { user } = await renderSignedIn(
      pane({
        placement: {
          ...besideTheChat,
          trace: { beside: true, foldsSidebar: false, insteadOfThread: false },
        },
      })
    )
    await user.click(await screen.findByRole("button", { name: runLine }))
    const panel = await screen.findByRole("complementary", { name: /^Run:/ })
    expect(await within(panel).findByLabelText("Run summary")).toBeVisible()
    await user.click(within(panel).getByRole("button", { name: "Close" }))
    await waitFor(() =>
      expect(screen.queryByRole("complementary", { name: /^Run:/ })).toBeNull()
    )
  })

  it("replies in a shared thread as a comment through the thread's messages", async () => {
    const api = fakeApi(dashboardThreadRoutes())
    const { user } = await renderSignedIn(pane())
    const tick = await screen.findByRole("checkbox", {
      name: "Send to Observer",
    })
    expect(tick).not.toBeChecked()
    await user.type(
      screen.getByRole("textbox", { name: "Message" }),
      "Rolled back{Enter}"
    )
    await waitFor(() =>
      expect(api.sent("POST", "/threads/m1/messages")).toHaveLength(1)
    )
    expect(api.sent("POST", "/threads/m1/messages")[0]?.body).toMatchObject({
      body: "Rolled back",
      to: "everyone",
    })
    expect(api.sent("POST", "/runs")).toHaveLength(0)
    expect(api.sent("POST", "/chats/c1/messages")).toHaveLength(0)
  })

  it("offers the first reaction and the page's own action on a person's reply, and shows what it quotes", async () => {
    fakeApi(
      sharedRoutes(request(), {}, [
        {
          ...reply(),
          reply_to: {
            id: "m1",
            actor: reply().actor,
            excerpt: "Was it the 13:40 deploy?",
          },
        },
      ])
    )
    await renderSignedIn(
      <ReplyToolsContext
        value={(message) => <button type="button">Keep {message.body}</button>}
      >
        {pane()}
      </ReplyToolsContext>
    )
    const said = (await screen.findByText("Rolled payment back")).closest(
      "article"
    )!
    const toolbar = within(said).getByRole("toolbar", {
      name: "Message actions",
    })
    expect(
      within(toolbar).getByRole("button", { name: "Add a reaction" })
    ).toBeInTheDocument()
    expect(
      within(toolbar).getByRole("button", { name: "Keep Rolled payment back" })
    ).toBeInTheDocument()
    expect(within(said).getByText("Was it the 13:40 deploy?")).toBeVisible()
  })

  it("folds a long task an agent gave its thread", async () => {
    const task = `Compare the two deploys. ${"Read every error. ".repeat(20)}`
    fakeApi(
      routes(request(), {
        "GET /chats/c1/messages": chatMessages([
          { ...root(), body: task, actor: observerActor },
        ]),
      })
    )
    const { user } = await renderSignedIn(pane())
    const toggle = await screen.findByRole("button", { name: "Show all" })
    expect(screen.getByText("Task from Observer")).toBeVisible()
    expect(toggle).toHaveAttribute("aria-expanded", "false")
    await user.click(toggle)
    expect(screen.getByRole("button", { name: "Show less" })).toHaveAttribute(
      "aria-expanded",
      "true"
    )
  })

  it("adds an answer to the observation its thread discusses", async () => {
    const api = fakeApi({
      ...dashboardThreadRoutes({ target: { kind: "observation", id: "ob1" } }),
      "POST /runs/r1/observation": {
        observation_id: "ob1",
        outcome: "created",
      },
    })
    const { user } = await renderSignedIn(pane())
    await user.click(
      await screen.findByRole("button", { name: "Save to observation" })
    )
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/observation")).toHaveLength(1)
    )
  })

  it("asks the agent from a shared thread when Send to Observer is ticked", async () => {
    const api = fakeApi(dashboardThreadRoutes())
    const { user } = await renderSignedIn(centre())
    await user.click(
      await screen.findByRole("checkbox", { name: "Send to Observer" })
    )
    await screen.findByRole("checkbox", { name: "Send to Observer" })
    await user.type(
      screen.getByRole("textbox", { name: "Message" }),
      "Which region?"
    )
    await user.click(screen.getByRole("button", { name: "Send" }))
    await waitFor(() =>
      expect(api.sent("POST", "/threads/m1/messages")).toHaveLength(1)
    )
    expect(api.sent("POST", "/threads/m1/messages")[0]?.body).toMatchObject({
      body: "Which region? @observer",
      to: "agent",
    })
  })

  it("shows the question of a run in a shared thread as a card", async () => {
    const question = runQuestion({ can_answer: false })
    fakeApi({
      ...sharedRoutes(
        request({
          state: "input_required",
          question,
          requested_by: { kind: "user", id: "u9", name: "Priya Shah" },
        }),
        {},
        [
          fixture(componentSchemas.Message, {
            ...reply(),
            actor: observerActor,
            question,
          }),
        ]
      ),
      "GET /agents": fixture(componentSchemas.AgentsOverview, { agents: [] }),
    })
    await renderSignedIn(pane())
    expect(
      await screen.findByRole("group", {
        name: "Observer asks Priya Shah Waiting on Priya Shah",
      })
    ).toBeVisible()
    expect(screen.getByText(/^Paused/)).toBeVisible()
  })

  it.each([
    ["Observer", {}],
    [
      "another agent",
      {
        "GET /chats/c1/responder": fixture(componentSchemas.ChatResponder, {
          chat_id: "c1",
          responder: { kind: "a2a", id: "a2", name: "Closer" },
        }),
      },
    ],
  ])(
    "marks a private chat reply as the answer to a waiting agent's question when %s is the responder",
    async (_responder, extra) => {
      let asked = true
      const api = fakeApi(
        routes(request(), {
          "GET /chats/c1/messages": messagesRoute(() =>
            root(
              null,
              null,
              asked
                ? {
                    agent: { kind: "a2a", id: "a1", name: "Triage" },
                    text: "Which region?",
                  }
                : null
            )
          ),
          "POST /chats/c1/messages": () => {
            asked = false
            return fixture(componentSchemas.ChatPosted, {
              chat_id: "c1",
              message_id: "m3",
              thread_id: "m1",
              to: "agent",
            })
          },
          ...extra,
        })
      )
      const { user } = await renderSignedIn(pane())
      await user.type(
        await screen.findByRole("textbox", { name: "Message" }),
        "eu-west"
      )
      expect(
        await screen.findByText("Your reply answers Triage's question.")
      ).toBeVisible()
      await user.click(screen.getByRole("button", { name: "Send answer" }))
      await waitFor(() =>
        expect(api.sent("POST", "/chats/c1/messages")[0]?.body).toMatchObject({
          body: "eu-west",
          thread_id: "m1",
        })
      )
      await user.type(
        screen.getByRole("textbox", { name: "Message" }),
        "and carts"
      )
      await waitFor(() =>
        expect(screen.queryByText(/Your reply answers/)).toBeNull()
      )
    }
  )

  it("does not mark a private chat reply as an answer when nothing is asked", async () => {
    fakeApi(routes(request()))
    const { user } = await renderSignedIn(pane())
    await user.type(
      await screen.findByRole("textbox", { name: "Message" }),
      "eu-west"
    )
    expect(screen.queryByText(/Your reply answers/)).toBeNull()
  })

  it("expands to the page placement, and closes by its button or Escape", async () => {
    fakeApi(routes(request()))
    const onClose = vi.fn()
    const { user } = await renderSignedIn(pane({ onClose }))
    await openMenu(user, "Thread menu")
    expect(
      screen.getByRole("menuitem", { name: "Open as a page" })
    ).toHaveAttribute("href", "/chats/c1/t/m1?view=page")
    await user.keyboard("{Escape}")
    expect(onClose).not.toHaveBeenCalled()
    await user.click(screen.getByRole("button", { name: "Close thread" }))
    expect(onClose).toHaveBeenCalledOnce()
    await user.click(screen.getByRole("textbox", { name: "Message" }))
    await user.keyboard("{Escape}")
    expect(onClose).toHaveBeenCalledTimes(2)
  })

  it.each([
    [
      { kind: "agent", customAgentId: "a1", threadId: "m1" },
      "/agents/custom/a1/runs/m1",
    ],
    [
      {
        kind: "observation",
        observationId: "o1",
        chatId: "c1",
        threadId: "m1",
      },
      "/chats/c1/t/m1?view=page",
    ],
  ] as const)("opens as a page from %j", async (from, href) => {
    fakeApi(routes(request()))
    const { user } = await renderSignedIn(pane({ place: from }))
    await openMenu(user, "Thread menu")
    expect(
      screen.getByRole("menuitem", { name: "Open as a page" })
    ).toHaveAttribute("href", href)
  })

  it("resolves the thread", async () => {
    const api = fakeApi(
      routes(request(), {
        "POST /threads/m1/resolve": { thread: {} },
      })
    )
    const { user } = await renderSignedIn(pane())
    await user.click(await screen.findByRole("button", { name: "Resolve" }))
    await waitFor(() =>
      expect(api.sent("POST", "/threads/m1/resolve")).toHaveLength(1)
    )
  })

  it("offers Reopen on a resolved thread", async () => {
    fakeApi(routes(request(), {}, "2026-12-09T14:30:00Z"))
    await renderSignedIn(pane())
    expect(await screen.findByRole("button", { name: "Reopen" })).toBeVisible()
  })

  it("opens the cited evidence in the trace panel, again after another tab", async () => {
    fakeApi(routes(request()))
    const { user } = await renderSignedIn(pane())
    const cite = await screen.findByRole("button", { name: /^Evidence 1/ })
    await user.click(cite)
    const panel = within(
      await screen.findByRole("complementary", { name: /^Run:/ })
    )
    expect(
      await panel.findByRole("tab", { name: /^Evidence/, selected: true })
    ).toBeVisible()
    expect(
      panel.getByText("payment request timeouts").closest("li")
    ).toHaveAttribute("aria-current", "true")
    await user.click(panel.getByRole("tab", { name: /^Trace/ }))
    await user.click(cite)
    expect(
      panel.getByRole("tab", { name: /^Evidence/, selected: true })
    ).toBeVisible()
  })

  it("says so when the thread is not in the chat", async () => {
    fakeApi({
      ...routes(request()),
      "GET /chats/c1/messages": chatMessages([chatMessage({ id: "other" })]),
    })
    await renderSignedIn(pane({ threadId: "m9" }))
    expect(await screen.findByText("Thread not found")).toBeVisible()
  })
})

describe("thread in the centre", () => {
  it("shows the status line and title, and opens the trace from the run line", async () => {
    fakeApi(routes(request()))
    const { user } = await renderSignedIn(centre())
    expect(
      await screen.findByRole("heading", {
        level: 1,
        name: "payment timed out after its 13:40 deploy",
      })
    ).toBeVisible()
    expect(screen.getByText(/^Run at \d\d:\d\d · Investigation$/)).toBeVisible()
    await user.click(await screen.findByRole("button", { name: runLine }))
    expect(onOpenTrace).toHaveBeenCalledWith(
      "r1",
      expect.objectContaining({ id: "m1" })
    )
  })

  it("copies the link of the thread from its first message", async () => {
    fakeApi(routes(request()))
    const { user } = await renderSignedIn(centre())
    const first = await screen.findByRole("article", { name: /^You, / })
    await user.click(within(first).getByRole("button", { name: "Copy link" }))
    expect(await navigator.clipboard.readText()).toBe(
      `${location.origin}/chats/c1/t/m1`
    )
  })

  it("puts a back button to the chat, scrolled to the digest, before the breadcrumb", async () => {
    fakeApi(routes(request()))
    await renderSignedIn(centre())
    const link = await screen.findByRole("link", {
      name: "Back to Checkout incident",
    })
    expect(link).toHaveAttribute("href", "/chats/c1?message=m1")
    const crumb = await screen.findByRole("link", { name: "Checkout incident" })
    expect(crumb).toHaveAttribute("href", "/chats/c1")
  })

  it("stops a running run", async () => {
    const running = request({
      state: "running",
      status: "running",
      finished_at: null,
      can_cancel: true,
      finding: null,
      allowed_actions: ["cancel"],
    })
    const api = fakeApi(
      routes(running, {
        "POST /runs/r1/cancel": {
          request: { ...running, state: "canceling" },
        },
      })
    )
    const { user } = await renderSignedIn(centre())
    await user.click(await screen.findByRole("button", { name: "Stop" }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/cancel")).toHaveLength(1)
    )
    expect(screen.queryByRole("button", { name: "Resolve" })).toBeNull()
  })

  it("offers the dashboard a finished build saved", async () => {
    fakeApi(
      routes(
        request({
          kind: "build",
          result_kind: "version",
          result_version: 1,
          dashboard_id: "d9",
          finding: null,
        })
      )
    )
    await renderSignedIn(centre())
    const link = await screen.findByRole("link", { name: "Open dashboard" })
    expect(link).toHaveAttribute("href", "/d/d9")
  })

  it("says what a change to a dashboard came to", async () => {
    fakeApi(
      routes(
        request({
          finding: null,
          error: null,
          draft: fixture(componentSchemas.RunDraft, {
            state: "saved",
            summary: 'Added "Targets down"',
            version: 2,
          }),
        })
      )
    )
    await renderSignedIn(centre())
    expect(await screen.findByText("Saved as version 2")).toBeVisible()
  })

  it("offers no dashboard for a run that saved none", async () => {
    fakeApi(
      routes(
        request({
          result_kind: "answer",
          result_version: null,
          dashboard_id: null,
        })
      )
    )
    await renderSignedIn(centre())
    await answerIn("Observer, 13:41")
    expect(screen.queryByRole("link", { name: "Open dashboard" })).toBeNull()
  })

  it("resolves and re-runs a finished run", async () => {
    const api = fakeApi(
      routes(request(), {
        "POST /threads/m1/resolve": { thread: {} },
        "POST /runs/r1/rerun": { request: request({ id: "r2" }) },
      })
    )
    const { user } = await renderSignedIn(centre())
    await user.click(await screen.findByRole("button", { name: "Resolve" }))
    await waitFor(() =>
      expect(api.sent("POST", "/threads/m1/resolve")).toHaveLength(1)
    )
    const rerun = (await screen.findAllByRole("button", { name: "Re-run" }))[0]
    expect(rerun).toBeDefined()
    if (rerun !== undefined) await user.click(rerun)
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/rerun")).toHaveLength(1)
    )
  })

  it("queues a follow-up sent while the run works and reads it back from the server", async () => {
    const running = request({
      state: "running",
      status: "running",
      finished_at: null,
      can_cancel: true,
      finding: null,
      allowed_actions: ["cancel"],
    })
    const held = fixture(componentSchemas.QueuedTurn, {
      thread_id: "m1",
      prompt: "Also check cart",
      kind: "ask",
      state: "waiting",
      context: [],
      created_at: "2026-12-09T14:23:00Z",
      updated_at: "2026-12-09T14:23:00Z",
    })
    let queued = false
    const api = fakeApi(
      routes(running, {
        "GET /chats/c1/messages": messagesRoute(() =>
          root(null, queued ? held : null)
        ),
        "PUT /chats/c1/queued-turn": () => {
          queued = true
          return fixture(componentSchemas.Chat, {
            id: "c1",
            queued_turn: held,
          })
        },
      })
    )
    const { user } = await renderSignedIn(centre())
    const box = await screen.findByRole("textbox", { name: "Message" })
    expect(screen.queryByRole("region", { name: "Queued message" })).toBeNull()
    await user.type(box, "Also check cart{Enter}")
    const waiting = await screen.findByRole("region", {
      name: "Queued message",
    })
    expect(within(waiting).getByText("Also check cart")).toBeVisible()
    expect(
      await within(waiting).findByRole("button", { name: "Send now" })
    ).toBeVisible()
    const [sent] = api.sent("PUT", "/chats/c1/queued-turn")
    expect(sent?.body).toMatchObject({
      prompt: "Also check cart",
      thread_id: "m1",
    })
  })

  it("shows a follow-up the server holds for a thread without replies", async () => {
    const running = request({
      state: "running",
      status: "running",
      finished_at: null,
      finding: null,
    })
    const waiting = messagesRoute(() =>
      root(
        null,
        fixture(componentSchemas.QueuedTurn, {
          thread_id: "m1",
          prompt: "Then check payments",
          state: "waiting",
          created_at: "2026-12-09T14:23:00Z",
        })
      )
    )
    fakeApi(
      routes(running, {
        "GET /chats/c1/messages": (asked: SentRequest) =>
          asked.search.get("thread_id") === null
            ? chatMessages([{ ...root(), thread: null }])
            : waiting(asked),
      })
    )
    await renderSignedIn(centre())
    expect(await screen.findByText("Then check payments")).toBeVisible()
    expect(screen.getByText("Queued")).toBeVisible()
  })

  it("ticks Ask in a shared thread whose agent follows it", async () => {
    fakeApi(
      dashboardThreadRoutes({
        agent: { kind: "builtin", id: null, asking: true, state: "following" },
        agent_off: false,
      })
    )
    await renderSignedIn(centre())
    const tick = await screen.findByRole("checkbox", {
      name: "Send to Observer",
    })
    await waitFor(() => expect(tick).toBeChecked())
  })

  it("marks nothing as an answer while no agent asks", async () => {
    fakeApi(routes(request()))
    const { user } = await renderSignedIn(centre())
    await user.type(
      await screen.findByRole("textbox", { name: "Message" }),
      "eu-west"
    )
    expect(screen.queryByText(/Your reply answers/)).toBeNull()
  })

  it("draws the panel toggle only when a page gives one", async () => {
    fakeApi(routes(request()))
    const onToggle = vi.fn()
    const { user } = await renderSignedIn(
      <Hosts>
        <ThreadView
          chatId="c1"
          threadId="m1"
          placement="centre"
          place={place}
          parentLabel="Checkout incident"
          onOpenTrace={onOpenTrace}
          panel={{ label: "Observation", shown: true, onToggle }}
        />
      </Hosts>
    )
    await pickAction(user, "Hide observation", "Thread menu")
    expect(onToggle).toHaveBeenCalledTimes(1)
  })

  it("draws no panel toggle on its own", async () => {
    fakeApi(routes(request()))
    await renderSignedIn(centre())
    await screen.findByRole("heading", { level: 1 })
    expect(screen.queryByRole("button", { name: "Thread menu" })).toBeNull()
  })

  it("shows the replies of a private chat's thread", async () => {
    fakeApi(routes(request()))
    await renderSignedIn(centre())
    expect(await screen.findByText("Rolled payment back")).toBeVisible()
    expect(screen.getByRole("separator", { name: "1 reply" })).toBeVisible()
  })

  it("shows the answer of the thread's own run once", async () => {
    const runReply = chatMessage({
      id: "m3",
      kind: "run",
      body: "payment timed out",
      created_at: "2026-12-09T13:43:10Z",
      run: { id: "r1", kind: "investigate", state: "succeeded" },
    })
    fakeApi(
      routes(request(), {
        "GET /chats/c1/messages": ({ search }: { search: URLSearchParams }) =>
          search.get("thread_id") === null
            ? chatMessages([root()])
            : chatMessages([chatReply(), runReply]),
      })
    )
    await renderSignedIn(centre())
    expect(await screen.findByText("Rolled payment back")).toBeVisible()
    expect(await answerIn("Observer, 13:41")).toBeVisible()
    expect(
      screen.getAllByRole("button", { name: "Save to observation" })
    ).toHaveLength(1)
    expect(screen.getByRole("separator", { name: "1 reply" })).toBeVisible()
  })

  describe("a second run that works after the first one answered", () => {
    const second = request({
      id: "r2",
      state: "running",
      status: "running",
      started_at: "2026-12-09T14:10:00Z",
      finished_at: null,
      can_cancel: true,
      finding: null,
      allowed_actions: ["cancel"],
      steps: [
        fixture(componentSchemas.AgentStep, {
          message: "Comparing the two deploys",
          status: "ok",
        }),
      ],
    })
    const firstAnswer = chatMessage({
      id: "m3",
      kind: "run",
      body: "payment timed out",
      actor: observerActor,
      created_at: "2026-12-09T13:43:10Z",
      run: { id: "r1", kind: "investigate", state: "succeeded" },
    })
    const question = chatMessage({
      id: "m4",
      body: "Is the new deploy better?",
      created_at: "2026-12-09T14:10:00Z",
      run: { id: "r2", kind: "investigate", state: "running" },
    })

    function served(rootPatch: Parameters<typeof chatMessage>[0] = {}) {
      const opened = {
        ...root(),
        threads: [
          startedThread({ thread_id: "m1", run_id: "r2", state: "running" }),
        ],
        ...rootPatch,
      }
      return routes(request(), {
        "GET /chats/c1/messages": ({ search }: { search: URLSearchParams }) =>
          search.get("thread_id") === null
            ? chatMessages([chatMessage(opened)])
            : chatMessages([question, firstAnswer]),
        "GET /runs/r2": { request: second },
        "POST /runs/r2/cancel": {
          request: { ...second, state: "canceling" },
        },
      })
    }

    it.each([
      ["a person's question", {}],
      ["a message that names no run", { run: null }],
    ])("is the run of a thread under %s", async (_, rootPatch) => {
      const api = fakeApi(served(rootPatch))
      const { user } = await renderSignedIn(centre())
      expect(
        await within(screen.getByTestId("title-host")).findByText(
          "payment timed out after its 13:40 deploy"
        )
      ).toBeVisible()
      expect(await screen.findByText("Comparing the two deploys")).toBeVisible()
      const firstAnswered = await screen.findByRole("article", {
        name: "Observer, 13:43",
      })
      await waitFor(() =>
        expect(firstAnswered).toHaveTextContent(
          "payment started timing out at 13:42"
        )
      )
      const actions = within(
        screen.getByRole("toolbar", { name: "Page actions" })
      )
      expect(actions.queryByRole("button", { name: "Resolve" })).toBeNull()
      await user.click(actions.getByRole("button", { name: "Stop" }))
      await waitFor(() =>
        expect(api.sent("POST", "/runs/r2/cancel")).toHaveLength(1)
      )
      expect(api.sent("POST", "/runs/r1/cancel")).toHaveLength(0)
    })
  })

  it("loads every page of a private chat's thread and counts them all", async () => {
    const older = chatMessage({
      id: "m2",
      body: "Older reply",
      created_at: "2026-12-09T13:50:00Z",
    })
    const newer = chatMessage({
      id: "m3",
      body: "Newer reply",
      created_at: "2026-12-09T13:58:00Z",
    })
    fakeApi(
      routes(request(), {
        "GET /chats/c1/messages": ({ search }: { search: URLSearchParams }) => {
          if (search.get("thread_id") === null) return chatMessages([root()])
          return search.get("cursor") === null
            ? chatMessages([newer], { next_cursor: "page-2", total_count: 2 })
            : chatMessages([older], { total_count: null })
        },
      })
    )
    await renderSignedIn(centre())
    expect(await screen.findByText("Older reply")).toBeVisible()
    expect(screen.getByText("Newer reply")).toBeVisible()
    expect(screen.getByRole("separator", { name: "2 replies" })).toBeVisible()
  })

  describe("a shared thread with more replies than one page", () => {
    const path = "/threads/m1/messages"
    const replies = Array.from({ length: 130 }, (_, index) => ({
      ...reply(),
      id: `reply-${index}`,
      body: `Reply number ${index}.`,
      created_at: new Date(Date.UTC(2026, 11, 9, 14, index)).toISOString(),
    }))

    function served(messages = replies) {
      return {
        ...sharedRoutes(request(), {}, messages),
        "GET /agents": fixture(componentSchemas.AgentsOverview, { agents: [] }),
      }
    }

    it("shows every reply, oldest first", async () => {
      const api = fakeApi(served())
      await renderSignedIn(centre())
      expect(await screen.findByText("Reply number 129.")).toBeVisible()
      expect(
        screen.getAllByText(/^Reply number/).map((each) => each.textContent)
      ).toEqual(replies.map(({ body }) => body))
      expect(
        screen.getByRole("separator", { name: "130 replies" })
      ).toBeVisible()
      expect(api.sent("GET", path)).toHaveLength(2)
    })

    it("shows a reply that starts a new page", async () => {
      const messages = replies.slice(0, 100)
      fakeApi(served(messages))
      const { queryClient } = await renderSignedIn(centre())
      expect(await screen.findByText("Reply number 99.")).toBeVisible()
      messages.push(...replies.slice(100, 101))
      void queryClient.invalidateQueries({
        queryKey: chatKeys.thread("c1", "m1"),
      })
      expect(await screen.findByText("Reply number 100.")).toBeVisible()
    })

    it("offers Retry when a later page does not load", async () => {
      let broken = true
      const shared: Record<string, unknown> = served()
      const pages = shared[`GET ${path}`] as (asked: SentRequest) => unknown
      fakeApi({
        ...shared,
        [`GET ${path}`]: (asked: SentRequest) =>
          broken && asked.search.has("cursor")
            ? problem(500, "internal")
            : pages(asked),
      })
      const { user } = await renderSignedIn(centre())
      const retry = await screen.findByRole("button", { name: "Retry" })
      expect(screen.getByText("Reply number 99.")).toBeVisible()
      broken = false
      await user.click(retry)
      expect(await screen.findByText("Reply number 129.")).toBeVisible()
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull()
    })
  })

  it("shows a queued run of a reply from the server's data", async () => {
    fakeApi(
      sharedRoutes(request(), {}, [
        {
          ...reply(),
          run: { id: "r9", status: "queued", assigned_kind: "builtin" },
        },
      ])
    )
    await renderSignedIn(centre())
    expect(
      await screen.findByText("Queued: starts when this step ends")
    ).toBeVisible()
  })

  it("shows the agent at work under the reply that asked it", async () => {
    fakeApi({
      ...sharedRoutes(request(), {}, [
        {
          ...reply(),
          run: { id: "r9", status: "running", assigned_kind: "builtin" },
        },
      ]),
      "GET /runs/r9": {
        request: request({
          id: "r9",
          state: "running",
          status: "running",
          started_at: "2026-12-09T14:10:00Z",
          finished_at: null,
          finding: null,
          steps: [
            fixture(componentSchemas.AgentStep, {
              message: "Comparing the two deploys",
              status: "ok",
            }),
          ],
        }),
      },
    })
    await renderSignedIn(centre())
    const step = await screen.findByText("Comparing the two deploys")
    expect(step.closest("article")).toHaveAccessibleName(/^Observer, /)
  })

  it("shows the question a reply asked before its run, in a chat the detail route does not serve", async () => {
    const user = {
      kind: "user",
      origin: "web",
      client: null,
      acting_for: null,
      agent: null,
    } as const
    const commenterRoot = chatMessage({
      id: "m1",
      body: "They are all from the frontend proxy.",
      actor: {
        ...user,
        id: "u2",
        name: "commenter",
        label: "commenter",
        run_id: null,
      },
      run: null,
      thread: {
        replies: 2,
        last_reply_at: null,
        resolved_at: null,
        queued_turn: null,
        question: null,
        digest: {
          v: 1,
          root: "They are all from the frontend proxy.",
          run: { id: "r1", state: "succeeded", result_kind: "answer" },
          answer: { title: "payment timed out after its 13:40 deploy" },
        },
      },
    })
    const question = fixture(componentSchemas.Message, {
      ...reply(),
      id: "m2",
      body: "Which service has the most 5xx responses?",
      actor: { ...user, id: "u3", name: "admin", label: "admin", run_id: null },
      run: { id: "r1", status: "succeeded", assigned_kind: "builtin" },
    })
    const written = fixture(componentSchemas.Message, {
      ...reply(),
      id: "m3",
      body: "Answered: payment timed out",
      created_at: "2026-12-09T13:59:00Z",
      actor: {
        kind: "agent",
        id: "a1",
        name: "Observer",
        label: "Observer",
        origin: null,
        client: null,
        run_id: "r1",
        acting_for: null,
        agent: null,
      },
    })
    fakeApi({
      ...sharedRoutes(request(), {}, [question, written]),
      "GET /chats/c1": problem(404, "not_found"),
      "GET /chats/c1/messages": chatMessages([commenterRoot]),
    })
    await renderSignedIn(centre())
    const asked = await screen.findByText(
      "Which service has the most 5xx responses?"
    )
    const answer = await answerIn("Observer, 13:41")
    expect(
      asked.compareDocumentPosition(answer) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    expect(
      screen.queryByText("Answered: payment timed out")
    ).not.toBeInTheDocument()
  })

  it("shows the answer of every ask in a shared thread under its question, with its own evidence", async () => {
    const asker = {
      kind: "user",
      id: "u3",
      name: "admin",
      label: "admin",
      origin: "web",
      client: null,
      run_id: null,
      acting_for: null,
      agent: null,
    } as const
    const answeredBy = (run: string) =>
      ({
        ...asker,
        label: "Observer",
        run_id: run,
        acting_for: { kind: "user", id: "u3", name: "admin" },
        agent: { kind: "builtin", name: "Observer", client: null },
      }) as const
    const firstFinding = must(request().finding ?? undefined)
    const secondFinding = fixture(componentSchemas.Finding, {
      ...firstFinding,
      id: "f2",
      agent_request_id: "r2",
      title: "Checkout error count per minute panel proposal",
      claims: [
        {
          text: "checkout errors are counted per minute by status",
          evidence: ["evidence-2"],
          inferred: false,
        },
      ],
      markdown: "checkout errors are counted per minute by status",
      evidence: [
        { id: "evidence-2", title: "checkout errors per minute" },
        { id: "evidence-3", title: "checkout errors by status" },
      ],
    })
    const first = request()
    const second = request({ id: "r2", finding: secondFinding })
    const answerOf = (finding: typeof firstFinding) => ({
      finding,
      can_save: false,
      run: null,
    })
    const answeredFirst = fixture(componentSchemas.Message, {
      ...reply(),
      id: "m2",
      body: "Answered.",
      created_at: "2026-12-09T13:45:00Z",
      actor: answeredBy("r1"),
      answer: answerOf(firstFinding),
    })
    const question = fixture(componentSchemas.Message, {
      ...reply(),
      id: "m3",
      body: "Add a panel with the checkout error count per minute",
      created_at: "2026-12-09T13:50:00Z",
      actor: asker,
      run: { id: "r2", status: "succeeded", assigned_kind: "builtin" },
    })
    const answeredSecond = fixture(componentSchemas.Message, {
      ...reply(),
      id: "m4",
      body: "Answered.",
      created_at: "2026-12-09T13:55:00Z",
      actor: answeredBy("r2"),
      answer: answerOf(secondFinding),
    })
    const followedUp = chatMessage({
      ...root(),
      thread: {
        ...must(root().thread),
        replies: 3,
        digest: {
          v: 1,
          root: "Why did checkout 5xx jump at 13:40?",
          run: { id: "r2", state: "succeeded", result_kind: "answer" },
          answer: { title: "Checkout error count per minute panel proposal" },
        },
      },
    })
    fakeApi({
      ...sharedRoutes(first, {}, [answeredFirst, question, answeredSecond]),
      "GET /chats/c1": problem(404, "not_found"),
      "GET /chats/c1/messages": chatMessages([followedUp]),
      "GET /runs/r2": { request: second },
    })
    const { user } = await renderSignedIn(centre())
    const firstAnswer = await screen.findByText(
      /payment started timing out at 13:42/
    )
    const secondAnswer = await screen.findByText(
      /checkout errors are counted per minute by status/
    )
    const asked = screen.getByText(
      "Add a panel with the checkout error count per minute"
    )
    expect(
      asked.compareDocumentPosition(secondAnswer) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    expect(screen.queryByText("Answered.")).not.toBeInTheDocument()
    await user.click(
      within(must(firstAnswer.closest("article") ?? undefined)).getByRole(
        "button",
        {
          name: /^Evidence 1/,
        }
      )
    )
    expect(onOpenTrace).toHaveBeenLastCalledWith(
      "r1",
      expect.objectContaining({ id: "m1" })
    )
    expect(useRunTarget.getState().target).toEqual({
      id: "r1",
      evidenceId: "evidence-1",
    })
  })

  it("shows a thread that is missing", async () => {
    fakeApi({
      ...routes(request()),
      "GET /threads/m9/messages": problem(404, "not_found"),
    })
    await renderSignedIn(
      <Hosts>
        <ThreadView
          chatId="c1"
          threadId="m9"
          placement="centre"
          place={place}
          parentLabel="Checkout incident"
          onOpenTrace={onOpenTrace}
        />
      </Hosts>
    )
    expect(await screen.findByText("Thread not found")).toBeVisible()
  })
})

describe("thread on a phone", () => {
  it("is its own page with the back button", async () => {
    const real = window.matchMedia.bind(window)
    vi.spyOn(window, "matchMedia").mockImplementation((query) =>
      Object.defineProperty(real(query), "matches", {
        value: query.includes("max-width: 899px"),
      })
    )
    fakeApi(routes(request()))
    await renderSignedIn(
      <Hosts>
        <ThreadView
          chatId="c1"
          threadId="m1"
          placement="phone"
          place={place}
          parentLabel="Checkout incident"
          onOpenTrace={onOpenTrace}
        />
      </Hosts>
    )
    const link = await screen.findByRole("link", {
      name: "Back to Checkout incident",
    })
    expect(link).toHaveAttribute("href", "/chats/c1?message=m1")
    expect(screen.getByText("in Checkout incident")).toBeVisible()
  })
})
