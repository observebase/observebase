import { getSchema, Mark as MarkExtension } from "@tiptap/core"
import {
  Fragment,
  type MarkType,
  type Node,
  type Schema,
} from "@tiptap/pm/model"

import { sequenceDiff, type DiffStep } from "@/lib/sequence-diff"

import { ObjectRow, PageDocument, RawMarkdown, TextRow } from "./page-schema"
import { splitText } from "./source"
import { textExtensions } from "./text-extensions"

export type TextPart =
  | { kind: "same" | "added" | "removed"; markdown: string }
  | { kind: "changed"; piece: Node }

const Added = MarkExtension.create({
  name: "added",
  renderHTML: () => ["ins", 0],
})

const Removed = MarkExtension.create({
  name: "removed",
  renderHTML: () => ["del", 0],
})

export const textDiffSchema: Schema = getSchema([
  PageDocument,
  TextRow,
  ObjectRow,
  RawMarkdown,
  ...textExtensions,
  Added,
  Removed,
])

const leastShared = 0.3

type Piece = { markdown: string; node: Node | null }

type Word = { text: string; node: Node }

function piecesOf(markdown: string): Piece[] {
  return splitText(markdown).pieces.map(({ source, node }) => ({
    markdown: source,
    node: node === null ? null : textDiffSchema.nodeFromJSON(node),
  }))
}

function markOf(kind: "add" | "del"): MarkType {
  const type = textDiffSchema.marks[kind === "add" ? "added" : "removed"]
  if (type === undefined) throw new Error("The schema has no diff marks")
  return type
}

function wordsOf(line: Node): Word[] {
  return line.children.flatMap((node) =>
    node.isText
      ? (node.text?.match(/\s+|[^\s]+/g) ?? []).map((text) => ({
          text,
          node: textDiffSchema.text(text, node.marks),
        }))
      : [{ text: "", node }]
  )
}

function isSameWord(a: Word, b: Word): boolean {
  return a.text === b.text && a.node.eq(b.node)
}

function marked(node: Node, type: MarkType): Node {
  if (node.isInline) return node.mark(type.create().addToSet(node.marks))
  return node.copy(
    Fragment.from(node.children.map((each) => marked(each, type)))
  )
}

function mergedLine(before: Node, after: Node): Node | null {
  const steps = sequenceDiff(wordsOf(before), wordsOf(after), isSameWord)
  const letters = (kinds: string) =>
    steps
      .filter(({ kind }) => kinds.includes(kind))
      .reduce((total, { item }) => total + item.text.trim().length, 0)
  const longest = Math.max(letters("same del"), letters("same add"))
  if (longest > 0 && letters("same") / longest < leastShared) return null
  return after.copy(
    Fragment.from(
      steps.map(({ kind, item }) =>
        kind === "same" ? item.node : marked(item.node, markOf(kind))
      )
    )
  )
}

function merged(before: Node, after: Node): Node | null {
  if (before.type !== after.type) return null
  if (before.type.name === "codeBlock" || before.isLeaf) return null
  if (before.isTextblock) return mergedLine(before, after)
  const children = pairedSteps(
    before.children,
    after.children,
    (a, b) => a.eq(b),
    merged
  ).map((step): Node => {
    if (step.kind === "same" || step.kind === "changed") return step.item
    return marked(step.item, markOf(step.kind))
  })
  return after.copy(Fragment.from(children))
}

type Paired<T, M> = DiffStep<T> | { kind: "changed"; item: M }

function pairedSteps<T, M>(
  before: readonly T[],
  after: readonly T[],
  same: (a: T, b: T) => boolean,
  merge: (a: T, b: T) => M | null
): Paired<T, M>[] {
  const paired: Paired<T, M>[] = []
  let gone: T[] = []
  let fresh: T[] = []
  const settle = () => {
    const added = [...fresh]
    const addFirst = (count: number) =>
      added
        .splice(0, count)
        .forEach((item) => paired.push({ kind: "add", item }))
    for (const item of gone) {
      const at = added.findIndex((each) => merge(item, each) !== null)
      const partner = added[at]
      const both = partner === undefined ? null : merge(item, partner)
      if (both === null) paired.push({ kind: "del", item })
      else {
        addFirst(at)
        added.shift()
        paired.push({ kind: "changed", item: both })
      }
    }
    addFirst(added.length)
    gone = []
    fresh = []
  }
  for (const step of sequenceDiff(before, after, same)) {
    if (step.kind === "del") gone.push(step.item)
    else if (step.kind === "add") fresh.push(step.item)
    else {
      settle()
      paired.push(step)
    }
  }
  settle()
  return paired
}

const partKinds = { same: "same", add: "added", del: "removed" } as const

export function textDiff(before: string, after: string): TextPart[] {
  return pairedSteps(
    piecesOf(before),
    piecesOf(after),
    (a, b) => a.markdown.trim() === b.markdown.trim(),
    (a, b) =>
      a.node === null || b.node === null ? null : merged(a.node, b.node)
  ).map((step): TextPart =>
    step.kind === "changed"
      ? { kind: "changed", piece: step.item }
      : { kind: partKinds[step.kind], markdown: step.item.markdown }
  )
}
