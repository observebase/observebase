import type {
  ChangeSpec,
  EditorState,
  StateCommand,
  Transaction,
} from "@codemirror/state"

import type { CodeRange } from "./markdown-marks"

const itemStart =
  /^([ \t]*)(?:([-*+])|(\d{1,9})([.)]))([ \t]+)(\[[ xX]\][ \t]+)?/
const quoteStart = /^[ \t]*(?:>[ \t]?)+/
const indentation = /^[ \t]*/

type Target = { state: EditorState; dispatch: (tr: Transaction) => void }

function edit(
  { state, dispatch }: Target,
  changes: ChangeSpec,
  anchor: number,
  head = anchor
): true {
  if (state.readOnly) return true
  dispatch(
    state.update({
      changes,
      selection: { anchor, head },
      scrollIntoView: true,
      userEvent: "input",
    })
  )
  return true
}

function newlineInCode(target: Target, code: CodeRange): boolean {
  const { state } = target
  const { from, to } = state.selection.main
  const line = state.doc.lineAt(from)
  const container = state
    .sliceDoc(state.doc.lineAt(code.from).from, code.from)
    .replace(/[^>\s]/g, " ")
  if (
    from === to &&
    !code.closed &&
    line.from === state.doc.lineAt(code.from).from
  ) {
    if (from !== line.to) return false
    return edit(
      target,
      { from, insert: `\n${container}\n${container}${code.fence}` },
      from + 1 + container.length
    )
  }
  if (from < code.code.from) return false
  const before = line.number > 1 ? state.doc.line(line.number - 1) : null
  const ends =
    from === to &&
    code.closed &&
    line.text.trim() === container.trim() &&
    before?.text.trim() === container.trim() &&
    before.from > code.code.from &&
    line.to === code.code.to
  if (ends) {
    const after = state.sliceDoc(line.to, code.to)
    return edit(
      target,
      { from: before.from - 1, to: code.to, insert: `${after}\n` },
      before.from - 1 + after.length + 1
    )
  }
  const outer = line.text.startsWith(container) ? container : ""
  const indent =
    outer + (indentation.exec(line.text.slice(outer.length))?.[0] ?? "")
  return edit(
    target,
    { from, to, insert: `\n${indent}` },
    from + 1 + indent.length
  )
}

type CodesOf = (state: EditorState) => readonly CodeRange[]

export function newline(codesOf: CodesOf) {
  const command: StateCommand = (target) => {
    const { state } = target
    const { from, to } = state.selection.main
    const code = codesOf(state).find(
      (each) => from >= each.from && to <= each.to
    )
    if (code !== undefined && from !== code.to && newlineInCode(target, code)) {
      return true
    }
    if (code !== undefined && !code.closed && newlineInCode(target, code)) {
      return true
    }
    const line = state.doc.lineAt(from)
    const item = itemStart.exec(line.text)
    const prefix = item?.[0] ?? quoteStart.exec(line.text)?.[0] ?? ""
    if (
      prefix === "" ||
      code !== undefined ||
      from < line.from + prefix.length
    ) {
      return edit(target, { from, to, insert: "\n" }, from + 1)
    }
    if (from === to && line.text.trim() === prefix.trim()) {
      const above = line.number > 1 ? state.doc.line(line.number - 1).text : ""
      const gap = above.trim() === "" ? "" : "\n"
      return edit(
        target,
        { from: line.from, to: line.to, insert: gap },
        line.from + gap.length
      )
    }
    const [, indent = "", bullet, number, delimiter = "", space = " ", task] =
      item ?? []
    const next =
      item === null
        ? prefix
        : `${indent}${bullet ?? `${Number(number) + 1}${delimiter}`}${space}${task === undefined ? "" : "[ ] "}`
    return edit(
      target,
      { from, to, insert: `\n${next}` },
      from + 1 + next.length
    )
  }
  return command
}

