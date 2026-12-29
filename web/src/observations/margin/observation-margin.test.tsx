import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  ActionsHost,
  created,
  editor,
  fakeApi,
  problem,
  renderSignedIn,
  respond,
} from "@/test/signed-in"

import { ObservationPage } from "../observation-page"
import type { Block } from "../queries"
import type { Suggestion } from "../suggestion-queries"
import { useUnsent } from "../unsent-text"

vi.mock("@/lib/scoped-storage", () => ({
  scopedKey: (name: string) => `${name}:u1`,
}))

const person = {
  kind: "user" as const,
  id: editor.id,
  name: editor.name,
  origin: "web" as const,
  run_id: null,
  client: null,
  label: editor.name,
  agent: null,
  acting_for: null,
}

const observer = {
  ...person,
  kind: "agent" as const,
  id: "observer",
  name: "Observer",
  label: "Observer",
  run_id: "r1",
  agent: { kind: "builtin" as const, name: "Observer", client: null },
}

const latency = "Checkout latency doubled after the deploy."

function block(patch: Partially<Block> = {}): Block {
  return fixture(componentSchemas.ObservationBlock, {
    id: "b1",
    observation_id: "o1",
    kind: "text",
    state: "live",
    position: 0,
    width: "full",
    height: null,
    version: 2,
    run_id: null,
    body: { markdown: latency },
    created_by: person,
    agent_text: false,
    allowed_actions: ["update", "remove"],
    ...patch,
  })
}

function suggestion(patch: Partially<Suggestion> = {}): Suggestion {
  return fixture(componentSchemas.ObservationSuggestion, {
    id: "s1",
    observation_id: "o1",
    block_id: "b1",
    block_kind: "text",
    base_version: 2,
    action: "replace",
    body: { markdown: "Checkout latency tripled after the deploy." },
    agent_text: false,
    state: "open",
    out_of_date: false,
    thread_id: null,
    author: { ...person, id: "u2", name: "Dev Patel", label: "Dev Patel" },
    allowed_actions: ["accept", "reject"],
    ...patch,
  })
}

const everything = { comment: true, edit: true, manage: false, create: true }
const comments = { ...everything, edit: false, create: false }

type Server = {
  blocks?: Block[]
  suggestions?: Suggestion[]
  quote?: string | null
  permissions?: typeof everything
  routes?: Record<string, unknown>
}

function server({
  blocks = [block()],
  suggestions = [],
  quote = null,
  permissions = everything,
  routes = {},
}: Server) {
  const held = { blocks, suggestions }
  const api = fakeApi({
    "GET /observations/o1": () =>
      fixture(componentSchemas.ObservationEnvelope, {
        chat_id: null,
        observation: fixture(componentSchemas.Observation, {
          id: "o1",
          folder_id: "f1",
          title: "Checkout slowed down",
          state: "open",
          allowed_actions: permissions.edit ? ["update"] : [],
          findings: [],
          blocks: held.blocks,
        }),
        folder: { id: "f1", title: "Pay", general: false, personal: false },
        permissions,
      }),
    "GET /observations/o1/rcas": { rcas: [] },
    "GET /observations/o1/timeline": { entries: [], next_cursor: null },
    "GET /observations/o1/follow-ups": { follow_ups: [] },
    "GET /observations/o1/suggestions": () => ({
      suggestions: held.suggestions,
    }),
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /threads": {
      threads:
        quote === null
          ? []
          : [
              fixture(componentSchemas.Thread, {
                id: "t1",
                status: "open",
                block_id: "b1",
                anchor: { kind: "text", pos: { x: 0, y: 0 }, quote },
                allowed_actions: ["reply", "resolve"],
              }),
            ],
      messages:
        quote === null
          ? []
          : [
              fixture(componentSchemas.Message, {
                id: "t1",
                thread_id: "t1",
                is_root: true,
                body: "Is this p95?",
                actor: person,
                block_id: "b1",
                reply_to: null,
                edited_at: null,
              }),
            ],
      next_cursor: null,
      can_comment: true,
    },
    ...routes,
  })
  return { api, held }
}

