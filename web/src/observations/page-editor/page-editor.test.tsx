import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import type { Editor } from "@tiptap/core"
import { NodeSelection, TextSelection } from "@tiptap/pm/state"
import { EditorView } from "@tiptap/pm/view"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import { useCanvasTool } from "@/dashboards/canvas-tools"
import { must } from "@/test/must"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  editor as editorPrincipal,
  fakeApi,
  problem,
  renderSignedIn,
  respond,
  type SentRequest,
} from "@/test/signed-in"

import showPanelResult from "@/mcp-panel/fixtures/show-panel-result.json"

import type { AgentEdit } from "../margin/agent-edits"
import type { Reveal } from "../block-list"
import { observationQuery, type Block } from "../queries"
import { findQuotes } from "../text-quote"
import { findRow } from "./page-commands"
import { heightOf } from "./page-rows"
import PageEditor from "./page-editor"

const actor = {
  kind: "user" as const,
  id: editorPrincipal.id,
  name: editorPrincipal.name,
  origin: "web" as const,
  run_id: null,
  client: null,
  label: editorPrincipal.name,
}

function text(id: string, markdown: string, patch: Partially<Block> = {}) {
  return fixture(componentSchemas.ObservationBlock, {
    id,
    observation_id: "o1",
    kind: "text",
    state: "live",
    width: "full",
    height: null,
    version: 1,
    body: { markdown },
    created_by: actor,
    agent_text: false,
    allowed_actions: ["update", "remove"],
    ...patch,
  })
}

function run(id: string): Block {
  return text(id, "", {
    kind: "run",
    body: { request_id: "r1", cites: [] },
    created_by: { ...actor, run_id: "r1" },
  })
}

function panel(id: string, patch: Partially<Block> = {}): Block {
  return text(id, "", {
    kind: "panel",
    body: { panel: showPanelResult.structuredContent.panel },
    ...patch,
  })
}

type EditBody = {
  changes: {
    action: string
    id?: string
    temp_id?: string
    body?: { markdown: string }
  }[]
}

function server(
  initial: Block[],
  edit?: (request: SentRequest) => Response | undefined,
  beforeRead?: () => Promise<void>
) {
  let blocks = initial.map((block, position) => ({ ...block, position }))
  const envelope = () =>
    fixture(componentSchemas.ObservationEnvelope, {
      observation: fixture(componentSchemas.Observation, {
        id: "o1",
        title: "Checkout",
        blocks,
        findings: [],
      }),
      permissions: { comment: true, edit: true, manage: false, create: true },
    })
  const api = fakeApi({
    "GET /auth/session": { authenticated: true, principal: editorPrincipal },
    "GET /observations/o1": async () => {
      await beforeRead?.()
      return envelope()
    },
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /threads/mentionable": {
      users: [
        {
          id: "0b7a7a52-7d43-4c5c-9d6b-0f1f5b5f0001",
          name: "Priya Shah",
          email: "priya@example.com",
        },
      ],
    },
    "PUT /observations/o1/layout": (request: SentRequest) => {
      const { blocks: wanted } = request.body as { blocks: { id: string }[] }
      blocks = wanted.flatMap(({ id }, position) =>
        blocks
          .filter((block) => block.id === id)
          .map((block) => ({ ...block, position }))
      )
      return { blocks }
    },
    "POST /observations/o1/blocks": (request: SentRequest) => {
      const { position = blocks.length } = request.body as {
        position?: number
      }
      const added = panel("frozen", { kind: "snapshot" })
      blocks = blocks
        .toSpliced(position, 0, { ...added, position })
        .map((block, index) => ({ ...block, position: index }))
      return respond(201, { block: { ...added, position } })
    },
    "POST /observations/o1/edits": (request: SentRequest) => {
      const refusal = edit?.(request)
      if (refusal !== undefined) return refusal
      const ids: Record<string, string> = {}
      const changed = new Set<string | undefined>()
      for (const change of (request.body as EditBody).changes) {
        const { markdown = "" } = change.body ?? {}
        if (change.action === "remove") {
          blocks = blocks.filter(({ id }) => id !== change.id)
        } else if (change.temp_id !== undefined) {
          const id = `made-${blocks.length}`
          ids[change.temp_id] = id
          changed.add(id)
          blocks = [
            ...blocks,
            { ...text(id, markdown), position: blocks.length },
          ]
        } else {
          changed.add(change.id)
          blocks = blocks.map((block) =>
            block.id === change.id
              ? { ...block, version: block.version + 1, body: { markdown } }
              : block
          )
        }
      }
      return {
        blocks: blocks.filter(({ id }) => changed.has(id)),
        ids,
        updated_at: "2026-12-04T12:00:00Z",
      }
    },
  })
  return {
    api,
    edits: () =>
      api
        .sent("POST", "/observations/o1/edits")
        .flatMap(({ body }) => (body as EditBody).changes),
  }
}

