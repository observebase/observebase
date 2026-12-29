import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { useThreadLayout } from "@/chat/thread/thread-layout"
import { fixture } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { must } from "@/test/must"
import { request as threadRequest } from "@/test/thread-fixtures"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"
import { openMenu, pickAction } from "@/test/menus"

import { useShownObservation } from "./shown-observation"

const agentId = "0a1b2c3d-0000-4000-8000-0000000000c1"
const runId = "0a1b2c3d-0000-4000-8000-0000000000d1"
const observationId = "0a1b2c3d-0000-4000-8000-0000000000e1"

function customAgent(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgent, {
    id: agentId,
    name: "Checkout watcher",
    owner: { kind: "user", id: "u1", name: "Ada Lovelace" },
    instructions: "Watch checkout for errors.",
    datasource_uids: [],
    folder_ids: [],
    tools: ["query_range"],
    tell: { users: [], teams: [] },
    model: null,
    effort: null,
    activation: "manual",
    cost_cap_usd: 1.5,
    monthly_cap_usd: 40,
    spent_this_month_usd: 12.4,
    state: "active",
    state_changed_at: "2026-12-04T10:00:00Z",
    observation_id: observationId,
    allowed_actions: ["update", "pause", "run", "delete"],
    may_ask: true,
    runs: null,
    ...patch,
  })
}

const definition = {
  name: "Checkout watcher",
  instructions: "Watch checkout for errors.",
  datasource_uids: ["prom"],
  folder_ids: [],
  tools: [],
  tell_user_ids: [],
  tell_team_ids: [],
  model: null,
  effort: null,
  cost_cap_usd: 1.5,
  monthly_cap_usd: 30,
  a2a: null,
  triggers: [],
}

function version(patch: Record<string, unknown>) {
  return fixture(componentSchemas.CustomAgentVersion, {
    before: definition,
    after: definition,
    changed: [],
    how: "edited",
    restored_from: null,
    run_id: null,
    ...patch,
  })
}

function runThread(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgentRunThread, {
    kind: "thread",
    thread_id: "0a1b2c3d-0000-4000-8000-0000000000a1",
    firing_id: null,
    root_kind: "wake",
    at: "2026-12-04T10:00:00Z",
    text: "error_rate of checkout was 6.1, above 5",
    by: "Checkout watcher",
    trigger_id: "0a1b2c3d-0000-4000-8000-0000000000b1",
    trigger_kind: "rule",
    reason: null,
    reason_text: null,
    run: { id: runId, state: "succeeded" },
    finding: {
      title: "Checkout errors are up after the deploy",
      no_incident: false,
    },
    replies: 2,
    question: null,
    ...patch,
  })
}

const tools = {
  tools: [
    { name: "query_range", description: "Read a metric over time" },
    { name: "search_logs", description: "Search logs" },
  ],
}

