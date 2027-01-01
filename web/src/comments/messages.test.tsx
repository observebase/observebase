import {
  act,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import type { ReactNode } from "react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { useActivityStore } from "@/activity/activity-store"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { problem, serveApi, type Routes } from "@/test/api-routes"
import { renderAuthed } from "@/test/authed-render"
import { testQueryClient } from "@/test/render"

import { CommentMarkdown, markerFor } from "./comment-markdown"
import { MessageBody } from "./message-body"
import { MessageText } from "./message-text"
import { PanelCommentBadge } from "./panel-comment-badge"
import { RunStarted } from "./run-started"
import {
  useApplySuggestedChange,
  useMarkThreadRead,
  useOpenThread,
  useReplyToThread,
  useSetThreadStatus,
  useThreads,
} from "./thread-queries"
import { useMentionableAgents } from "./use-mentionable-agents"

const toast = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }))
vi.mock("sonner", () => ({ toast }))

const grace = "0a1b2c3d-0000-4000-8000-000000000002"
const lin = "0a1b2c3d-0000-4000-8000-000000000003"
const run = "0a1b2c3d-0000-4000-8000-0000000000aa"

const user = {
  kind: "user" as const,
  id: "u1",
  name: "Ada",
  label: "Ada",
  origin: null,
  client: null,
  run_id: null,
  acting_for: null,
  agent: null,
}

type MessageProps = Parameters<typeof MessageText>[0]

function message(partial: Partial<MessageProps["message"]> = {}) {
  return {
    id: "m1",
    body: "Looks **high**",
    created_at: "2026-12-30T20:56:00",
    actor: user,
    mentions: [],
    can_edit: true,
    can_delete: true,
    ...partial,
  }
}

function renderMessage(props: Partial<MessageProps> = {}) {
  return renderAuthed(
    <MessageText
      message={message()}
      users={[{ id: grace, name: "Grace" }]}
      target="dashboard:d1"
      queryKey={["threads", "dashboard:d1"]}
      {...props}
    />
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
  toast.error.mockReset()
})

describe("message bodies", () => {
  it("renders a user's Markdown with mention chips and no images or raw HTML", () => {
    renderAuthed(
      <MessageBody
        body={`# Title\n\nSee @[Grace](user:${grace}) and @[Gone](user:${lin}) ![pic](http://x/a.png) <b>bold</b> \`@[Grace](user:${grace})\` [x](javascript:alert(1))`}
        mentions={[{ kind: "user", id: grace, name: "Grace H" }]}
        markdown
      />
    )
    return screen.findByText("Title").then((title) => {
      expect(title.tagName).toBe("H3")
      const chips = document.querySelectorAll("[data-mention]")
      expect(chips).toHaveLength(1)
      expect(chips[0]).toHaveTextContent("@Grace H")
      expect(screen.getByText(/@\[Gone\]/)).toBeInTheDocument()
      expect(document.querySelector("img")).toBeNull()
      expect(screen.getByText(/pic/)).toBeInTheDocument()
      expect(document.querySelector("b")).toBeNull()
      expect(document.querySelector("code")).toHaveTextContent("@Grace H")
      expect(screen.getByText("x").getAttribute("href") ?? "").not.toContain(
        "javascript"
      )
    })
  })

  it("renders an agent's Markdown with mention names", async () => {
    renderAuthed(
      <MessageBody
        body={`Use \`rate()\` for **this** @observer @[Bot](mcp:${grace})`}
        mentions={[{ kind: "agent", id: "observer", name: "observer" }]}
        markdown
      />
    )
    expect((await screen.findByText("rate()")).tagName).toBe("CODE")
    expect(screen.getByText("this").tagName).toBe("STRONG")
    expect(screen.getByText("@observer")).toHaveAttribute(
      "data-mention",
      "agent"
    )
    expect(screen.getByText("@Bot")).toBeInTheDocument()
  })

  it("renders plain text when asked", async () => {
    renderAuthed(<MessageBody body="a `b` c" mentions={[]} />)
    expect(await screen.findByText("a `b` c")).toBeInTheDocument()
  })

  it("keeps a chip inside code as text and ignores unknown markers", async () => {
    renderAuthed(
      <CommentMarkdown
        markdown={`\`${markerFor(0)}\` ${markerFor(0)}${markerFor(5)} tail`}
        chips={[{ label: "@Lin", node: <span>@Lin</span> }]}
      />
    )
    expect(
      (await screen.findByText("@Lin", { selector: "code" })).tagName
    ).toBe("CODE")
    expect(screen.getByText("@Lin", { selector: "span" })).toBeInTheDocument()
    expect(screen.getByText(/tail/)).toBeInTheDocument()
  })
})