const onAsk = vi.fn()
const noSuggested = new Map()
const noEdits: readonly AgentEdit[] = []

function Page() {
  const { data } = useQuery(observationQuery("o1"))
  const [reveal, setReveal] = useState<Reveal | null>(null)
  const [saveSlot, setSaveSlot] = useState<HTMLElement | null>(null)
  const [barSlot, setBarSlot] = useState<HTMLElement | null>(null)
  return (
    <>
      <div ref={setSaveSlot} />
      {data === undefined ? null : (
        <PageEditor
          observation={data.observation}
          canComment
          onlyYou={false}
          suggestions={noSuggested}
          edits={noEdits}
          onSuggest={vi.fn()}
          threads={new Map()}
          highlightedBlockId={null}
          onOpenThread={vi.fn()}
          reveal={reveal}
          onRevealed={() => setReveal(null)}
          onAdded={(id) => setReveal({ id, focus: true })}
          panels={{ onNewQuery: null, onFromDashboard: vi.fn() }}
          onAsk={onAsk}
          saveSlot={saveSlot}
          barSlot={barSlot}
        />
      )}
      <div ref={setBarSlot} />
    </>
  )
}

async function open() {
  const view = await renderSignedIn(
    <>
      <Toaster />
      <Page />
    </>,
    { url: "/o/o1", asksSession: true }
  )
  const field = await screen.findByRole("textbox", { name: "Page" })
  const { editor } = field as HTMLElement & { editor: Editor }
  return { ...view, field, editor }
}

function type(editor: Editor, row: string, words: string) {
  act(() => {
    const found = findRow(editor.state.doc, row)
    if (found === null) throw new Error(`no row ${row}`)
    const end = found.pos + found.row.nodeSize - 2
    editor.view.dispatch(editor.state.tr.insertText(words, end))
  })
}

function select(editor: Editor, words: string) {
  act(() => {
    editor.view.dom.focus()
    const { doc } = editor.state
    let from = 0
    doc.descendants((node, pos) => {
      const at = node.text?.indexOf(words) ?? -1
      if (at >= 0) from = pos + at
    })
    editor.view.dispatch(
      editor.state.tr.setSelection(
        TextSelection.create(doc, from, from + words.length)
      )
    )
  })
}

beforeEach(() => {
  onAsk.mockClear()
  useCanvasTool.getState().close()
  vi.spyOn(EditorView.prototype, "coordsAtPos").mockReturnValue({
    left: 40,
    right: 40,
    top: 100,
    bottom: 120,
  })
})

