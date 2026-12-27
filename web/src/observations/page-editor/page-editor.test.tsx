import { useQuery } from "@tanstack/react-query"
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import type { Editor } from "@tiptap/core"
import { NodeSelection, TextSelection } from "@tiptap/pm/state"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  editor as editorPrincipal,
  fakeApi,
  problem,
  renderSignedIn,
  type SentRequest,
} from "@/test/signed-in"

import { observationQuery, type Block } from "../queries"
import { findRow } from "./page-commands"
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
  edit?: (request: SentRequest) => Response | undefined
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
    "GET /observations/o1": envelope,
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
    "POST /observations/o1/edits": (request: SentRequest) => {
      const refusal = edit?.(request)
      if (refusal !== undefined) return refusal
      const ids: Record<string, string> = {}
      for (const change of (request.body as EditBody).changes) {
        const { markdown = "" } = change.body ?? {}
        if (change.action === "remove") {
          blocks = blocks.filter(({ id }) => id !== change.id)
        } else if (change.temp_id !== undefined) {
          const id = `made-${blocks.length}`
          ids[change.temp_id] = id
          blocks = [
            ...blocks,
            { ...text(id, markdown), position: blocks.length },
          ]
        } else {
          blocks = blocks.map((block) =>
            block.id === change.id
              ? { ...block, version: block.version + 1, body: { markdown } }
              : block
          )
        }
      }
      return { blocks, ids, updated_at: "2026-12-04T12:00:00Z" }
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

function Page() {
  const { data } = useQuery(observationQuery("o1"))
  return data === undefined ? null : (
    <PageEditor
      observation={data.observation}
      canComment
      threads={new Map()}
      highlightedBlockId={null}
      onOpenThread={vi.fn()}
      reveal={null}
      onRevealed={vi.fn()}
      footerSlot={null}
    />
  )
}

async function open() {
  const view = await renderSignedIn(
    <>
      <Toaster />
      <Page />
    </>,
    { url: "/o/o1" }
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

describe("the page editor", () => {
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
