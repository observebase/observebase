import type { ContextChip } from "@/chat/context-chips"

import {
  timeChoices,
  timeLabel,
  timePhrases,
  type TimePhrase,
} from "./time-phrases"

export type ThingKind =
  "service" | "dashboard" | "panel" | "datasource" | "saved_search"

export type Thing = {
  kind: ThingKind
  id: string
  name: string
  detail: string
  datasource?: string
}

export type Span = { start: number; end: number }

export type ThingToken = Span & { thing: Thing }

export type TokenState = {
  text: string
  tokens: ThingToken[]
  dismissed: Span[]
}

const thingKindLabels: Record<ThingKind, string> = {
  service: "Service",
  dashboard: "Dashboard",
  panel: "Panel",
  datasource: "Datasource",
  saved_search: "Saved search",
}

function sameThing(
  a: Pick<Thing, "kind" | "id">,
  b: Pick<Thing, "kind" | "id">
): boolean {
  return a.kind === b.kind && a.id === b.id
}

type Edit = { from: number; to: number; shift: number }

function commonHead(before: string, after: string, limit: number): number {
  let head = 0
  while (head < limit && before[head] === after[head]) head += 1
  return head
}

function editAtCaret(
  before: string,
  after: string,
  caret: number
): Edit | null {
  const shift = after.length - before.length
  const to = caret - shift
  if (to < 0 || to > before.length || caret > after.length) return null
  if (after.slice(caret) !== before.slice(to)) return null
  return { from: commonHead(before, after, Math.min(caret, to)), to, shift }
}

function editOf(before: string, after: string, caret?: number): Edit {
  const atCaret = caret === undefined ? null : editAtCaret(before, after, caret)
  if (atCaret !== null) return atCaret
  const limit = Math.min(before.length, after.length)
  const head = commonHead(before, after, limit)
  let tail = 0
  while (
    tail < limit - head &&
    before[before.length - 1 - tail] === after[after.length - 1 - tail]
  ) {
    tail += 1
  }
  return {
    from: head,
    to: before.length - tail,
    shift: after.length - before.length,
  }
}

function remapSpans<T extends Span>(
  spans: readonly T[],
  before: string,
  after: string,
  caret?: number
): T[] {
  if (before === after) return [...spans]
  const edit = editOf(before, after, caret)
  const kept: T[] = []
  for (const span of spans) {
    if (span.end <= edit.from) kept.push(span)
    else if (span.start >= edit.to) {
      kept.push({
        ...span,
        start: span.start + edit.shift,
        end: span.end + edit.shift,
      })
    }
  }
  return kept
}

export function remapTokens(
  state: TokenState,
  text: string,
  caret?: number
): TokenState {
  if (state.text === text) return state
  return {
    text,
    tokens: remapSpans(state.tokens, state.text, text, caret).filter(
      (token) => text.slice(token.start, token.end) === token.thing.name
    ),
    dismissed: remapSpans(state.dismissed, state.text, text, caret),
  }
}

export function hashTriggerAt(text: string, caret: number): number | null {
  const head = text.slice(0, caret)
  const at = head.lastIndexOf("#")
  if (at < 0) return null
  const before = text[at - 1]
  if (before !== undefined && !/\s/.test(before)) return null
  const query = head.slice(at + 1)
  return /\s/.test(query) || /^\d+$/.test(query) ? null : at
}

export function insertThing(
  state: TokenState,
  from: number,
  to: number,
  thing: Thing
): { state: TokenState; caret: number } {
  const { text } = state
  const after = text.slice(to)
  const trail = /^\s/.test(after) ? "" : " "
  const next = `${text.slice(0, from)}${thing.name}${trail}${after}`
  const shift = next.length - text.length
  const tokens: ThingToken[] = [
    { start: from, end: from + thing.name.length, thing },
  ]
  for (const token of state.tokens) {
    if (token.end <= from) tokens.push(token)
    else if (token.start >= to) {
      tokens.push({
        ...token,
        start: token.start + shift,
        end: token.end + shift,
      })
    }
  }
  return {
    state: {
      text: next,
      tokens: tokens.sort((a, b) => a.start - b.start),
      dismissed: remapSpans(
        state.dismissed,
        text,
        next,
        from + thing.name.length + trail.length
      ),
    },
    caret: from + thing.name.length + 1,
  }
}

export function spanToRemove(
  spans: readonly Span[],
  selection: Span,
  key: "Backspace" | "Delete"
): Span | null {
  if (selection.start !== selection.end) return null
  const caret = selection.start
  return (
    spans.find((span) =>
      key === "Backspace"
        ? caret > span.start && caret <= span.end
        : caret >= span.start && caret < span.end
    ) ?? null
  )
}

export function withoutSpan(
  text: string,
  span: Span
): { text: string; caret: number } {
  const before = text.slice(0, span.start)
  let after = text.slice(span.end)
  if (/\s$/.test(before) || before === "") after = after.replace(/^ /, "")
  return { text: `${before}${after}`, caret: span.start }
}

const nameRune = /[\p{L}\p{Nd}_-]/u

