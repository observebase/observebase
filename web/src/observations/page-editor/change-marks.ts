import { Extension } from "@tiptap/core"
import { DOMSerializer, Fragment, type Node } from "@tiptap/pm/model"
import { Plugin, PluginKey, type EditorState } from "@tiptap/pm/state"
import { Decoration, DecorationSet, type EditorView } from "@tiptap/pm/view"

import { findRow } from "./page-commands"
import { splitText } from "./source"
import { textDiff, textDiffSchema, type TextPart } from "./text-diff"

export type RowChange =
  | { kind: "suggestion"; id: string; now: string; wanted: string }
  | { kind: "agent-edit"; now: string; before: string }

export type RowChanges = ReadonlyMap<string, RowChange>

type Place = { from: number; to: number; isPiece: boolean }

type Addition = { at: number; nodes: readonly Node[]; isInline: boolean }

type PlacedChange = { gone: Place[]; added: Addition[] }

const markNames = { added: "added", removed: "removed" } as const

function has(node: Node, name: keyof typeof markNames): boolean {
  return node.marks.some(({ type }) => type.name === markNames[name])
}

function isAll(node: Node, name: keyof typeof markNames): boolean {
  if (node.isInline) return has(node, name)
  return node.childCount > 0 && node.children.every((each) => isAll(each, name))
}

function plain(node: Node): Node {
  if (node.isInline) {
    return node.mark(
      node.marks.filter(({ type }) => type.name !== markNames.added)
    )
  }
  return node.copy(Fragment.from(node.children.map(plain)))
}

function walk(node: Node, start: number, found: PlacedChange): number {
  let at = start + 1
  for (const child of node.children) {
    if (isAll(child, "added")) {
      const last = found.added.at(-1)
      if (child.isInline && last?.isInline === true && last.at === at) {
        found.added[found.added.length - 1] = {
          ...last,
          nodes: [...last.nodes, plain(child)],
        }
      } else {
        found.added.push({
          at,
          nodes: [plain(child)],
          isInline: child.isInline,
        })
      }
      continue
    }
    if (isAll(child, "removed")) {
      const inside = child.isInline ? 0 : 1
      found.gone.push({
        from: at + inside,
        to: at + child.nodeSize - inside,
        isPiece: false,
      })
      at += child.nodeSize
    } else if (child.isLeaf || child.isText) at += child.nodeSize
    else at = walk(child, at, found)
  }
  return at + 1
}

function nodesOf(markdown: string): Node[] {
  return splitText(markdown).pieces.map(({ source, node }) =>
    node === null
      ? textDiffSchema.node("codeBlock", null, textDiffSchema.text(source))
      : textDiffSchema.nodeFromJSON(node)
  )
}

function placedInside(
  part: Extract<TextPart, { kind: "changed" }>,
  piece: Node,
  at: number
): PlacedChange | null {
  if (piece.type.name === "table") return null
  const inside: PlacedChange = { gone: [], added: [] }
  const end = walk(part.piece, at, inside)
  const isMarked = inside.gone.length + inside.added.length > 0
  return isMarked && end === at + piece.nodeSize ? inside : null
}

function placeChange(
  row: Node,
  pos: number,
  now: string,
  wanted: string
): PlacedChange | null {
  const pieces = nodesOf(now)
  const isUnedited =
    row.childCount >= pieces.length &&
    row.children.every((piece, index) => {
      const saved = pieces[index]
      if (saved === undefined) return piece.content.size === 0
      return (
        piece.type.name === "rawMarkdown" ||
        (piece.type.name === saved.type.name &&
          piece.textContent === saved.textContent &&
          piece.nodeSize === saved.nodeSize)
      )
    })
  if (!isUnedited) return null
  const wantedPieces = nodesOf(wanted)
  const placed: PlacedChange = { gone: [], added: [] }
  let at = pos + 1
  let index = 0
  let wantedIndex = 0
  for (const part of textDiff(now, wanted)) {
    const fresh = part.kind === "removed" ? [] : [wantedPieces[wantedIndex]]
    if (part.kind !== "removed") wantedIndex += 1
    const nodes = fresh.filter((node) => node !== undefined)
    if (part.kind === "added") {
      placed.added.push({ at, nodes, isInline: false })
      continue
    }
    const piece = row.maybeChild(index)
    if (piece === null) return null
    index += 1
    const inside =
      part.kind === "changed" ? placedInside(part, piece, at) : null
    if (inside !== null) {
      placed.gone.push(...inside.gone)
      placed.added.push(...inside.added)
    } else if (part.kind !== "same") {
      placed.gone.push({ from: at, to: at + piece.nodeSize, isPiece: true })
      if (part.kind === "changed") {
        placed.added.push({ at: at + piece.nodeSize, nodes, isInline: false })
      }
    }
    at += piece.nodeSize
  }
  return placed
}