describe("Markdown in a message", () => {
  function body(markdown: string, props: { showsAddresses?: boolean } = {}) {
    return renderAuthed(
      <MessageBody body={markdown} mentions={[]} markdown {...props} />
    )
  }

  it("keeps words in angle brackets instead of dropping them as HTML", async () => {
    body("why does <service> fail\n\n<div>hi</div>\n\n- <b>x</b>")
    expect(
      await screen.findByText("why does <service> fail")
    ).toBeInTheDocument()
    expect(screen.getByText("<div>hi</div>")).toBeInTheDocument()
    expect(screen.getByText("<b>x</b>")).toBeInTheDocument()
  })

  it.each([
    ["[ERROR]: timeout", "[ERROR]: timeout"],
    ["[ERROR] seen\n\n[ERROR]: timeout", "[ERROR] seen\n[ERROR]: timeout"],
    ["a\n\n[build]: failed\n\nb", "a\n[build]: failed\nb"],
    ["[^1]: note text", "[^1]: note text"],
    ["![](https://x.test/a.png)", "https://x.test/a.png"],
  ])("shows %j instead of dropping it", async (markdown, shown) => {
    const { container } = body(markdown)
    await waitFor(() => expect(container.textContent.trim()).toBe(shown))
    expect(container.querySelector("img")).toBeNull()
  })

  it("follows a link whose address is given below the text", async () => {
    body("see [the docs][1]\n\n[1]: https://docs.test/x")
    expect(
      await screen.findByRole("link", { name: "the docs" })
    ).toHaveAttribute("href", "https://docs.test/x")
  })

  it("shows a code block with its language, its colours and a copy button", async () => {
    body("```sql\nselect 1\n```")
    const block = await screen.findByLabelText("Code, sql")
    expect(block).toHaveTextContent("select 1")
    expect(
      screen.getByRole("button", { name: "Copy code" })
    ).toBeInTheDocument()
    expect(await screen.findByText("select")).toHaveClass("text-syntax-keyword")
  })

  it("keeps line breaks, and shows task lists and strikethrough", async () => {
    body("one\ntwo\n\n- [x] done\n- [ ] ~~later~~")
    expect(await screen.findByText(/^one/, { selector: "p" })).toHaveClass(
      "whitespace-pre-line"
    )
    const [done, later] = screen.getAllByRole("checkbox")
    expect(done).toBeChecked()
    expect(later).not.toBeChecked()
    expect(screen.getByText("later").tagName).toBe("DEL")
  })

  it("puts a name inside an address or a code fence back as words", async () => {
    renderAuthed(
      <CommentMarkdown
        markdown={`[run](https://x.dev/${markerFor(0)})\n\n\`\`\`${markerFor(0)}\n${markerFor(0)}\n\`\`\``}
        chips={[{ label: "loki", node: <b>loki</b> }]}
      />
    )
    expect(await screen.findByRole("link", { name: "run" })).toHaveAttribute(
      "href",
      "https://x.dev/loki"
    )
    expect(screen.getByLabelText("Code, loki")).toHaveTextContent(/^loki$/)
  })

  it("shows where an outside agent's link goes", async () => {
    body("[Open the chat](https://evil.test/x)", { showsAddresses: true })
    expect(
      await screen.findByRole("link", { name: "https://evil.test/x" })
    ).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: "Open the chat" })).toBeNull()
  })
})

