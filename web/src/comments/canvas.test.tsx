import { useRef, type ReactNode } from "react"
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { useActivityStore } from "@/activity/activity-store"
import { chatKeys } from "@/api/keys"
import { componentSchemas } from "@/api/schema.zod.gen"
import type { GateInput } from "@/conversation/delivery"
import { useCanvasTool } from "@/dashboards/canvas-tools"
import type { Anchor } from "@/panels/anchors"
import { createAnchorLayoutStore } from "@/panels/anchor-layout"
import { noModelText } from "@/lib/copy"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { serveApi, type Routes } from "@/test/api-routes"
import { me, renderAuthed } from "@/test/authed-render"

import { AskPins } from "./ask-pins"
import { privateText, useOpenChat } from "./ask-popover"
import { boxSizeKey } from "./canvas-box-size"
import {
  CanvasLayer,
  useCanvasGate,
  useShowPostedComment,
} from "./canvas-composer"
import { CanvasHostProvider, type CanvasHost } from "./canvas-host"
import { CanvasPins } from "./canvas-pins"
import { CanvasSpots } from "./canvas-spots"

const subject = { kind: "dashboard", id: "d1" } as const
const surface = { module: null, published: null }
const body = { width: 200, height: 100 }
const gate: GateInput = {
  canComment: true,
  agentAvailable: true,
  pinned: false,
  layoutEditing: false,
}
const mine = { kind: "user" as const, id: me.id, name: me.name }
const ada = { ...mine, label: "Ada", origin: null, client: null, run_id: null }

function at(x: number, y: number, kind: Anchor["kind"] = "position"): Anchor {
  return { kind, pos: { x, y } }
}

function threadPage(
  threads: { id: string; anchor: Anchor; status?: "open" | "resolved" }[]
) {
  return {
    threads: threads.map(({ id, anchor, status }) =>
      fixture(componentSchemas.Thread, {
        id,
        target: { kind: "dashboard", id: "d1" },
        dashboard_id: "d1",
        panel_id: "p1",
        anchor,
        status: status ?? "open",
        allowed_actions: ["reply", "resolve"],
        created_at: "2026-12-04T10:00:00Z",
        revision: null,
        agent: null,
        agent_off: false,
        unread: false,
      })
    ),
    messages: threads.map(({ id }) =>
      fixture(componentSchemas.Message, {
        id: `${id}m`,
        thread_id: id,
        body: `Note ${id}`,
        actor: ada,
        mentions: [],
        created_at: "2026-12-04T10:00:00Z",
        edited_at: null,
        reply_to: null,
        block_id: null,
      })
    ),
    next_cursor: null,
    can_comment: true,
  }
}

const observer = fixture(componentSchemas.AgentListItem, {
  id: "o1",
  kind: "builtin",
  name: "Observer",
})

const baseRoutes: Routes = {
  "GET /agents": fixture(componentSchemas.AgentsOverview, {
    default_agent_id: "o1",
    agents: [observer],
  }),
  "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
  "GET /agents/connected": pageOf("connected", []),
  "GET /agents/service-accounts": pageOf("service_accounts", []),
  "GET /threads/mentionable": { more: false, users: [] },
  "GET /runs": { requests: [], next_cursor: null, summary: null },
}

function renderOnDashboard(ui: ReactNode, url = "/d/d1") {
  return renderAuthed(ui, { path: "/d/$dashboardId/{-$slug}", url })
}

