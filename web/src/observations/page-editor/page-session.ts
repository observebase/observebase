import type { Editor } from "@tiptap/core"
import type { Node } from "@tiptap/pm/model"
import { EditorState, TextSelection, type Transaction } from "@tiptap/pm/state"

import { ApiError, NetworkError, problemText, sentence } from "@/api/errors"
import type { components } from "@/api/schema.gen"

import { PageEditRefused } from "../errors"
import type { Block } from "../queries"
import {
  findRow,
  needsLineBelow,
  newRowId,
  removeRow,
  rowOfSelection,
} from "./page-commands"
import {
  editsFor,
  type EditBody,
  type PageEdits,
  type SavedRow,
} from "./page-edits"
import { mergedText, replaceChangedPieces } from "./merge-text"
import { allowRemoval } from "./page-guards"
import {
  heightOf,
  holdsText,
  isTextRow,
  markdownOf,
  PageText,
  rowIdOf,
  widthOf,
} from "./page-rows"

export type PageTransport = {
  edit: (body: EditBody) => Promise<components["schemas"]["EditedObservation"]>
  arrange: (
    body: components["schemas"]["ObservationLayoutRequest"]
  ) => Promise<unknown>
  bringBack: (blockId: string) => Promise<Block>
  reload: () => Promise<readonly Block[]>
}

export type RowProblem =
  | { kind: "conflict"; theirs: Block | null }
  | { kind: "refused"; text: string; markdown: string }

type SaveState =
  | { kind: "saved" }
  | { kind: "unsaved" }
  | { kind: "saving" }
  | { kind: "failed"; text: string; triesAgain: boolean }

export type PageView = {
  save: SaveState
  problems: ReadonlyMap<string, RowProblem>
  blocks: ReadonlyMap<string, Block>
}

const pauseMs = 800
const longestWaitMs = 5_000
const retryMs = [2_000, 5_000, 15_000]
const longestRetryMs = 30_000

const cameBackText =
  "Someone changed a block that you removed, so it is back on the page"

function inOrder(blocks: readonly Block[]): Block[] {
  return blocks.toSorted((a, b) => a.position - b.position)
}

function savedRowOf(block: Block): SavedRow {
  return {
    blockId: block.id,
    version: block.version,
    markdown: holdsText(block) ? markdownOf(block) : null,
    width: block.width,
    height: block.height,
  }
}

function mayPassLater(error: unknown): boolean {
  return (
    error instanceof NetworkError ||
    !(error instanceof ApiError) ||
    error.status === 429 ||
    error.status >= 500
  )
}

function namesMissingBlock({ changes }: PageEdits, error: unknown): boolean {
  if (error instanceof PageEditRefused) {
    const change = changes[error.change]
    return (
      error.status === 404 &&
      change?.action === "add" &&
      change.after !== undefined
    )
  }
  return error instanceof ApiError && error.code === "invalid_block"
}

function quiet(tr: Transaction): Transaction {
  return tr.setMeta("addToHistory", false)
}

type Caret = { rowId: string; offset: number }

function caretIn(tr: Transaction): Caret | null {
  const { $head } = tr.selection
  if ($head.depth === 0) return null
  return {
    rowId: rowIdOf($head.node(1)),
    offset: $head.pos - $head.before(1),
  }
}

function putCaret(tr: Transaction, { rowId, offset }: Caret) {
  const found = findRow(tr.doc, rowId)
  if (found === null) return
  const at = found.pos + Math.min(offset, found.row.nodeSize - 1)
  tr.setSelection(TextSelection.near(tr.doc.resolve(at), -1))
}

export class PageSession {
  private readonly text: PageText
  private readonly saved = new Map<string, SavedRow>()
  private readonly removed = new Map<string, string>()
  private readonly rowOfBlock = new Map<string, string>()
  private savedOrder: string[] = []
  private view: PageView = {
    save: { kind: "saved" },
    problems: new Map(),
    blocks: new Map(),
  }
  private readonly listeners = new Set<() => void>()
  private timer: ReturnType<typeof setTimeout> | null = null
  private waitingSince: number | null = null
  private running: Promise<void> | null = null
  private latest: readonly Block[] | null = null
  private failures = 0
  private unsure = false

  readonly editor: Editor
  private readonly transport: PageTransport
  private readonly notify: (text: string) => void