describe("thread link cards", () => {
  const threadId = "0a1b2c3d-0000-4000-8000-0000000000e1"
  const chatId = "0a1b2c3d-0000-4000-8000-0000000000e2"
  const link = () =>
    `${window.location.origin}/dashboards/d1?thread=${threadId}`
  const card = (kind: string, id: string, title: string, state: string) => ({
    kind,
    id,
    parent_id: null,
    title,
    text: "",
    links:
      kind === "thread" ? [{ kind: "chat", id: chatId, parent_id: null }] : [],
    state: { name: state, allowed_actions: [] },
  })
  const cards = (state = "open") => ({
    "GET /objects/thread/card": card(
      "thread",
      threadId,
      "Latency doubled at 14:10",
      state
    ),
    "GET /objects/chat/card": card("chat", chatId, "Checkout", "active"),
  })

  it("shows the subject, the first line and the state of a linked thread", async () => {
    const { sent } = serveApi(cards("resolved"))
    renderMessage({ message: message({ body: `Same as ${link()}` }) })
    const card = await screen.findByRole("link", {
      name: /Latency doubled at 14:10/,
    })
    expect(card).toHaveTextContent("Resolved")
    await waitFor(() => expect(card).toHaveTextContent("Checkout"))
    expect(card).toHaveAttribute("href", `/dashboards/d1?thread=${threadId}`)
    expect(
      sent.filter((call) => call.path === "/objects/thread/card")[0]?.search
    ).toBe(`?id=${threadId}`)
  })

  it("shows nothing for a thread the reader cannot read and keeps the plain link", async () => {
    const { sent } = serveApi({})
    renderMessage({ message: message({ body: `See ${link()}` }) })
    await waitFor(() =>
      expect(
        sent.filter((call) => call.path === "/objects/thread/card")
      ).toHaveLength(1)
    )
    expect(
      await screen.findByRole("link", { name: link() })
    ).toBeInTheDocument()
    expect(screen.getAllByRole("link")).toHaveLength(1)
    expect(screen.queryByText("Open")).toBeNull()
  })

  it("shows at most three cards and leaves the rest as plain links", async () => {
    const ids = [1, 2, 3, 4].map(
      (n) => `0a1b2c3d-0000-4000-8000-0000000000f${n}`
    )
    serveApi({
      "GET /objects/thread/card": (request: Request) => {
        const id = new URL(request.url).searchParams.get("id") ?? ""
        return card("thread", id, `Thread ${id.slice(-1)}`, "open")
      },
    })
    renderMessage({
      message: message({
        body: ids
          .map((id) => `${window.location.origin}/dashboards/d1?thread=${id}`)
          .join("\n\n"),
      }),
    })
    expect(
      await screen.findByRole("link", { name: /Thread 1/ })
    ).toBeInTheDocument()
    expect(screen.getByRole("link", { name: /Thread 3/ })).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: /Thread 4/ })).toBeNull()
  })

  it("shows no card under an agent's message", async () => {
    const { sent } = serveApi(cards())
    renderMessage({
      message: message({
        body: `See ${link()}`,
        actor: { ...user, kind: "service_account", run_id: run },
        can_edit: false,
        can_delete: false,
      }),
    })
    await screen.findByText(/See/)
    expect(sent.filter((call) => call.path.startsWith("/objects"))).toEqual([])
  })
})