function open(principal = editor) {
  return renderSignedIn(
    <ActionsHost>
      <ObservationPage
        observationId="o1"
        onThreadChange={vi.fn()}
        rca={{ open: false, onOpenChange: vi.fn() }}
      />
      <Toaster />
    </ActionsHost>,
    { url: "/o/o1", principal }
  )
}

const rect = new DOMRect(10, 20, 40, 16)

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(1400)
  Range.prototype.getBoundingClientRect = () => rect
  Range.prototype.getClientRects = () =>
    Object.assign([rect], { item: () => rect })
})

afterEach(() => {
  localStorage.clear()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  useUnsent.setState({ drafts: {}, opened: null })
})

describe("a comment beside its words", () => {
  it("shows the thread in the margin and opens it with a click", async () => {
    server({ quote: "latency doubled" })
    const { user } = await open()
    const card = await screen.findByRole("article", {
      name: /Comment by Ada on "latency doubled"/,
    })
    expect(
      screen.queryByRole("button", { name: /1 thread on/ })
    ).not.toBeInTheDocument()
    await user.click(within(card).getByRole("button", { name: /Is this p95/ }))
    expect(
      await within(card).findByRole("textbox", { name: "Reply" })
    ).toBeVisible()
    expect(within(card).getByRole("button", { name: "Resolve" })).toBeVisible()
  })

  it("is reached from the text with the keyboard, and Escape goes back", async () => {
    server({ quote: "latency doubled" })
    const { user } = await open()
    const card = await screen.findByRole("article", { name: /Comment by Ada/ })
    const page = screen.getByRole("textbox", { name: "Page" })
    page.focus()
    await user.keyboard("{Alt>}{F9}{/Alt}")
    await waitFor(() => expect(card).toHaveFocus())
    await user.keyboard("{Escape}")
    await waitFor(() => expect(page).toHaveFocus())
  })

  it("stays on the block when its words are gone", async () => {
    server({ quote: "no longer here" })
    await open()
    expect(
      await screen.findByRole("button", { name: /1 thread on/ })
    ).toBeVisible()
    expect(screen.queryByRole("article")).not.toBeInTheDocument()
  })

  it("opens from an icon when the page is narrow", async () => {
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(600)
    server({ quote: "latency doubled" })
    const { user } = await open()
    expect(screen.queryByRole("article")).not.toBeInTheDocument()
    await user.click(
      await screen.findByRole("button", { name: /Comment by Ada on/ })
    )
    expect(
      await screen.findByRole("article", { name: /Comment by Ada on/ })
    ).toBeVisible()
  })

  it("keeps an unsent reply when the card closes", async () => {
    server({ quote: "latency doubled", suggestions: [suggestion()] })
    const { user } = await open()
    const card = await screen.findByRole("article", { name: /Comment by Ada/ })
    await user.click(within(card).getByRole("button", { name: /Is this p95/ }))
    await user.type(
      await within(card).findByRole("textbox", { name: "Reply" }),
      "Yes, p95"
    )
    await user.click(
      screen.getByRole("article", { name: /Suggested change by Dev/ })
    )
    await user.click(within(card).getByRole("button", { name: /Is this p95/ }))
    expect(
      await within(card).findByRole("textbox", { name: "Reply" })
    ).toHaveValue("Yes, p95")
  })
})

