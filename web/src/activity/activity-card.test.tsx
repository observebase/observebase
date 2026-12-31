import { createRef, useState } from "react"
import {
  act,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import userEvent from "@testing-library/user-event"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { useThreadLayout } from "@/chat/thread/thread-layout"
import type { EditorView, PanelsSave } from "@/panel-editor/panel-editor"
import { RendererLoadError } from "@/panels/renderer-load"
import type { Dashboard } from "@/spec"
import { fixture } from "@/test/api-fixtures"
import { problem, serveApi } from "@/test/api-routes"
import { renderAuthed } from "@/test/authed-render"
import { testQueryClient } from "@/test/render"
import { screenWidth } from "@/test/screen-width"
import { PanelHost } from "@/test/signed-in"
import {
  messagesRoute,
  request,
  root,
  routes,
  sharedRoutes,
} from "@/test/thread-fixtures"
import { pickAction } from "@/test/menus"

import { ActivityCard } from "./activity-card"
import {
  useActivityStacked,
  useActivityStore,
  useChatPaneStacked,
  useCurrentChat,
  useDashboardPanelWidth,
} from "./activity-store"
import type { EditGuard } from "./edit-pane"
import { EditorBoundary } from "./editor-boundary"
import { EditorViewSwitch } from "./editor-view-switch"

const toast = vi.hoisted(() => ({ success: vi.fn() }))
vi.mock("sonner", () => ({ toast }))

vi.mock("@/panel-editor/panel-editor", () => ({
  default: function FakeEditor(props: {
    target: { save: (input: PanelsSave) => Promise<unknown>; adding: boolean }
    panel: { title?: string }
    readOnly: boolean
    view: EditorView
    onDirtyChange: (dirty: boolean) => void
    onSaved: () => void
    onDiscard: () => void
    onOpenLatest: () => void
  }) {
    async function save() {
      await props.target.save({
        patch: { update: [] },
        summary: "s",
        parent_version: 5,
        propose: false,
        acceptEmpty: false,
      } as unknown as PanelsSave)
      props.onSaved()
    }
    return (
      <div>
        <p>
          Editing {props.panel.title} in {props.view}
          {props.readOnly ? ", read only" : ""}
          {props.target.adding ? ", new" : ""}
        </p>
        <button type="button" onClick={() => props.onDirtyChange(true)}>
          Change
        </button>
        <button type="button" onClick={() => void save()}>
          Save
        </button>
        <button type="button" onClick={props.onDiscard}>
          Discard
        </button>
        <button type="button" onClick={props.onOpenLatest}>
          Open latest
        </button>
      </div>
    )
  },
}))

const specJson = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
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
      id: "row",
      type: "row",
      title: "Section",
      gridPos: { x: 0, y: 4, w: 24, h: 1 },
      panels: [],
    },
  ],
}

const spec = specJson as Dashboard

const envelope = fixture(componentSchemas.DashboardWithVersion, {
  dashboard: {
    id: "d1",
    title: "Checkout",
    permissions: { comment: true, edit: true, manage: true, create: true },
    provisioned: false,
    managed_by: "workspace",
  },
  version: {
    version: 5,
    spec: specJson,
    unverified: { panels: [], variables: [] },
  },
})

function serve() {
  return serveApi({
    "GET /dashboards/d1": envelope,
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
    "POST /dashboards/d1/panels": () =>
      Response.json(
        {
          outcome: "proposed",
          proposal_id: "pr9",
          revision: 1,
          opened: true,
        },
        { status: 202 }
      ),
  })
}

type CardProps = Parameters<typeof ActivityCard>[0]

function renderCard(url: string, props: Partial<CardProps> = {}) {
  const onClose = vi.fn()
  const guardRef = createRef<EditGuard>()
  const view = renderAuthed(
    <PanelHost>
      {" "}
      <ActivityCard
        view="activity"
        dashboardId="d1"
        apiId="d1"
        spec={spec}
        version={5}
        latestVersion={5}
        pinned={false}
        canEdit
        folder={{
          id: "f1",
          title: "Payments",
          general: false,
          personal: false,
        }}
        canManage
        madeBy={null}
        back={undefined}
        timeRange={{}}
        selections={null}
        composerRef={createRef()}
        guardRef={guardRef}
        onSelectPanel={vi.fn()}
        onClose={onClose}
        {...props}
      />
    </PanelHost>,
    { path: "/d/$dashboardId/{-$slug}", url }
  )
  return { ...view, onClose, guardRef }
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  toast.success.mockReset()
  useThreadLayout.setState(useThreadLayout.getInitialState())
  localStorage.clear()
  useActivityStore.setState({
    open: false,
    drafts: {},
    targets: {},
    focusUntil: 0,
  })
})

