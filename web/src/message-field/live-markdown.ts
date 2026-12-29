import {
  EditorState,
  StateEffect,
  StateField,
  type Extension,
  type Range,
} from "@codemirror/state"
import {
  Decoration,
  EditorView,
  WidgetType,
  type DecorationSet,
} from "@codemirror/view"

import { coloredRanges } from "@/answers/code-colors"
import { markClass } from "@/conversation/token-mirror"
import type { Mark } from "@/conversation/tokens"

import {
  markdownMarks,
  type CodeRange,
  type LineLook,
  type MarkdownMark,
  type MarkdownMarks,
} from "./markdown-marks"

const indentStep = 1.4

class PrefixWidget extends WidgetType {
  readonly label: string
  readonly depth: number

  constructor(label: string, depth: number) {
    super()
    this.label = label
    this.depth = depth
  }

  eq(other: PrefixWidget) {
    return other.label === this.label && other.depth === this.depth
  }

  toDOM() {
    const mark = document.createElement("span")
    mark.className =
      "inline-block pr-[0.45em] text-right whitespace-nowrap text-muted-foreground"
    mark.style.width = `${this.depth * indentStep}em`
    mark.style.textIndent = "0"
    mark.textContent = this.label
    return mark
  }
}

const fenceClass =
  "bg-muted px-2! font-mono text-[0.72em] leading-[1.7] text-muted-foreground"

const lineClasses: Record<LineLook, string> = {
  code: "bg-muted px-2! font-mono text-[0.87em]",
  fence: `rounded-t-control ${fenceClass}`,
  "fence-end": `rounded-b-control ${fenceClass}`,
  quote: "border-l-2 pl-3! text-muted-foreground",
  heading: "font-semibold",
  table: "font-mono text-[0.87em]",
}

const headingSizes = ["text-[1.2em]", "text-[1.1em]"]

export const setMessageMarks = StateEffect.define<readonly Mark[]>()

const messageMarks = StateField.define<readonly Mark[]>({
  create: () => [],
  update(marks, transaction) {
    for (const effect of transaction.effects) {
      if (effect.is(setMessageMarks)) {
        return effect.value.filter(
          (mark) => mark.end <= transaction.newDoc.length
        )
      }
    }
    if (!transaction.docChanged) return marks
    return marks
      .map((mark) => ({
        ...mark,
        start: transaction.changes.mapPos(mark.start, 1),
        end: transaction.changes.mapPos(mark.end, -1),
      }))
      .filter((mark) => mark.start < mark.end)
  },
})

const parsed = StateField.define<MarkdownMarks>({
  create: (state) => markdownMarks(state.doc.toString()),
  update: (marks, transaction) =>
    transaction.docChanged
      ? markdownMarks(transaction.newDoc.toString())
      : marks,
})

export function codesOf(state: EditorState): readonly CodeRange[] {
  return state.field(parsed).codes
}

function caretInside(state: EditorState, range: { from: number; to: number }) {
  return state.selection.ranges.some(
    ({ from, to }) => to > range.from && from < range.to
  )
}

function decorationOf(
  state: EditorState,
  mark: MarkdownMark
): Range<Decoration> | null {
  switch (mark.kind) {
    case "words":
      return mark.from < mark.to
        ? Decoration.mark({ class: mark.className }).range(mark.from, mark.to)
        : null
    case "hidden":
      return caretInside(state, mark.shownInside)
        ? Decoration.mark({ class: "text-muted-foreground" }).range(
            mark.from,
            mark.to
          )
        : Decoration.replace({}).range(mark.from, mark.to)
    case "prefix":
      return Decoration.replace(
        mark.label === null
          ? {}
          : { widget: new PrefixWidget(mark.label, mark.depth) }
      ).range(mark.from, mark.to)
    case "item":
      return Decoration.line({
        attributes: {
          style: `padding-left: ${mark.depth * indentStep}em; text-indent: -${mark.depth * indentStep}em`,
        },
      }).range(mark.from)
    case "line":
      return Decoration.line({
        class:
          mark.look === "heading"
            ? `${lineClasses.heading} ${headingSizes[mark.level - 1] ?? ""}`
            : lineClasses[mark.look],
      }).range(mark.from)
  }
}

function codeColors(state: EditorState): Range<Decoration>[] {
  return codesOf(state).flatMap(({ language, code }) =>
    coloredRanges(state.sliceDoc(code.from, code.to), language).map(
      ({ from, to, className }) =>
        Decoration.mark({ class: className }).range(
          code.from + from,
          code.from + to
        )
    )
  )
}

function decorate(state: EditorState): DecorationSet {
  const { marks } = state.field(parsed)
  return Decoration.set(
    [
      ...marks.flatMap((mark) => decorationOf(state, mark) ?? []),
      ...codeColors(state),
      ...state.field(messageMarks).flatMap((mark) =>
        mark.start >= mark.end
          ? []
          : Decoration.mark({
              class: `box-decoration-clone ${markClass[mark.kind]}`,
              attributes: { "data-mark": mark.kind },
            }).range(mark.start, mark.end)
      ),
    ],
    true
  )
}

const decorations = StateField.define<DecorationSet>({
  create: decorate,
  update: (current, transaction) =>
    transaction.docChanged ||
    transaction.selection !== undefined ||
    transaction.effects.some((effect) => effect.is(setMessageMarks))
      ? decorate(transaction.state)
      : current,
  provide: (field) => EditorView.decorations.from(field),
})

const prefixesMoveAsOne = EditorView.atomicRanges.of((view) =>
  Decoration.set(
    view.state
      .field(parsed)
      .marks.filter((mark) => mark.kind === "prefix")
      .map((mark) => Decoration.mark({}).range(mark.from, mark.to)),
    true
  )
)

export const liveMarkdown: Extension = [
  messageMarks,
  parsed,
  decorations,
  prefixesMoveAsOne,
]