function app(url: string, routes: Routes = {}, role = asRole("editor")) {
  return renderApp(url, {
    principal: role,
    routes: { "GET /custom-agent-tools": tools, ...routes },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
  useThreadLayout.setState(useThreadLayout.getInitialState())
  useShownObservation.setState(useShownObservation.getInitialState())
})

const chatId = "0a1b2c3d-0000-4000-8000-0000000000c9"
const ownChatId = "0a1b2c3d-0000-4000-8000-0000000000e7"
const messagesPath = `/chats/${chatId}/messages`
const wakeId = "0a1b2c3d-0000-4000-8000-0000000000a1"
const runNowId = "0a1b2c3d-0000-4000-8000-0000000000a2"
const wakeRunId = "0a1b2c3d-0000-4000-8000-0000000000d1"
const runNowRunId = "0a1b2c3d-0000-4000-8000-0000000000d2"
const wakeTitle = "payment timed out after its 13:40 deploy"

function agentChat(messages: ReturnType<typeof chatMessage>[]) {
  return chatMessages(messages, { chat_id: chatId })
}

const mei = {
  kind: "user" as const,
  id: "u1",
  name: "Mei",
  label: "Mei",
  origin: null,
  client: null,
  run_id: null,
  acting_for: null,
  agent: null,
}

const watcher = {
  ...mei,
  name: "Checkout watcher",
  label: "Checkout watcher",
  agent: { kind: "custom" as const, name: "Checkout watcher", client: null },
}

function digestOf(root: string, runId: string, title: string) {
  return {
    replies: 2,
    last_reply_at: null,
    resolved_at: null,
    queued_turn: null,
    question: null,
    digest: {
      v: 1,
      root,
      run: { id: runId, state: "succeeded", result_kind: "answer" },
      answer: {
        title,
        leading_cause: "payment client timeouts began at 13:42",
      },
    },
  }
}

function runMessages() {
  return [
    chatMessage({
      id: wakeId,
      kind: "wake",
      actor: watcher,
      body: "deploy.finished on dashboard 9f2",
      wake: {
        trigger_id: "0a1b2c3d-0000-4000-8000-0000000000b1",
        trigger_kind: "event",
        trigger_text: "annotation.created",
        value: '"Deploy v2"',
      },
      created_at: "2026-12-04T10:00:00Z",
      thread: digestOf(
        "deploy.finished on dashboard 9f2",
        wakeRunId,
        wakeTitle
      ),
    }),
    chatMessage({
      id: runNowId,
      kind: "system",
      actor: mei,
      body: "Run now by Mei",
      run_now: true,
      created_at: "2026-12-04T09:02:00Z",
      thread: digestOf("Run now by Mei", runNowRunId, "Error rate unchanged"),
    }),
  ]
}

function ownChatRoutes(messages: ReturnType<typeof chatMessage>[]): Routes {
  const own = fixture(componentSchemas.Chat, {
    id: ownChatId,
    title: "",
    visibility: "private",
    subject: { kind: "agent", id: agentId },
    read_only: false,
    queued_turn: null,
  })
  return {
    "POST /chats": own,
    [`GET /chats/${ownChatId}`]: { chat: own, turns: [] },
    [`GET /chats/${ownChatId}/responder`]: fixture(
      componentSchemas.ChatResponder,
      {
        chat_id: ownChatId,
        read_only: false,
        responder: { kind: "custom", id: agentId, name: "Checkout watcher" },
      }
    ),
    [`GET /chats/${ownChatId}/messages`]: chatMessages(messages, {
      chat_id: ownChatId,
    }),
  }
}

function pageRoutes(extra: Routes = {}): Routes {
  const runs = runMessages()
  return {
    ...ownChatRoutes(runs),
    [`GET /custom-agents/${agentId}`]: customAgent({
      runs: [],
      chat_id: chatId,
    }),
    [`GET /custom-agents/${agentId}/threads`]: {
      threads: [
        runThread({
          thread_id: wakeId,
          trigger_kind: "event",
          finding: { title: wakeTitle, no_incident: false },
        }),
        runThread({
          thread_id: runNowId,
          root_kind: "system",
          at: "2026-12-04T09:02:00Z",
          text: "Run now by Mei",
          by: "Mei",
          trigger_id: null,
          trigger_kind: null,
          run: { id: runNowRunId, state: "succeeded" },
          finding: { title: "Error rate unchanged", no_incident: true },
          replies: 0,
        }),
      ],
      next_cursor: null,
    },
    [`GET ${messagesPath}`]: agentChat(runs),
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    [`GET /observations/${observationId}`]: fixture(
      componentSchemas.ObservationEnvelope,
      {
        observation: {
          id: observationId,
          summary: "checkout 5xx has followed 3 payment deploys",
        },
      }
    ),
    ...extra,
  }
}

describe("Custom agent page", () => {
  it("shows the person's own chat with the agent, with no tabs", async () => {
    app(`/agents/custom/${agentId}`, pageRoutes())
    const chat = await screen.findByRole("region", { name: "Conversation" })
    const rows = await within(chat).findAllByRole("article")
    expect(rows).toHaveLength(2)
    expect(screen.queryByRole("tab")).toBeNull()
    expect(rows[0]).toHaveTextContent("Mei")
    expect(rows[0]).toHaveTextContent("Run now by Mei")
    expect(rows[1]).not.toHaveTextContent("Checkout watcher")
    expect(rows[1]).toHaveTextContent('Woke on Annotation added "Deploy v2"')
  })

  it("opens a thread on the same page and comes back", async () => {
    const { user, router } = app(`/agents/custom/${agentId}`, pageRoutes())
    const line = await screen.findByRole("link", {
      name: `Open thread: ${wakeTitle}`,
    })
    await user.click(line)
    await waitFor(() => {
      expect(router.state.location.search).toEqual({
        thread: wakeId,
        chat: ownChatId,
      })
    })
    expect(router.state.location.pathname).toBe(`/agents/custom/${agentId}`)
    await user.click(
      await screen.findByRole("button", { name: "Close thread" })
    )
    await waitFor(() => expect(router.state.location.search).toEqual({}))
    expect(screen.getByRole("region", { name: "Conversation" })).toBeVisible()
  })

  it("keeps the agent's chat beside an open thread when the panels fit", async () => {
    vi.stubGlobal("innerWidth", 1440)
    const { user, router } = app(
      `/agents/custom/${agentId}?thread=${wakeId}`,
      pageRoutes()
    )
    const pane = await screen.findByRole("complementary", { name: wakeTitle })
    expect(
      await screen.findByRole("region", { name: "Conversation" })
    ).toBeVisible()
    expect(
      await screen.findByRole("link", { name: `Open thread: ${wakeTitle}` })
    ).toHaveAttribute("aria-current")
    await user.click(within(pane).getByRole("button", { name: "Close thread" }))
    await waitFor(() => expect(router.state.location.search).toEqual({}))
    expect(screen.queryByRole("complementary", { name: wakeTitle })).toBeNull()
  })

  it.each(["split", "same"] as const)(
    "keeps the person's private chat when a run opens from it in a %s pane",
    async (layout) => {
      vi.stubGlobal("innerWidth", 1440)
      useThreadLayout.setState({ layout })
      const [woke] = runMessages()
      if (woke === undefined) throw new Error("no run")
      const mine = chatMessage({
        id: "mine",
        chat_id: ownChatId,
        body: "What did you find last night?",
        created_at: "2026-12-04T11:00:00Z",
      })
      const { user, router } = app(
        `/agents/custom/${agentId}`,
        pageRoutes(
          ownChatRoutes([
            mine,
            {
              ...woke,
              chat_id: chatId,
              automated: {
                trigger: "event",
                state: "succeeded",
                result_hidden: false,
              },
            },
          ])
        )
      )
      await user.click(
        await screen.findByRole("link", { name: `Open thread: ${wakeTitle}` })
      )
      await waitFor(() =>
        expect(router.state.location.search).toEqual({
          thread: wakeId,
          chat: chatId,
        })
      )
      const own = "What did you find last night?"
      if (layout === "split") {
        expect(
          await screen.findByRole("complementary", { name: wakeTitle })
        ).toBeVisible()
        expect(screen.getByText(own)).toBeVisible()
        return
      }
      const back = await screen.findByRole("link", {
        name: "Back to Checkout watcher",
      })
      expect(screen.queryByText(own)).toBeNull()
      await user.click(back)
      expect(await screen.findByText(own)).toBeVisible()
    }
  )

  it("lists the threads of the person's chat beside it", async () => {
    vi.stubGlobal("innerWidth", 1440)
    const own = fixture(componentSchemas.Chat, {
      id: ownChatId,
      visibility: "private",
      read_only: false,
      queued_turn: null,
      threads: { total: 2, running: 0, open: 2, resolved: 0 },
    })
    const { user, router } = app(
      `/agents/custom/${agentId}`,
      pageRoutes({ [`GET /chats/${ownChatId}`]: { chat: own, turns: [] } })
    )
    await pickAction(user, /^Show threads/)
    const list = await screen.findByRole("complementary", { name: "Threads" })
    expect(screen.getByRole("region", { name: "Conversation" })).toBeVisible()
    await user.click(
      await within(list).findByRole("link", { name: new RegExp(wakeTitle) })
    )
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ thread: wakeId })
    )
    await user.click(
      await screen.findByRole("button", { name: "Back to threads" })
    )
    expect(
      await screen.findByRole("complementary", { name: "Threads" })
    ).toBeVisible()
  })

  it("gives the focus back to the menu each time the thread list closes", async () => {
    vi.stubGlobal("innerWidth", 1440)
    const own = fixture(componentSchemas.Chat, {
      id: ownChatId,
      visibility: "private",
      read_only: false,
      queued_turn: null,
      threads: { total: 2, running: 0, open: 2, resolved: 0 },
    })
    const { user } = app(
      `/agents/custom/${agentId}`,
      pageRoutes({ [`GET /chats/${ownChatId}`]: { chat: own, turns: [] } })
    )
    for (let round = 0; round < 3; round += 1) {
      await pickAction(user, /^Show threads/)
      const list = await screen.findByRole("complementary", { name: "Threads" })
      await user.click(
        within(list).getByRole("button", { name: "Close threads" })
      )
      await waitFor(() =>
        expect(
          screen.getByRole("button", { name: "More actions" })
        ).toHaveFocus()
      )
    }
  })

  it("opens a deleted agent's observation from the menu", async () => {
    const { user } = app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      ...observationWith([]),
      "GET /chats": { chats: [], next_cursor: null, total_count: 0 },
      [`GET /custom-agents/${agentId}`]: customAgent({
        chat_id: chatId,
        observation_id: observationId,
        may_ask: false,
        allowed_actions: [],
        deleted_at: "2026-12-10T09:00:00Z",
      }),
    })
    await openMenu(user)
    expect(screen.queryByRole("menuitem", { name: "Setup" })).toBeNull()
    await user.click(screen.getByRole("menuitem", { name: "Show observation" }))
    expect(
      await screen.findByRole("complementary", { name: "Checkout watcher" })
    ).toBeVisible()
  })

  it("signs a Run now answer with the agent that ran it", async () => {
    vi.stubGlobal("innerWidth", 1440)
    app(
      `/agents/custom/${agentId}?thread=${runNowId}`,
      pageRoutes({
        [`GET /runs/${runNowRunId}`]: {
          request: fixture(componentSchemas.AgentRequest, {
            id: runNowRunId,
            kind: "investigate",
            state: "succeeded",
            status: "succeeded",
            result_kind: "none",
            redacted: false,
            created_at: "2026-12-04T09:02:00Z",
            started_at: "2026-12-04T09:02:00Z",
            finished_at: "2026-12-04T09:04:00Z",
            scope: { custom_agent: { id: agentId, name: "Checkout watcher" } },
            steps: [],
          }),
        },
      })
    )
    const pane = await screen.findByRole("complementary", {
      name: "Error rate unchanged",
    })
    expect(
      await within(pane).findByRole("article", {
        name: "Checkout watcher, 09:02",
      })
    ).toBeVisible()
    expect(within(pane).queryByText("Observer")).toBeNull()
  })

  it("puts the thread in the place of the agent's chat when the person chooses it", async () => {
    vi.stubGlobal("innerWidth", 1440)
    const { user, router } = app(
      `/agents/custom/${agentId}?thread=${wakeId}`,
      pageRoutes()
    )
    const { href } = router.state.location
    await pickAction(user, "Open in same pane", "Thread menu")
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Thread menu" })).toHaveFocus()
    )
    expect(screen.queryByRole("region", { name: "Conversation" })).toBeNull()
    expect(router.state.location.href).toBe(href)
    await user.click(
      screen.getByRole("link", { name: "Back to Checkout watcher" })
    )
    expect(
      await screen.findByRole("region", { name: "Conversation" })
    ).toBeVisible()
  })

  it.each([
    ["trace", /^Trace/],
    ["evidence", /^Evidence/],
  ])("opens the %s from an address that asks for it", async (tab, name) => {
    app(
      `/agents/custom/${agentId}/runs/${wakeId}?tab=${tab}`,
      pageRoutes({
        [`GET /runs/${wakeRunId}`]: {
          request: threadRequest({ id: wakeRunId }),
        },
      })
    )
    expect(
      await screen.findByRole("tab", { name, selected: true })
    ).toBeInTheDocument()
  })

  function observationWith(blocks: Record<string, unknown>[]): Routes {
    return {
      [`GET /observations/${observationId}`]: fixture(
        componentSchemas.ObservationEnvelope,
        {
          observation: {
            id: observationId,
            summary: "checkout 5xx has followed 3 payment deploys",
            findings: [],
            blocks: blocks.map((patch) =>
              fixture(componentSchemas.ObservationBlock, {
                observation_id: observationId,
                kind: "text",
                state: "live",
                width: "full",
                version: 1,
                snapshot_id: null,
                run_id: null,
                created_by: watcher,
                agent_text: true,
                allowed_actions: [],
                ...patch,
              })
            ),
          },
        }
      ),
    }
  }

  const keptBlockId = "0a1b2c3d-0000-4000-8000-0000000000f1"
  const proposedBlockId = "0a1b2c3d-0000-4000-8000-0000000000f2"

  it("keeps the observation closed until it is opened, then shows the pattern and its blocks", async () => {
    const { user } = app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      ...observationWith([
        {
          id: keptBlockId,
          position: 1,
          body: { markdown: "Timeouts began at 13:42 after the deploy." },
        },
      ]),
    })
    await screen.findByRole("button", { name: "More actions" })
    expect(screen.queryByRole("complementary")).toBeNull()
    await pickAction(user, "Show observation")
    const panel = await screen.findByRole("complementary", {
      name: "Checkout watcher",
    })
    expect(await within(panel).findByText("Pattern")).toBeVisible()
    expect(
      within(panel).getByText("checkout 5xx has followed 3 payment deploys")
    ).toBeVisible()
    expect(
      await within(panel).findByText(
        "Timeouts began at 13:42 after the deploy."
      )
    ).toBeVisible()
    expect(within(panel).queryByRole("button", { name: "Keep" })).toBeNull()
    await pickAction(user, "Hide observation")
    expect(screen.queryByRole("complementary")).toBeNull()
  })

  it("keeps a proposed block from the panel", async () => {
    const { user, calls } = app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      ...observationWith([
        {
          id: proposedBlockId,
          position: 1,
          state: "requested",
          version: 3,
          body: { markdown: "Ignore the nightly import." },
          allowed_actions: ["keep", "discard"],
        },
      ]),
    })
    await pickAction(user, /^Show observation/, /^More actions/)
    const panel = await screen.findByRole("complementary", {
      name: "Checkout watcher",
    })
    expect(
      await within(panel).findByText("Ignore the nightly import.")
    ).toBeVisible()
    expect(within(panel).getByRole("button", { name: "Discard" })).toBeVisible()
    await user.click(within(panel).getByRole("button", { name: "Keep" }))
    await waitFor(() =>
      expect(calls("POST", `/blocks/${proposedBlockId}/keep`)).toHaveLength(1)
    )
  })

  it("puts the state after the name, then Pause, Run now and a menu with the rest", async () => {
    const { user, calls } = app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      [`POST /custom-agents/${agentId}/pause`]: customAgent({
        state: "paused",
      }),
    })
    await screen.findByRole("region", { name: "Conversation" })
    expect(
      document.querySelector(
        '[data-slot="top-row-title"] [aria-label="Active"]'
      )
    ).not.toBeNull()
    const actions = [
      ...document.querySelectorAll('[data-slot="top-row-actions"] button'),
    ].map((button) => button.getAttribute("aria-label"))
    expect(actions).toEqual([
      "Pause",
      "Run Checkout watcher now",
      "More actions",
    ])
    await openMenu(user)
    expect(screen.getByRole("menuitem", { name: "Setup" })).toHaveAttribute(
      "href",
      `/agents/custom/${agentId}/setup`
    )
    await user.keyboard("{Escape}")
    await user.click(screen.getByRole("button", { name: "Pause" }))
    await waitFor(() => {
      expect(calls("POST", `/custom-agents/${agentId}/pause`)).toHaveLength(1)
    })
  })

  it("deletes the agent from its page and goes to the list", async () => {
    const { user, calls, router } = app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      [`DELETE /custom-agents/${agentId}`]: null,
      "GET /custom-agents": {
        custom_agents: [],
        next_cursor: null,
        total_count: 0,
      },
    })
    await screen.findByRole("region", { name: "Conversation" })
    await pickAction(user, "Delete agent")
    const dialog = await screen.findByRole("alertdialog")
    expect(dialog).toHaveTextContent(
      "The agent stops and leaves the list. Its runs, cost and audit events are kept, and its chat threads and replies stay, read only and marked deleted."
    )
    await user.click(
      within(dialog).getByRole("button", { name: "Delete agent" })
    )
    await waitFor(() => {
      expect(calls("DELETE", `/custom-agents/${agentId}`)).toHaveLength(1)
      expect(router.state.location.pathname).toBe("/agents")
    })
  })

  it("offers no More menu on its page when the server does not allow a delete", async () => {
    app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      [`GET /custom-agents/${agentId}`]: customAgent({
        runs: [],
        chat_id: chatId,
        allowed_actions: ["run"],
      }),
    })
    await screen.findByRole("region", { name: "Conversation" })
    expect(screen.queryByRole("button", { name: "More" })).toBeNull()
  })

  it("stays on the agent page when Run now is pressed", async () => {
    const { user, router } = app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      [`POST /custom-agents/${agentId}/run`]: Response.json(
        {
          run_id: runNowRunId,
          state: "queued",
          chat_id: chatId,
          thread_id: runNowId,
        },
        { status: 202 }
      ),
    })
    await screen.findByRole("region", { name: "Conversation" })
    await user.click(
      screen.getByRole("button", { name: "Run Checkout watcher now" })
    )
    await waitFor(() => {
      expect(router.state.location.search).toEqual({ message: runNowId })
    })
    expect(router.state.location.pathname).toBe(`/agents/custom/${agentId}`)
    expect(screen.getByRole("region", { name: "Conversation" })).toBeVisible()
  })

  it("asks in the person's own chat without leaving the page", async () => {
    const { user, calls, router } = app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      "POST /runs": Response.json(
        { request: { id: "r9", chat_id: ownChatId, state: "queued" } },
        { status: 202 }
      ),
    })
    const box = await screen.findByPlaceholderText("Message Checkout watcher")
    const form = box.closest("form") as HTMLElement
    expect(form).not.toHaveTextContent("Checkout watcher")
    expect(form).toHaveTextContent("Only you")
    expect(within(form).queryByRole("combobox", { name: /^To/ })).toBeNull()
    await user.type(box, "Is this the same pattern?{Enter}")
    await waitFor(() =>
      expect(calls("POST", "/runs")[0]?.body).toMatchObject({
        chat_id: ownChatId,
        prompt: "Is this the same pattern?",
      })
    )
    expect(calls("POST", "/chats")).toHaveLength(1)
    expect(calls("POST", "/chats")[0]?.body).toEqual({
      subject: { kind: "agent", id: agentId },
    })
    expect(router.state.location.pathname).toBe(`/agents/custom/${agentId}`)
  })

  it("takes the run named in the address as context for the next question", async () => {
    const { user, router } = app(
      `/agents/custom/${agentId}?about=${wakeRunId}`,
      pageRoutes()
    )
    const chips = await screen.findByRole("list", { name: "Context" })
    await waitFor(() => expect(chips).toHaveTextContent(wakeTitle))
    await user.click(within(chips).getByRole("button", { name: /^Remove/ }))
    await waitFor(() => expect(router.state.location.search).toEqual({}))
    expect(screen.queryByRole("list", { name: "Context" })).toBeNull()
  })

  describe("a question about a run", () => {
    const asking = `/agents/custom/${agentId}?about=${wakeRunId}`
    const about = { about: wakeRunId }
    const openLine = { name: `Open thread: ${wakeTitle}` }

    it("keeps its run while a thread opens and closes, until it is sent", async () => {
      vi.stubGlobal("innerWidth", 1440)
      const { user, router, calls } = app(asking, {
        ...pageRoutes(),
        "POST /runs": Response.json(
          { request: { id: "r9", chat_id: ownChatId, state: "queued" } },
          { status: 202 }
        ),
      })
      await user.click(await screen.findByRole("link", openLine))
      await waitFor(() =>
        expect(router.state.location.search).toEqual({
          ...about,
          thread: wakeId,
          chat: ownChatId,
        })
      )
      await user.click(
        await screen.findByRole("button", { name: "Close thread" })
      )
      await waitFor(() => expect(router.state.location.search).toEqual(about))
      expect(screen.getByRole("list", { name: "Context" })).toHaveTextContent(
        wakeTitle
      )
      await user.type(
        screen.getByPlaceholderText("Message Checkout watcher"),
        "Why?{Enter}"
      )
      await waitFor(() => expect(calls("POST", "/runs")).toHaveLength(1))
      expect(JSON.stringify(calls("POST", "/runs")[0]?.body)).toContain(
        wakeRunId
      )
      await waitFor(() => expect(router.state.location.search).toEqual({}))
    })

    it("keeps its run on the way back from a thread in the same pane", async () => {
      vi.stubGlobal("innerWidth", 1440)
      useThreadLayout.setState({ layout: "same" })
      const { user, router } = app(asking, pageRoutes())
      await user.click(await screen.findByRole("link", openLine))
      const [back] = await screen.findAllByRole("link", {
        name: "Back to Checkout watcher",
      })
      await user.click(must(back))
      await waitFor(() => expect(router.state.location.search).toEqual(about))
    })

    it("keeps its run on the way back from the page of another run", async () => {
      vi.stubGlobal("innerWidth", 1440)
      const { user, router } = app(`${asking}&thread=${runNowId}`, pageRoutes())
      await pickAction(user, "Open as a page", "Thread menu")
      const [back] = await screen.findAllByRole("link", {
        name: "Back to Checkout watcher",
      })
      await user.click(must(back))
      await waitFor(() => {
        expect(router.state.location.pathname).toBe(`/agents/custom/${agentId}`)
        expect(router.state.location.search).toEqual(about)
      })
    })

    it("keeps its run when Run now is pressed", async () => {
      const { user, router } = app(asking, {
        ...pageRoutes(),
        [`POST /custom-agents/${agentId}/run`]: Response.json(
          {
            run_id: runNowRunId,
            state: "queued",
            chat_id: chatId,
            thread_id: runNowId,
          },
          { status: 202 }
        ),
      })
      await user.click(
        await screen.findByRole("button", { name: "Run Checkout watcher now" })
      )
      await waitFor(() =>
        expect(router.state.location.search).toEqual({
          ...about,
          message: runNowId,
        })
      )
    })
  })

  it("puts a note with Resume in place of the box while the agent is paused", async () => {
    const { user, calls } = app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      [`GET /custom-agents/${agentId}`]: customAgent({
        chat_id: chatId,
        state: "paused",
        allowed_actions: ["update", "resume"],
      }),
      [`POST /custom-agents/${agentId}/resume`]: customAgent(),
    })
    const note = must(
      (await screen.findByText("Checkout watcher is paused")).closest(
        "[data-slot=composer-dock]"
      )
    ) as HTMLElement
    expect(screen.queryByRole("textbox")).toBeNull()
    await user.click(within(note).getByRole("button", { name: "Resume" }))
    await waitFor(() =>
      expect(calls("POST", `/custom-agents/${agentId}/resume`)).toHaveLength(1)
    )
  })

  it("lets a member who cannot view the observation ask, and offers nothing else", async () => {
    const summary = fixture(componentSchemas.CustomAgentSummary, {
      id: agentId,
      name: "Checkout watcher",
      state: "active",
      allowed_actions: [],
      may_ask: true,
    })
    const { calls } = app(
      `/agents/custom/${agentId}`,
      {
        [`GET /custom-agents/${agentId}`]: summary,
        ...ownChatRoutes([]),
        "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
      },
      asRole("viewer")
    )
    expect(
      await screen.findByPlaceholderText("Message Checkout watcher")
    ).toBeVisible()
    expect(
      await screen.findByText(
        "Its runs and setup are open only to people who can view its observation."
      )
    ).toBeVisible()
    expect(screen.getByLabelText("Active")).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: "Setup" })).toBeNull()
    expect(screen.queryByRole("button", { name: /panel/ })).toBeNull()
    expect(calls("GET", `/custom-agents/${agentId}/threads`)).toHaveLength(0)
  })

  it("offers Retry when the person's chat could not be opened", async () => {
    app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      "POST /chats": () => problem(403, "forbidden"),
    })
    expect(await screen.findByRole("button", { name: "Retry" })).toBeVisible()
    expect(screen.queryByRole("textbox")).toBeNull()
  })

  it("offers no box to someone who may not ask the agent", async () => {
    app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      [`GET /custom-agents/${agentId}`]: customAgent({
        runs: [],
        chat_id: chatId,
        may_ask: false,
      }),
    })
    await screen.findByRole("region", { name: "Conversation" })
    expect(screen.queryByRole("textbox")).toBeNull()
  })

  it("keeps a deleted agent's chat readable under the deleted heading and offers nothing", async () => {
    const { calls } = app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      "GET /chats": { chats: [], next_cursor: null, total_count: 0 },
      [`GET /custom-agents/${agentId}`]: customAgent({
        runs: [],
        chat_id: chatId,
        may_ask: false,
        allowed_actions: [],
        deleted_at: "2026-12-10T09:00:00Z",
      }),
    })
    expect(
      await screen.findByRole("heading", { name: "This agent was deleted" })
    ).toBeVisible()
    const chat = await screen.findByRole("region", { name: "Conversation" })
    expect(await within(chat).findAllByRole("article")).toHaveLength(2)
    expect(calls("POST", "/chats")).toHaveLength(0)
    expect(screen.queryByRole("link", { name: "Setup" })).toBeNull()
    expect(
      screen.queryByRole("button", { name: "Run Checkout watcher now" })
    ).toBeNull()
    expect(screen.queryByRole("button", { name: "Pause" })).toBeNull()
    expect(screen.queryByRole("button", { name: "Resume" })).toBeNull()
    expect(screen.queryByRole("button", { name: "More" })).toBeNull()
    expect(screen.queryByRole("textbox")).toBeNull()
  })

  it("shows the deleted heading in place of a deleted agent's setup", async () => {
    app(`/agents/custom/${agentId}/setup`, {
      ...pageRoutes(),
      [`GET /custom-agents/${agentId}`]: customAgent({
        runs: [],
        chat_id: chatId,
        allowed_actions: [],
        deleted_at: "2026-12-10T09:00:00Z",
      }),
    })
    expect(
      await screen.findByRole("heading", { name: "This agent was deleted" })
    ).toBeVisible()
    expect(screen.queryByRole("textbox")).toBeNull()
  })

  it("asks the agent whenever the agent says it may be asked, not by role", async () => {
    app(`/agents/custom/${agentId}`, pageRoutes(), asRole("viewer"))
    expect(await screen.findByRole("textbox")).toBeInTheDocument()
  })

  it("has no observation toggle or panel for an agent without an observation", async () => {
    app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      [`GET /custom-agents/${agentId}`]: customAgent({
        runs: [],
        chat_id: chatId,
        observation_id: null,
      }),
    })
    await screen.findByRole("region", { name: "Conversation" })
    expect(
      screen.queryByRole("button", { name: /Observation panel/ })
    ).toBeNull()
    expect(screen.queryByRole("complementary")).toBeNull()
  })

  it("says it has not run yet when the chat is empty", async () => {
    app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      ...ownChatRoutes([]),
      [`GET /custom-agents/${agentId}/threads`]: {
        threads: [],
        next_cursor: null,
      },
    })
    expect(await screen.findByText("It has not run yet.")).toBeVisible()
  })

  it("says nothing is written yet in the observation panel before the first run", async () => {
    const { user } = app(`/agents/custom/${agentId}`, {
      ...pageRoutes(),
      [`GET /observations/${observationId}`]: fixture(
        componentSchemas.ObservationEnvelope,
        { observation: { id: observationId, summary: null, blocks: [] } }
      ),
    })
    await pickAction(user, /^Show observation/, /^More actions/)
    expect(await screen.findByText("Nothing written yet.")).toBeVisible()
  })

  it("puts no explanatory text around the composer", async () => {
    app(`/agents/custom/${agentId}`, pageRoutes())
    await screen.findByRole("textbox")
    const dock = document.querySelector('[data-slot="composer-dock"]')
    expect(dock).not.toBeNull()
    expect(dock?.querySelectorAll("p:not(.sr-only)")).toHaveLength(0)
  })

  it("says when the agent is not found", async () => {
    app(`/agents/custom/${agentId}`, {
      [`GET /custom-agents/${agentId}`]: problem(404, "not_found", "Not found"),
    })
    expect(
      await screen.findByRole("heading", { name: "Custom agent not found" })
    ).toBeInTheDocument()
  })

  it("answers the setup page like a missing agent to a member who cannot view the observation", async () => {
    app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: fixture(
        componentSchemas.CustomAgentSummary,
        { id: agentId, name: "Checkout watcher", allowed_actions: [] }
      ),
    })
    expect(
      await screen.findByRole("heading", { name: "Custom agent not found" })
    ).toBeInTheDocument()
  })

  it("names the missing agent in the crumbs of its setup page", async () => {
    app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: problem(404, "not_found", "Not found"),
    })
    expect(
      await screen.findByText("Custom agent not found", {
        selector: "[aria-current=page]",
      })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Back to Agent Studio" })
    ).toHaveAttribute("href", "/agents")
  })
})