describe("a suggested change", () => {
  it("shows in the text and is accepted by an editor", async () => {
    const changed = block({
      version: 3,
      body: { markdown: "Checkout latency tripled after the deploy." },
    })
    const { api, held } = server({
      suggestions: [suggestion()],
      routes: {
        "POST /suggestions/s1/accept": () => {
          held.suggestions = []
          held.blocks = [changed]
          return {
            suggestion: suggestion({ state: "accepted" }),
            block: changed,
          }
        },
      },
    })
    const { user } = await open()
    const page = await screen.findByRole("textbox", { name: "Page" })
    const card = await screen.findByRole("article", {
      name: /Suggested change by Dev Patel/,
    })
    await waitFor(() =>
      expect(page.querySelector("del")).toHaveTextContent("doubled")
    )
    expect(page.querySelector("ins")).toHaveTextContent("tripled")
    expect(within(card).getByText(/Removes "doubled"/)).toBeInTheDocument()
    await user.click(within(card).getByRole("button", { name: "Accept" }))
    await waitFor(() => expect(card).not.toBeInTheDocument())
    expect(api.sent("POST", "/suggestions/s1/accept")).toHaveLength(1)
    expect(page).toHaveTextContent("Checkout latency tripled after the deploy.")
    expect(page.querySelector("del")).toBeNull()
  })

  it("shows the current text when the block changed before Accept", async () => {
    const current = block({
      version: 3,
      body: { markdown: "Latency is fine." },
    })
    const { held } = server({
      suggestions: [suggestion()],
      routes: {
        "POST /suggestions/s1/accept": () => {
          held.suggestions = [
            suggestion({ out_of_date: true, allowed_actions: ["reject"] }),
          ]
          held.blocks = [current]
          return respond(409, {
            error: "the block changed",
            code: "version_conflict",
            current,
          })
        },
      },
    })
    const { user } = await open()
    await user.click(await screen.findByRole("button", { name: "Accept" }))
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The block changed after this was suggested"
    )
    expect(await screen.findByText("Latency is fine.")).toBeVisible()
    expect(await screen.findByText(/This is out of date/)).toBeVisible()
    expect(
      screen.queryByRole("button", { name: "Accept" })
    ).not.toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Reject" })).toBeVisible()
  })

  it("is rejected by an editor, and the page stays as it is", async () => {
    const { api, held } = server({
      suggestions: [
        suggestion({ allowed_actions: ["accept", "reject", "withdraw"] }),
      ],
      routes: {
        "POST /suggestions/s1/reject": () => {
          held.suggestions = []
          return { suggestion: suggestion({ state: "rejected" }) }
        },
      },
    })
    const { user } = await open()
    const page = await screen.findByRole("textbox", { name: "Page" })
    await waitFor(() => expect(page.querySelector("ins")).not.toBeNull())
    const card = screen.getByRole("article", { name: /Suggested change/ })
    expect(within(card).queryByRole("button", { name: "Withdraw" })).toBeNull()
    await user.click(within(card).getByRole("button", { name: "Reject" }))
    await waitFor(() => expect(card).not.toBeInTheDocument())
    expect(api.sent("POST", "/suggestions/s1/reject")).toHaveLength(1)
    expect(page).toHaveTextContent(latency)
    await waitFor(() => expect(page.querySelector("ins, del")).toBeNull())
  })

  it("is withdrawn by its author, who may only comment", async () => {
    const { api } = server({
      permissions: comments,
      blocks: [block({ allowed_actions: [] })],
      suggestions: [
        suggestion({ author: person, allowed_actions: ["withdraw"] }),
      ],
      routes: {
        "POST /suggestions/s1/withdraw": {
          suggestion: suggestion({ state: "withdrawn" }),
        },
      },
    })
    const { user } = await open()
    const card = await screen.findByRole("article", { name: /Suggested/ })
    expect(
      within(card).queryByRole("button", { name: "Accept" })
    ).not.toBeInTheDocument()
    expect((await screen.findByText("tripled")).tagName).toBe("INS")
    await user.click(within(card).getByRole("button", { name: "Withdraw" }))
    await waitFor(() =>
      expect(api.sent("POST", "/suggestions/s1/withdraw")).toHaveLength(1)
    )
  })
})

