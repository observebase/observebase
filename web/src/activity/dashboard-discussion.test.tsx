import { createRef, useState } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Message, Thread } from "@/comments/thread-queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { problem, serveApi, type Routes } from "@/test/api-routes"
import { renderAuthed } from "@/test/authed-render"
import { pageOf } from "@/test/paged"
import { chatMessages } from "@/test/chat-messages"
import {
  root,
  request as runRequest,
  sharedRoutes,
} from "@/test/thread-fixtures"

import { useActivityStore } from "./activity-store"
import { DashboardDiscussion } from "./dashboard-discussion"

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
      title: "Latency",
      gridPos: { x: 6, y: 0, w: 6, h: 4 },
      datasource: "ch",
      queries: [{ query: "SELECT 2" }],
    },
  ],
}

const author = {
  kind: "user" as const,
  id: "u2",
  name: "Grace",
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
      unverified: { panels: [], variables: [] },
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
    created_at: "2026-12-01T10:00:00Z",
    ...partial,
  })
}

function message(partial: Partially<Message>): Message {
  return fixture(componentSchemas.Message, {
    id: "t1",
    thread_id: "t1",
    is_root: true,
    body: "Errors look high",
    actor: author,
    created_at: "2026-12-01T10:00:00Z",
    edited_at: null,
    reply_to: null,
    block_id: null,
    mentions: [],
    ...partial,
  })
}

function routes(overrides: Routes = {}): Routes {
  return {
    "GET /dashboards/d1": dashboard(),
    "GET /dashboards/d1/revisions": { revisions: [], next_cursor: null },
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /runs": { requests: [], next_cursor: null, summary: null },
    "GET /threads": {
      threads: [],
      messages: [],
      next_cursor: null,
      can_comment: true,
    },
    "GET /mentionables": { users: [], agents: [] },
    "POST /threads": fixture(componentSchemas.ThreadSent, {
      thread: { id: "t9" },
      to: "everyone",
      replayed: false,
    }),
    ...overrides,
  }
}

type Props = Partial<Parameters<typeof DashboardDiscussion>[0]>

function renderDiscussion(props: Props = {}) {
  const onScopeChange = vi.fn()
  const onSelectPanel = vi.fn()
  const composerRef = createRef<HTMLTextAreaElement | null>()
  const view = renderAuthed(
    <DashboardDiscussion
      dashboardId="d1"
      apiId="d1"
      title="Checkout"
      pinned={false}
      madeBy={null}
      panelId={null}
      onScopeChange={onScopeChange}
      onSelectPanel={onSelectPanel}
      composerRef={composerRef}
      focusedThreadId={undefined}
      openThread={{ id: undefined, onOpen: vi.fn(), onBack: vi.fn() }}
      zone={undefined}
      {...props}
    />,
    { path: "/d/$dashboardId/{-$slug}", url: "/d/d1" }
  )
  return { ...view, onScopeChange, onSelectPanel, composerRef }
}

afterEach(() => {
  vi.unstubAllGlobals()
  useActivityStore.setState({
    drafts: {},
    targets: {},
    chats: {},
    focusUntil: 0,
  })
})