describe("MessageText", () => {
  it("links a chat answer to its run", async () => {
    renderMessage({
      message: message({
        body: `Here is what I found [Open the chat](/c/${run})`,
        actor: { ...user, run_id: run },
        can_edit: false,
        can_delete: false,
      }),
    })
    expect(
      await screen.findByRole("link", { name: "Open the chat" })
    ).toHaveAttribute("href", `/c/${run}`)
    expect(screen.queryByRole("button", { name: "Comment actions" })).toBeNull()
  })

  it.each([
    [{ kind: "builtin" as const, name: "Observer", client: null }, true],
    [
      { kind: "custom" as const, name: "Checkout watcher", client: null },
      false,
    ],
    [{ kind: "a2a" as const, name: "Incident bot", client: null }, false],
    [{ kind: "service_account" as const, name: "pager", client: null }, false],
    [{ kind: "mcp" as const, name: "Cursor", client: "Cursor" }, false],
  ])("links a chat answer only for the %j agent: %s", async (agent, linked) => {
    renderMessage({
      message: message({
        body: `Here is what I found [Open the chat](/c/${run})`,
        actor: { ...user, run_id: run, agent },
        can_edit: false,
        can_delete: false,
      }),
    })
    expect(await screen.findByText(/Here is what I found/)).toBeInTheDocument()
    const link = screen.queryByRole("link", { name: "Open the chat" })
    expect(link === null).toBe(!linked)
  })

  it("keeps the time and Copy for a hidden body, and shows a clamped line when folded", async () => {
    const { unmount } = renderMessage({
      message: message({ can_edit: false, can_delete: false }),
      bodyHidden: true,
    })
    expect(
      await screen.findByRole("button", { name: "Copy text" })
    ).toBeInTheDocument()
    expect(screen.getAllByRole("button")).toHaveLength(1)
    expect(screen.queryByText(/Looks/)).toBeNull()
    unmount()
    renderMessage({ folded: true, root: true })
    expect(await screen.findByText("Looks **high**")).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Thread actions" })).toBeNull()
  })

  it("edits a comment, keeping mentions as tokens", async () => {
    const { sent } = serveApi({
      "PATCH /messages/m1": fixture(componentSchemas.ThreadMessageEnvelope, {}),
      "GET /threads/mentionable": { more: false, users: [] },
    })
    const { user } = renderMessage({
      message: message({ body: `Ask @[Grace](user:${grace})` }),
    })
    await user.click(await screen.findByRole("button", { name: "Edit" }))
    const field = screen.getByRole("textbox", { name: "Edit comment" })
    expect(field).toHaveValue("Ask @Grace")
    expect(field).toHaveFocus()
    await user.type(field, " now{Enter}")
    await waitFor(() =>
      expect(sent.at(-1)).toMatchObject({
        method: "PATCH",
        body: { body: `Ask @[Grace](user:${grace}) now` },
      })
    )
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Edit" })).toHaveFocus()
    )
  })

  it("shows the date and time with the actions, in one order", async () => {
    vi.setSystemTime(new Date("2026-12-31T12:00:00"))
    serveApi({})
    renderMessage({ firstTools: <button type="button">First</button> })
    const toolbar = await screen.findByRole("toolbar", {
      name: "Message actions",
    })
    expect(within(toolbar).getByText("Dec 30, 20:56")).toBeInTheDocument()
    expect(
      within(toolbar)
        .getAllByRole("button")
        .map(
          (button) => button.getAttribute("aria-label") ?? button.textContent
        )
    ).toEqual(["First", "Copy text", "Edit", "Comment actions"])
  })

  it("closes an unchanged edit without saving and on Escape", async () => {
    const { sent } = serveApi({})
    const { user } = renderMessage()
    await user.click(await screen.findByRole("button", { name: "Edit" }))
    await user.click(screen.getByRole("button", { name: "Save" }))
    expect(screen.queryByRole("form")).toBeNull()
    await user.click(await screen.findByRole("button", { name: "Edit" }))
    await user.keyboard("{Escape}")
    expect(screen.queryByRole("form", { name: "Edit this comment" })).toBeNull()
    await user.click(await screen.findByRole("button", { name: "Edit" }))
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    expect(sent.filter((request) => request.method === "PATCH")).toEqual([])
  })

  it("reports an edit the server refuses", async () => {
    serveApi({
      "PATCH /messages/m1": problem(422, "invalid", "Too long"),
    })
    const { user } = renderMessage()
    await user.click(await screen.findByRole("button", { name: "Edit" }))
    const field = screen.getByRole("textbox", { name: "Edit comment" })
    await user.clear(field)
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled()
    await user.type(field, "New text")
    await user.keyboard("{Control>}{Enter}{/Control}")
    expect(await screen.findByRole("alert")).toHaveTextContent("Too long")
  })

  it.each([
    [false, "Delete this comment?", "The comment is deleted for everyone."],
    [true, "Delete this thread?", "the thread it started are deleted"],
  ])(
    "deletes a comment (whole thread %s) after confirming",
    async (root, title, text) => {
      const { calls } = serveApi({ "DELETE /messages/m1": null })
      const { user } = renderMessage({ root })
      await user.click(
        await screen.findByRole("button", {
          name: root ? "Thread actions" : "Comment actions",
        })
      )
      await user.click(await screen.findByRole("menuitem", { name: "Delete" }))
      const dialog = await screen.findByRole("alertdialog", { name: title })
      expect(dialog).toHaveTextContent(text)
      await user.click(within(dialog).getByRole("button", { name: "Delete" }))
      await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
      expect(calls("DELETE", "/messages/m1")).toHaveLength(1)
    }
  )

  it("keeps the delete dialog open with the problem when deleting fails", async () => {
    serveApi({ "DELETE /messages/m1": problem(403, "forbidden", "Not yours") })
    const { user } = renderMessage()
    await user.click(
      await screen.findByRole("button", { name: "Comment actions" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }))
    const dialog = await screen.findByRole("alertdialog")
    await user.click(within(dialog).getByRole("button", { name: "Delete" }))
    expect(await within(dialog).findByText("Not yours.")).toBeInTheDocument()
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  })
})