describe("ActivityCard", () => {
  it("switches between the activity and chat tabs and closes", async () => {
    serve()
    const { user, router, onClose } = renderCard("/d/d1?panel=p1")
    const tabs = await screen.findByRole("tablist", { name: "Side panel" })
    expect(within(tabs).getByRole("tab", { name: "Activity" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
    expect(
      await screen.findByText("No activity matches these filters.")
    ).toBeInTheDocument()
    await user.click(screen.getByRole("combobox", { name: "Panel" }))
    await user.click(await screen.findByRole("option", { name: "All panels" }))
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("panel")
    )
    await user.click(within(tabs).getByRole("tab", { name: "Chat" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ tab: "chat" })
    )
    expect(useActivityStore.getState().open).toBe(true)
    await user.click(screen.getByRole("button", { name: "Close panel" }))
    expect(onClose).toHaveBeenCalledOnce()
  })

  it("shows the discussion of the dashboard with the open threads counted", async () => {
    serveApi({
      "GET /dashboards/d1": envelope,
      "GET /dashboards/d1/revisions": { revisions: [], next_cursor: null },
      "GET /runs": { requests: [], next_cursor: null, summary: null },
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
      "GET /mentionables": { users: [], agents: [] },
      "GET /threads": {
        threads: [
          fixture(componentSchemas.Thread, {
            id: "m1",
            status: "open",
            block_id: null,
            anchor: null,
            created_at: "2026-12-01T10:00:00Z",
          }),
        ],
        messages: [
          fixture(componentSchemas.Message, {
            id: "m1",
            thread_id: "m1",
            is_root: true,
            body: "Deploy freeze until 16:00",
            created_at: "2026-12-01T10:00:00Z",
            block_id: null,
            reply_to: null,
            edited_at: null,
            reactions: [],
          }),
        ],
        next_cursor: null,
        can_comment: true,
      },
    })
    const { user, router } = renderCard("/d/d1?tab=discussion", {
      view: "discussion",
    })
    const tabs = await screen.findByRole("tablist", { name: "Side panel" })
    expect(
      within(tabs).getByRole("tab", { name: /^Discussion/ })
    ).toHaveAttribute("aria-selected", "true")
    expect(
      await screen.findByText("Deploy freeze until 16:00")
    ).toBeInTheDocument()
    expect(
      within(tabs).getByRole("tab", { name: "Discussion 1 open" })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "Add a reaction" })
    ).toBeInTheDocument()
    await user.click(within(tabs).getByRole("tab", { name: "Activity" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ tab: "activity" })
    )
  })

  describe("with an open thread", () => {
    const title = "payment timed out after its 13:40 deploy"
    const line = { name: `Open thread: ${title}` }

    function serveThread(chat = sharedRoutes(request())) {
      const question = {
        id: "m1",
        thread_id: "m1",
        is_root: true,
        body: "Why did checkout 5xx jump?",
        created_at: "2026-12-09T13:41:00Z",
      }
      const asked = {
        threads: [
          fixture(componentSchemas.Thread, {
            id: "m1",
            status: "open",
            allowed_actions: ["reply"],
          }),
        ],
        messages: [
          fixture(componentSchemas.Message, question),
          fixture(componentSchemas.Message, {
            ...question,
            id: "m2",
            is_root: false,
            answer: {
              finding: fixture(componentSchemas.Finding, {
                title,
                agent_request_id: "r1",
              }),
              can_save: false,
              run: null,
            },
          }),
        ],
        next_cursor: null,
        can_comment: true,
      }
      serveApi({
        ...chat,
        "GET /chats/c1/messages": ({ url }: Request) =>
          messagesRoute(() => root())({ search: new URL(url).searchParams }),
        "GET /dashboards/d1": envelope,
        "GET /dashboards/d1/revisions": { revisions: [], next_cursor: null },
        "GET /runs": { requests: [], next_cursor: null, summary: null },
        "GET /mentionables": { users: [], agents: [] },
        "GET /threads": asked,
        "GET /objects/thread/card": {
          kind: "thread",
          id: "m1",
          links: [{ kind: "chat", id: "c1", parent_id: null }],
        },
      })
    }

    const open = "/d/d1?tab=discussion&open=m1"

    it("keeps the discussion open beside it when both panels fit", async () => {
      vi.stubGlobal("innerWidth", 1440)
      serveThread()
      const { user, router } = renderCard("/d/d1?tab=discussion", {
        view: "discussion",
      })
      await user.click(await screen.findByRole("button", line))
      expect(router.state.location.search).toMatchObject({ open: "m1" })
      const heading = await screen.findByRole("heading", {
        level: 2,
        name: title,
      })
      await waitFor(() => expect(heading).toHaveFocus())
      expect(screen.getByRole("list", { name: "Discussion" })).toBeVisible()
      expect(screen.getByRole("button", line)).toHaveAttribute(
        "aria-current",
        "true"
      )
      await user.click(screen.getByRole("button", { name: "Close thread" }))
      await waitFor(() =>
        expect(router.state.location.search).not.toHaveProperty("open")
      )
      expect(screen.getByRole("button", line)).toHaveFocus()
    })

    it("takes the place of the discussion when they do not fit, and goes back to it", async () => {
      vi.stubGlobal("innerWidth", 1200)
      serveThread()
      const { user } = renderCard(open, { view: "discussion" })
      expect(
        await screen.findByRole("heading", { level: 2, name: title })
      ).toBeVisible()
      expect(screen.queryByRole("list", { name: "Discussion" })).toBeNull()
      await user.click(
        screen.getByRole("button", { name: "Back to discussion" })
      )
      await waitFor(async () =>
        expect(await screen.findByRole("button", line)).toHaveFocus()
      )
    })

    it.each(["m1", "m2"])(
      "opens the thread of the message %s a link names, and closes only the thread",
      async (linked) => {
        vi.stubGlobal("innerWidth", 1440)
        serveThread()
        const { user, router } = renderCard(`/d/d1?thread=${linked}`, {
          view: "discussion",
        })
        await screen.findByRole("complementary", { name: title })
        await user.click(screen.getByRole("button", { name: "Close thread" }))
        await waitFor(() =>
          expect(router.state.location.search).toEqual({ tab: "discussion" })
        )
        expect(screen.queryByRole("complementary", { name: title })).toBeNull()
      }
    )

    it("puts the caret in the thread's composer after Reply in thread", async () => {
      vi.stubGlobal("innerWidth", 1440)
      serveThread()
      const { user } = renderCard("/d/d1?tab=discussion", {
        view: "discussion",
      })
      const [reply] = await screen.findAllByRole("button", {
        name: /^Reply in thread/,
      })
      await user.click(reply!)
      const pane = await screen.findByRole("complementary", { name: title })
      const field = await within(pane).findByRole("textbox", {
        name: "Message",
      })
      await waitFor(() => expect(field).toHaveFocus())
    })

    it("moves into the card and back out with an unsent reply", async () => {
      vi.stubGlobal("innerWidth", 1440)
      serveThread()
      const { user, router } = renderCard(open, { view: "discussion" })
      const pane = await screen.findByRole("complementary", { name: title })
      const reply = await within(pane).findByRole("textbox", {
        name: "Message",
      })
      await user.type(reply, "Hold the release")
      const { href } = router.state.location
      await pickAction(user, "Open in same pane", "Thread menu", pane)
      const menu = screen.getByRole("button", { name: "Thread menu" })
      await waitFor(() => expect(menu).toHaveFocus())
      expect(screen.queryByRole("list", { name: "Discussion" })).toBeNull()
      expect(screen.queryByRole("button", { name: "Close thread" })).toBeNull()
      expect(
        screen.getByRole("button", { name: "Back to discussion" })
      ).toBeVisible()
      expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue(
        "Hold the release"
      )
      await pickAction(user, "Open in split pane", "Thread menu")
      await waitFor(() =>
        expect(
          screen.getByRole("button", { name: "Thread menu" })
        ).toHaveFocus()
      )
      expect(
        await screen.findByRole("list", { name: "Discussion" })
      ).toBeVisible()
      expect(reply).toHaveValue("Hold the release")
      expect(reply).toBeVisible()
      expect(router.state.location.href).toBe(href)
    })

    it("opens beside the dashboard's chat too", async () => {
      vi.stubGlobal("innerWidth", 1440)
      serveThread()
      const { user, router } = renderCard("/d/d1?tab=chat&chat=c1", {
        view: "chat",
      })
      const link = await screen.findByRole("link", line)
      expect(link).toHaveAttribute("href", "/d/d1?tab=chat&chat=c1&open=m1")
      await user.click(link)
      await waitFor(() =>
        expect(router.state.location.search).toMatchObject({ open: "m1" })
      )
      expect(
        await screen.findByRole("complementary", { name: title })
      ).toBeVisible()
      expect(screen.getByRole("region", { name: "Conversation" })).toBeVisible()
    })

    it.each([1200, 1440])(
      "lists the threads of the chat and comes back to the list, %i px wide",
      async (width) => {
        vi.stubGlobal("innerWidth", width)
        serveThread(routes(request()))
        const { user } = renderCard("/d/d1?tab=chat&chat=c1", { view: "chat" })
        await user.click(
          await screen.findByRole("button", { name: "Threads, 1 not resolved" })
        )
        const heading = await screen.findByRole("heading", { name: "Threads" })
        await waitFor(() => expect(heading).toHaveFocus())
        const pane = screen.getByRole("complementary", { name: "Threads" })
        await user.click(
          await within(pane).findByRole("link", { name: new RegExp(title) })
        )
        await screen.findByRole("heading", { level: 2, name: title })
        await user.click(
          screen.getByRole("button", { name: "Back to threads" })
        )
        expect(
          await screen.findByRole("heading", { name: "Threads" })
        ).toBeVisible()
        await user.click(
          screen.getByRole("button", { name: /^(Close threads|Back to chat)$/ })
        )
        expect(screen.queryByRole("heading", { name: "Threads" })).toBeNull()
        expect(
          await screen.findByRole("region", { name: "Conversation" })
        ).toBeVisible()
      }
    )

    it("fills the screen on a phone", async () => {
      vi.stubGlobal("innerWidth", 390)
      screenWidth(390)
      serveThread()
      renderCard(open, { view: "discussion" })
      const pane = await screen.findByRole("complementary", { name: title })
      expect(pane).toHaveClass("fixed", "inset-0")
      expect(
        within(pane).getByRole("button", { name: "Back to discussion" })
      ).toBeVisible()
    })

    it("leaves the thread when the panel turns to another tab", async () => {
      vi.stubGlobal("innerWidth", 1440)
      serveThread()
      const { user, router } = renderCard(open, { view: "discussion" })
      await user.click(await screen.findByRole("tab", { name: "Chat" }))
      await waitFor(() =>
        expect(router.state.location.search).toMatchObject({ tab: "chat" })
      )
      expect(router.state.location.search).not.toHaveProperty("open")
    })

    it("says so when the thread cannot be seen", async () => {
      vi.stubGlobal("innerWidth", 1440)
      serveApi({
        "GET /objects/thread/card": problem(404, "not_found"),
      })
      renderCard(open, { view: "discussion" })
      expect(
        await screen.findByText(
          "This thread is not there, or you cannot see it."
        )
      ).toBeVisible()
      expect(
        screen.getByRole("button", { name: "Back to discussion" })
      ).toBeVisible()
    })
  })

  it("sends an ask to fix to the composer of the Discussion tab", async () => {
    serveApi({
      "GET /dashboards/d1": {
        ...envelope,
        version: {
          ...envelope.version,
          unverified: {
            panels: [{ panel_id: "p1", issues: [{ message: "no data" }] }],
            variables: [],
          },
        },
      },
      "GET /dashboards/d1/revisions": { revisions: [], next_cursor: null },
      "GET /dashboards/d1/versions": { versions: [], next_cursor: null },
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
      "GET /imports": {
        imports: [fixture(componentSchemas.ImportMeta, {})],
        next_cursor: null,
      },
      "GET /dashboards/d1/import": fixture(componentSchemas.ImportRecord, {
        dashboard_id: "d1",
        report: {
          counts: {
            total: 1,
            imported: 0,
            partial: 0,
            placeholder: 0,
            unverified: 1,
          },
          panels: [],
          notes: [],
        },
      }),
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
      "GET /mentionables": { users: [], agents: [] },
    })
    const { user, router } = renderCard("/d/d1?panel=p1")
    await user.click(
      await screen.findByRole("button", { name: "Ask the agent to fix" })
    )
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ tab: "discussion" })
    )
    expect(router.state.location.search).not.toHaveProperty("panel")
    expect(useActivityStore.getState().drafts.d1).toContain(
      'Fix the unverified panel "Errors" (p1).'
    )
    expect(useActivityStore.getState().targets.d1).toBe("p1")
    expect(useActivityStore.getState().focusUntil).toBeGreaterThan(0)
  })

  it("shows the share pane", async () => {
    serve()
    renderCard("/d/d1", { view: "share" })
    expect(
      await screen.findByRole("heading", { name: "Share" })
    ).toBeInTheDocument()
  })

  it("explains a panel that is not in the version and goes back to activity", async () => {
    serve()
    const { user, router } = renderCard("/d/d1?panel=gone&edit=query", {
      view: "edit",
    })
    expect(
      await screen.findByRole("heading", { name: "Panel not found" })
    ).toBeInTheDocument()
    expect(
      screen.getByText("This panel is not in version 5.")
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Back to activity" }))
    await waitFor(() => expect(router.state.location.search).toEqual({}))
    expect(useActivityStore.getState().open).toBe(true)
  })

  it("refuses to edit a row", async () => {
    serve()
    const { user, router } = renderCard("/d/d1?panel=row&edit=query", {
      view: "edit",
    })
    expect(
      await screen.findByText("This panel cannot be edited.")
    ).toBeInTheDocument()
    const backs = screen.getAllByRole("button", { name: /Back to activity/ })
    await user.click(backs[1]!)
    await waitFor(() => expect(router.state.location.search).toEqual({}))
  })

  it("edits a panel, switches its view and proposes the save", async () => {
    serve()
    const { user, router } = renderCard("/d/d1?panel=p1&edit=query&version=4", {
      view: "edit",
      version: 4,
      pinned: true,
    })
    expect(
      await screen.findByRole("heading", { name: "Edit Errors" })
    ).toBeInTheDocument()
    expect(
      await screen.findByText("Editing Errors in editor, read only")
    ).toBeInTheDocument()
    await user.click(screen.getByRole("radio", { name: "JSON" }))
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({ edit: "json" })
    )
    await user.click(screen.getByRole("button", { name: "Open latest" }))
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("version")
    )
    await user.click(screen.getByRole("button", { name: "Save" }))
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(
        "Proposed for an editor to merge",
        expect.objectContaining({ action: expect.anything() as unknown })
      )
    )
    await waitFor(() => expect(router.state.location.search).toEqual({}))
  })

  it("asks before leaving a changed draft for the layout", async () => {
    serve()
    const { user, guardRef } = renderCard("/d/d1?panel=p1&edit=query", {
      view: "edit",
    })
    await user.click(await screen.findByRole("button", { name: "Change" }))
    const proceed = vi.fn()
    act(() => guardRef.current?.leaveThen(proceed))
    const dialog = await screen.findByRole("alertdialog")
    expect(proceed).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole("button", { name: /Discard/ }))
    await waitFor(() => expect(proceed).toHaveBeenCalledOnce())
  })

  it("leaves a clean draft for the layout at once", async () => {
    serve()
    const { guardRef } = renderCard("/d/d1?panel=p1&edit=query", {
      view: "edit",
    })
    await screen.findByText(/Editing Errors/)
    const proceed = vi.fn()
    act(() => guardRef.current?.leaveThen(proceed))
    expect(proceed).toHaveBeenCalledOnce()
  })
})