const agentWordsClass =
  "bg-primary-container text-on-primary-container underline decoration-dotted underline-offset-2"
const goneClass = "bg-diff-del text-diff-del-foreground line-through"
const addedClass =
  "bg-diff-add text-diff-add-foreground underline underline-offset-2"

function decorationsFor(
  row: Node,
  pos: number,
  change: RowChange
): Decoration[] {
  const other = change.kind === "suggestion" ? change.wanted : change.before
  const placed = placeChange(row, pos, change.now, other)
  if (placed === null) return []
  const isSuggestion = change.kind === "suggestion"
  const attributes = isSuggestion
    ? { nodeName: "del", class: goneClass, "data-suggestion": change.id }
    : { class: agentWordsClass, "data-agent-edit": "" }
  const gone = placed.gone.map(({ from, to, isPiece }) =>
    isPiece
      ? Decoration.node(from, to, attributes)
      : Decoration.inline(from, to, attributes)
  )
  if (!isSuggestion) return gone
  const added = placed.added.map(({ at, nodes, isInline }) =>
    Decoration.widget(
      at,
      () => {
        const mark = document.createElement("ins")
        mark.className = isInline ? addedClass : `${addedClass} block`
        mark.dataset.suggestion = change.id
        mark.contentEditable = "false"
        mark.append(
          DOMSerializer.fromSchema(textDiffSchema).serializeFragment(
            Fragment.from(nodes)
          )
        )
        return mark
      },
      {
        side: 1,
        ignoreSelection: true,
        key: `${change.id}:${at}:${nodes.map(String).join()}`,
      }
    )
  )
  return [...gone, ...added]
}

function sameChange(a: RowChange | undefined, b: RowChange): boolean {
  return JSON.stringify(a) === JSON.stringify(b)
}

type Drawn = { row: Node; pos: number; change: RowChange; marks: Decoration[] }

type State = {
  changes: RowChanges
  drawn: Map<string, Drawn>
  set: DecorationSet
}

const changeMarks = new PluginKey<State>("changeMarks")

function draw(
  { doc }: EditorState,
  changes: RowChanges,
  before: Map<string, Drawn>
): State {
  const drawn = new Map<string, Drawn>()
  for (const [rowId, change] of changes) {
    const found = findRow(doc, rowId)
    if (found === null) continue
    const { row, pos } = found
    const known = before.get(rowId)
    drawn.set(
      rowId,
      known?.row === row &&
        known.pos === pos &&
        sameChange(known.change, change)
        ? known
        : { row, pos, change, marks: decorationsFor(row, pos, change) }
    )
  }
  return {
    changes,
    drawn,
    set: DecorationSet.create(
      doc,
      [...drawn.values()].flatMap(({ marks }) => marks)
    ),
  }
}

export const ChangeMarks = Extension.create({
  name: "changeMarks",
  addProseMirrorPlugins: () => [
    new Plugin<State>({
      key: changeMarks,
      state: {
        init: () => ({
          changes: new Map(),
          drawn: new Map(),
          set: DecorationSet.empty,
        }),
        apply: (tr, value, _before, state) => {
          // eslint-disable-next-line @typescript-eslint/no-unsafe-assignment -- ProseMirror types a transaction's metadata as any
          const changes: RowChanges | undefined = tr.getMeta(changeMarks)
          if (changes === undefined && !tr.docChanged) return value
          return draw(state, changes ?? value.changes, value.drawn)
        },
      },
      props: {
        decorations: (state) => changeMarks.getState(state)?.set ?? null,
      },
    }),
  ],
})

export function showChanges(view: EditorView, changes: RowChanges) {
  view.dispatch(
    view.state.tr.setMeta(changeMarks, changes).setMeta("addToHistory", false)
  )
}