describe("writing a suggestion", () => {
  async function writeOne(user: { click: (at: Element) => Promise<void> }) {
    await user.click(await screen.findByText(latency))
    const field = await screen.findByRole("textbox", {
      name: /Your change to/,
    })
    return field
  }

  function type(field: HTMLElement, text: string) {
    const draft = useUnsent.getState()
    const [key = ""] = Object.keys(draft.drafts)
    expect(field).toBeVisible()
    draft.write(key, { text, startedFrom: latency, version: 2 })
  }

  it("keeps the draft while the person reads, and sends it", async () => {
    const { api } = server({
      permissions: comments,
      blocks: [block({ allowed_actions: [] })],
      routes: {
        "POST /blocks/b1/suggestions": () =>
          created({ suggestion: suggestion() }),
      },
    })
    const { user } = await open()
    const field = await writeOne(user)
    await waitFor(() => expect(field).toHaveFocus())
    type(field, "Checkout latency tripled.")
    await user.click(screen.getByRole("button", { name: "Mode: Suggesting" }))
    await user.click(
      await screen.findByRole("menuitemradio", { name: /Viewing/ })
    )
    await waitFor(() => expect(field).not.toBeInTheDocument())
    await user.click(screen.getByRole("button", { name: "Mode: Viewing" }))
    await user.click(
      await screen.findByRole("menuitemradio", { name: /Suggesting/ })
    )
    expect(
      await screen.findByRole("textbox", { name: /Your change to/ })
    ).toHaveTextContent("Checkout latency tripled.")
    await user.click(screen.getByRole("button", { name: "Suggest" }))
    await waitFor(() =>
      expect(api.sent("POST", "/blocks/b1/suggestions")[0]?.body).toEqual({
        version: 2,
        action: "replace",
        body: { markdown: "Checkout latency tripled." },
      })
    )
  })

  it("shows a draft only to the person who wrote it", async () => {
    server({
      permissions: comments,
      blocks: [block({ allowed_actions: [] })],
    })
    const first = await open()
    type(await writeOne(first.user), "Checkout latency tripled.")
    first.unmount()
    const second = await open({ ...editor, id: "u2", name: "Dev Patel" })
    expect(await screen.findByText(latency)).toBeVisible()
    expect(
      screen.queryByRole("textbox", { name: /Your change to/ })
    ).not.toBeInTheDocument()
    second.unmount()
    await open()
    expect(
      await screen.findByRole("textbox", { name: /Your change to/ })
    ).toHaveTextContent("Checkout latency tripled.")
  })

  it("keeps the draft and shows the current text after a conflict", async () => {
    const current = block({
      version: 3,
      body: { markdown: "Latency is fine." },
      allowed_actions: [],
    })
    const { api, held } = server({
      permissions: comments,
      blocks: [block({ allowed_actions: [] })],
      routes: {
        "POST /blocks/b1/suggestions": () => {
          held.blocks = [current]
          return respond(409, {
            error: "the block changed",
            code: "version_conflict",
            current,
          })
        },
      },
    })
    const { user } = await open()
    type(await writeOne(user), "Checkout latency tripled.")
    await user.click(await screen.findByRole("button", { name: "Suggest" }))
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Latency is fine.")
    await user.click(
      screen.getByRole("button", { name: "Suggest mine anyway" })
    )
    await waitFor(() =>
      expect(api.sent("POST", "/blocks/b1/suggestions")[1]?.body).toMatchObject(
        { version: 3, body: { markdown: "Checkout latency tripled." } }
      )
    )
  })

  it("leaves an editor no way to change the page while suggesting", async () => {
    server({ suggestions: [suggestion()] })
    const { user } = await open()
    await user.click(
      await screen.findByRole("button", { name: "Mode: Editing" })
    )
    await user.click(
      await screen.findByRole("menuitemradio", { name: /Suggesting/ })
    )
    expect(
      await screen.findByText("Switch to Editing to accept it.")
    ).toBeVisible()
    for (const name of ["Accept", "Panel", "Logs", "Checkout slowed down"]) {
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument()
    }
    expect(screen.getByRole("button", { name: "Ask Observer" })).toBeVisible()
    expect(
      screen.queryByRole("textbox", { name: "Page" })
    ).not.toBeInTheDocument()
  })

  it("suggests removing a block from its menu", async () => {
    const { api } = server({
      permissions: comments,
      blocks: [block({ allowed_actions: [] })],
      routes: {
        "POST /blocks/b1/suggestions": () =>
          created({
            suggestion: suggestion({ action: "remove", body: null }),
          }),
      },
    })
    const { user } = await open()
    await user.click(
      await screen.findByRole("button", { name: "Block actions" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Suggest removing" })
    )
    await waitFor(() =>
      expect(api.sent("POST", "/blocks/b1/suggestions")[0]?.body).toEqual({
        version: 2,
        action: "remove",
      })
    )
  })
})

describe("an agent's edit", () => {
  const edited = block({
    agent_text: true,
    updated_at: new Date().toISOString(),
  })
  const versionOf = (version: number, patch: object = {}) =>
    fixture(componentSchemas.ObservationBlockVersion, {
      block_id: "b1",
      version,
      kind: "text",
      state: "live",
      removed: false,
      body: { markdown: latency },
      created_at: new Date().toISOString(),
      author: observer,
      ...patch,
    })
  const history = (versions: unknown[], trigger = "mention") => ({
    "GET /observations/o1/history": {
      versions,
      updated_at: "2026-12-01T10:00:00Z",
      next_cursor: null,
    },
    "GET /runs/r1": {
      request: fixture(componentSchemas.AgentRequest, {
        id: "r1",
        trigger: trigger as "mention" | "schedule",
        status: "succeeded",
        requested_by: { kind: "user", id: editor.id, name: editor.name },
      }),
    },
  })
  const both = history([
    versionOf(2),
    versionOf(1, {
      author: person,
      body: { markdown: "Checkout latency rose after the deploy." },
    }),
  ])

  it("names the agent and who asked, and is undone", async () => {
    const { api } = server({
      blocks: [edited],
      routes: { ...both, "POST /blocks/b1/restore": { block: edited } },
    })
    const { user } = await open()
    const card = await screen.findByRole("article", {
      name: /Edit by Observer/,
    })
    expect(
      await within(card).findByText("edited this block, asked by you")
    ).toBeVisible()
    await user.click(within(card).getByRole("button", { name: "Undo" }))
    await waitFor(() =>
      expect(api.sent("POST", "/blocks/b1/restore")[0]?.body).toEqual({
        version: 2,
        to_version: 1,
      })
    )
  })

  it("says nothing about a run that no person asked for", async () => {
    const { api } = server({
      blocks: [edited],
      routes: history([versionOf(2)], "schedule"),
    })
    await open()
    await waitFor(() => expect(api.sent("GET", "/runs/r1")).not.toHaveLength(0))
    await screen.findByRole("textbox", { name: "Page" })
    expect(screen.queryByRole("article")).not.toBeInTheDocument()
  })

  it("says so when the block changed since", async () => {
    server({
      blocks: [edited],
      routes: {
        ...both,
        "POST /blocks/b1/restore": () => problem(409, "version_conflict"),
      },
    })
    const { user } = await open()
    await user.click(await screen.findByRole("button", { name: "Undo" }))
    expect(
      await screen.findByText(/This block changed after the agent's edit/)
    ).toBeVisible()
  })

  it("stays closed on this device", async () => {
    server({ blocks: [edited], routes: both })
    const first = await open()
    await first.user.click(
      await screen.findByRole("button", { name: "Close this note" })
    )
    await waitFor(() =>
      expect(screen.queryByRole("article")).not.toBeInTheDocument()
    )
    first.unmount()
    await open()
    await screen.findByRole("textbox", { name: "Page" })
    expect(screen.queryByRole("article")).not.toBeInTheDocument()
  })

  it("offers to remove a block that the agent added", async () => {
    const { api } = server({
      blocks: [{ ...edited, version: 1 }],
      routes: {
        ...history([versionOf(1)]),
        "DELETE /blocks/b1": undefined,
      },
    })
    const { user } = await open()
    await user.click(await screen.findByRole("button", { name: "Remove" }))
    await waitFor(() =>
      expect(api.sent("DELETE", "/blocks/b1")[0]?.search.get("version")).toBe(
        "1"
      )
    )
  })
})

describe("the Discussion", () => {
  it("shows the words of a comment and goes to them", async () => {
    server({ quote: "latency doubled" })
    const { user } = await open()
    const card = await screen.findByRole("article", { name: /Comment by Ada/ })
    await user.click(screen.getByRole("button", { name: /^Discussion/ }))
    await user.click(
      await screen.findByRole("button", {
        name: 'Show "latency doubled" on the page',
      })
    )
    await waitFor(() => expect(card).toHaveFocus())
  })
})