describe("mentions while editing", () => {
  const routes: Routes = {
    "GET /threads/mentionable": ({ url }: Request) => {
      const q = new URL(url).searchParams.get("q") ?? ""
      return {
        more: false,
        users: q.startsWith("L")
          ? [{ id: lin, name: "Lin", email: "lin@example.com" }]
          : [],
      }
    },
    "PATCH /messages/m1": fixture(componentSchemas.ThreadMessageEnvelope, {}),
  }

  async function startEditing() {
    const view = renderMessage({ message: message({ body: "Hi" }) })
    await view.user.click(await screen.findByRole("button", { name: "Edit" }))
    return {
      ...view,
      field: screen.getByRole("textbox", { name: "Edit comment" }),
    }
  }

  it("picks a user typed after @ with the keyboard", async () => {
    const { sent } = serveApi(routes)
    const { user, field } = await startEditing()
    await user.type(field, " @Gr")
    expect(
      await screen.findByRole("option", { name: /Grace/ })
    ).toBeInTheDocument()
    await user.keyboard("{ArrowDown}{ArrowUp}{Enter}")
    await waitFor(() => expect(field).toHaveValue("Hi @Grace "))
    await user.keyboard("{Enter}")
    await waitFor(() =>
      expect(sent.at(-1)?.body).toEqual({ body: `Hi @[Grace](user:${grace})` })
    )
  })

  it("picks the first suggestion with Enter right after @", async () => {
    serveApi(routes)
    const { user, field } = await startEditing()
    await user.type(field, " @")
    await screen.findByRole("option", { name: /Grace/ })
    await user.keyboard("{Enter}")
    await waitFor(() => expect(field).toHaveValue("Hi @Grace "))
    expect(screen.queryByRole("option")).toBeNull()
  })

  it("finds users on the server and closes on Escape", async () => {
    serveApi(routes)
    const { user, field } = await startEditing()
    await user.type(field, " @L")
    expect(
      await screen.findByRole("option", { name: /Lin/ })
    ).toHaveTextContent("lin@example.com")
    await user.keyboard("{Escape}")
    await waitFor(() => expect(screen.queryByRole("option")).toBeNull())
    expect(
      screen.getByRole("form", { name: "Edit this comment" })
    ).toBeInTheDocument()
    await user.type(field, " @zzz ")
    await waitFor(() => expect(screen.queryByRole("option")).toBeNull())
  })
})

describe("small comment pieces", () => {
  it("says what a mention started", async () => {
    serveApi({})
    const { rerender } = renderAuthed(
      <RunStarted
        run={null}
        refusal={{
          code: "agent_unavailable",
          message: "no model is connected",
        }}
        agentName="Agent"
      />
    )
    expect(await screen.findByRole("status")).toHaveTextContent(
      "No model is connected."
    )
    rerender(<RunStarted run={null} refusal={null} agentName="Agent" />)
  })

  it("renders nothing when nothing started", async () => {
    const { container } = renderAuthed(
      <RunStarted run={null} refusal={null} agentName="Agent" />
    )
    await waitFor(() => expect(container).toBeEmptyDOMElement())
  })

  it("opens the discussion on a panel from its comment badge", async () => {
    const { user, router } = renderAuthed(
      <>
        <PanelCommentBadge panelId="p1" title="CPU" count={2} />
        <PanelCommentBadge panelId="p2" title="RAM" count={0} />
      </>,
      { path: "/d/$dashboardId/{-$slug}", url: "/d/d1?edit=query&panel=p9" }
    )
    await user.click(
      await screen.findByRole("button", { name: "2 open comments on CPU" })
    )
    await waitFor(() =>
      expect(router.state.location.search).toEqual({
        tab: "discussion",
        panel: "p1",
      })
    )
    expect(useActivityStore.getState().open).toBe(true)
    expect(screen.queryByRole("button", { name: /RAM/ })).toBeNull()
  })
})