describe("EditorViewSwitch", () => {
  function Switch() {
    const [view, setView] = useState<EditorView>("editor")
    return <EditorViewSwitch view={view} onChange={setView} />
  }

  it("moves between views with the arrow keys", async () => {
    const user = userEvent.setup()
    render(<Switch />)
    const editor = screen.getByRole("radio", { name: "Editor" })
    expect(editor).toHaveAttribute("aria-checked", "true")
    await user.click(editor)
    await user.keyboard("{ArrowRight}")
    expect(screen.getByRole("radio", { name: "JSON" })).toHaveFocus()
    expect(screen.getByRole("radio", { name: "JSON" })).toBeChecked()
    await user.keyboard("{ArrowDown}")
    expect(editor).toHaveFocus()
    await user.keyboard("{ArrowUp}{Enter}a")
    expect(screen.getByRole("radio", { name: "JSON" })).toBeChecked()
    await user.keyboard("{ArrowLeft}")
    expect(editor).toBeChecked()
  })
})

describe("EditorBoundary", () => {
  function Boom({ error }: { error: { current: Error | null } }) {
    if (error.current !== null) throw error.current
    return <p>Editor ready</p>
  }

  it("offers a retry after a crash and a reload after a failed load", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined)
    const user = userEvent.setup()
    const error = { current: new Error("broken") as Error | null }
    const { unmount } = render(
      <EditorBoundary>
        <Boom error={error} />
      </EditorBoundary>
    )
    expect(
      screen.getByText("Could not load the panel editor")
    ).toBeInTheDocument()
    error.current = null
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(screen.getByText("Editor ready")).toBeInTheDocument()
    unmount()

    const reload = vi
      .spyOn(window.location, "reload")
      .mockImplementation(() => undefined)
    error.current = new RendererLoadError("chunk")
    render(
      <EditorBoundary>
        <Boom error={error} />
      </EditorBoundary>
    )
    await user.click(screen.getByRole("button", { name: "Reload page" }))
    expect(reload).toHaveBeenCalledOnce()
    reload.mockRestore()
    vi.mocked(console.error).mockRestore()
  })
})