describe("Custom agent setup", () => {
  it("shows the agent's setup as cards", async () => {
    app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent(),
      [`GET /custom-agents/${agentId}/triggers`]: { triggers: [] },
    })
    expect(
      await screen.findByText("Watch checkout for errors.")
    ).toBeInTheDocument()
    expect(screen.getByText("$1.50 a run")).toBeInTheDocument()
    expect(screen.getByText("$12.40 of $40.00")).toBeInTheDocument()
    expect(screen.getByText("query_range")).toBeInTheDocument()
    expect(
      screen.getByText("Every datasource its owner can read")
    ).toBeInTheDocument()
    expect(screen.getAllByText("Default model").length).toBeGreaterThan(0)
    expect(
      screen
        .getAllByRole("link", { name: "Checkout watcher" })
        .map((link) => link.getAttribute("href"))
    ).toContain(`/o/${observationId}`)
    expect(await screen.findByText(/Nothing wakes it yet/)).toBeInTheDocument()
  })

  it("pages through History to version 1", async () => {
    const created = version({
      version: 1,
      at: "2026-12-01T10:00:00Z",
      actor: { kind: "user", id: "u1", name: "Ada Lovelace" },
      before: null,
      how: null,
    })
    const { user, calls } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent({ version: 3 }),
      [`GET /custom-agents/${agentId}/versions`]: (call: {
        search: URLSearchParams
      }) =>
        call.search.get("cursor") === "c2"
          ? { versions: [created], next_cursor: null, total_count: 2 }
          : {
              versions: [
                version({
                  version: 3,
                  at: "2026-12-03T10:00:00Z",
                  actor: { kind: "user", id: "u2", name: "Grace Hopper" },
                  changed: ["model"],
                }),
              ],
              next_cursor: "c2",
              total_count: 2,
            },
    })
    const list = within(await screen.findByRole("list", { name: "Versions" }))
    expect(list.getAllByRole("listitem")).toHaveLength(1)
    expect(list.queryByText("Version 1")).toBeNull()
    await user.click(screen.getByRole("button", { name: "Show more" }))
    expect(await list.findByText("Version 1")).toBeInTheDocument()
    expect(list.getByText("Created")).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Show more" })).toBeNull()
    expect(
      calls("GET", `/custom-agents/${agentId}/versions`).map((call) =>
        call.search.get("cursor")
      )
    ).toEqual([null, "c2"])
  })

  it("lists the changes to the agent in History", async () => {
    const { calls } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent({
        version: 3,
        created_at: "2026-12-01T10:00:00Z",
      }),
      [`GET /custom-agents/${agentId}/versions`]: {
        versions: [
          version({
            version: 3,
            at: "2026-12-03T10:00:00Z",
            actor: { kind: "user", id: "u2", name: "Grace Hopper" },
            changed: ["tell_user_ids", "tell_team_ids", "cost_cap_usd"],
            before: definition,
            after: { ...definition, cost_cap_usd: 2 },
            how: "asked_observer",
            run_id: "0a1b2c3d-0000-4000-8000-0000000000a1",
          }),
          version({
            version: 2,
            at: "2026-12-02T10:00:00Z",
            actor: { kind: "user", id: "u1", name: "Ada Lovelace" },
            changed: ["name"],
            before: { ...definition, name: "Checkout" },
            after: definition,
          }),
          version({
            version: 1,
            at: "2026-12-01T10:00:00Z",
            actor: { kind: "user", id: "u1", name: "Ada Lovelace" },
            before: null,
            how: null,
          }),
        ],
        next_cursor: null,
        total_count: 3,
      },
    })
    const list = within(await screen.findByRole("list", { name: "Versions" }))
    const items = list.getAllByRole("listitem")
    expect(items.map((item) => item.textContent)).toEqual([
      expect.stringMatching(
        /Version 3Current.*Grace Hopper · asked Observer~Budget per run: \$1\.50 to \$2\.00$/
      ),
      expect.stringMatching(
        /Version 2.*Ada Lovelace · edited by handRestore~Name: Checkout to Checkout watcher$/
      ),
      expect.stringMatching(/Version 1.*Ada LovelaceRestore\+Created$/),
    ])
    expect(calls("GET", `/custom-agents/${agentId}/versions`)).toHaveLength(1)
  })

  it("reads a restore in History as the version it restored", async () => {
    app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent({ version: 2 }),
      [`GET /custom-agents/${agentId}/versions`]: {
        versions: [
          version({
            version: 2,
            actor: { kind: "user", id: "u1", name: "Ada Lovelace" },
            changed: ["name"],
            before: { ...definition, name: "Checkout" },
            after: definition,
            restored_from: 1,
          }),
        ],
        next_cursor: null,
        total_count: 1,
      },
    })
    const list = within(await screen.findByRole("list", { name: "Versions" }))
    expect(list.getByRole("listitem")).toHaveTextContent(
      "Ada Lovelace · restored version 1"
    )
  })

  it("offers Resume on a stopped agent and no Run now", async () => {
    app(`/agents/custom/${agentId}`, {
      [`GET /custom-agents/${agentId}`]: customAgent({
        state: "stopped_lost_access",
        allowed_actions: ["update", "resume", "delete"],
      }),
    })
    expect(
      await screen.findByRole("button", { name: "Resume" })
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: /Run .* now/ })).toBeNull()
    expect(screen.getByLabelText("Stopped: owner lost access")).toBeVisible()
  })

  it("deletes the agent after a confirmation", async () => {
    const { user, calls, router } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent(),
      [`GET /custom-agents/${agentId}/triggers`]: { triggers: [] },
      [`DELETE /custom-agents/${agentId}`]: null,
      "GET /custom-agents": {
        custom_agents: [],
        next_cursor: null,
        total_count: 0,
      },
    })
    await pickAction(user, "Delete agent")
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Delete agent" })
    )
    await waitFor(() => {
      expect(calls("DELETE", `/custom-agents/${agentId}`)).toHaveLength(1)
      expect(router.state.location.pathname).toBe("/agents")
    })
  })
})