describe("the page editor", () => {
  it("keeps the other blocks while it saves one of them", async () => {
    let answerRead = () => {}
    let read = Promise.resolve()
    const { edits } = server(
      [text("a", "Errors rose"), text("b", "Second"), text("c", "Third")],
      undefined,
      () => read
    )
    const { editor, unmount } = await open()
    const rows = () => editor.state.doc.children.map((row) => row.textContent)
    let fewest = rows().length
    editor.on("transaction", () => {
      fewest = Math.min(fewest, rows().length)
    })
    read = new Promise((resolve) => {
      answerRead = resolve
    })
    type(editor, "a", " at noon")
    await waitFor(() => expect(edits()).toHaveLength(1), { timeout: 3000 })
    type(editor, "b", " line")
    await waitFor(() => expect(edits()).toHaveLength(2), { timeout: 3000 })
    answerRead()
    await screen.findByText("Saved")

    expect(rows()).toEqual(["Errors rose at noon", "Second line", "Third"])
    expect(fewest).toBe(3)
    expect(
      screen.queryByRole("group", { name: "This text is not saved" })
    ).toBeNull()
    unmount()
  })

  it("saves what a person types without a button", async () => {
    const { edits } = server([text("a", "Errors rose")])
    const { editor, unmount } = await open()
    expect(edits()).toEqual([])
    type(editor, "a", " at noon")
    await waitFor(
      () =>
        expect(edits()).toMatchObject([
          {
            action: "update",
            id: "a",
            body: { markdown: "Errors rose at noon" },
          },
        ]),
      { timeout: 3000 }
    )
    unmount()
  })

  it("writes text that is still unsaved when the person leaves", async () => {
    const { edits } = server([text("a", "Errors rose")])
    const { editor, unmount } = await open()
    type(editor, "a", " again")
    unmount()
    await waitFor(() => expect(edits()).toHaveLength(1))
  })

  it("keeps the text of a page whose save fails, and shows it again", async () => {
    const answers = [problem(503, "unavailable", "try later")]
    const { edits } = server([text("a", "Errors rose")], () => answers.pop())
    const first = await open()
    type(first.editor, "a", " and stayed")
    first.unmount()
    await waitFor(() => expect(edits()).toHaveLength(1))
    const second = await open()
    expect(second.field).toHaveTextContent("Errors rose and stayed")
    await waitFor(() => expect(edits()).toHaveLength(2))
    second.unmount()
  })

  it("moves a block with the arrow keys on its handle and says where it is", async () => {
    const { api } = server([text("a", "First"), text("b", "Second")])
    const { unmount } = await open()
    const handle = await screen.findByRole("button", {
      name: "Move or resize Second",
    })
    fireEvent.keyDown(handle, { key: "ArrowUp" })
    expect(
      await screen.findByText("Second: position 1 of 2")
    ).toBeInTheDocument()
    fireEvent.keyDown(
      screen.getByRole("button", { name: "Move or resize Second" }),
      { key: "ArrowUp" }
    )
    expect(
      await screen.findByText("Second: can't move further")
    ).toBeInTheDocument()
    await waitFor(
      () =>
        expect(
          api.sent("PUT", "/observations/o1/layout")[0]?.body
        ).toMatchObject({ blocks: [{ id: "b" }, { id: "a" }] }),
      { timeout: 3000 }
    )
    unmount()
  })

  it("undoes a resize from the block's handle, which keeps the focus", async () => {
    server([run("r"), text("a", "Below")])
    const { editor, unmount } = await open()
    const handle = () =>
      screen.getByRole("button", { name: "Move or resize Run" })
    const height = () =>
      heightOf(must(findRow(editor.state.doc, "r") ?? undefined).row)
    const before = height()
    const block = await screen.findByRole("region", { name: "Run" })
    const grip = must(block.querySelector(".cursor-nwse-resize") ?? undefined)
    fireEvent.pointerDown(grip, { button: 0, clientX: 0, clientY: 0 })
    fireEvent.pointerMove(grip, { clientX: 0, clientY: 200 })
    fireEvent.pointerUp(grip, { clientX: 0, clientY: 200 })
    const after = height()
    expect(after).not.toBe(before)
    await waitFor(() => expect(handle()).toHaveFocus())
    fireEvent.keyDown(handle(), { key: "z", metaKey: true })
    expect(height()).toBe(before)
    fireEvent.keyDown(handle(), { key: "z", metaKey: true, shiftKey: true })
    expect(height()).toBe(after)
    unmount()
  })

  it("keeps the content of a block in place when the block moves", async () => {
    server([run("r"), text("a", "Below")])
    const { unmount } = await open()
    const before = await screen.findByRole("region", { name: "Run" })
    fireEvent.keyDown(
      within(before).getByRole("button", { name: "Move or resize Run" }),
      { key: "ArrowDown" }
    )
    expect(await screen.findByText("Run: position 2 of 2")).toBeInTheDocument()
    expect(screen.getByRole("region", { name: "Run" })).toBe(before)
    unmount()
  })

  it("shows one hint on an empty page", async () => {
    server([])
    const { field, unmount } = await open()
    expect(
      screen.getByText("Write what you see, or add a panel below")
    ).toBeVisible()
    expect(field.querySelector("[data-hint]")).toBeNull()
    unmount()
  })

  it("asks before it removes what an agent wrote", async () => {
    const { edits } = server([run("r"), text("a", "Below")])
    const { user, editor, unmount } = await open()
    await user.click(
      await screen.findByRole("button", { name: "Actions for Run" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Delete block" })
    )
    const dialog = await screen.findByRole("alertdialog")
    expect(findRow(editor.state.doc, "r")).not.toBeNull()
    await user.click(
      within(dialog).getByRole("button", { name: "Delete block" })
    )
    await waitFor(() => expect(findRow(editor.state.doc, "r")).toBeNull())
    await waitFor(
      () => expect(edits()).toMatchObject([{ action: "remove", id: "r" }]),
      { timeout: 3000 }
    )
    unmount()
  })

  it("edits a piece that it cannot format as Markdown source", async () => {
    const { edits } = server([text("a", "Text\n\n<details>Old</details>")])
    const { user, unmount } = await open()
    await user.click(await screen.findByRole("button", { name: "Edit source" }))
    const source = screen.getByRole("textbox", { name: "Markdown source" })
    expect(source).toHaveValue("<details>Old</details>")
    fireEvent.change(source, { target: { value: "**New**" } })
    await user.click(screen.getByRole("button", { name: "Done" }))
    expect((await screen.findByText("New")).tagName).toBe("STRONG")
    await waitFor(
      () =>
        expect(edits().at(-1)).toMatchObject({
          body: { markdown: "Text\n\n**New**" },
        }),
      { timeout: 3000 }
    )
    unmount()
  })

  it("starts a line of text when someone types with a block selected", async () => {
    server([run("r"), text("a", "Below")])
    const { editor, unmount } = await open()
    act(() => {
      const { view, state } = editor
      view.dispatch(state.tr.setSelection(NodeSelection.create(state.doc, 0)))
      view.someProp("handleTextInput", (handle) =>
        handle(view, 0, 1, "N", () => view.state.tr)
      )
    })
    expect(editor.state.doc.childCount).toBe(3)
    expect(editor.state.doc.child(1).textContent).toBe("N")
    expect(findRow(editor.state.doc, "r")).not.toBeNull()
    unmount()
  })

  it("offers people and agents after @, and writes the mention", async () => {
    const { edits } = server([text("a", "Ask ")])
    const { user, editor, unmount } = await open()
    act(() => {
      editor.view.dom.focus()
      const { state } = editor
      const end = state.doc.child(0).nodeSize - 2
      editor.view.dispatch(
        state.tr
          .setSelection(TextSelection.create(state.doc, end))
          .insertText(" @pri", end)
      )
    })
    const list = await screen.findByRole("listbox", {
      name: "People and agents",
    })
    await user.click(await within(list).findByText("Priya Shah"))
    await waitFor(
      () =>
        expect(edits().at(-1)?.body?.markdown).toContain(
          "@[Priya Shah](user:0b7a7a52-7d43-4c5c-9d6b-0f1f5b5f0001)"
        ),
      { timeout: 3000 }
    )
    unmount()
  })
})

describe("the name of a block", () => {
  it("lists the headings of a table", async () => {
    server([text("a", "| Service | Errors |\n| --- | --- |\n| cart | 3 |")])
    const { unmount } = await open()
    expect(
      await screen.findByRole("button", {
        name: "Actions for Service, Errors",
      })
    ).toBeInTheDocument()
    unmount()
  })
})

describe("the bar over selected text", () => {
  it("formats the words that are selected", async () => {
    const { edits } = server([text("a", "Errors rose")])
    const { user, editor, unmount } = await open()
    select(editor, "rose")
    const bar = await screen.findByRole("toolbar", { name: "Selected text" })
    await user.click(within(bar).getByRole("button", { name: "Bold" }))
    expect(within(bar).getByRole("button", { name: "Bold" })).toHaveAttribute(
      "aria-pressed",
      "true"
    )
    await waitFor(
      () => expect(edits().at(-1)?.body?.markdown).toBe("Errors **rose**"),
      { timeout: 3000 }
    )
    unmount()
  })

  it("makes a link, and refuses an address that is not safe", async () => {
    const { edits } = server([text("a", "Errors rose")])
    const { user, editor, unmount } = await open()
    select(editor, "rose")
    await user.click(await screen.findByRole("button", { name: "Link" }))
    const address = screen.getByRole("textbox", { name: "Link address" })
    await user.type(address, "javascript:alert(1){Enter}")
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Use a web address"
    )
    await user.clear(address)
    await user.type(address, "example.com/run{Enter}")
    await waitFor(
      () =>
        expect(edits().at(-1)?.body?.markdown).toBe(
          "Errors [rose](https://example.com/run)"
        ),
      { timeout: 3000 }
    )
    unmount()
  })

  it("starts a comment on the selected words", async () => {
    server([text("a", "Errors rose")])
    const { user, editor, unmount } = await open()
    select(editor, "rose")
    await user.click(await screen.findByRole("button", { name: "Comment" }))
    await waitFor(() =>
      expect(useCanvasTool.getState().draft).toMatchObject({
        ownerId: "a",
        tool: "comment",
        anchor: { quote: "rose" },
      })
    )
    unmount()
  })

  it("quotes a mention as it stands on the page", async () => {
    server([
      text(
        "a",
        "Ask @[Priya Shah](user:0b7a7a52-7d43-4c5c-9d6b-0f1f5b5f0001) today"
      ),
    ])
    const { user, field, editor, unmount } = await open()
    act(() => {
      editor.view.dom.focus()
      const { state, view } = editor
      const end = state.doc.child(0).nodeSize - 2
      view.dispatch(
        state.tr.setSelection(TextSelection.create(state.doc, 2, end))
      )
    })
    await user.click(await screen.findByRole("button", { name: "Comment" }))
    await waitFor(() =>
      expect(useCanvasTool.getState().draft?.anchor?.quote).toBe(
        "Ask @Priya Shah today"
      )
    )
    expect(findQuotes(field, "Ask @Priya Shah today").map(String)).toEqual([
      "Ask @Priya Shah today",
    ])
    unmount()
  })

  it("closes with Escape until the selection changes", async () => {
    server([text("a", "Errors rose")])
    const { user, editor, unmount } = await open()
    select(editor, "rose")
    await screen.findByRole("toolbar", { name: "Selected text" })
    await user.keyboard("{Escape}")
    expect(screen.queryByRole("toolbar", { name: "Selected text" })).toBeNull()
    select(editor, "Errors")
    expect(
      await screen.findByRole("toolbar", { name: "Selected text" })
    ).toBeVisible()
    unmount()
  })
})

describe("leaving the selected text", () => {
  it("closes the bar when the focus moves elsewhere", async () => {
    server([text("a", "Errors rose")])
    const { editor, unmount } = await open()
    select(editor, "rose")
    const bar = await screen.findByRole("toolbar", { name: "Selected text" })
    act(() => within(bar).getByRole("button", { name: "Bold" }).focus())
    expect(bar).toBeInTheDocument()
    act(() => screen.getByRole("button", { name: "Lists" }).focus())
    expect(screen.queryByRole("toolbar", { name: "Selected text" })).toBeNull()
    unmount()
  })
})

describe("freezing a panel", () => {
  async function freezeFrom(
    start: (user: Awaited<ReturnType<typeof open>>["user"]) => Promise<void>
  ) {
    let answerRead = () => {}
    let read = Promise.resolve()
    const { api } = server(
      [panel("p"), text("a", "Below")],
      undefined,
      () => read
    )
    const scrolled: string[] = []
    vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(function (
      this: Element
    ) {
      const block = this.querySelector("[data-block-id]")
      scrolled.push(block?.getAttribute("data-block-id") ?? "")
    })
    const { user, unmount } = await open()
    read = new Promise((resolve) => {
      answerRead = resolve
    })
    await start(user)
    await waitFor(() =>
      expect(api.sent("POST", "/observations/o1/blocks")).toHaveLength(1)
    )
    expect(scrolled).toEqual([])
    answerRead()
    const frozen = await screen.findByRole("region", { name: "Snapshot" })
    await waitFor(() => expect(scrolled).toEqual(["frozen"]))
    expect(frozen).toHaveFocus()
    unmount()
  }

  it("scrolls to the new block from the menu of the panel", () =>
    freezeFrom(async (user) => {
      await user.click(
        await screen.findByRole("button", { name: /^Panel menu/ })
      )
      await user.click(
        await screen.findByRole("menuitem", { name: "Freeze as snapshot" })
      )
    }))

  it("scrolls to the new block from the bar at the bottom", () =>
    freezeFrom(async (user) => {
      await user.click(await screen.findByRole("button", { name: "Panel" }))
      await user.click(
        await screen.findByRole("menuitem", { name: /^Snapshot/ })
      )
      fireEvent.click(
        await screen.findByRole("menuitem", {
          name: showPanelResult.structuredContent.title,
        })
      )
    }))
})

describe("the bar at the bottom", () => {
  it("adds a list where the cursor is", async () => {
    const { edits } = server([text("a", "Errors rose")])
    const { user, unmount } = await open()
    await user.click(await screen.findByRole("button", { name: "Lists" }))
    await user.click(
      await screen.findByRole("menuitem", { name: "Bulleted list" })
    )
    expect(await screen.findByRole("listitem")).toBeInTheDocument()
    expect(edits()).toEqual([])
    unmount()
  })

  it("asks Observer about the selected words", async () => {
    server([text("a", "Errors rose")])
    const { user, editor, unmount } = await open()
    select(editor, "rose")
    await user.click(
      await screen.findByRole("button", { name: "Ask Observer" })
    )
    await waitFor(() =>
      expect(onAsk).toHaveBeenCalledWith(
        expect.objectContaining({ blockId: "a", label: '"rose"' })
      )
    )
    unmount()
  })

  it("asks Observer about the block with the cursor", async () => {
    server([text("a", "Errors rose")])
    const { user, editor, unmount } = await open()
    act(() => {
      editor.view.dom.focus()
    })
    await user.click(
      await screen.findByRole("button", { name: "Ask Observer" })
    )
    await waitFor(() =>
      expect(onAsk).toHaveBeenCalledWith({ blockId: "a", label: "Errors rose" })
    )
    unmount()
  })
})

describe("text that is not saved", () => {
  it("says so and saves again when asked", async () => {
    const answers = [problem(422, "invalid", "not now")]
    const { edits } = server([text("a", "Errors rose")], () => answers.pop())
    const { user, editor, unmount } = await open()
    expect(await screen.findByText("Saved")).toBeVisible()
    type(editor, "a", " again")
    expect(
      await screen.findByText("Not saved", {}, { timeout: 3000 })
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Try again" }))
    expect(await screen.findByText("Saved")).toBeVisible()
    expect(edits()).toHaveLength(2)
    unmount()
  })

  it("shows both texts after a conflict and lets the person choose", async () => {
    let refused = false
    const { edits } = server([text("a", "Errors rose")], () => {
      if (refused) return undefined
      refused = true
      return respond(409, {
        error: "stale",
        code: "version_conflict",
        change: 0,
        current: text("a", "Their words", { version: 2 }),
      })
    })
    const { user, editor, unmount } = await open()
    type(editor, "a", " again")
    const notice = await screen.findByRole(
      "group",
      { name: "This text is not saved" },
      { timeout: 3000 }
    )
    expect(within(notice).getByText("Their words")).toBeVisible()
    expect(editor.state.doc.textContent).toContain("Errors rose again")
    await user.click(within(notice).getByRole("button", { name: "Keep mine" }))
    await waitFor(
      () =>
        expect(edits().at(-1)).toMatchObject({
          id: "a",
          version: 2,
          body: { markdown: "Errors rose again" },
        }),
      { timeout: 3000 }
    )
    unmount()
  })
})