describe("activity hooks", () => {
  it("fits the panes to the window as it resizes", () => {
    const { result } = renderHook(() => ({
      activity: useActivityStacked(false),
      edit: useActivityStacked(true),
      chat: useChatPaneStacked(),
      width: useDashboardPanelWidth(),
    }))
    expect(result.current).toMatchObject({
      activity: false,
      edit: true,
      chat: true,
      width: 454,
    })
    const width = window.innerWidth
    act(() => {
      window.innerWidth = 2000
      window.dispatchEvent(new Event("resize"))
    })
    expect(result.current).toMatchObject({
      edit: false,
      chat: false,
      width: 520,
    })
    act(() => {
      window.innerWidth = width
      window.dispatchEvent(new Event("resize"))
    })
  })

  it("forgets a remembered chat that is gone and prefers the address", async () => {
    const { calls } = serveApi({
      "GET /chats/gone": problem(404, "not_found"),
      "GET /chats/ok": {
        chat: fixture(componentSchemas.Chat, {
          id: "ok",
          dashboard_id: "d2",
          read_only: false,
        }),
        turns: [],
      },
    })
    const queryClient = testQueryClient()
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    )
    useActivityStore.setState({ chats: { d1: "gone", d2: "ok" } })
    const { result, rerender } = renderHook(
      ({ id, address }: { id: string; address: string | undefined }) =>
        useCurrentChat(id, address),
      {
        wrapper,
        initialProps: { id: "d1", address: undefined as string | undefined },
      }
    )
    expect(result.current).toBe("gone")
    await waitFor(() => expect(result.current).toBeUndefined())
    expect(useActivityStore.getState().chats).toEqual({ d2: "ok" })
    rerender({ id: "d1", address: "c9" })
    expect(result.current).toBe("c9")
    rerender({ id: "d2", address: undefined })
    await waitFor(() => expect(calls("GET", "/chats/ok")).toHaveLength(1))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    expect(result.current).toBe("ok")
  })
})