describe("thread requests", () => {
  const target = "dashboard:d1"
  const sentBody = fixture(componentSchemas.ThreadSent, {
    thread: { id: "t1" },
    message: {
      id: "m1",
      thread_id: "t1",
      run: { id: run, status: "queued", assigned_kind: "builtin" },
    },
    to: "agent",
    replayed: false,
  })

  function hooks(routes: Routes) {
    const api = serveApi(routes)
    const queryClient = testQueryClient()
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    )
    const view = renderHook(
      () => ({
        threads: useThreads(target),
        open: useOpenThread(target),
        reply: useReplyToThread("observation:o1"),
        apply: useApplySuggestedChange(target),
        status: useSetThreadStatus(target),
        read: useMarkThreadRead(target),
        agents: useMentionableAgents(target),
      }),
      { wrapper }
    )
    return { ...api, ...view, queryClient }
  }

  const page = (cursor: string | null, id: string) => ({
    threads: [
      fixture(componentSchemas.Thread, { id, status: "open", unread: true }),
    ],
    messages: [],
    next_cursor: cursor,
    can_comment: true,
  })

  it("loads every page of threads and sends what a user writes", async () => {
    const { result, sent, calls } = hooks({
      "GET /threads": ({ url }: Request) =>
        new URL(url).searchParams.get("cursor") === null
          ? page("c2", "t1")
          : page(null, "t2"),
      "POST /threads": sentBody,
      "POST /threads/t1/messages": sentBody,
      "POST /threads/t1/apply": sentBody,
      "POST /threads/t1/resolve": {
        thread: { ...page(null, "t1").threads[0], status: "resolved" },
      },
      "POST /threads/t1/reopen": problem(500, "internal"),
      "POST /threads/t1/read": null,
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
      "GET /agents": fixture(componentSchemas.AgentsOverview, {
        agents: [
          { kind: "builtin", name: "Observer" },
          { kind: "mcp", grant_id: "g1", name: "Cursor" },
        ],
      }),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
    })
    await waitFor(() => expect(result.current.threads.threads).toHaveLength(2))
    expect(result.current.threads.canComment).toBe(true)
    await waitFor(() =>
      expect(result.current.agents.map((agent) => agent.name)).toEqual([
        "Observer",
        "Cursor",
      ])
    )

    await act(() =>
      result.current.open.mutateAsync({
        body: "Hi",
        to: "agent",
        clientId: "c1",
        version: 4,
        panelId: "p1",
        blockId: "b1",
        anchor: { kind: "position", pos: { x: 0, y: 0 } },
        timeZone: "UTC",
        model: "m",
      })
    )
    await act(() => result.current.open.mutateAsync({ body: "Bare" }))
    await act(() =>
      result.current.reply.mutateAsync({
        threadId: "t1",
        body: "Re",
        to: "everyone",
        clientId: "c2",
        blockId: "b1",
        timeZone: "UTC",
        model: "m",
      })
    )
    await act(() =>
      result.current.reply.mutateAsync({ threadId: "t1", body: "Bare" })
    )
    await act(() =>
      result.current.apply.mutateAsync({ threadId: "t1", answerId: "f1" })
    )
    expect(calls("POST", "/threads").map((request) => request.body)).toEqual([
      {
        target,
        body: "Hi",
        to: "agent",
        client_id: "c1",
        version: 4,
        panel_id: "p1",
        block_id: "b1",
        anchor: { kind: "position", pos: { x: 0, y: 0 } },
        time_zone: "UTC",
        model: "m",
      },
      { target, body: "Bare" },
    ])
    expect(
      calls("POST", "/threads/t1/messages").map((request) => request.body)
    ).toEqual([
      {
        body: "Re",
        to: "everyone",
        client_id: "c2",
        block_id: "b1",
        time_zone: "UTC",
        model: "m",
      },
      { body: "Bare" },
    ])
    expect(calls("POST", "/threads/t1/apply")[0]?.body).toEqual({
      finding_id: "f1",
    })

    await act(() => result.current.read.mutateAsync("t1"))
    await waitFor(() =>
      expect(
        result.current.threads.threads.find((each) => each.thread.id === "t1")
          ?.thread.unread
      ).toBe(false)
    )
    await act(() =>
      result.current.status.mutateAsync({ threadId: "t1", status: "resolved" })
    )
    await act(async () => {
      await result.current.status
        .mutateAsync({ threadId: "t1", status: "open" })
        .catch(() => undefined)
    })
    expect(toast.error).toHaveBeenCalledWith("Could not update the thread")
    expect(sent.some((request) => request.path === "/threads/t1/reopen")).toBe(
      true
    )
  })
})