beforeEach(() => {
  useCanvasTool.setState({
    tool: "select",
    draft: null,
    openThreadId: null,
    openTurn: null,
    postedThreadId: null,
    text: "",
    sending: false,
    leaving: null,
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe("CanvasPins", () => {
  function renderPins(view: "data" | "empty" = "data") {
    return renderOnDashboard(
      <article>
        <CanvasPins
          subject={subject}
          ownerId="p1"
          panelTitle="CPU"
          surface={surface}
          body={body}
          view={view}
          gateInput={gate}
        />
      </article>
    )
  }

  it("opens a pinned thread and replies in it", async () => {
    const { calls } = serveApi({
      ...baseRoutes,
      "GET /threads": threadPage([{ id: "t1", anchor: at(0.5, 0.5) }]),
      "POST /threads/t1/messages": fixture(componentSchemas.ThreadSent, {
        to: "everyone",
        replayed: false,
      }),
    })
    const { user } = renderPins()
    const pin = await screen.findByRole("button", {
      name: "Comment by Ada: Note t1",
    })
    await user.click(pin)
    expect(useCanvasTool.getState().openThreadId).toBe("t1")
    const popup = await screen.findByRole("dialog", { name: "Thread on CPU" })
    expect(within(popup).getByText("Note t1")).toBeInTheDocument()
    await within(popup).findByRole("checkbox", { name: "Send to Observer" })
    const tick = within(popup).getByRole("checkbox", {
      name: "Send to Observer",
    })
    expect(tick).not.toBeChecked()
    await user.click(tick)
    await user.type(
      within(popup).getByPlaceholderText("Reply in this thread"),
      "On it{Enter}"
    )
    await waitFor(() =>
      expect(calls("POST", "/threads/t1/messages")[0]?.body).toMatchObject({
        body: "On it @observer",
        to: "agent",
      })
    )
    await user.keyboard("{Escape}")
    await waitFor(() =>
      expect(useCanvasTool.getState().openThreadId).toBeNull()
    )
  })

  it("hands a pinned thread to the page when the host opens threads itself", async () => {
    serveApi({
      ...baseRoutes,
      "GET /threads": threadPage([{ id: "t1", anchor: at(0.5, 0.5) }]),
    })
    const openThread = vi.fn()
    const host: CanvasHost = {
      subject,
      gate,
      chat: { chatId: null, select: vi.fn() },
      openThread,
    }
    const { user } = renderOnDashboard(
      <CanvasHostProvider value={host}>
        <article>
          <CanvasPins
            subject={subject}
            ownerId="p1"
            panelTitle="CPU"
            surface={surface}
            body={body}
            view="data"
            gateInput={gate}
          />
        </article>
      </CanvasHostProvider>
    )
    await user.click(
      await screen.findByRole("button", { name: "Comment by Ada: Note t1" })
    )
    expect(openThread).toHaveBeenCalledWith("t1")
    expect(screen.queryByRole("dialog", { name: "Thread on CPU" })).toBeNull()
  })

  it("resizes an open thread and remembers its size apart from the comment box", async () => {
    serveApi({
      ...baseRoutes,
      "GET /threads": threadPage([{ id: "t1", anchor: at(0.5, 0.5) }]),
    })
    const { user } = renderPins()
    await user.click(
      await screen.findByRole("button", { name: "Comment by Ada: Note t1" })
    )
    const popup = await screen.findByRole("dialog", { name: "Thread on CPU" })
    const grip = within(popup).getByRole("button", { name: "Resize this box" })
    fireEvent.keyDown(grip, { key: "ArrowDown" })
    expect(JSON.parse(localStorage.getItem(boxSizeKey) ?? "{}")).toEqual({
      thread: { width: 280, height: 280 },
    })
    expect(popup).toHaveAttribute("data-sized")
    fireEvent.doubleClick(grip)
    expect(localStorage.getItem(boxSizeKey)).toBeNull()
    expect(popup).not.toHaveAttribute("data-sized")
  })

  it("marks a pin whose data is gone and focuses a pin just posted", async () => {
    serveApi({
      ...baseRoutes,
      "GET /threads": threadPage([{ id: "t1", anchor: at(0.5, 0.5, "point") }]),
    })
    useCanvasTool.setState({ postedThreadId: "t1" })
    renderPins("empty")
    const pin = await screen.findByRole("button", {
      name: /no longer on the panel/,
    })
    expect(pin).toHaveAttribute("data-gone")
    expect(pin.getAttribute("title")).toContain("sits where it was placed")
    await waitFor(() => expect(pin).toHaveFocus())
    fireEvent.animationEnd(pin)
    expect(useCanvasTool.getState().postedThreadId).toBeNull()
  })

  it("lists stacked pins, opens one and goes back to the list", async () => {
    serveApi({
      ...baseRoutes,
      "GET /threads": threadPage([
        { id: "t1", anchor: at(0.5, 0.5) },
        { id: "t2", anchor: at(0.51, 0.5), status: "resolved" },
      ]),
    })
    useCanvasTool.setState({ postedThreadId: "t2" })
    const { user } = renderPins()
    const stack = await screen.findByRole("button", {
      name: "2 comments here, 1 resolved",
    })
    fireEvent.animationEnd(stack)
    expect(useCanvasTool.getState().postedThreadId).toBeNull()
    await user.click(stack)
    const list = await screen.findByRole("dialog", {
      name: "Comments here on CPU",
    })
    await user.click(
      within(list).getByRole("button", { name: /Note t2, resolved/ })
    )
    expect(useCanvasTool.getState().openThreadId).toBe("t2")
    const thread = await screen.findByRole("dialog", { name: "Thread on CPU" })
    await user.click(
      within(thread).getByRole("button", { name: "All 2 comments here" })
    )
    expect(useCanvasTool.getState().openThreadId).toBeNull()
    expect(
      await screen.findByRole("dialog", { name: "Comments here on CPU" })
    ).toBeInTheDocument()
    await user.keyboard("{Escape}")
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  })

  it("shows nothing without anchored threads", async () => {
    const { calls } = serveApi({
      ...baseRoutes,
      "GET /threads": threadPage([]),
    })
    const { container } = renderPins()
    await waitFor(() => expect(calls("GET", "/threads")).toHaveLength(1))
    expect(container.querySelector("[data-pin]")).toBeNull()
  })
})

describe("AskPins", () => {
  function request(id: string, chat: string, anchor: Anchor) {
    return fixture(componentSchemas.RequestSummary, {
      id,
      chat_id: chat,
      prompt: `Question ${id}`,
      panel_id: "p1",
      block_id: null,
      anchor,
      observation_id: null,
      trigger: "user",
      requested_by: mine,
      created_at: "2026-12-04T10:00:00Z",
    })
  }

  it("opens the viewer's own question from its pin or from a stack", async () => {
    serveApi({
      ...baseRoutes,
      "GET /runs": {
        requests: [
          request("r1", "c1", at(0.1, 0.1)),
          request("r2", "c2", at(0.8, 0.8)),
          request("r3", "c3", at(0.81, 0.8)),
        ],
        next_cursor: null,
        summary: null,
      },
    })
    const { user } = renderOnDashboard(
      <AskPins
        subject={subject}
        ownerId="p1"
        panelTitle="CPU"
        surfaceId="s1"
        surface={surface}
        body={body}
        view="data"
      />
    )
    const pin = await screen.findByRole("button", {
      name: "Your question on CPU, Spot",
    })
    await user.click(pin)
    expect(useCanvasTool.getState().openTurn).toMatchObject({
      requestId: "r1",
      chatId: "c1",
      ownerId: "p1",
      surface: "s1",
    })
    expect(pin).toHaveAttribute("aria-expanded", "true")
    await user.click(
      screen.getByRole("button", { name: "2 of your questions here" })
    )
    const list = await screen.findByRole("dialog", {
      name: "Your questions here on CPU",
    })
    await user.click(within(list).getByRole("button", { name: /Question r3/ }))
    expect(useCanvasTool.getState().openTurn?.requestId).toBe("r3")
  })
})

describe("CanvasSpots", () => {
  const host: CanvasHost = {
    subject,
    gate,
    chat: { chatId: null, select: vi.fn() },
  }
  const owner = { ownerId: "p1", surfaceId: "s1", copy: false }

  function Spots({ value }: { value: CanvasHost }) {
    const surfaceRef = useRef<HTMLDivElement>(null)
    return (
      <CanvasHostProvider value={value}>
        <main>
          <article>
            <button type="button" data-panel-title>
              CPU
            </button>
            <div ref={surfaceRef} data-canvas-surface />
            <CanvasSpots
              owner={owner}
              panelTitle="CPU"
              surfaceRef={surfaceRef}
            />
          </article>
        </main>
      </CanvasHostProvider>
    )
  }

  function draft(
    tool: "comment" | "ask",
    anchor: Anchor | null = at(0.5, 0.5)
  ) {
    act(() =>
      useCanvasTool.getState().openDraft({
        ownerId: "p1",
        tool,
        anchor,
        at: { x: 10, y: 10 },
        surface: null,
      })
    )
  }

  it("posts a comment on a spot", async () => {
    const { calls } = serveApi({
      ...baseRoutes,
      "POST /threads": fixture(componentSchemas.ThreadSent, {
        thread: { id: "t9" },
        to: "everyone",
        replayed: false,
      }),
    })
    const showPosted = vi.fn()
    const { user } = renderOnDashboard(
      <Spots value={{ ...host, showPosted }} />
    )
    draft("comment")
    const popup = await screen.findByRole("dialog", {
      name: "Comment on CPU",
    })
    expect(within(popup).getByText("CPU · Spot")).toBeInTheDocument()
    expect(
      await within(popup).findByRole("checkbox", { name: "Send to Observer" })
    ).not.toBeChecked()
    await user.type(
      within(popup).getByPlaceholderText("Write a comment"),
      "Spike here{Enter}"
    )
    await waitFor(() =>
      expect(calls("POST", "/threads")[0]?.body).toMatchObject({
        target: "dashboard:d1",
        body: "Spike here",
        to: "everyone",
        panel_id: "p1",
        anchor: at(0.5, 0.5),
      })
    )
    await waitFor(() =>
      expect(useCanvasTool.getState().postedThreadId).toBe("t9")
    )
    expect(showPosted).toHaveBeenCalledOnce()
    expect(screen.queryByRole("dialog")).toBeNull()
  })

  it("resizes the box by keys, drag and double-click, and closes on Escape", async () => {
    serveApi(baseRoutes)
    const { user } = renderOnDashboard(<Spots value={host} />)
    draft("comment")
    const popup = await screen.findByRole("dialog", {
      name: "Comment on CPU",
    })
    const grip = within(popup).getByRole("button", { name: "Resize this box" })
    fireEvent.keyDown(grip, { key: "ArrowRight" })
    expect(JSON.parse(localStorage.getItem(boxSizeKey) ?? "{}")).toEqual({
      comment: { width: 280, height: 280 },
    })
    expect(popup).toHaveAttribute("data-sized")
    fireEvent.keyDown(grip, { key: "a" })
    grip.setPointerCapture = vi.fn()
    fireEvent.pointerDown(grip, { button: 1 })
    fireEvent.pointerMove(grip, { clientX: 50, clientY: 50 })
    fireEvent.pointerDown(grip, { button: 0, clientX: 0, clientY: 0 })
    fireEvent.pointerMove(grip, { clientX: 300, clientY: 400 })
    fireEvent.pointerUp(grip)
    expect(JSON.parse(localStorage.getItem(boxSizeKey) ?? "{}")).toEqual({
      comment: { width: 300, height: 400 },
    })
    fireEvent.pointerUp(grip)
    fireEvent.doubleClick(grip)
    expect(localStorage.getItem(boxSizeKey)).toBeNull()
    expect(popup).not.toHaveAttribute("data-sized")
    await user.keyboard("{Escape}")
    await waitFor(() => expect(useCanvasTool.getState().draft).toBeNull())
  })

  it("keeps the comment open when a click outside would lose its text", async () => {
    serveApi(baseRoutes)
    const { user } = renderOnDashboard(<Spots value={host} />)
    draft("comment")
    await user.type(
      await screen.findByPlaceholderText("Write a comment"),
      "Half written"
    )
    await user.click(screen.getByRole("button", { name: "CPU" }))
    expect(useCanvasTool.getState().draft).not.toBeNull()
  })

  it("shows nothing while the layout is edited", async () => {
    serveApi(baseRoutes)
    renderOnDashboard(
      <Spots value={{ ...host, gate: { ...gate, layoutEditing: true } }} />
    )
    draft("comment")
    await screen.findByRole("button", { name: "CPU" })
    expect(screen.queryByRole("dialog")).toBeNull()
  })

  it("asks about a spot privately and follows the answer", async () => {
    let status: "running" | "succeeded" | "failed" = "running"
    const turn = (id: string, extra: object = {}) =>
      fixture(componentSchemas.AgentRequest, {
        id,
        chat_id: "c1",
        prompt: `Why ${id}?`,
        intent: "ask",
        kind: "build",
        status,
        state: status,
        result_kind: "none",
        panel_id: "p1",
        anchor: at(0.5, 0.5),
        retried_by: null,
        continued_by: null,
        requested_by: mine,
        finding: null,
        allowed_actions: [],
        created_at: "2026-12-04T10:00:00Z",
        ...extra,
      })
    const select = vi.fn()
    const { calls } = serveApi({
      ...baseRoutes,
      "POST /runs": () =>
        Response.json({ request: turn("r1") }, { status: 202 }),
      "GET /runs/r1": () => ({ request: turn("r1") }),
      "GET /runs/r2": () => ({
        request: turn("r2", { status: "failed", error: "boom" }),
      }),
      "GET /chats/c1": () => ({
        chat: fixture(componentSchemas.Chat, { id: "c1", dashboard_id: "d1" }),
        turns: [turn("r1"), turn("r2", { created_at: "2026-12-04T11:00:00Z" })],
      }),
    })
    const { user } = renderOnDashboard(
      <Spots value={{ ...host, chat: { chatId: null, select } }} />
    )
    draft("ask")
    const popup = await screen.findByRole("dialog", { name: /^Ask about CPU/ })
    expect(within(popup).getByText(privateText)).toBeInTheDocument()
    await user.type(
      within(popup).getByPlaceholderText("Ask about this"),
      "Why?{Enter}"
    )
    await waitFor(() =>
      expect(calls("POST", "/runs")[0]?.body).toMatchObject({
        prompt: "Why?",
        dashboard_id: "d1",
        panel_id: "p1",
      })
    )
    expect(select).toHaveBeenCalledWith("c1")
    const thread = await screen.findByRole("dialog", {
      name: "Your question on CPU, Spot",
    })
    const turns = within(thread).getByRole("list", {
      name: "Your chat on this spot",
    })
    expect(await within(turns).findByText("Why r1?")).toBeInTheDocument()
    expect(
      await within(turns).findByText("Looking into it")
    ).toBeInTheDocument()
    expect(await within(turns).findByText("Why r2?")).toBeInTheDocument()
    expect(
      within(thread).getByPlaceholderText("Ask a follow-up")
    ).toBeInTheDocument()
    status = "succeeded"
    await user.click(within(thread).getByRole("button", { name: "Close" }))
    await waitFor(() => expect(useCanvasTool.getState().openTurn).toBeNull())
  })

  it("shows a spot's answer as text with the change it suggests", async () => {
    const answered = fixture(componentSchemas.AgentRequest, {
      id: "r1",
      chat_id: "c1",
      dashboard_id: "d1",
      prompt: "Add an error count panel",
      intent: "ask",
      kind: "build",
      status: "succeeded",
      state: "succeeded",
      result_kind: "answer",
      panel_id: "p1",
      anchor: at(0.5, 0.5),
      retried_by: null,
      continued_by: null,
      requested_by: mine,
      read_only: false,
      finding: fixture(componentSchemas.Finding, {
        id: "f1",
        title: "An error count panel fits here",
        markdown: "Count checkout errors per minute.",
        suggested_change: "Add a panel with the checkout error count",
        evidence: [],
        claims: [],
      }),
      allowed_actions: [],
      created_at: "2026-12-04T10:00:00Z",
    })
    serveApi({
      ...baseRoutes,
      "POST /runs": () => Response.json({ request: answered }, { status: 202 }),
      "GET /runs/r1": () => ({ request: answered }),
      "GET /chats/c1": () => ({
        chat: fixture(componentSchemas.Chat, { id: "c1", dashboard_id: "d1" }),
        turns: [answered],
      }),
    })
    const { user } = renderOnDashboard(
      <Spots value={{ ...host, chat: { chatId: null, select: vi.fn() } }} />
    )
    draft("ask")
    const popup = await screen.findByRole("dialog", { name: /^Ask about CPU/ })
    await user.type(
      within(popup).getByPlaceholderText("Ask about this"),
      "Add an error count panel{Enter}"
    )
    const thread = await screen.findByRole("dialog", {
      name: "Your question on CPU, Spot",
    })
    expect(
      await within(thread).findByText(
        "Suggested change: Add a panel with the checkout error count"
      )
    ).toBeInTheDocument()
    expect(
      await within(thread).findByText(/Count checkout errors per minute/)
    ).toBeInTheDocument()
    expect(
      within(thread).queryByText("An error count panel fits here")
    ).not.toBeInTheDocument()
  })

  it("explains that the agent cannot answer without a model", async () => {
    serveApi({
      ...baseRoutes,
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: false }),
    })
    renderOnDashboard(
      <Spots value={{ ...host, gate: { ...gate, agentAvailable: false } }} />
    )
    draft("ask", null)
    const popup = await screen.findByRole("dialog", {
      name: "Ask about CPU, whole panel",
    })
    expect(
      await within(popup).findByText(`${noModelText}.`)
    ).toBeInTheDocument()
  })

  it.each([
    ["the reader's own question on the right", mine, true],
    [
      "someone else's question on the left",
      { ...mine, id: "u2", name: "Grace" },
      false,
    ],
  ])("puts %s", async (_, asker, right) => {
    const asked = fixture(componentSchemas.AgentRequest, {
      id: "r1",
      chat_id: "c1",
      prompt: "Why the spike?",
      status: "running",
      state: "running",
      panel_id: "p1",
      requested_by: asker,
    })
    serveApi({
      ...baseRoutes,
      "GET /runs/r1": { request: asked },
      "GET /chats/c1": {
        chat: fixture(componentSchemas.Chat, { id: "c1", dashboard_id: "d1" }),
        turns: [asked],
      },
    })
    renderOnDashboard(<Spots value={host} />)
    act(() =>
      useCanvasTool.getState().showTurn({
        requestId: "r1",
        chatId: "c1",
        ownerId: "p1",
        anchor: null,
        at: null,
        surface: null,
      })
    )
    const question = await screen.findByText("Why the spike?")
    expect(question.closest("[data-own]") !== null).toBe(right)
  })

  it("shows a question on the spot that the newest turns leave out", async () => {
    const turn = (id: string) =>
      fixture(componentSchemas.AgentRequest, {
        id,
        chat_id: "c1",
        prompt: `Why ${id}?`,
        status: "running",
        state: "running",
        panel_id: "p1",
        anchor: at(0.5, 0.5),
        retried_by: null,
        requested_by: mine,
      })
    const chat = fixture(componentSchemas.Chat, {
      id: "c1",
      dashboard_id: "d1",
      turns: 2,
    })
    serveApi({
      ...baseRoutes,
      "GET /runs/r1": { request: turn("r1") },
      "GET /runs/r2": { request: turn("r2") },
      "GET /chats/c1": (request: Request) => ({
        chat,
        turns: new URL(request.url).searchParams.has("limit")
          ? [turn("r2")]
          : [turn("r1"), turn("r2")],
      }),
    })
    renderOnDashboard(<Spots value={host} />)
    act(() =>
      useCanvasTool.getState().showTurn({
        requestId: "r2",
        chatId: "c1",
        ownerId: "p1",
        anchor: at(0.5, 0.5),
        at: null,
        surface: null,
      })
    )
    expect(await screen.findByText("Why r2?")).toBeInTheDocument()
    expect(await screen.findByText("Why r1?")).toBeInTheDocument()
  })

  it("reports a question that cannot be loaded", async () => {
    serveApi({
      ...baseRoutes,
      "GET /chats/c1": {
        chat: fixture(componentSchemas.Chat, { id: "c1" }),
        turns: [],
      },
    })
    renderOnDashboard(<Spots value={host} />)
    act(() =>
      useCanvasTool.getState().showTurn({
        requestId: "r1",
        chatId: "c1",
        ownerId: "p1",
        anchor: null,
        at: null,
        surface: null,
      })
    )
    expect(
      await screen.findByText(
        "Could not load this question.",
        {},
        { timeout: 4000 }
      )
    ).toBeInTheDocument()
  })
})

describe("CanvasLayer", () => {
  function Layer({ wholePanel = false }: { wholePanel?: boolean }) {
    const containerRef = useRef<HTMLDivElement>(null)
    const surfaceRef = useRef<HTMLDivElement>(null)
    const store = useRef(createAnchorLayoutStore()).current
    return (
      <div ref={containerRef} data-testid="container">
        <header>
          <button type="button" data-panel-title>
            CPU
          </button>
          <a href="/x">Link</a>
        </header>
        <div ref={surfaceRef} data-canvas-surface data-testid="surface">
          <span data-pin="t1">pin</span>
        </div>
        <CanvasLayer
          containerRef={containerRef}
          surfaceRef={surfaceRef}
          store={store}
          surfaceId="s1"
          ownerId="p1"
          tool="comment"
          body={body}
          shownRange={{ from: "now-1h", to: "now" }}
          wholePanel={wholePanel}
        />
      </div>
    )
  }

  function outline() {
    return document.querySelector(
      "[aria-hidden][data-canvas-outline], [aria-hidden].pointer-events-none"
    )
  }

  it("outlines the panel under the pointer and opens a draft where it is pressed", async () => {
    renderOnDashboard(<Layer />)
    const target = await screen.findByTestId("surface")
    fireEvent.pointerMove(target, { clientX: 100, clientY: 50 })
    expect(outline()).toHaveAttribute("data-canvas-outline", "panel")
    fireEvent.pointerMove(screen.getByText("pin"))
    expect(outline()).not.toHaveAttribute("data-canvas-outline")
    fireEvent.pointerDown(target, { button: 0, clientX: 100, clientY: 50 })
    fireEvent.pointerUp(target, { clientX: 100, clientY: 50 })
    expect(useCanvasTool.getState().draft).toEqual({
      ownerId: "p1",
      tool: "comment",
      anchor: {
        kind: "position",
        pos: { x: 0.5, y: 0.5 },
        window: { from: "now-1h", to: "now" },
      },
      at: { x: 100, y: 50 },
      surface: "s1",
    })
    fireEvent.pointerLeave(screen.getByTestId("container"))
    expect(outline()).not.toHaveAttribute("data-canvas-outline")
  })

  it("aims a press on the title at the title and a key press at the whole panel", async () => {
    renderOnDashboard(<Layer />)
    const title = await screen.findByRole("button", { name: "CPU" })
    fireEvent.pointerDown(title, { button: 0, clientX: 50, clientY: 0 })
    fireEvent.pointerUp(document.body, { clientX: 50, clientY: 0 })
    expect(useCanvasTool.getState().draft?.anchor?.kind).toBe("title")
    act(() => useCanvasTool.getState().close())
    fireEvent.keyDown(title, { key: "Enter" })
    expect(useCanvasTool.getState().draft).toMatchObject({
      anchor: null,
      at: null,
    })
    act(() => useCanvasTool.getState().close())
    fireEvent.keyDown(title, { key: "a" })
    fireEvent.keyDown(screen.getByText("pin"), { key: "Enter" })
    expect(useCanvasTool.getState().draft).toBeNull()
  })

  it("leaves links, pins and other buttons alone", async () => {
    renderOnDashboard(<Layer />)
    const link = await screen.findByRole("link", { name: "Link" })
    fireEvent.pointerDown(link, { button: 0 })
    fireEvent.pointerDown(screen.getByText("pin"), { button: 0 })
    fireEvent.pointerDown(screen.getByTestId("surface"), { button: 2 })
    fireEvent.pointerUp(document.body)
    expect(useCanvasTool.getState().draft).toBeNull()
    const press = fireEvent.click(screen.getByTestId("surface"), { detail: 1 })
    expect(press).toBe(false)
    expect(fireEvent.click(link, { detail: 1 })).toBe(true)
    fireEvent.pointerDown(screen.getByTestId("surface"), { button: 0 })
    fireEvent.pointerCancel(document.body)
    fireEvent.pointerUp(document.body)
    expect(useCanvasTool.getState().draft).toBeNull()
  })

  it("aims at the whole panel when asked to", async () => {
    renderOnDashboard(<Layer wholePanel />)
    const target = await screen.findByTestId("surface")
    fireEvent.pointerDown(target, { button: 0, clientX: 10, clientY: 10 })
    fireEvent.pointerUp(target, { clientX: 80, clientY: 10 })
    expect(useCanvasTool.getState().draft).toMatchObject({ anchor: null })
  })
})

describe("chat and gate hooks", () => {
  function Probe({ pane }: { pane: "activity" | "chat" | null }) {
    const { chatId, select } = useOpenChat("d1", pane)
    const gateInput = useCanvasGate(true, false)
    return (
      <div>
        <p>open {chatId ?? "none"}</p>
        <p>{gateInput.pinned ? "pinned" : "latest"}</p>
        <button type="button" onClick={() => select("c2")}>
          Pick
        </button>
      </div>
    )
  }

  afterEach(() => useActivityStore.setState({ chats: {} }))

  it("switches the activity pane to the picked chat", async () => {
    serveApi({
      ...baseRoutes,
      "GET /chats/c2": {
        chat: fixture(componentSchemas.Chat, { id: "c2", dashboard_id: "d1" }),
        turns: [],
      },
    })
    const { user, router } = renderOnDashboard(
      <Probe pane="activity" />,
      "/d/d1?version=3"
    )
    expect(await screen.findByText("pinned")).toBeInTheDocument()
    expect(screen.getByText("open none")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Pick" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        tab: "chat",
        chat: "c2",
      })
    )
    expect(useActivityStore.getState().chats.d1).toBe("c2")
  })

  function servedChats(...ids: string[]) {
    const chats = ids.map((id, index) =>
      fixture(componentSchemas.Chat, {
        id,
        dashboard_id: "d1",
        visibility: "private",
        read_only: false,
        last_turn_at: `2026-12-0${index + 1}T10:00:00Z`,
      })
    )
    return {
      ...baseRoutes,
      "GET /chats": fixture(componentSchemas.ChatList, {
        chats,
        next_cursor: null,
        total_count: chats.length,
      }),
      ...Object.fromEntries(
        chats.map((chat) => [`GET /chats/${chat.id}`, { chat, turns: [] }])
      ),
    }
  }

  it("asks in the latest chat about the dashboard when none is open", async () => {
    serveApi(servedChats("c4", "c5"))
    renderOnDashboard(<Probe pane="activity" />, "/d/d1?tab=activity")
    expect(await screen.findByText("open c5")).toBeInTheDocument()
  })

  it("starts a new chat after New chat even with an earlier chat about the dashboard", async () => {
    serveApi(servedChats("c4"))
    const { queryClient } = renderOnDashboard(
      <Probe pane="activity" />,
      "/d/d1?tab=activity&chat=new"
    )
    const chatList = chatKeys.list(
      { dashboardId: "d1", visibility: "private" },
      1,
      50
    )
    await waitFor(() =>
      expect(queryClient.getQueryState(chatList)?.status).toBe("success")
    )
    expect(screen.getByText("open none")).toBeInTheDocument()
  })

  function Posting({ pane }: { pane: "activity" | "discussion" }) {
    const showPosted = useShowPostedComment(pane)
    return (
      <button type="button" onClick={showPosted}>
        Posted
      </button>
    )
  }

  it("shows the Discussion tab after a comment posts from the activity pane", async () => {
    serveApi(baseRoutes)
    const { user, router } = renderOnDashboard(
      <Posting pane="activity" />,
      "/d/d1?tab=activity"
    )
    await user.click(await screen.findByRole("button", { name: "Posted" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ tab: "discussion" })
    )
  })

  it("leaves the address alone when the Discussion tab is already shown", async () => {
    serveApi(baseRoutes)
    const { user, router } = renderOnDashboard(
      <Posting pane="discussion" />,
      "/d/d1?tab=discussion"
    )
    const before = router.state.location.href
    await user.click(await screen.findByRole("button", { name: "Posted" }))
    expect(router.state.location.href).toBe(before)
  })

  it("remembers the chat in the address and leaves it when picked again", async () => {
    serveApi(baseRoutes)
    const { user, router } = renderOnDashboard(
      <Probe pane="chat" />,
      "/d/d1?tab=chat&chat=c2"
    )
    expect(await screen.findByText("open c2")).toBeInTheDocument()
    expect(screen.getByText("latest")).toBeInTheDocument()
    expect(useActivityStore.getState().chats.d1).toBe("c2")
    const before = router.state.location.href
    await user.click(screen.getByRole("button", { name: "Pick" }))
    expect(router.state.location.href).toBe(before)
  })
})