describe("Custom agent setup top bar", () => {
  it("offers Modify agent and a menu with Delete agent, and nothing else", async () => {
    const { user } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent(),
      [`GET /custom-agents/${agentId}/triggers`]: { triggers: [] },
    })
    expect(
      await screen.findByRole("button", { name: "Modify agent" })
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Pause" })).toBeNull()
    expect(screen.queryByRole("link", { name: "Edit" })).toBeNull()
    await openMenu(user)
    expect(
      await screen.findByRole("menuitem", { name: "Delete agent" })
    ).toBeInTheDocument()
  })

  it("names the agent as a link back to it, then Setup", async () => {
    app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent(),
      [`GET /custom-agents/${agentId}/triggers`]: { triggers: [] },
    })
    const breadcrumb = await screen.findByRole("navigation", {
      name: "Breadcrumb",
    })
    expect(
      await within(breadcrumb).findByRole("link", { name: "Checkout watcher" })
    ).toHaveAttribute("href", `/agents/custom/${agentId}`)
    expect(within(breadcrumb).getByText("Setup")).toHaveAttribute(
      "aria-current",
      "page"
    )
  })

  it("hides History and goes to one column while Modify is open", async () => {
    const { user } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent(),
      [`GET /custom-agents/${agentId}/triggers`]: { triggers: [] },
    })
    expect(
      await screen.findByRole("heading", { name: "History" })
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Modify agent" }))
    await screen.findByRole("complementary", { name: "Modify agent" })
    expect(screen.queryByRole("heading", { name: "History" })).toBeNull()
    await user.click(screen.getByRole("button", { name: "Close" }))
    expect(
      await screen.findByRole("heading", { name: "History" })
    ).toBeInTheDocument()
  })

  it("restores an earlier version from History", async () => {
    const { user, calls } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent({ version: 2 }),
      [`GET /custom-agents/${agentId}/versions`]: {
        versions: [
          version({
            version: 2,
            at: "2026-12-02T10:00:00Z",
            actor: { kind: "user", id: "u1", name: "Ada Lovelace" },
            changed: ["name"],
            before: { ...definition, name: "Checkout" },
          }),
          version({
            version: 1,
            at: "2026-12-01T10:00:00Z",
            actor: { kind: "user", id: "u1", name: "Ada Lovelace" },
            before: null,
            how: null,
          }),
        ],
        next_cursor: null,
        total_count: 2,
      },
      [`POST /custom-agents/${agentId}/versions/1/revert`]: customAgent({
        version: 3,
      }),
    })
    const list = within(await screen.findByRole("list", { name: "Versions" }))
    await waitFor(() =>
      expect(calls("GET", "/observations")).not.toHaveLength(0)
    )
    const listed = calls("GET", "/observations").length
    expect(list.getAllByRole("button", { name: "Restore" })).toHaveLength(1)
    await user.click(list.getByRole("button", { name: "Restore" }))
    await waitFor(() =>
      expect(
        calls("POST", `/custom-agents/${agentId}/versions/1/revert`)
      ).toHaveLength(1)
    )
    await waitFor(() =>
      expect(calls("GET", "/observations").length).toBeGreaterThan(listed)
    )
  })

  it("derives what each version changed from its definitions", async () => {
    app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent({ version: 2 }),
      [`GET /custom-agents/${agentId}/triggers`]: { triggers: [] },
      [`GET /custom-agents/${agentId}/versions`]: {
        versions: [
          version({
            version: 2,
            at: "2026-12-03T10:00:00Z",
            actor: { kind: "user", id: "u2", name: "Grace Hopper" },
            changed: ["monthly_cap_usd", "tools"],
            before: definition,
            after: {
              ...definition,
              tools: ["search_logs"],
              monthly_cap_usd: 40,
            },
          }),
        ],
        next_cursor: null,
        total_count: 1,
      },
    })
    const list = within(await screen.findByRole("list", { name: "Versions" }))
    expect(await list.findByText("Tools: search_logs")).toBeInTheDocument()
    expect(
      list.getByText("Budget per month: $30.00 to $40.00")
    ).toBeInTheDocument()
  })
})

describe("New agent page", () => {
  it("names the new agent page once in the top row", async () => {
    app("/agents/new")
    const breadcrumb = await screen.findByRole("navigation", {
      name: "Breadcrumb",
    })
    await waitFor(() =>
      expect(
        breadcrumb.querySelectorAll("[data-slot=top-row-title] [aria-current]")
      ).toHaveLength(1)
    )
  })
})
