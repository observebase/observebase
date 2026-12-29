import type { Node } from "@tiptap/pm/model"
import { TextSelection } from "@tiptap/pm/state"
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  onTestFinished,
  vi,
} from "vitest"

import { ApiError, NetworkError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"

import { PageEditRefused } from "../errors"
import type { Block } from "../queries"
import { createPageEditor } from "./create-editor"
import { moveRow, openRowAt } from "./page-commands"
import type { EditBody } from "./page-edits"
import { rowIdOf, widthOf } from "./page-rows"
import { PageSession, type PageTransport } from "./page-session"
import { constructSamples, realSamples } from "./samples"

const actor = {
  kind: "user" as const,
  id: "u1",
  name: "Ed Lee",
  origin: "web" as const,
  run_id: null,
  client: null,
  label: "Ed Lee",
}

function block(id: string, patch: Partially<Block> = {}): Block {
  return fixture(componentSchemas.ObservationBlock, {
    id,
    observation_id: "o1",
    kind: "text",
    state: "live",
    position: 0,
    width: "full",
    height: null,
    version: 1,
    body: { markdown: `Text of ${id}.` },
    created_by: actor,
    agent_text: false,
    run_id: null,
    allowed_actions: ["update", "remove"],
    ...patch,
  })
}

const text = (id: string, markdown: string, patch: Partially<Block> = {}) =>
  block(id, { body: { markdown }, ...patch })

const panel = (id: string, patch: Partially<Block> = {}) =>
  block(id, { kind: "panel", body: { panel: { type: "stat" } }, ...patch })

function numbered(blocks: Block[]): Block[] {
  return blocks.map((each, position) => ({ ...each, position }))
}

class Server {
  blocks: Block[]
  readonly requests: EditBody[] = []
  readonly layouts: string[][] = []
  readonly calls: string[] = []
  failWith: Error[] = []
  loseAnswer = false
  private added = 0
  private readonly gone = new Map<string, Block>()

  constructor(blocks: Block[]) {
    this.blocks = numbered(blocks)
  }

  private arranged(blocks: readonly Block[], layout: { id: string }[]) {
    const order = layout.map(({ id }) => {
      const named = blocks.find((each) => each.id === id)
      if (named === undefined) {
        throw new ApiError(
          422,
          "invalid_block",
          `block ${id} is not on this observation`
        )
      }
      return named
    })
    blocks.forEach((each, index) => {
      if (order.includes(each)) return
      const above = blocks[index - 1]
      order.splice(above === undefined ? 0 : order.indexOf(above) + 1, 0, each)
    })
    return numbered(order)
  }

  readonly transport: PageTransport = {
    edit: async (body) => {
      await Promise.resolve()
      this.calls.push("edit")
      const failure = this.failWith.shift()
      if (failure !== undefined) throw failure
      this.requests.push(body)
      const ids: Record<string, string> = {}
      const touched: string[] = []
      let blocks = [...this.blocks]
      const gone: Block[] = []
      body.changes.forEach((change, index) => {
        if (change.action === "add") {
          this.added += 1
          const id = `s${this.added}`
          const after = blocks.findIndex(
            (each) => each.id === (ids[change.after ?? ""] ?? change.after)
          )
          if (change.after !== undefined && after < 0) {
            throw new PageEditRefused(
              new ApiError(404, "not_found", "observation block not found"),
              index,
              undefined
            )
          }
          ids[change.temp_id] = id
          blocks.splice(
            after + 1,
            0,
            block(id, { body: change.body, width: change.width ?? "full" })
          )
          touched.push(id)
          return
        }
        const at = blocks.findIndex((each) => each.id === change.id)
        const now = blocks[at]
        if (now === undefined) {
          throw new PageEditRefused(
            new ApiError(404, "not_found", "not found"),
            index,
            undefined
          )
        }
        if (now.version !== change.version) {
          throw new PageEditRefused(
            new ApiError(409, "version_conflict", "changed"),
            index,
            now
          )
        }
        if (change.action === "remove") {
          gone.push(now)
          blocks.splice(at, 1)
          return
        }
        blocks[at] = {
          ...now,
          body: change.body,
          version: now.version + 1,
        }
        touched.push(now.id)
      })
      if (body.layout !== undefined) {
        const layout = body.layout.map(({ id }) => ({ id: ids[id] ?? id }))
        blocks = this.arranged(blocks, layout)
      }
      this.blocks = numbered(blocks)
      for (const each of gone) this.gone.set(each.id, each)
      if (this.loseAnswer) {
        this.loseAnswer = false
        throw new NetworkError("gone")
      }
      return {
        blocks: this.blocks.filter(({ id }) => touched.includes(id)),
        ids,
        updated_at: "2026-12-27T00:00:00Z",
      }
    },
    arrange: async ({ blocks }) => {
      await Promise.resolve()
      this.layouts.push(blocks.map(({ id }) => id))
      this.blocks = this.arranged(this.blocks, blocks)
    },
    bringBack: async (blockId) => {
      await Promise.resolve()
      this.calls.push("bring back")
      const was = this.gone.get(blockId)
      if (was === undefined) throw new ApiError(404, "not_found", "not found")
      const back = { ...was, version: was.version + 2 }
      this.blocks = numbered(this.blocks.toSpliced(was.position, 0, back))
      return this.blocks.find(({ id }) => id === blockId) ?? back
    },
    reload: () => {
      this.calls.push("reload")
      return Promise.resolve(this.blocks)
    },
  }

  remove(id: string) {
    this.blocks = numbered(this.blocks.filter((each) => each.id !== id))
  }

  change(id: string, patch: Partially<Block>) {
    this.blocks = this.blocks.map((each) =>
      each.id === id
        ? block(id, { ...each, version: each.version + 1, ...patch })
        : each
    )
  }

  get texts(): string[] {
    return this.blocks.map(({ kind, body }) =>
      kind === "text" ? String(body.markdown) : kind
    )
  }
}

type Page = ReturnType<typeof open>

let opened: PageSession[] = []

function open(blocks: Block[]) {
  const server = new Server(blocks)
  const notices: string[] = []
  const asked: string[][] = []
  const editor = createPageEditor({
    question: {
      isNeeded: (row) => row.type.name === "objectRow",
      ask: (rows) => asked.push(rows.map((row) => String(row.attrs.id))),
    },
  })
  onTestFinished(() => editor.destroy())
  const session = new PageSession(
    editor,
    server.transport,
    server.blocks,
    (notice) => notices.push(notice)
  )
  opened.push(session)
  return { server, session, editor, notices, asked }
}

function find({ editor }: Page, words: string): number {
  let at = -1
  editor.state.doc.descendants((node: Node, pos) => {
    const inside = node.isText ? (node.text ?? "").indexOf(words) : -1
    if (at < 0 && inside >= 0) at = pos + inside
  })
  if (at < 0) throw new Error(`"${words}" is not on the page`)
  return at
}

function select({ editor }: Page, from: number, to = from) {
  const { state, view } = editor
  view.dispatch(
    state.tr.setSelection(TextSelection.create(state.doc, from, to))
  )
}

function type({ editor }: Page, words: string) {
  const { state, view } = editor
  const { from, to } = state.selection
  const handled = view.someProp("handleTextInput", (handle) =>
    handle(view, from, to, words, () => state.tr.insertText(words))
  )
  if (handled !== true) view.dispatch(state.tr.insertText(words))
}

function press({ editor }: Page, key: string) {
  const event = new KeyboardEvent("keydown", { key })
  const handled = editor.view.someProp("handleKeyDown", (handle) =>
    handle(editor.view, event)
  )
  if (handled !== true && !editor.state.selection.empty) {
    editor.view.dispatch(editor.state.tr.deleteSelection())
  }
}

async function pause() {
  await vi.advanceTimersByTimeAsync(1_000)
}

beforeEach(() => {
  vi.useFakeTimers()
})

afterEach(() => {
  for (const session of opened) session.dispose()
  opened = []
  vi.useRealTimers()
})

describe("a page that nobody edits", () => {
  it.each([...realSamples, ...constructSamples])(
    "is never written: $name",
    async ({ markdown }) => {
      const page = open([text("a", markdown), panel("p")])
      select(page, 2)
      await page.session.flush()
      expect(page.server.calls).toEqual([])
      expect(page.session.isSettled).toBe(true)
    }
  )
})

describe("a page with the escapes that were written before", () => {
  it.each([
    "http://node\\_exporter:9100 is down",
    "- https://my\\_host/path\n- postgres\\_db:5432",
    "| Host |\n| --- |\n| http://node\\_exporter:9100 |",
    "See https://example.com/a\\_b?x=1&amp;y=2 &gt; 5 \\*",
  ])("sends no edit by itself: %s", async (markdown) => {
    const page = open([text("a", markdown), text("b", "Two.")])
    select(page, find(page, "Two"))
    page.session.receive(page.server.blocks)
    await vi.advanceTimersByTimeAsync(60_000)
    await page.session.flush()
    expect(page.server.calls).toEqual([])
    expect(page.server.texts).toEqual([markdown, "Two."])
  })
})

describe("typing", () => {
  it.each([...realSamples, ...constructSamples])(
    "changes only the paragraph it is in: $name",
    async ({ markdown }) => {
      const whole = `First one.\n\n${markdown.trim()}\n\nLast *one* with _marks_.`
      const page = open([text("a", whole)])
      select(page, find(page, "First") + 5)
      type(page, " new")
      await pause()
      expect(page.server.texts).toEqual([
        whole.replace("First one", "First new one"),
      ])
    }
  )

  it("saves after a pause, with the version that the last save returned", async () => {
    const page = open([text("a", "One."), text("b", "Two.")])
    select(page, find(page, "Two"))
    type(page, "x")
    expect(page.session.current().save.kind).toBe("unsaved")
    expect(page.server.requests).toEqual([])
    await pause()
    type(page, "y")
    await pause()
    expect(page.server.requests.map(({ changes }) => changes)).toEqual([
      [
        {
          action: "update",
          id: "b",
          version: 1,
          body: { markdown: "xTwo." },
        },
      ],
      [
        {
          action: "update",
          id: "b",
          version: 2,
          body: { markdown: "xyTwo." },
        },
      ],
    ])
    expect(page.session.current().save.kind).toBe("saved")
  })

  it("adds a block on an empty page and keeps writing to it", async () => {
    const page = open([])
    type(page, "Hello")
    await pause()
    type(page, " there")
    await pause()
    expect(page.server.texts).toEqual(["Hello there"])
    expect(page.server.blocks).toHaveLength(1)
  })

  it("adds text below a panel at the end of the page", async () => {
    const page = open([panel("p")])
    select(page, page.editor.state.doc.content.size - 2)
    type(page, "Below")
    await pause()
    expect(page.server.texts).toEqual(["panel", "Below"])
  })

  it("writes the original text back after an undo", async () => {
    const markdown = "A _slanted_ word.\n\n* one\n* two"
    const page = open([text("a", markdown)])
    select(page, find(page, "one"))
    type(page, "x")
    await pause()
    expect(page.server.texts).not.toEqual([markdown])
    page.editor.commands.undo()
    await pause()
    expect(page.server.texts).toEqual([markdown])
  })

  it("removes an emptied block only after the cursor leaves it", async () => {
    const page = open([text("a", "One."), text("b", "Two.")])
    const at = find(page, "Two.")
    select(page, at, at + 4)
    press(page, "Backspace")
    await pause()
    expect(page.server.blocks).toHaveLength(2)
    select(page, find(page, "One"))
    await pause()
    expect(page.server.texts).toEqual(["One."])
  })
})

describe("joining and splitting", () => {
  it("joins two blocks in one request", async () => {
    const page = open([text("a", "One."), text("b", "Two.")])
    select(page, find(page, "Two"))
    press(page, "Backspace")
    await pause()
    expect(page.server.requests).toEqual([
      {
        changes: [
          {
            action: "update",
            id: "a",
            version: 1,
            body: { markdown: "One.Two." },
          },
          { action: "remove", id: "b", version: 1 },
        ],
      },
    ])
  })

  it("brings the removed block back before it shortens the joined one", async () => {
    const page = open([text("a", "One."), text("b", "Two.")])
    select(page, find(page, "Two"))
    press(page, "Backspace")
    await pause()
    page.server.calls.length = 0
    page.editor.commands.undo()
    await pause()
    expect(page.server.calls).toEqual(["bring back", "edit"])
    expect(page.server.texts).toEqual(["One.", "Two."])
    expect(page.server.blocks.map(({ id }) => id)).toEqual(["a", "b"])
  })

  it("repeats text instead of losing it when only the first step of that works", async () => {
    const page = open([text("a", "One."), text("b", "Two.")])
    select(page, find(page, "Two"))
    press(page, "Backspace")
    await pause()
    page.server.failWith = [new ApiError(403, "forbidden", "no")]
    page.editor.commands.undo()
    await pause()
    expect(page.server.texts).toEqual(["One.Two.", "Two."])
    expect(page.session.current().save.kind).toBe("failed")
  })

  it("splits a block where a panel is dropped", async () => {
    const page = open([text("a", "One.\n\nTwo."), panel("p")])
    const { state, view } = page.editor
    const tr = moveRow(
      state,
      "p",
      state.doc.resolve(find(page, "Two")).before(2)
    )
    if (tr !== null) view.dispatch(tr)
    await pause()
    expect(page.server.texts).toEqual(["One.", "panel", "Two."])
    expect(page.server.requests).toHaveLength(1)
  })

  it("saves a move as a layout and nothing else", async () => {
    const page = open([text("a", "One."), panel("p"), text("b", "Two.")])
    const tr = moveRow(page.editor.state, "p", 0)
    if (tr !== null) page.editor.view.dispatch(tr)
    await pause()
    expect(page.server.layouts).toEqual([["p", "a", "b"]])
    expect(page.server.requests).toEqual([])
  })

  it("gives the place in the page for a block that goes in at the cursor", async () => {
    const page = open([text("a", "One.\n\nTwo.")])
    const { state, view } = page.editor
    const tr = state.tr
    const second = openRowAt(tr, find(page, "One") + 2)
    view.dispatch(tr)
    expect(second).toBeGreaterThan(0)
    expect(await page.session.positionAfter("a")).toBe(1)
    expect(page.server.texts).toEqual(["One.", "Two."])
  })
})

describe("the caret in a block that someone else changes", () => {
  it("stays in the block, at the same place or at its new end", () => {
    const page = open([text("a", "Errors rose."), panel("p")])
    select(page, find(page, "rose"))
    const change = (markdown: string, version: number) => {
      page.session.receive(
        numbered([text("a", markdown, { version }), panel("p")])
      )
      const { $head } = page.editor.state.selection
      return $head.parent.textBetween(0, $head.parentOffset)
    }
    expect(change("Errors rose at noon.", 2)).toBe("Errors ")
    expect(change("Err", 3)).toBe("Err")
  })
})

describe("an answer from a run", () => {
  const answer = () => text("r", "Answer.", { run_id: "run1" })

  it("does not join the text above it or below it", async () => {
    const page = open([text("a", "One."), answer(), text("b", "Two.")])
    select(page, find(page, "Answer"))
    press(page, "Backspace")
    select(page, find(page, "Two"))
    press(page, "Backspace")
    select(page, find(page, "Answer") + 7)
    press(page, "Delete")
    select(page, find(page, "One.") + 4)
    press(page, "Delete")
    await page.session.flush()
    expect(page.server.requests).toEqual([])
  })

  it.each([
    ["starts above it", "One.", "Answer.", ["Ox", "wer.", "Two."]],
    ["ends below it", "Answer.", "Two.", ["One.", "Ax", "o."]],
  ])(
    "stays its own block when a selection that %s is typed over",
    async (_name, first, last, expected) => {
      const page = open([text("a", "One."), answer(), text("b", "Two.")])
      const end = last === "Answer." ? 3 : 2
      select(page, find(page, first) + 1, find(page, last) + end)
      type(page, "x")
      await pause()
      expect(page.server.texts).toEqual(expected)
      expect(page.server.blocks.map(({ id }) => id)).toEqual(["a", "r", "b"])
    }
  )

  it("is not cut in two by a panel that is dropped on it", async () => {
    const page = open([
      text("r", "One.\n\nTwo.", { run_id: "run1" }),
      panel("p"),
    ])
    const { state, view } = page.editor
    const tr = moveRow(state, "p", find(page, "One"))
    if (tr !== null) view.dispatch(tr)
    await pause()
    expect(page.server.texts).toEqual(["panel", "One.\n\nTwo."])
  })

  it("can be edited", async () => {
    const page = open([answer()])
    select(page, find(page, "Answer"))
    type(page, "My ")
    await pause()
    expect(page.server.texts).toEqual(["My Answer."])
  })
})

describe("a save that fails", () => {
  it("keeps the text, says so and tries again", async () => {
    const page = open([text("a", "One.")])
    page.server.failWith = [new NetworkError("offline")]
    select(page, find(page, "One"))
    type(page, "x")
    await pause()
    expect(page.session.current().save).toMatchObject({ kind: "failed" })
    expect(page.session.isSettled).toBe(false)
    expect(find(page, "xOne.")).toBeGreaterThan(0)
    await vi.advanceTimersByTimeAsync(3_000)
    expect(page.server.texts).toEqual(["xOne."])
    expect(page.session.isSettled).toBe(true)
  })

  it("waits longer after each failure", async () => {
    const page = open([text("a", "One.")])
    page.server.failWith = Array.from(
      { length: 9 },
      () => new NetworkError("offline")
    )
    select(page, find(page, "One"))
    type(page, "x")
    const sentAt: number[] = []
    for (let second = 1; second <= 90; second += 1) {
      const before = page.server.calls.filter((call) => call === "edit").length
      await vi.advanceTimersByTimeAsync(1_000)
      const now = page.server.calls.filter((call) => call === "edit").length
      if (now > before) sentAt.push(second)
    }
    expect(sentAt).toEqual([1, 3, 8, 23, 53, 83])
  })

  it("saves at least every five seconds while the person keeps typing", async () => {
    const page = open([text("a", "One.")])
    select(page, find(page, "One"))
    for (let count = 0; count < 12; count += 1) {
      type(page, "x")
      await vi.advanceTimersByTimeAsync(500)
    }
    expect(page.server.requests).toHaveLength(1)
  })

  it("does not add a block twice when only the answer was lost", async () => {
    const page = open([])
    page.server.loseAnswer = true
    type(page, "Hello")
    await pause()
    await vi.advanceTimersByTimeAsync(3_000)
    expect(page.server.texts).toEqual(["Hello"])
    type(page, "!")
    await pause()
    expect(page.server.texts).toEqual(["Hello!"])
  })

  it("names the refused block and still saves the others", async () => {
    const page = open([text("a", "One."), text("b", "Two.")])
    page.server.failWith = [
      new PageEditRefused(
        new ApiError(422, "invalid_block", "markdown is too long"),
        0,
        undefined
      ),
    ]
    select(page, find(page, "One"))
    type(page, "x")
    select(page, find(page, "Two"))
    type(page, "y")
    await pause()
    expect(page.server.texts).toEqual(["One.", "yTwo."])
    expect(page.session.current().problems.get("a")).toMatchObject({
      kind: "refused",
      text: "Markdown is too long.",
    })
    select(page, find(page, "xOne"))
    type(page, "z")
    await pause()
    expect(page.server.texts).toEqual(["zxOne.", "yTwo."])
    expect(page.session.isSettled).toBe(true)
  })
})

describe("two people on one page", () => {
  it("keeps both changes when they edit different blocks", async () => {
    const page = open([text("a", "One."), text("b", "Two.")])
    select(page, find(page, "One"))
    type(page, "x")
    page.server.change("b", { body: { markdown: "Theirs." } })
    page.session.receive(page.server.blocks)
    await pause()
    expect(page.server.texts).toEqual(["xOne.", "Theirs."])
    expect(find(page, "Theirs.")).toBeGreaterThan(0)
    page.editor.commands.undo()
    expect(find(page, "Theirs.")).toBeGreaterThan(0)
  })

  async function inConflict() {
    const page = open([text("a", "One."), text("b", "Two.")])
    page.server.change("a", { body: { markdown: "Theirs." } })
    select(page, find(page, "One"))
    type(page, "x")
    select(page, find(page, "Two"))
    type(page, "y")
    await pause()
    return page
  }

  it("shows both texts when they edit the same block, and saves the rest", async () => {
    const page = await inConflict()
    expect(page.session.current().problems.get("a")).toMatchObject({
      kind: "conflict",
      theirs: { body: { markdown: "Theirs." } },
    })
    expect(page.server.texts).toEqual(["Theirs.", "yTwo."])
    expect(find(page, "xOne.")).toBeGreaterThan(0)
  })

  it("saves both edits when they are in different paragraphs of one block", async () => {
    const page = open([text("a", "One.\n\nTwo.\n\nThree.")])
    page.server.change("a", {
      body: { markdown: "One, theirs.\n\nTwo.\n\nThree.\n\nFour." },
      width: "half",
    })
    select(page, find(page, "Two") + 3)
    type(page, "x")
    await pause()
    expect(page.server.texts).toEqual([
      "One, theirs.\n\nTwox.\n\nThree.\n\nFour.",
    ])
    expect(page.session.isSettled).toBe(true)
    expect(widthOf(page.editor.state.doc.child(0))).toBe("half")
    type(page, "y")
    await pause()
    expect(page.server.texts[0]).toContain("Twoxy.")
    page.editor.commands.undo()
    page.editor.commands.undo()
    await pause()
    expect(page.server.texts).toEqual([
      "One, theirs.\n\nTwo.\n\nThree.\n\nFour.",
    ])
  })

  it("asks when both edits are in the same paragraph of a longer block", async () => {
    const page = open([text("a", "One.\n\nTwo.")])
    page.server.change("a", { body: { markdown: "One.\n\nTheirs." } })
    select(page, find(page, "Two"))
    type(page, "x")
    await pause()
    expect(page.session.current().problems.get("a")?.kind).toBe("conflict")
    expect(page.server.texts).toEqual(["One.\n\nTheirs."])
  })

  it("writes over their text when the person keeps their own", async () => {
    const page = await inConflict()
    page.session.keepMine("a")
    await pause()
    expect(page.server.texts).toEqual(["xOne.", "yTwo."])
    expect(page.session.isSettled).toBe(true)
  })

  it("asks again when their text changed after the person saw it", async () => {
    const page = await inConflict()
    page.server.change("a", { body: { markdown: "Theirs again." } })
    page.session.keepMine("a")
    await pause()
    expect(page.server.texts).toEqual(["Theirs again.", "yTwo."])
    expect(page.session.current().problems.get("a")).toMatchObject({
      kind: "conflict",
      theirs: { body: { markdown: "Theirs again." } },
    })
  })

  it("takes their text when the person chooses it, and undo brings the own text back", async () => {
    const page = await inConflict()
    page.session.useTheirs("a")
    await pause()
    expect(page.server.texts).toEqual(["Theirs.", "yTwo."])
    expect(page.session.isSettled).toBe(true)
    page.editor.commands.undo()
    await pause()
    expect(page.server.texts).toEqual(["xOne.", "yTwo."])
  })

  it("does not remove a block while a conflict is open", async () => {
    const page = open([text("a", "One."), text("b", "Two.")])
    page.server.change("a", { body: { markdown: "Theirs." } })
    select(page, find(page, "Two"))
    press(page, "Backspace")
    await pause()
    expect(page.server.texts).toEqual(["Theirs.", "Two."])
    page.session.keepMine("a")
    await pause()
    expect(page.server.texts).toEqual(["One.Two."])
  })

  it("puts a removed block back when someone else changed it", async () => {
    const page = open([text("a", "One."), text("b", "Two.")])
    page.server.change("b", { body: { markdown: "Theirs." } })
    select(page, find(page, "Two"))
    press(page, "Backspace")
    await pause()
    expect(page.server.texts).toEqual(["One.Two.", "Theirs."])
    expect(find(page, "Theirs.")).toBeGreaterThan(0)
    expect(page.notices).toHaveLength(1)
  })

  it("asks when the block it edits was removed by someone else", async () => {
    const page = open([text("a", "One."), text("b", "Two.")])
    page.server.blocks = page.server.blocks.slice(1)
    select(page, find(page, "One"))
    type(page, "x")
    await pause()
    expect(page.session.current().problems.get("a")).toEqual({
      kind: "conflict",
      theirs: null,
    })
    page.session.keepMine("a")
    await pause()
    expect(page.server.texts).toEqual(["xOne.", "Two."])
  })

  it("saves new text where it now stands when the block above it was removed", async () => {
    const page = open([text("a", "One."), panel("p"), text("b", "Two.")])
    const { state, view } = page.editor
    const row = state.schema.node("textRow", { id: "new-1" }, [
      state.schema.node("paragraph", null, [state.schema.text("Mine")]),
    ])
    view.dispatch(state.tr.insert(find(page, "Two.") - 2, row))
    page.server.remove("p")
    await pause()
    expect(page.server.texts).toEqual(["One.", "Mine", "Two."])
    expect(page.editor.state.doc.childCount).toBe(3)
    expect(page.session.isSettled).toBe(true)
  })

  it("keeps an edit of the removed block apart from new text below it", async () => {
    const page = open([
      text("a", "One."),
      text("r", "Answer.", { run_id: "run1" }),
    ])
    select(page, find(page, "Answer"))
    type(page, "x")
    select(page, page.editor.state.doc.content.size - 2)
    type(page, "Mine")
    page.server.remove("r")
    await pause()
    expect(page.server.texts).toEqual(["One.", "Mine"])
    expect(page.session.current().problems.get("r")).toEqual({
      kind: "conflict",
      theirs: null,
    })
  })

  it("shows a refusal of new text that the page cannot repair", async () => {
    const page = open([panel("p")])
    page.server.failWith = Array.from(
      { length: 9 },
      () =>
        new PageEditRefused(
          new ApiError(404, "not_found", "observation block not found"),
          0,
          undefined
        )
    )
    select(page, page.editor.state.doc.content.size - 2)
    type(page, "Below")
    await vi.advanceTimersByTimeAsync(60_000)
    expect([...page.session.current().problems.values()]).toMatchObject([
      { kind: "refused", text: "Observation block not found." },
    ])
    expect(page.server.calls).toEqual(["edit", "reload"])
  })

  function moveToTop(page: Page, id: string) {
    const tr = moveRow(page.editor.state, id, 0)
    if (tr !== null) page.editor.view.dispatch(tr)
  }

  it("saves a move again without a block that someone else removed", async () => {
    const page = open([panel("p"), text("b", "Two."), text("c", "Three.")])
    moveToTop(page, "c")
    page.server.remove("b")
    await pause()
    expect(page.server.layouts).toEqual([
      ["c", "p", "b"],
      ["c", "p"],
    ])
    expect(page.server.texts).toEqual(["Three.", "panel"])
    expect(page.session.isSettled).toBe(true)
  })

  it("saves a move and a change of text again without a removed block", async () => {
    const page = open([panel("p"), text("b", "Two."), text("c", "Three.")])
    moveToTop(page, "c")
    select(page, find(page, "Three"))
    type(page, "x")
    page.server.remove("b")
    await pause()
    expect(page.server.texts).toEqual(["xThree.", "panel"])
    expect(page.session.isSettled).toBe(true)
  })

  it("stops when the server keeps refusing a move", async () => {
    const page = open([panel("p"), text("c", "Three.")])
    const arrange = vi
      .spyOn(page.server.transport, "arrange")
      .mockRejectedValue(new ApiError(422, "invalid_block", "not this order"))
    moveToTop(page, "c")
    await vi.advanceTimersByTimeAsync(60_000)
    expect(arrange).toHaveBeenCalledTimes(1)
    expect(page.session.current().save).toMatchObject({
      kind: "failed",
      triesAgain: false,
    })
  })

  it("follows blocks that others add, move, resize and remove", () => {
    const page = open([text("a", "One."), panel("p"), text("b", "Two.")])
    select(page, find(page, "Two") + 2)
    page.session.receive(
      numbered([
        panel("p", { width: "half" }),
        text("b", "Two."),
        text("c", "New."),
      ])
    )
    const rows = page.editor.state.doc.children
    expect(rows.map((row) => [rowIdOf(row), widthOf(row)])).toEqual([
      ["p", "half"],
      ["b", "full"],
      ["c", "full"],
    ])
    expect(page.editor.state.selection.from).toBe(find(page, "Two") + 2)
    expect(page.session.isSettled).toBe(true)
  })
})

describe("removing more than text", () => {
  it("asks before a selection removes a panel", async () => {
    const page = open([text("a", "One."), panel("p"), text("b", "Two.")])
    select(page, find(page, "One") + 1, find(page, "Two") + 1)
    press(page, "Backspace")
    await page.session.flush()
    expect(page.asked).toEqual([["p"]])
    expect(page.server.requests).toEqual([])
  })
})