export function leaveCode(codesOf: CodesOf): StateCommand {
  return (target) => {
    const { doc, selection } = target.state
    const { from, to } = selection.main
    const code = codesOf(target.state).at(-1)
    if (from !== to || code?.closed !== true || code.to !== doc.length) {
      return false
    }
    if (from < doc.lineAt(code.code.to).from) return false
    return edit(target, { from: code.to, insert: "\n" }, code.to + 1)
  }
}

export const indentItem: StateCommand = (target) => {
  const { state } = target
  const { head } = state.selection.main
  const line = state.doc.lineAt(head)
  const item = itemStart.exec(line.text)
  const above = line.number > 1 ? state.doc.line(line.number - 1).text : ""
  const parent = itemStart.exec(above)
  if (item === null || parent === null) return false
  const own = (item[1] ?? "").length
  const [, indent = "", bullet, number = "", delimiter = "", space = ""] =
    parent
  const inside =
    indent.length + (bullet ?? number + delimiter).length + space.length
  const by = inside - own
  if (by <= 0) return false
  return edit(target, { from: line.from, insert: " ".repeat(by) }, head + by)
}

export const outdentItem: StateCommand = (target) => {
  const { state } = target
  const { head } = state.selection.main
  const line = state.doc.lineAt(head)
  const own = itemStart.exec(line.text)?.[1] ?? ""
  if (own === "") return false
  let to = 0
  for (let at = line.number - 1; at >= 1; at -= 1) {
    const indent = itemStart.exec(state.doc.line(at).text)?.[1]
    if (indent === undefined) break
    if (indent.length < own.length) {
      to = indent.length
      break
    }
  }
  const by = own.length - to
  return edit(
    target,
    { from: line.from, to: line.from + by },
    Math.max(line.from, head - by)
  )
}

function endsWithMark(text: string, mark: string): boolean {
  if (!text.endsWith(mark)) return false
  if (mark !== "*") return true
  const stars = /\**$/.exec(text)?.[0].length ?? 0
  return stars % 2 === 1
}

function startsWithMark(text: string, mark: string): boolean {
  if (!text.startsWith(mark)) return false
  if (mark !== "*") return true
  const stars = /^\**/.exec(text)?.[0].length ?? 0
  return stars % 2 === 1
}

export function toggleMark(mark: "**" | "*" | "`" | "~~"): StateCommand {
  return (target) => {
    const { state } = target
    const range = state.selection.main
    const selected = state.sliceDoc(range.from, range.to)
    const from = range.from + (selected.length - selected.trimStart().length)
    const to = Math.max(
      from,
      range.to - (selected.length - selected.trimEnd().length)
    )
    const { length } = mark
    const wrapped =
      endsWithMark(state.sliceDoc(0, from), mark) &&
      startsWithMark(state.sliceDoc(to), mark)
    if (wrapped) {
      return edit(
        target,
        [
          { from: from - length, to: from },
          { from: to, to: to + length },
        ],
        from - length,
        to - length
      )
    }
    if (from === to && startsWithMark(state.sliceDoc(to), mark)) {
      return edit(target, [], to + length)
    }
    return edit(
      target,
      [
        { from, insert: mark },
        { from: to, insert: mark },
      ],
      from + length,
      to + length
    )
  }
}

const address = /^https?:\/\/\S+$/

function insideCode(state: EditorState, codes: readonly CodeRange[]): boolean {
  const { from, to } = state.selection.main
  if (codes.some((code) => from >= code.from && to <= code.to)) return true
  const before = state.sliceDoc(state.doc.lineAt(from).from, from)
  return before.split("`").length % 2 === 0
}

export function linkOver(
  target: Target,
  pasted: string,
  codes: readonly CodeRange[]
): boolean {
  const { from, to } = target.state.selection.main
  const words = target.state.sliceDoc(from, to)
  const url = pasted.trim()
  if (words.trim() === "" || words.includes("\n") || address.test(words))
    return false
  if (!address.test(url) || insideCode(target.state, codes)) return false
  const insert = `[${words}](${url})`
  return edit(target, { from, to, insert }, from + insert.length)
}
