import { useState } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { useThreadLayout } from "@/chat/thread/thread-layout"
import { fixture, type Partially } from "@/test/api-fixtures"
import { must } from "@/panels/must"
import {
  request as agentRun,
  routes as threadRoutes,
} from "@/test/thread-fixtures"
import {
  ActionsHost,
  LeadHost,
  editor,
  fakeApi,
  problem,
  renderSignedIn,
  respond,
} from "@/test/signed-in"
import { openMenu, pickAction } from "@/test/menus"

import { blockTitle } from "./block-rows"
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

const reader = { comment: false, edit: false, manage: false, create: false }

function envelope(
  patch: Partially<Observation> = {},
  permissions = { comment: true, edit: true, manage: false, create: true },
  chatId: string | null = null
) {
  return fixture(componentSchemas.ObservationEnvelope, {
    chat_id: chatId,
    observation: observation(patch),
    folder: { id: "f1", title: "Payments", general: false, personal: false },
    permissions,
  })
}

function routes(extra: Record<string, unknown> = {}) {
  return {
    "GET /observations/o1": envelope(),
    "GET /observations/o1/rcas": { rcas: [] },
    "GET /observations/o1/timeline": { entries: [], next_cursor: null },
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

const agentBlock = block({
  id: "b2",
  position: 1,
  run_id: "r1",
  agent_text: true,
  created_by: { ...actor, run_id: "r1" },
  body: {
    markdown:
      'Root cause <img src=x onerror="alert(1)"> in `checkout` ![chart](https://evil.test/x.png) [see](https://evil.test)',
  },
})

type Clicks = { click: (element: Element) => Promise<void> }

async function openDiscussion(user: Clicks) {
  await user.click(await screen.findByRole("button", { name: /^Discussion/ }))
  return screen.findByRole("complementary", { name: "Discussion" })
}

async function blockOnPage(id: string) {
  await screen.findByRole("textbox", { name: "Page" })
  return must(document.querySelector(`[data-block-id="${id}"]`))
}

afterEach(() => {
  localStorage.clear()
  vi.unstubAllGlobals()
  useThreadLayout.setState(useThreadLayout.getInitialState())
})

describe("ObservationPage", () => {
  it("says a comment in a personal folder is for its owner only", async () => {
    const own = envelope()
    fakeApi(
      routes({
        "GET /observations/o1": {
          ...own,
          folder: { ...own.folder, title: "My Dashboards", personal: true },
        },
      })
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    const panel = await openDiscussion(user)
    expect(within(panel).getAllByText("Only you")).not.toHaveLength(0)
    expect(screen.queryByText("Everyone with access")).toBeNull()
  })

  it("opens as a page with the discussion closed, and a button opens it", async () => {
    fakeApi(routes())
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    expect(
      await screen.findByRole("textbox", { name: "Page" })
    ).toHaveTextContent("Checkout latency doubled after the deploy.")
    const button = screen.getByRole("button", { name: "Discussion" })
    expect(button).toHaveAttribute("aria-pressed", "false")
    expect(
      screen.queryByRole("complementary", { name: "Discussion" })
    ).toBeNull()

    const panel = await openDiscussion(user)
    expect(
      within(panel).getByRole("heading", { name: "Discussion" })
    ).toHaveFocus()
    expect(within(panel).getByPlaceholderText("Write a comment")).toBeVisible()
    expect(within(panel).getAllByText("Everyone with access")).not.toHaveLength(
      0
    )

    await user.click(
      within(panel).getByRole("button", { name: "Close the discussion" })
    )
    expect(
      screen.queryByRole("complementary", { name: "Discussion" })
    ).toBeNull()
    expect(button).toHaveFocus()
  })

  it("asks Observer about the page without sending anything", async () => {
    const api = fakeApi(routes())
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click(
      await screen.findByRole("button", { name: "Ask Observer" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Discussion",
    })
    const field = within(panel).getByPlaceholderText("Write a comment")
    await waitFor(() => expect(field).toHaveFocus())
    expect(field).toHaveValue("@observer ")
    expect(api.requests.filter(({ method }) => method !== "GET")).toEqual([])
  })

  it("keeps the focused thread out of the resolved fold", async () => {
    const thread = (id: string, status: "open" | "resolved") =>
      fixture(componentSchemas.Thread, {
        id,
        status,
        allowed_actions: status === "open" ? ["reply", "resolve"] : ["reopen"],
        anchor: null,
        block_id: null,
        created_at: "2026-12-01T10:00:00Z",
      })
    const message = (id: string, body: string) =>
      fixture(componentSchemas.Message, {
        id,
        thread_id: id,
        is_root: true,
        body,
        actor,
        created_at: "2026-12-01T10:00:00Z",
        block_id: null,
        reply_to: null,
        edited_at: null,
      })
    fakeApi(
      routes({
        "GET /threads": {
          threads: [
            thread("m1", "open"),
            thread("m2", "resolved"),
            thread("m3", "resolved"),
          ],
          messages: [
            message("m1", "Still open"),
            message("m2", "Settled one"),
            message("m3", "Settled two"),
          ],
          next_cursor: null,
          can_comment: true,
        },
      })
    )
    await renderSignedIn(
      <ActionsHost>
        <ObservationPage
          observationId="o1"
          focusedThreadId="m2"
          onThreadChange={vi.fn()}
          rca={{ open: false, onOpenChange: vi.fn() }}
        />
      </ActionsHost>,
      { url: "/o/o1" }
    )
    expect(await screen.findByText("Settled one")).toBeVisible()
    expect(screen.queryByText("Settled two")).toBeNull()
    expect(
      screen.getByRole("button", { name: "1 resolved thread" })
    ).toBeVisible()
  })

  it("renders an observation from its own record", async () => {
    const api = fakeApi(
      routes({
        "GET /observations/o1": envelope(
          { blocks: [block(), agentBlock], allowed_actions: [] },
          reader
        ),
      })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(
      await screen.findByRole("heading", { name: "Checkout slowed down" })
    ).toBeVisible()
    expect(screen.queryByRole("textbox", { name: "Page" })).toBeNull()
    expect(screen.getByText("Open")).toBeVisible()
    expect(screen.getByRole("link", { name: "Payments" })).toHaveAttribute(
      "href",
      "/f/f1"
    )
    expect(screen.getByText("doubled").tagName).toBe("STRONG")
    const answer = screen.getByRole("region", { name: /^Root cause/ })
    expect(answer).toHaveTextContent(
      /Root cause <img src=x onerror="alert\(1\)"> in checkout/
    )
    expect(answer.querySelector("img, script")).toBeNull()
    expect(within(answer).getByRole("link", { name: /chart/ })).toHaveAttribute(
      "href",
      "https://evil.test/x.png"
    )
    expect(within(answer).getByText("checkout").tagName).toBe("CODE")
    await waitFor(() =>
      expect(document.title).toBe(
        "Checkout slowed down - Observations - Observebase"
      )
    )
    expect(
      api.requests.some((request) => request.path.startsWith("/chats"))
    ).toBe(false)
  })

  it.each([
    [404, "not_found"],
    [400, "invalid"],
  ])("explains an observation that answers %i", async (status, code) => {
    fakeApi(routes({ "GET /observations/o1": problem(status, code) }))
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(
      await screen.findByRole("heading", { name: "Observation not found" })
    ).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Back to Observations" })
    ).toHaveAttribute("href", "/observations")
  })

  it("retries an observation that could not load", async () => {
    let calls = 0
    fakeApi(
      routes({
        "GET /observations/o1": () =>
          ++calls === 1
            ? problem(500, "internal", "server fell over")
            : envelope(),
      })
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    expect(
      await screen.findByText("Could not load this observation")
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(
      await screen.findByRole("button", { name: "Checkout slowed down" })
    ).toBeVisible()
  })

  it("renames the observation and reports a refused title", async () => {
    let calls = 0
    const api = fakeApi(
      routes({
        "PATCH /observations/o1": () =>
          ++calls === 1
            ? problem(422, "invalid", "title is too long")
            : envelope({ title: "Checkout is slow" }),
      })
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click(
      await screen.findByRole("button", { name: "Checkout slowed down" })
    )
    const field = screen.getByRole("textbox", { name: "Title" })
    await user.clear(field)
    await user.type(field, "Checkout is slow{Enter}")
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Title is too long."
    )
    await user.type(field, "{Enter}")
    expect(
      await screen.findByRole("button", { name: "Checkout is slow" })
    ).toBeVisible()
    expect(api.sent("PATCH", "/observations/o1").at(-1)?.body).toEqual({
      title: "Checkout is slow",
    })
  })

  it("leaves the title alone on Escape or when unchanged", async () => {
    const api = fakeApi(routes())
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click(
      await screen.findByRole("button", { name: "Checkout slowed down" })
    )
    await user.type(
      screen.getByRole("textbox", { name: "Title" }),
      " now{Escape}"
    )
    await user.click(
      screen.getByRole("button", { name: "Checkout slowed down" })
    )
    await user.type(screen.getByRole("textbox", { name: "Title" }), "{Enter}")
    expect(
      screen.getByRole("button", { name: "Checkout slowed down" })
    ).toBeVisible()
    expect(api.sent("PATCH", "/observations/o1")).toEqual([])
  })

  it("shows a plain title to someone who cannot rename", async () => {
    fakeApi(
      routes({ "GET /observations/o1": envelope({ allowed_actions: [] }) })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(
      await screen.findByRole("heading", {
        level: 1,
        name: "Checkout slowed down",
      })
    ).toBeVisible()
    expect(
      screen.queryByRole("button", { name: "Checkout slowed down" })
    ).toBeNull()
    expect(screen.queryByRole("button", { name: "Resolve" })).toBeNull()
  })

  it("resolves with a one-line summary", async () => {
    let calls = 0
    const api = fakeApi(
      routes({
        "POST /observations/o1/resolve": () =>
          ++calls === 1
            ? problem(409, "invalid_transition", "already resolved")
            : envelope({
                state: "resolved",
                summary: "Rolled back",
                allowed_actions: ["reopen"],
              }),
      })
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click(await screen.findByRole("button", { name: "Resolve" }))
    const dialog = await screen.findByRole("dialog", {
      name: "Resolve this observation",
    })
    const resolve = within(dialog).getByRole("button", { name: "Resolve" })
    expect(resolve).toHaveAttribute("aria-disabled", "true")
    expect(resolve).toHaveAccessibleDescription("Write a summary")
    expect(resolve).toHaveAttribute("title", "Write a summary")
    const field = within(dialog).getByRole("textbox", { name: "Summary" })
    await user.type(field, "x".repeat(501))
    expect(
      within(dialog).getByText("Keep it under 500 characters")
    ).toBeVisible()
    await user.clear(field)
    await user.type(field, "Rolled back")
    expect(within(dialog).getByText("11/500")).toBeVisible()
    expect(resolve).not.toHaveAttribute("title")
    await user.click(resolve)
    expect(await within(dialog).findByText("Already resolved.")).toBeVisible()
    await user.click(resolve)
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(api.sent("POST", "/observations/o1/resolve").at(-1)?.body).toEqual({
      summary: "Rolled back",
    })
    expect(await screen.findByText("Resolved")).toBeVisible()
    expect(screen.getByText("Rolled back")).toBeVisible()
  })

  it("reopens a resolved observation and reports a failure", async () => {
    const { Toaster } = await import("@/components/ui/sonner")
    let calls = 0
    fakeApi(
      routes({
        "GET /observations/o1": envelope({
          state: "resolved",
          summary: "Rolled back",
          allowed_actions: ["reopen"],
        }),
        "POST /observations/o1/reopen": () =>
          ++calls === 1 ? problem(403, "forbidden") : envelope(),
      })
    )
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        {page()}
      </>,
      { url: "/o/o1" }
    )
    await user.click(await screen.findByRole("button", { name: "Reopen" }))
    expect(
      await screen.findByText("The change could not be saved. Try again.")
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Reopen" }))
    expect(await screen.findByText("Open")).toBeVisible()
  })

  it("keeps and discards suggested blocks", async () => {
    const suggested = block({
      id: "s1",
      state: "requested",
      position: 1,
      allowed_actions: ["keep", "discard"],
      body: { markdown: "Suggested" },
    })
    const other = block({
      id: "s2",
      state: "requested",
      position: 2,
      allowed_actions: ["keep", "discard"],
      body: { markdown: "Another" },
    })
    const api = fakeApi(
      routes({
        "GET /observations/o1": envelope({
          blocks: [block(), suggested, other],
        }),
        "POST /blocks/s1/keep": {
          block: { ...suggested, state: "live", version: 2 },
        },
        "POST /blocks/s2/discard": undefined,
      })
    )
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findAllByText("Ada suggests this block")).toHaveLength(
      2
    )
    const [keep] = screen.getAllByRole("button", { name: "Keep" })
    await user.click(must(keep))
    await waitFor(() =>
      expect(api.sent("POST", "/blocks/s1/keep")[0]?.body).toEqual({
        version: 1,
      })
    )
    const [, discard] = screen.getAllByRole("button", { name: "Discard" })
    await user.click(must(discard))
    await waitFor(() =>
      expect(api.sent("POST", "/blocks/s2/discard")).toHaveLength(1)
    )
  })

  it("deletes the observation and returns to the list", async () => {
    const api = fakeApi(routes({ "DELETE /observations/o1": undefined }))
    const { user, router } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click(
      await screen.findByRole("button", { name: "More actions" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Delete observation" })
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete this observation?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Delete observation" })
    )
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/observations")
    )
    expect(api.sent("DELETE", "/observations/o1")).toHaveLength(1)
  })

  it("keeps the delete dialog open with the reason it failed", async () => {
    fakeApi(routes({ "DELETE /observations/o1": problem(403, "forbidden") }))
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await user.click(
      await screen.findByRole("button", { name: "More actions" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Delete observation" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Delete observation" })
    )
    expect(
      await within(dialog).findByText(/^One observation could not be deleted/)
    ).toBeVisible()
  })

  it("pins the observation to its dashboard", async () => {
    const { Toaster } = await import("@/components/ui/sonner")
    const api = fakeApi(
      routes({
        "GET /observations/o1": envelope({ can_pin: true, dashboard_id: "d1" }),
        "POST /observations/o1/pin": {
          dashboard_id: "d1",
          annotation_id: "a1",
        },
      })
    )
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        {page()}
      </>,
      { url: "/o/o1" }
    )
    await user.click(
      await screen.findByRole("button", { name: "More actions" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Pin to dashboard" })
    )
    expect(
      await screen.findByText("Pinned to the dashboard")
    ).toBeInTheDocument()
    expect(api.sent("POST", "/observations/o1/pin")).toHaveLength(1)
  })

  it("drafts a postmortem, and says when the page already has one", async () => {
    const { Toaster } = await import("@/components/ui/sonner")
    const draft = block({
      id: "b9",
      position: 1,
      body: { markdown: "## Incident summary" },
    })
    let drafted = false
    const api = fakeApi(
      routes({
        "GET /observations/o1": () =>
          envelope({ blocks: drafted ? [block(), draft] : [block()] }),
        "POST /observations/o1/postmortem-draft": () => {
          if (drafted) {
            return problem(409, "postmortem_exists", "it already has a draft")
          }
          drafted = true
          return respond(
            201,
            fixture(componentSchemas.BlockList, { blocks: [draft] })
          )
        },
      })
    )
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        {page()}
      </>,
      { url: "/o/o1" }
    )
    const ask = async () => {
      await user.click(
        await screen.findByRole("button", { name: "More actions" })
      )
      await user.click(
        await screen.findByRole("menuitem", { name: "Draft a postmortem" })
      )
    }
    await ask()
    expect(await screen.findAllByText("Incident summary")).not.toHaveLength(0)
    await ask()
    expect(
      await screen.findByText(/It already has a draft/)
    ).toBeInTheDocument()
    expect(api.sent("POST", "/observations/o1/postmortem-draft")).toHaveLength(
      2
    )
  })

  it("copies a link to the observation", async () => {
    const { Toaster } = await import("@/components/ui/sonner")
    fakeApi(routes())
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        {page()}
      </>,
      { url: "/o/o1" }
    )
    const writeText = vi.fn(() => Promise.resolve())
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    })
    await pickAction(user, "Copy link")
    expect(await screen.findByText("Link copied")).toBeInTheDocument()
    expect(writeText).toHaveBeenCalledWith(`${window.location.origin}/o/o1`)
  })

  it("invites a first block on an empty page", async () => {
    fakeApi(routes({ "GET /observations/o1": envelope({ blocks: [] }) }))
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(
      await screen.findByText("Write what you see, or add a panel below")
    ).toBeVisible()
  })

  it("tells a reader that the page is empty", async () => {
    fakeApi(
      routes({
        "GET /observations/o1": envelope(
          { blocks: [], allowed_actions: [] },
          reader
        ),
      })
    )
    await renderSignedIn(page(), { url: "/o/o1" })
    expect(await screen.findByText("No blocks yet")).toBeVisible()
    expect(
      screen.queryByRole("toolbar", { name: "Add to the page" })
    ).toBeNull()
  })

  it("folds a long agent answer", async () => {
    const long = [
      "Checkout slowed because the cache was cold. ".repeat(10),
      "Later detail ".repeat(30),
    ].join("\n\n")
    fakeApi(
      routes({
        "GET /observations/o1": envelope(
          {
            allowed_actions: [],
            blocks: [
              block({
                run_id: "r1",
                agent_text: true,
                allowed_actions: [],
                body: { markdown: long },
              }),
            ],
          },
          reader
        ),
      })
    )
    const { user } = await renderSignedIn(page(), {
      url: "/o/o1",
      principal: { ...editor, role: "viewer" },
    })
    const more = await screen.findByRole("button", {
      name: "The rest of the answer",
    })
    expect(screen.queryByText(/Later detail/)).toBeNull()
    await user.click(more)
    expect(screen.getByText(/Later detail/)).toBeVisible()
  })
})

function blockThread(
  id: string,
  blockId: string,
  status: "open" | "resolved" = "open"
) {
  return fixture(componentSchemas.Thread, {
    id,
    status,
    allowed_actions: status === "open" ? ["reply", "resolve"] : ["reopen"],
    anchor: null,
    block_id: blockId,
    created_at: "2026-12-01T10:00:00Z",
  })
}

function threadMessage(id: string, threadId: string, body: string) {
  return fixture(componentSchemas.Message, {
    id,
    thread_id: threadId,
    is_root: id === threadId,
    body,
    actor,
    created_at: "2026-12-01T10:00:00Z",
    block_id: null,
    reply_to: null,
    edited_at: null,
  })
}

function withBlockThreads(
  threads: ReturnType<typeof blockThread>[],
  messages: ReturnType<typeof threadMessage>[]
) {
  return routes({
    "GET /threads": {
      threads,
      messages,
      next_cursor: null,
      can_comment: true,
    },
  })
}

function threadPage(options: {
  focusedThreadId?: string
  onThreadChange?: (threadId: string | null) => void
}) {
  return (
    <LeadHost>
      <ActionsHost>
        <ObservationPage
          observationId="o1"
          {...(options.focusedThreadId === undefined
            ? {}
            : { focusedThreadId: options.focusedThreadId })}
          onThreadChange={options.onThreadChange ?? vi.fn()}
          rca={{ open: false, onOpenChange: vi.fn() }}
        />
      </ActionsHost>
    </LeadHost>
  )
}

const heldThread = {
  ...threadRoutes(agentRun()),
  ...withBlockThreads(
    [blockThread("m1", "b1")],
    [
      threadMessage("m1", "m1", "2 s may be too tight"),
      threadMessage("t2", "m1", "Then 2.5 s for 3DS"),
    ]
  ),
  "GET /observations/o1": envelope({}, undefined, "c1"),
}

describe("the page header", () => {
  it("holds the discussion, Resolve and a menu with the history and the link", async () => {
    fakeApi(routes())
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    const toolbar = await screen.findByRole("toolbar", { name: "Page actions" })
    for (const name of ["Discussion", "Resolve", "More actions"]) {
      expect(await within(toolbar).findByRole("button", { name })).toBeVisible()
    }
    expect(await within(toolbar).findByText("Saved")).toBeVisible()
    expect(screen.getByText("Open")).toBeVisible()
    await openMenu(user)
    for (const name of ["Version history", "Copy link"]) {
      expect(screen.getByRole("menuitem", { name })).toBeVisible()
    }
  })

  it("moves the RCA entry into the More menu", async () => {
    const onOpenChange = vi.fn()
    fakeApi(
      routes({
        "GET /observations/o1": envelope({ allowed_actions: ["publish"] }),
      })
    )
    const { user } = await renderSignedIn(
      <ActionsHost>
        <ObservationPage
          observationId="o1"
          onThreadChange={vi.fn()}
          rca={{ open: false, onOpenChange }}
        />
      </ActionsHost>,
      { url: "/o/o1" }
    )
    await user.click(
      await screen.findByRole("button", { name: "More actions" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Publish as RCA" })
    )
    expect(onOpenChange).toHaveBeenCalledWith(true)
  })

  it("draws the discussion without a Show or Block filter", async () => {
    fakeApi(routes())
    const { user } = await renderSignedIn(page(), { url: "/o/o1" })
    await openDiscussion(user)
    expect(screen.queryByRole("combobox", { name: "Show" })).toBeNull()
    expect(screen.queryByRole("combobox", { name: "Block" })).toBeNull()
    expect(screen.queryByRole("combobox", { name: "Write on" })).toBeNull()
  })
})

function HeldThreadPage({ opened }: { opened?: string }) {
  const [threadId, setThreadId] = useState(opened)
  return threadPage({
    ...(threadId === undefined ? {} : { focusedThreadId: threadId }),
    onThreadChange: (next) => setThreadId(next ?? undefined),
  })
}

describe("block threads on the observation page", () => {
  const title = blockTitle(block())

  it("opens a thread from its digest card", async () => {
    fakeApi(heldThread)
    const onThreadChange = vi.fn()
    const { user } = await renderSignedIn(threadPage({ onThreadChange }), {
      url: "/o/o1",
    })
    const panel = await openDiscussion(user)
    const feed = await within(panel).findByRole("list", { name: "Discussion" })
    expect(within(feed).getByText("2 s may be too tight")).toBeVisible()
    const card = within(feed).getByRole("button", {
      name: `Open the thread on ${title}`,
    })
    expect(within(feed).getAllByText("Then 2.5 s for 3DS")).toEqual([
      within(card).getByText("Then 2.5 s for 3DS"),
    ])
    await user.click(card)
    expect(onThreadChange).toHaveBeenCalledWith("m1")
  })

  it("shows a linked thread in the discussion's place, with a way back", async () => {
    fakeApi(heldThread)
    const { user } = await renderSignedIn(<HeldThreadPage opened="m1" />, {
      url: "/o/o1?thread=m1",
    })
    expect(await screen.findByText("Rolled payment back")).toBeVisible()
    expect(screen.queryByRole("list", { name: "Discussion" })).toBeNull()
    expect(await blockOnPage("b1")).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Back to discussion" }))
    const feed = await screen.findByRole("list", { name: "Discussion" })
    expect(screen.queryByText("Rolled payment back")).toBeNull()
    expect(
      within(feed).getByRole("button", { name: `Open the thread on ${title}` })
    ).toHaveFocus()
  })

  it("shows a thread beside the discussion and the page when all three fit", async () => {
    vi.stubGlobal("innerWidth", 1440)
    fakeApi(heldThread)
    const { user } = await renderSignedIn(<HeldThreadPage />, { url: "/o/o1" })
    await openDiscussion(user)
    const line = await screen.findByRole("button", {
      name: `Open the thread on ${title}`,
    })
    await user.click(line)
    expect(await screen.findByText("Rolled payment back")).toBeVisible()
    expect(line).toHaveAttribute("aria-current", "true")
    expect(await blockOnPage("b1")).toBeVisible()

    await pickAction(user, "Open in same pane", "Thread menu")
    const menu = screen.getByRole("button", { name: "Thread menu" })
    await waitFor(() => expect(menu).toHaveFocus())
    expect(screen.queryByRole("list", { name: "Discussion" })).toBeNull()
    expect(await blockOnPage("b1")).toBeVisible()

    await pickAction(user, "Open in split pane", "Thread menu")
    expect(
      await screen.findByRole("list", { name: "Discussion" })
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Close thread" }))
    expect(screen.queryByText("Rolled payment back")).toBeNull()
    expect(screen.getByRole("list", { name: "Discussion" })).toBeVisible()
  })

  it.each([1000, 1440])(
    "replies in the thread of the first comment, before the page knows its chat, %i px wide",
    async (width) => {
      vi.stubGlobal("innerWidth", width)
      fakeApi({
        ...heldThread,
        "GET /observations/o1": envelope(),
        "GET /objects/thread/card": {
          kind: "thread",
          id: "m1",
          links: [{ kind: "chat", id: "c1", parent_id: null }],
        },
      })
      const { user } = await renderSignedIn(<HeldThreadPage />, {
        url: "/o/o1",
      })
      await openDiscussion(user)
      const [reply] = await screen.findAllByRole("button", {
        name: /^Reply in thread/,
      })
      await user.click(must(reply))
      expect(await screen.findByText("Rolled payment back")).toBeVisible()
      const field = await screen.findByRole("textbox", { name: "Message" })
      await waitFor(() => expect(field).toHaveFocus())
    }
  )

  it("hides a thread with its discussion behind another panel, and brings both back", async () => {
    vi.stubGlobal("innerWidth", 1440)
    const held = envelope({ allowed_actions: ["move"] }, undefined, "c1")
    fakeApi({ ...heldThread, "GET /observations/o1": held })
    const { user } = await renderSignedIn(
      <ActionsHost>
        <HeldThreadPage />
      </ActionsHost>,
      { url: "/o/o1" }
    )
    await openDiscussion(user)
    await user.click(
      await screen.findByRole("button", {
        name: `Open the thread on ${title}`,
      })
    )
    expect(await screen.findByText("Rolled payment back")).toBeVisible()

    await user.click(screen.getByRole("button", { name: "More actions" }))
    await user.click(
      await screen.findByRole("menuitem", { name: "Move to folder" })
    )
    await waitFor(() =>
      expect(screen.getByText("Rolled payment back")).not.toBeVisible()
    )
    const button = screen.getByRole("button", { name: /^Discussion/ })
    await user.click(button)
    expect(screen.getByText("Rolled payment back")).toBeVisible()
    expect(screen.getByRole("list", { name: "Discussion" })).toBeVisible()
  })

  it.each([1000, 1440])(
    "lists the threads of the discussion and comes back to the list, %i px wide",
    async (width) => {
      vi.stubGlobal("innerWidth", width)
      fakeApi(heldThread)
      const { user } = await renderSignedIn(<HeldThreadPage />, {
        url: "/o/o1",
      })
      await openDiscussion(user)
      await user.click(
        await screen.findByRole("button", { name: "Threads, 1 not resolved" })
      )
      const heading = await screen.findByRole("heading", { name: "Threads" })
      await waitFor(() => expect(heading).toHaveFocus())
      await user.click(
        await screen.findByRole("button", { name: /^2 s may be too tight/ })
      )
      expect(await screen.findByText("Rolled payment back")).toBeVisible()
      await user.click(
        await screen.findByRole("button", { name: "Back to threads" })
      )
      expect(
        await screen.findByRole("heading", { name: "Threads" })
      ).toBeVisible()
      expect(screen.queryByText("Rolled payment back")).toBeNull()
      await user.click(
        screen.getByRole("button", {
          name: /^(Close threads|Back to discussion)$/,
        })
      )
      expect(screen.queryByRole("heading", { name: "Threads" })).toBeNull()
      expect(
        await screen.findByRole("list", { name: "Discussion" })
      ).toBeVisible()
    }
  )

  it("keeps an unsent comment while a thread is in the discussion's place", async () => {
    fakeApi(heldThread)
    const { user } = await renderSignedIn(<HeldThreadPage />, { url: "/o/o1" })
    const panel = await openDiscussion(user)
    await user.type(
      await within(panel).findByPlaceholderText("Write a comment"),
      "Half a thought"
    )
    useThreadLayout.setState({ layout: "same" })
    await user.click(
      screen.getByRole("button", { name: `Open the thread on ${title}` })
    )
    await user.click(
      await screen.findByRole("button", { name: "Back to discussion" })
    )
    expect(await screen.findByPlaceholderText("Write a comment")).toHaveValue(
      "Half a thought"
    )
  })

  it("quotes the block's text above the thread", async () => {
    fakeApi(heldThread)
    await renderSignedIn(threadPage({ focusedThreadId: "m1" }), {
      url: "/o/o1?thread=m1",
    })
    await screen.findByText("Rolled payment back")
    const quotes = screen
      .getAllByText("Checkout latency doubled after the deploy.")
      .map((text) => text.closest("blockquote"))
    expect(quotes).not.toEqual([null])
  })

  it("highlights a block while its digest card is hovered", async () => {
    fakeApi(heldThread)
    const { user } = await renderSignedIn(threadPage({}), { url: "/o/o1" })
    await openDiscussion(user)
    const section = await blockOnPage("b1")
    expect(section).not.toHaveAttribute("data-highlighted")
    const card = await screen.findByRole("button", {
      name: `Open the thread on ${title}`,
    })
    await user.hover(card)
    expect(section).toHaveAttribute("data-highlighted")
    await user.unhover(card)
    expect(section).not.toHaveAttribute("data-highlighted")
  })

  it("highlights the block of the open thread", async () => {
    fakeApi(heldThread)
    await renderSignedIn(threadPage({ focusedThreadId: "m1" }), {
      url: "/o/o1?thread=m1",
    })
    const section = await blockOnPage("b1")
    await waitFor(() => expect(section).toHaveAttribute("data-highlighted"))
  })

  it("opens a block's only thread from its marker", async () => {
    fakeApi(heldThread)
    const onThreadChange = vi.fn()
    const { user } = await renderSignedIn(threadPage({ onThreadChange }), {
      url: "/o/o1",
    })
    await user.click(
      await screen.findByRole("button", { name: `1 thread on ${title}` })
    )
    expect(onThreadChange).toHaveBeenCalledWith("m1")
  })

  it("lists a block's open threads from its marker when there are several", async () => {
    fakeApi(
      withBlockThreads(
        [
          blockThread("m1", "b1"),
          blockThread("t3", "b1"),
          blockThread("t4", "b1", "resolved"),
        ],
        [
          threadMessage("m1", "m1", "First thread"),
          threadMessage("t3", "t3", "Second thread"),
          threadMessage("t4", "t4", "Settled thread"),
        ]
      )
    )
    const onThreadChange = vi.fn()
    const { user } = await renderSignedIn(threadPage({ onThreadChange }), {
      url: "/o/o1",
    })
    await user.click(
      await screen.findByRole("button", { name: `2 threads on ${title}` })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: /Second thread/ })
    )
    expect(onThreadChange).toHaveBeenCalledWith("t3")
  })

  it("keeps the discussion when the observation has no chat yet", async () => {
    fakeApi(routes())
    await renderSignedIn(threadPage({ focusedThreadId: "m1" }), {
      url: "/o/o1?thread=m1",
    })
    expect(
      await screen.findByRole("list", { name: "Discussion" })
    ).toBeVisible()
  })
})