export function wholeNameSpans(text: string, name: string): Span[] {
  const spans: Span[] = []
  if (name === "") return spans
  let start = text.indexOf(name)
  while (start >= 0) {
    const end = start + name.length
    const before = text[start - 1]
    const after = text[end]
    if (
      (before === undefined || !nameRune.test(before)) &&
      (after === undefined || !nameRune.test(after))
    ) {
      spans.push({ start, end })
    }
    start = text.indexOf(name, end)
  }
  return spans
}

export function mentionSpans(
  text: string,
  displays: readonly string[]
): Span[] {
  const spans: Span[] = []
  const names = [...displays, "@observer"].sort((a, b) => b.length - a.length)
  for (const name of names) {
    for (const found of wholeNameSpans(text, name)) {
      if (!spans.some((s) => found.start < s.end && s.start < found.end)) {
        spans.push(found)
      }
    }
  }
  return spans.sort((a, b) => a.start - b.start)
}

export function timeToken(
  text: string,
  taken: readonly Span[],
  dismissed: readonly Span[]
): TimePhrase | null {
  const overlaps = (phrase: Span, spans: readonly Span[]) =>
    spans.some((span) => phrase.start < span.end && span.start < phrase.end)
  return (
    timePhrases(text).find(
      (phrase) =>
        !overlaps(phrase, taken) &&
        !dismissed.some(
          (span) => span.start === phrase.start && span.end === phrase.end
        )
    ) ?? null
  )
}

export type MarkKind = "thing" | "unreadable" | "mention" | "time"

export type Mark = Span & { kind: MarkKind }

export type Segment = { text: string; kind: MarkKind | null; at: number }

export function segmentsOf(text: string, marks: readonly Mark[]): Segment[] {
  const ordered = [...marks].sort((a, b) => a.start - b.start)
  const segments: Segment[] = []
  let at = 0
  for (const mark of ordered) {
    if (mark.start < at) continue
    if (mark.start > at) {
      segments.push({ text: text.slice(at, mark.start), kind: null, at })
    }
    segments.push({
      text: text.slice(mark.start, mark.end),
      kind: mark.kind,
      at: mark.start,
    })
    at = mark.end
  }
  if (at < text.length) segments.push({ text: text.slice(at), kind: null, at })
  return segments
}

export type Readability = (thing: Thing) => boolean | undefined

export function unreadableTokens(
  tokens: readonly ThingToken[],
  readable: Readability
): ThingToken[] {
  return tokens.filter((token) => readable(token.thing) === false)
}

export function unreadableText(tokens: readonly ThingToken[]): string | null {
  const first = tokens[0]
  if (first === undefined) return null
  return `You can't read ${first.thing.name}. Ask for access or remove it.`
}

export type ContextItem = { label: string; kind: ThingKind | "time" | null }

export type TimeActions = {
  open: boolean
  onOpenChange: (open: boolean) => void
  onUndo: () => void
  onChoose: (phrase: string) => void
}

export function timeChip(
  phrase: TimePhrase,
  actions: TimeActions
): ContextChip {
  const label = timeLabel(phrase.span)
  return {
    id: "time",
    label,
    title: `${label}, from your words`,
    time: true,
    onRemove: actions.onUndo,
    removeLabel: `Keep "${label}" as plain text`,
    menu: {
      label: `Time from your words: ${label}. Change it`,
      open: actions.open,
      onOpenChange: actions.onOpenChange,
      items: [
        ...timeChoices
          .map((choice) => ({
            label: choiceLabel(choice),
            onSelect: () => actions.onChoose(choice),
          }))
          .filter((item) => item.label !== label),
        { label: "Keep as plain text", onSelect: actions.onUndo },
      ],
    },
  }
}

function choiceLabel(choice: string): string {
  const span = timePhrases(choice)[0]?.span
  return span === undefined ? choice : timeLabel(span)
}

export function chipsWithTime(
  chips: readonly ContextChip[],
  time: ContextChip | null
): ContextChip[] {
  if (time === null) return [...chips]
  const at = chips.findIndex((chip) => chip.time === true)
  if (at < 0) return [...chips, time]
  return [
    ...chips.slice(0, at),
    time,
    ...chips.slice(at + 1).filter((chip) => chip.time !== true),
  ]
}

export function mergedContext(
  chips: readonly ContextChip[],
  tokens: readonly ThingToken[]
): ContextItem[] {
  const items: ContextItem[] = chips.map((chip) => ({
    label: chip.label,
    kind: chip.time === true ? "time" : (chip.covers?.kind ?? null),
  }))
  const seen: Pick<Thing, "kind" | "id">[] = chips.flatMap((chip) =>
    chip.covers === undefined ? [] : [chip.covers]
  )
  for (const token of tokens) {
    if (seen.some((thing) => sameThing(thing, token.thing))) continue
    seen.push(token.thing)
    items.push({ label: token.thing.name, kind: token.thing.kind })
  }
  return items
}

export function contextSummary(items: readonly ContextItem[]): string {
  if (items.length === 0) return ""
  const named = items.map((item) =>
    item.kind === null || item.kind === "time"
      ? item.label
      : `${item.label} (${thingKindLabels[item.kind].toLowerCase()})`
  )
  return `Context: ${named.join(", ")}.`
}