describe("DashboardDiscussion", () => {
  it("hands its composer to the page and keeps the draft in the store", async () => {
    serveApi(routes())
    const { user, composerRef } = renderDiscussion()
    const field = await screen.findByRole("textbox")
    await waitFor(() => expect(field).toBeEnabled())
    expect(composerRef.current).toBe(field)
    await user.type(field, "Hold the release")
    expect(useActivityStore.getState().drafts.d1).toBe("Hold the release")
  })

  it("focuses the composer once the threads have loaded", async () => {
    let release: () => void = () => {}
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    serveApi(
      routes({
        "GET /threads": async () => {
          await held
          return {
            threads: [],
            messages: [],
            next_cursor: null,
            can_comment: true,
          }
        },
      })
    )
    useActivityStore.getState().requestComposerFocus()
    renderDiscussion()
    const field = await screen.findByRole("textbox")
    expect(field).toBeDisabled()
    expect(field).not.toHaveFocus()
    expect(useActivityStore.getState().focusUntil).toBeGreaterThan(0)
    release()
    await waitFor(() => expect(field).toHaveFocus())
    expect(useActivityStore.getState().focusUntil).toBe(0)
  })

  it("puts the caret after a prefilled draft when it takes the focus", async () => {
    useActivityStore.getState().setDraft("d1", "Fix the panel")
    serveApi(routes())
    useActivityStore.getState().requestComposerFocus()
    renderDiscussion()
    const field = await screen.findByRole("textbox")
    await waitFor(() => expect(field).toHaveFocus())
    expect(field).toHaveProperty("selectionStart", "Fix the panel".length)
  })

  it("does not focus on its own when nobody asked", async () => {
    serveApi(routes())
    renderDiscussion()
    const field = await screen.findByRole("textbox")
    await waitFor(() => expect(field).toBeEnabled())
    expect(field).not.toHaveFocus()
  })

  it("starts from a draft kept in the store", async () => {
    useActivityStore.getState().setDraft("d1", "Fix the unverified panel")
    serveApi(routes())
    renderDiscussion()
    expect(await screen.findByRole("textbox")).toHaveValue(
      "Fix the unverified panel"
    )
  })

  it("aims the composer at a panel and back at the whole dashboard", async () => {
    serveApi(routes())
    const { user, onScopeChange } = renderDiscussion()
    const on = await screen.findByRole("combobox", { name: "Write on" })
    expect(on).toHaveTextContent("On the whole dashboard")
    await user.click(on)
    await user.click(await screen.findByRole("option", { name: "On Errors" }))
    expect(useActivityStore.getState().targets.d1).toBe("p1")
    expect(onScopeChange).toHaveBeenLastCalledWith(null)
    await waitFor(() =>
      expect(
        screen.getByRole("combobox", { name: "Write on" })
      ).toHaveTextContent("On Errors")
    )
    await user.click(screen.getByRole("combobox", { name: "Write on" }))
    await user.click(
      await screen.findByRole("option", { name: "On the whole dashboard" })
    )
    expect(useActivityStore.getState().targets.d1).toBeNull()
  })

  it("aims at the panel in the address", async () => {
    serveApi(routes())
    renderDiscussion({ panelId: "p2" })
    await waitFor(() =>
      expect(
        screen.getByRole("combobox", { name: "Write on" })
      ).toHaveTextContent("On Latency")
    )
  })

  it("forgets a stored target whose panel is gone", async () => {
    serveApi(routes())
    useActivityStore.getState().setTarget("d1", "removed")
    renderDiscussion()
    await waitFor(() =>
      expect(useActivityStore.getState().targets.d1).toBeNull()
    )
  })

  it("posts a comment on the chosen panel", async () => {
    useActivityStore.getState().setTarget("d1", "p1")
    const { calls } = serveApi(routes())
    const { user } = renderDiscussion()
    await waitFor(() =>
      expect(
        screen.getByRole("combobox", { name: "Write on" })
      ).toHaveTextContent("On Errors")
    )
    const field = await screen.findByRole("textbox")
    await waitFor(() => expect(field).toBeEnabled())
    await user.type(field, "Spike here{Enter}")
    await waitFor(() =>
      expect(calls("POST", "/threads")[0]?.body).toMatchObject({
        target: "dashboard:d1",
        body: "Spike here",
        panel_id: "p1",
      })
    )
  })

  it("names the panel a thread is about and filters nothing out of it", async () => {
    serveApi(
      routes({
        "GET /threads": {
          threads: [thread({ panel_id: "p1" })],
          messages: [message({})],
          next_cursor: null,
          can_comment: true,
        },
      })
    )
    renderDiscussion()
    const list = await screen.findByRole("list", { name: "Discussion" })
    expect(
      await within(list).findByText("Errors look high")
    ).toBeInTheDocument()
    expect(
      await within(list).findByRole("button", { name: "Show Errors" })
    ).toBeInTheDocument()
  })

  it("writes on the whole dashboard while another panel's thread exists", async () => {
    const { calls } = serveApi(
      routes({
        "GET /threads": {
          threads: [thread({ panel_id: "p1" })],
          messages: [message({})],
          next_cursor: null,
          can_comment: true,
        },
      })
    )
    const { user } = renderDiscussion()
    await screen.findByText("Errors look high")
    const field = await screen.findByRole("textbox")
    await waitFor(() => expect(field).toBeEnabled())
    await user.type(field, "General note{Enter}")
    await waitFor(() => expect(calls("POST", "/threads")).toHaveLength(1))
    expect(calls("POST", "/threads")[0]?.body).not.toHaveProperty("panel_id")
  })

  function threadsOf(...threads: Thread[]) {
    return {
      "GET /threads": {
        threads,
        messages: threads.map((item) =>
          message({ id: item.id, thread_id: item.id })
        ),
        next_cursor: null,
        can_comment: true,
      },
      "GET /objects/thread/card": problem(404, "not_found"),
    }
  }

  it("replies in a thread only when it takes replies", async () => {
    serveApi(routes(threadsOf(thread({ allowed_actions: ["reply"] }))))
    const { user } = renderDiscussion()
    await user.click(
      await screen.findByRole("button", { name: "Reply to Grace" })
    )
    expect(screen.getByText("Replying to Grace")).toBeInTheDocument()
    expect(screen.queryByRole("combobox", { name: "Write on" })).toBeNull()
    expect(screen.queryByRole("button", { name: "Resolve" })).toBeNull()
  })

  it("offers no reply on a thread that refuses replies", async () => {
    serveApi(routes(threadsOf(thread({ allowed_actions: ["resolve"] }))))
    renderDiscussion()
    expect(
      await screen.findByRole("button", { name: "Resolve" })
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Reply to Grace" })).toBeNull()
  })

  it("resolves a thread it may resolve", async () => {
    const { calls } = serveApi(
      routes({
        ...threadsOf(thread({})),
        "POST /threads/t1/resolve": {
          thread: thread({ status: "resolved", allowed_actions: ["reopen"] }),
        },
      })
    )
    const { user } = renderDiscussion()
    await user.click(await screen.findByRole("button", { name: "Resolve" }))
    await waitFor(() =>
      expect(calls("POST", "/threads/t1/resolve")).toHaveLength(1)
    )
  })

  it("hides Resolve while a revision asked in the thread is waiting or running", async () => {
    const running = thread({
      revision: { id: "r1", status: "running" },
    })
    serveApi(routes(threadsOf(running)))
    renderDiscussion()
    expect(
      await screen.findByRole("button", { name: "Reply to Grace" })
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Resolve" })).toBeNull()
  })

  it("reopens a resolved thread", async () => {
    const { calls } = serveApi(
      routes({
        ...threadsOf(
          thread({ status: "resolved", allowed_actions: ["reply", "reopen"] })
        ),
        "POST /threads/t1/reopen": { thread: thread({}) },
      })
    )
    const { user } = renderDiscussion()
    await user.click(
      await screen.findByRole("button", { name: "1 resolved thread" })
    )
    expect(screen.queryByRole("button", { name: "Resolve" })).toBeNull()
    await user.click(screen.getByRole("button", { name: "Reopen" }))
    await waitFor(() =>
      expect(calls("POST", "/threads/t1/reopen")).toHaveLength(1)
    )
  })

  it("starts a new thread on the whole dashboard beside an existing one", async () => {
    const { calls } = serveApi(routes(threadsOf(thread({}))))
    const { user } = renderDiscussion()
    await screen.findByText("Errors look high")
    const field = await screen.findByRole("textbox")
    await waitFor(() => expect(field).toBeEnabled())
    await user.type(field, "Separate question{Enter}")
    await waitFor(() => expect(calls("POST", "/threads")).toHaveLength(1))
    expect(calls("POST", "/threads/t1/messages")).toHaveLength(0)
  })

  it("replies in the thread an inbox link opened", async () => {
    const { calls } = serveApi(
      routes({
        ...threadsOf(thread({})),
        "POST /threads/t1/messages": fixture(componentSchemas.ThreadSent, {
          thread: { id: "t1" },
          to: "everyone",
          replayed: false,
        }),
      })
    )
    const { user } = renderDiscussion({ focusedThreadId: "t1" })
    expect(await screen.findByText("Replying to Grace")).toBeInTheDocument()
    const field = screen.getByRole("textbox")
    await waitFor(() => expect(field).toBeEnabled())
    await user.type(field, "On it{Enter}")
    await waitFor(() =>
      expect(calls("POST", "/threads/t1/messages")).toHaveLength(1)
    )
    expect(calls("POST", "/threads")).toHaveLength(0)
  })

  it.each([
    [
      { comment: false, edit: false },
      {},
      "To comment, ask the users who manage this folder",
    ],
    [
      { comment: true, edit: false },
      {},
      "You can view and comment in Payments.",
    ],
    [
      { comment: true, edit: false },
      { provisioned: true },
      "Duplicate it from the dashboard menu",
    ],
    [
      { comment: true, edit: true },
      { managed_by: "file" as const },
      "comes from a file on the server",
    ],
  ])("explains what %j may do", async (permissions, extra, note) => {
    serveApi(routes({ "GET /dashboards/d1": dashboard(permissions, extra) }))
    renderDiscussion()
    expect(await screen.findByText(note, { exact: false })).toBeInTheDocument()
  })

  it("gives a reader one notice with the access request in place of the composer", async () => {
    serveApi(
      routes({
        "GET /dashboards/d1": dashboard({ comment: false, edit: false }),
        "GET /threads": {
          threads: [],
          messages: [],
          next_cursor: null,
          can_comment: false,
        },
      })
    )
    renderDiscussion()
    expect(
      await screen.findByRole("button", { name: "Request comment access" })
    ).toBeInTheDocument()
    expect(
      screen.getByText("To comment, ask the users who manage this folder", {
        exact: false,
      })
    ).toBeInTheDocument()
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument()
    expect(screen.queryByText(/Users who can comment write here/)).toBeNull()
  })

  it("hands comments to an outside agent when no model is connected", async () => {
    serveApi(
      routes({
        "GET /agent": fixture(componentSchemas.AgentInfo, { available: false }),
      })
    )
    renderDiscussion({ madeBy: "made by Cursor" })
    const note = await screen.findByRole("region", {
      name: "Waiting for Cursor",
    })
    expect(note).toHaveTextContent("observebase threads list d1")
  })

  describe("threads", () => {
    const observer = {
      ...author,
      kind: "agent" as const,
      id: "o1",
      name: "Observer",
      label: "Observer",
      run_id: "r1",
    }
    const mei = { ...author, id: "u3", name: "Mei", label: "Mei" }

    function askedThread(extra: Message[] = []) {
      return {
        threads: [thread({ id: "m1" })],
        messages: [
          message({
            id: "m1",
            thread_id: "m1",
            body: "Why did checkout 5xx jump?",
            run: { id: "r1", status: "succeeded", assigned_kind: "builtin" },
          }),
          message({
            id: "m3",
            thread_id: "m1",
            is_root: false,
            body: "Answered.",
            actor: observer,
            created_at: "2026-12-01T10:02:00Z",
            answer: {
              finding: fixture(componentSchemas.Finding, {
                title: "payment timed out after its 13:40 deploy",
                markdown: "The payment service timed out.",
                agent_request_id: "r1",
              }),
              can_save: false,
              run: null,
            },
          }),
          ...extra,
        ],
        next_cursor: null,
        can_comment: true,
      }
    }

    const inChat = {
      kind: "thread",
      id: "m1",
      parent_id: null,
      title: "",
      text: "",
      links: [{ kind: "chat", id: "c1", parent_id: null }],
      state: { name: "open", allowed_actions: [] },
    }

    function threadRoutes(posted: () => boolean) {
      return routes({
        ...sharedRoutes(runRequest(), {
          id: "m1",
          target: { kind: "dashboard", id: "d1" },
        }),
        "GET /chats/c1": problem(404, "not_found"),
        "GET /chats/c1/messages": chatMessages([root()]),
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
        "GET /threads": () =>
          askedThread(
            posted()
              ? [
                  message({
                    id: "m4",
                    thread_id: "m1",
                    is_root: false,
                    body: "Rolled back",
                    created_at: "2026-12-01T10:05:00Z",
                  }),
                ]
              : []
          ),
        "GET /objects/thread/card": inChat,
      })
    }

    function OpensInPlace() {
      const [open, setOpen] = useState<string | undefined>()
      return (
        <DashboardDiscussion
          dashboardId="d1"
          apiId="d1"
          title="Checkout"
          pinned={false}
          madeBy={null}
          panelId={null}
          onScopeChange={vi.fn()}
          onSelectPanel={vi.fn()}
          composerRef={createRef()}
          focusedThreadId={undefined}
          openThread={{
            id: open,
            onOpen: setOpen,
            onBack: () => setOpen(undefined),
          }}
          zone={undefined}
        />
      )
    }

    it("lists a reply under its comment, with no card for a plain thread", async () => {
      serveApi(
        routes({
          "GET /threads": {
            threads: [thread({})],
            messages: [
              message({}),
              message({
                id: "t2",
                is_root: false,
                body: "Only the payment routes",
                actor: mei,
                created_at: "2026-12-01T10:05:00Z",
              }),
            ],
            next_cursor: null,
            can_comment: true,
          },
          "GET /objects/thread/card": problem(404, "not_found"),
        })
      )
      renderDiscussion()
      const list = await screen.findByRole("list", { name: "Discussion" })
      expect(
        await within(list).findByText("Only the payment routes")
      ).toBeVisible()
      expect(within(list).getAllByText("Errors look high")).toHaveLength(1)
      expect(
        within(list).queryByRole("button", { name: /Open thread/ })
      ).toBeNull()
    })

    it("shows an asked thread as one card named by the answer, never by the comment", async () => {
      serveApi(threadRoutes(() => false))
      const onOpen = vi.fn()
      const { user } = renderDiscussion({
        openThread: { id: undefined, onOpen, onBack: vi.fn() },
      })
      const list = await screen.findByRole("list", { name: "Discussion" })
      const card = await within(list).findByRole("button", {
        name: "Open thread: payment timed out after its 13:40 deploy",
      })
      expect(card).toHaveTextContent("Ask in a thread · Answer")
      expect(
        within(list).getAllByText("Why did checkout 5xx jump?")
      ).toHaveLength(1)
      expect(
        within(list).queryByText("The payment service timed out.")
      ).toBeNull()
      await user.click(card)
      expect(onOpen).toHaveBeenCalledWith("m1")
    })

    it("opens the thread in the panel with the comment box and its Ask tick, and lists a reply sent there on the way back", async () => {
      let posted = false
      const { calls } = serveApi({
        ...threadRoutes(() => posted),
        "POST /threads/m1/messages": () => {
          posted = true
          return fixture(componentSchemas.ThreadSent, { to: "everyone" })
        },
      })
      const { user } = renderAuthed(<OpensInPlace />, {
        path: "/d/$dashboardId/{-$slug}",
        url: "/d/d1",
      })
      await screen.findByRole("list", { name: "Discussion" })
      await user.click(
        await screen.findByRole("button", {
          name: "Open thread: payment timed out after its 13:40 deploy",
        })
      )
      expect(screen.queryByRole("list", { name: "Discussion" })).toBeNull()
      const tick = await screen.findByRole("checkbox", { name: "Ask" })
      expect(tick).not.toBeChecked()
      expect(screen.queryByRole("button", { name: /^Model:/ })).toBeNull()
      await user.type(
        screen.getByRole("textbox", { name: "Message" }),
        "Rolled back{Enter}"
      )
      await waitFor(() =>
        expect(calls("POST", "/threads/m1/messages")).toHaveLength(1)
      )
      await user.click(
        screen.getByRole("button", { name: "Back to discussion" })
      )
      const list = await screen.findByRole("list", { name: "Discussion" })
      expect(await within(list).findByText("Rolled back")).toBeVisible()
    })
  })
})