  constructor(
    editor: Editor,
    transport: PageTransport,
    blocks: readonly Block[],
    notify: (text: string) => void
  ) {
    this.editor = editor
    this.transport = transport
    this.notify = notify
    this.text = new PageText(editor.schema)
    const sorted = inOrder(blocks)
    const rows = sorted.map((block) => {
      this.remember(block.id, block)
      return this.text.rowFor(block, block.id)
    })
    this.savedOrder = sorted.map((block) => block.id)
    if (needsLineBelow(rows.at(-1) ?? null)) {
      rows.push(this.text.blankRow(newRowId()))
    }
    editor.view.updateState(
      EditorState.create({
        doc: editor.schema.node("doc", null, rows),
        plugins: editor.state.plugins,
      })
    )
    editor.on("transaction", ({ transaction }) => {
      if (transaction.getMeta("addToHistory") === false) return
      if (transaction.docChanged) this.saveAfterTyping()
      else if (
        transaction.selectionSet &&
        this.view.save.kind === "saved" &&
        this.pending(false) !== null
      ) {
        this.saveAfterTyping()
      }
    })
  }

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }

  readonly current = (): PageView => this.view

  get isSettled(): boolean {
    return this.view.save.kind === "saved" && this.view.problems.size === 0
  }

  unsavedText(): string {
    return this.editor.state.doc.children
      .filter(isTextRow)
      .flatMap((row) => {
        const markdown = this.text.markdownOf(row)
        const saved = this.saved.get(rowIdOf(row))?.markdown ?? ""
        return markdown.trim() === "" || markdown === saved ? [] : [markdown]
      })
      .join("\n\n")
  }

  blockOf(rowId: string): Block | undefined {
    return this.view.blocks.get(rowId)
  }

  rowIdFor(blockId: string): string {
    return this.rowOfBlock.get(blockId) ?? blockId
  }

  receive(blocks: readonly Block[]) {
    if (this.running === null) this.takeRemote(blocks)
    else this.latest = blocks
  }

  async flush(): Promise<void> {
    await this.start(true)
  }

  async positionAfter(rowId: string | null): Promise<number> {
    await this.flush()
    if (rowId === null) return 0
    const rows = this.editor.state.doc.children.map(rowIdOf)
    const above = rows.slice(0, rows.indexOf(rowId) + 1)
    return above.filter((id) => this.saved.has(id)).length
  }

  keepMine(rowId: string) {
    const problem = this.view.problems.get(rowId)
    if (problem?.kind !== "conflict") return
    if (problem.theirs !== null) this.remember(rowId, problem.theirs)
    this.setProblem(rowId, null)
    this.saveIn(0)
  }

  useTheirs(rowId: string) {
    const problem = this.view.problems.get(rowId)
    if (problem?.kind !== "conflict") return
    this.setProblem(rowId, null)
    const { state, view } = this.editor
    const { theirs } = problem
    if (theirs === null) {
      const tr = removeRow(state, rowId)
      if (tr !== null) view.dispatch(allowRemoval(tr))
      return
    }
    this.remember(rowId, theirs)
    const found = findRow(state.doc, rowId)
    if (found === null) return
    view.dispatch(
      state.tr.replaceWith(
        found.pos,
        found.pos + found.row.nodeSize,
        this.text.rowFor(theirs, rowId)
      )
    )
  }

  replaceSource(rowId: string, pos: number, markdown: string) {
    const { state, view } = this.editor
    const node = state.doc.nodeAt(pos)
    if (node === null) return
    const pieces = this.text.piecesFor(
      rowId,
      markdown,
      node.attrs.agent !== false
    )
    const nodes =
      pieces.length === 0 ? [state.schema.node("paragraph")] : pieces
    view.dispatch(state.tr.replaceWith(pos, pos + node.nodeSize, nodes))
  }

  dispose() {
    this.clearTimer()
    this.listeners.clear()
    this.editor.destroy()
  }

  private show(patch: Partial<PageView>) {
    this.view = { ...this.view, ...patch }
    for (const listener of this.listeners) listener()
  }

  private setProblem(rowId: string, problem: RowProblem | null) {
    const problems = new Map(this.view.problems)
    if (problem === null) problems.delete(rowId)
    else problems.set(rowId, problem)
    this.show({ problems })
  }

  private remember(rowId: string, block: Block) {
    this.saved.set(rowId, savedRowOf(block))
    this.rowOfBlock.set(block.id, rowId)
    this.removed.delete(rowId)
    this.show({ blocks: new Map(this.view.blocks).set(rowId, block) })
  }

  private forget(rowId: string) {
    const row = this.saved.get(rowId)
    if (row !== undefined) this.removed.set(rowId, row.blockId)
    this.saved.delete(rowId)
    this.savedOrder = this.savedOrder.filter((id) => id !== rowId)
  }

  private clearTimer() {
    if (this.timer !== null) clearTimeout(this.timer)
    this.timer = null
  }

  private saveAfterTyping() {
    const now = Date.now()
    this.waitingSince ??= now
    const longest = Math.max(0, this.waitingSince + longestWaitMs - now)
    this.saveIn(Math.min(pauseMs, longest))
  }

  private saveIn(wait: number) {
    this.clearTimer()
    this.timer = setTimeout(() => {
      this.timer = null
      void this.start(false)
    }, wait)
    if (this.running === null && this.view.save.kind === "saved") {
      this.show({ save: { kind: "unsaved" } })
    }
  }

  private async start(leaving: boolean): Promise<void> {
    while (this.running !== null) await this.running
    this.clearTimer()
    this.waitingSince = null
    this.running = this.save(leaving)
    await this.running
    this.running = null
    const latest = this.latest
    this.latest = null
    if (latest !== null) this.takeRemote(latest)
  }

  private async save(leaving: boolean): Promise<void> {
    try {
      if (this.unsure) {
        await this.reload()
        this.unsure = false
      }
      await this.returnRemoved()
      this.dropOldProblems()
      let edits = this.pending(leaving)
      while (edits !== null) {
        this.show({ save: { kind: "saving" } })
        await this.send(edits)
        if (this.timer !== null) break
        edits = this.pending(leaving)
      }
      this.failures = 0
      this.show({ save: { kind: this.timer === null ? "saved" : "unsaved" } })
    } catch (error) {
      const triesAgain = mayPassLater(error)
      this.show({
        save: { kind: "failed", text: problemText(error), triesAgain },
      })
      if (!triesAgain) return
      this.unsure = true
      const wait = retryMs[this.failures] ?? longestRetryMs
      this.failures += 1
      this.saveIn(wait)
    }
  }

  private pending(leaving: boolean): PageEdits | null {
    const { state } = this.editor
    const { problems } = this.view
    const edits = editsFor({
      doc: state.doc,
      saved: { rows: this.saved, order: this.savedOrder },
      textOf: (row) => this.text.markdownOf(row),
      typingIn: leaving ? null : rowOfSelection(state),
      isHeld: (rowId, markdown) => {
        const problem = problems.get(rowId)
        if (problem === undefined) return false
        return problem.kind === "conflict" || problem.markdown === markdown
      },
      mayRemove: problems.size === 0,
    })
    return edits.changes.length === 0 && edits.layout === null ? null : edits
  }

  private async reload(): Promise<readonly Block[]> {
    const blocks = await this.transport.reload()
    this.latest = null
    this.takeRemote(blocks)
    return blocks
  }

  private async findsRemovedBlocks(): Promise<boolean> {
    const known = [...this.saved.values()].map(({ blockId }) => blockId)
    const now = new Set((await this.reload()).map(({ id }) => id))
    return known.some((blockId) => !now.has(blockId))
  }

  private async send(edits: PageEdits): Promise<void> {
    const { changes, layout } = edits
    try {
      if (changes.length === 0) {
        await this.transport.arrange({ blocks: layout ?? [] })
        this.accept(edits, [], {})
        return
      }
      const { blocks, ids } = await this.transport.edit({
        changes,
        ...(layout === null ? {} : { layout }),
      })
      this.accept(edits, blocks, ids)
    } catch (error) {
      if (
        namesMissingBlock(edits, error) &&
        (await this.findsRemovedBlocks())
      ) {
        return
      }
      if (!(error instanceof PageEditRefused)) throw error
      this.hold(edits, error)
    }
  }

  private accept(
    { changes, changedRows, texts, layout, order }: PageEdits,
    blocks: readonly Block[],
    ids: Readonly<Record<string, string>>
  ) {
    const byId = new Map(blocks.map((block) => [block.id, block]))
    for (const { rowId, markdown } of texts) {
      const blockId = this.saved.get(rowId)?.blockId ?? ids[rowId]
      const block = blockId === undefined ? undefined : byId.get(blockId)
      if (block === undefined) continue
      this.remember(rowId, block)
      this.saved.set(rowId, { ...savedRowOf(block), markdown })
      if (this.view.problems.has(rowId)) this.setProblem(rowId, null)
    }
    changes.forEach((change, index) => {
      const rowId = changedRows[index]
      if (change.action === "remove" && rowId !== undefined) this.forget(rowId)
    })
    if (layout !== null) {
      layout.forEach((item, index) => {
        const rowId = order[index]
        const row = rowId === undefined ? undefined : this.saved.get(rowId)
        if (rowId === undefined || row === undefined) return
        this.saved.set(rowId, {
          ...row,
          width: item.width ?? row.width,
          height: item.height === undefined ? row.height : item.height,
        })
      })
    }
    const next = [...order]
    const placed = new Set(order)
    this.savedOrder.forEach((rowId, index) => {
      if (placed.has(rowId)) return
      placed.add(rowId)
      const above = this.savedOrder[index - 1]
      next.splice(above === undefined ? 0 : next.indexOf(above) + 1, 0, rowId)
    })
    this.savedOrder = next
    this.latest = null
  }

  private hold(edits: PageEdits, error: PageEditRefused) {
    const change = edits.changes[error.change]
    const rowId = edits.changedRows[error.change]
    if (change === undefined || rowId === undefined) throw error
    const theirs = error.current
    if (change.action === "remove") {
      if (error.status === 404) this.forget(rowId)
      else this.putBack(rowId, theirs, theirs ? cameBackText : error.message)
      return
    }
    const markdown = String(change.body.markdown)
    if (theirs !== undefined) {
      if (holdsText(theirs) && markdownOf(theirs) === markdown) {
        this.remember(rowId, theirs)
      } else if (!this.mergeTheirs(rowId, theirs)) {
        this.setProblem(rowId, { kind: "conflict", theirs })
      }
    } else if (error.status === 404 && change.action === "update") {
      this.forget(rowId)
      this.removed.delete(rowId)
      this.setProblem(rowId, { kind: "conflict", theirs: null })
    } else {
      this.setProblem(rowId, {
        kind: "refused",
        text: sentence(error.message),
        markdown,
      })
    }
  }

  private mergeTheirs(rowId: string, theirs: Block): boolean {
    const { state, view } = this.editor
    const saved = this.saved.get(rowId)
    const found = findRow(state.doc, rowId)
    if (saved === undefined || saved.markdown === null) return false
    if (found === null || !holdsText(theirs)) return false
    const markdown = mergedText(
      saved.markdown,
      this.text.markdownOf(found.row),
      markdownOf(theirs)
    )
    if (markdown === null) return false
    const merged = this.text.rowFor(
      { ...theirs, body: { ...theirs.body, markdown } },
      rowId
    )
    this.remember(rowId, theirs)
    const tr = state.tr
    replaceChangedPieces(tr, found, merged)
    this.takeSizes(tr, found.row, saved, theirs)
    view.dispatch(quiet(tr))
    return true
  }

  private putBack(rowId: string, theirs: Block | undefined, text: string) {
    const block = theirs ?? this.view.blocks.get(rowId)
    if (block === undefined) return
    this.remember(rowId, block)
    const tr = this.editor.state.tr
    this.insertAfterSaved(tr, rowId, this.text.rowFor(block, rowId))
    this.editor.view.dispatch(quiet(tr))
    this.notify(sentence(text))
  }

  private insertAfterSaved(tr: Transaction, rowId: string, row: Node) {
    const above = this.savedOrder
      .slice(0, this.savedOrder.indexOf(rowId))
      .toReversed()
      .map((id) => findRow(tr.doc, id))
      .find((found) => found !== null)
    tr.insert(above ? above.pos + above.row.nodeSize : 0, row)
  }

  private dropOldProblems() {
    for (const rowId of this.view.problems.keys()) {
      if (findRow(this.editor.state.doc, rowId) === null) {
        this.setProblem(rowId, null)
      }
    }
  }

  private async returnRemoved(): Promise<void> {
    for (const row of this.editor.state.doc.children) {
      const rowId = rowIdOf(row)
      const blockId = this.removed.get(rowId)
      if (blockId === undefined || this.saved.has(rowId)) continue
      try {
        const block = await this.transport.bringBack(blockId)
        this.remember(rowId, block)
        this.savedOrder = this.savedOrder.toSpliced(block.position, 0, rowId)
      } catch (error) {
        if (mayPassLater(error)) throw error
        this.removed.delete(rowId)
        if (isTextRow(row)) continue
        const tr = removeRow(this.editor.state, rowId)
        if (tr !== null) this.editor.view.dispatch(quiet(tr))
        this.notify(problemText(error))
      }
    }
  }

  private isEdited(row: Node, saved: SavedRow): boolean {
    return (
      this.view.problems.has(rowIdOf(row)) ||
      (isTextRow(row) && this.text.markdownOf(row) !== saved.markdown)
    )
  }

  private takeRemote(blocks: readonly Block[]) {
    const remote = inOrder(blocks)
    const { state, view } = this.editor
    const tr = state.tr
    const here = state.doc.children.map(rowIdOf)
    const rowsHere = new Set(here)
    const keepsOwnOrder =
      this.savedOrder.filter((id) => rowsHere.has(id)).join() !==
      here.filter((id) => this.saved.has(id)).join()

    const onServer = new Set(remote.map((block) => block.id))
    for (const [rowId, saved] of [...this.saved]) {
      if (onServer.has(saved.blockId)) continue
      const found = findRow(tr.doc, rowId)
      const edited = found !== null && this.isEdited(found.row, saved)
      this.forget(rowId)
      if (found === null) continue
      if (edited) {
        this.removed.delete(rowId)
        this.setProblem(rowId, { kind: "conflict", theirs: null })
      } else tr.delete(found.pos, found.pos + found.row.nodeSize)
    }

    const added = new Set<string>()
    for (const block of remote) {
      const known = this.rowOfBlock.get(block.id)
      const rowId = known ?? this.ownCopyOf(tr.doc, block) ?? block.id
      const saved = this.saved.get(rowId)
      if (saved === undefined) {
        this.remember(rowId, block)
        if (findRow(tr.doc, rowId) === null) added.add(rowId)
      } else this.takeBlock(tr, rowId, saved, block)
    }

    this.savedOrder = remote.map((block) => this.rowIdFor(block.id))
    for (const rowId of this.savedOrder) {
      const block = this.view.blocks.get(rowId)
      if (!added.has(rowId) || block === undefined) continue
      this.insertAfterSaved(tr, rowId, this.text.rowFor(block, rowId))
    }
    if (!keepsOwnOrder) this.reorder(tr)
    if (tr.docChanged) view.dispatch(quiet(tr))
  }

  private ownCopyOf(doc: Node, block: Block): string | undefined {
    if (!holdsText(block)) return undefined
    const row = doc.children.find(
      (each) =>
        isTextRow(each) &&
        !this.saved.has(rowIdOf(each)) &&
        !this.removed.has(rowIdOf(each)) &&
        this.text.markdownOf(each) === markdownOf(block)
    )
    return row === undefined ? undefined : rowIdOf(row)
  }

  private takeBlock(
    tr: Transaction,
    rowId: string,
    saved: SavedRow,
    block: Block
  ) {
    if (block.version < saved.version) return
    const found = findRow(tr.doc, rowId)
    if (found === null) return
    const { row, pos } = found
    if (this.isEdited(row, saved)) return
    const isNew =
      block.version > saved.version &&
      (holdsText(block) ? markdownOf(block) !== saved.markdown : isTextRow(row))
    this.remember(rowId, block)
    if (isNew) {
      const typing = caretIn(tr)
      tr.replaceWith(pos, pos + row.nodeSize, this.text.rowFor(block, rowId))
      if (typing?.rowId === rowId) putCaret(tr, typing)
    }
    this.takeSizes(tr, row, saved, block)
  }

  private takeSizes(tr: Transaction, row: Node, saved: SavedRow, block: Block) {
    const found = findRow(tr.doc, rowIdOf(row))
    if (found === null) return
    const [width, height] = [widthOf(row), heightOf(row)]
    const sizes = {
      width: width === saved.width ? block.width : width,
      height: height === saved.height ? block.height : height,
    }
    if (
      widthOf(found.row) === sizes.width &&
      heightOf(found.row) === sizes.height
    ) {
      return
    }
    tr.setNodeMarkup(found.pos, null, { ...found.row.attrs, ...sizes })
  }

  private reorder(tr: Transaction) {
    const groups: { first: string; rows: string[] }[] = []
    const leading: string[] = []
    for (const id of tr.doc.children.map(rowIdOf)) {
      if (this.saved.has(id)) groups.push({ first: id, rows: [id] })
      else (groups.at(-1)?.rows ?? leading).push(id)
    }
    const wanted = [
      ...leading,
      ...groups
        .toSorted(
          (a, b) =>
            this.savedOrder.indexOf(a.first) - this.savedOrder.indexOf(b.first)
        )
        .flatMap(({ rows }) => rows),
    ]
    const typing = caretIn(tr)
    let moved = false
    let pos = 0
    for (const id of wanted) {
      const found = findRow(tr.doc, id)
      if (found === null) continue
      if (found.pos !== pos) {
        tr.delete(found.pos, found.pos + found.row.nodeSize)
        tr.insert(pos, found.row)
        moved = true
      }
      pos += found.row.nodeSize
    }
    if (moved && typing !== null) putCaret(tr, typing)
  }
}