describe("useEditorEntryInDocument", () => {
  afterEach(() => {
    vi.doUnmock("@tanstack/react-router")
    vi.resetModules()
    window.history.replaceState(null, "")
  })

  it("puts an entry without the editor under a page that opened in it", async () => {
    window.history.replaceState({ __TSR_key: "first" }, "")
    const replace = vi.fn()
    const push = vi.fn()
    const location = {
      href: "/d/d1?panel=p1&edit=query",
      state: { __TSR_key: "first" },
    }
    vi.resetModules()
    vi.doMock("@tanstack/react-router", () => ({
      useRouter: () => ({ history: { location, replace, push } }),
    }))
    const { useEditorEntryInDocument } = await import("./editor-entry")
    renderHook(() => useEditorEntryInDocument())
    renderHook(() => useEditorEntryInDocument())
    expect(replace).toHaveBeenCalledOnce()
    expect(replace).toHaveBeenCalledWith("/d/d1", location.state, {
      ignoreBlocker: true,
    })
    await waitFor(() =>
      expect(push).toHaveBeenCalledWith(location.href, undefined, {
        ignoreBlocker: true,
      })
    )
  })

  it("leaves a page that was opened elsewhere alone", async () => {
    window.history.replaceState({ __TSR_key: "first" }, "")
    const replace = vi.fn()
    vi.resetModules()
    vi.doMock("@tanstack/react-router", () => ({
      useRouter: () => ({
        history: {
          location: { href: "/", state: { __TSR_key: "later" } },
          replace,
        },
      }),
    }))
    const { useEditorEntryInDocument } = await import("./editor-entry")
    renderHook(() => useEditorEntryInDocument())
    expect(replace).not.toHaveBeenCalled()
  })
})
