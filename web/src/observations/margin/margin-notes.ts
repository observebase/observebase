import type { ThreadWithMessages } from "@/comments/thread-queries"

import type { Block } from "../queries"
import type { Suggestion } from "../suggestion-queries"
import type { AgentEdit } from "./agent-edits"

type Placed = { key: string; block: Block }

export type ThreadNote = Placed & {
  kind: "thread"
  entry: ThreadWithMessages
  suggestions: readonly Suggestion[]
}

type SuggestionNote = Placed & {
  kind: "suggestion"
  suggestion: Suggestion
}

type AgentEditNote = Placed & { kind: "agent-edit"; edit: AgentEdit }

export type MarginNote = ThreadNote | SuggestionNote | AgentEditNote

export function threadKey(threadId: string): string {
  return `thread:${threadId}`
}

export function suggestionKey(suggestionId: string): string {
  return `suggestion:${suggestionId}`
}

function isBesideWords({ thread }: ThreadWithMessages): boolean {
  return (
    thread.status === "open" &&
    thread.anchor?.kind === "text" &&
    thread.anchor.quote !== undefined
  )
}

export function notesOf({
  blocks,
  threads,
  suggestions,
  edits,
}: {
  blocks: readonly Block[]
  threads: readonly ThreadWithMessages[]
  suggestions: readonly Suggestion[]
  edits: readonly AgentEdit[]
}): MarginNote[] {
  const byId = new Map(blocks.map((block) => [block.id, block]))
  const notes: MarginNote[] = []
  const inThread = new Set<string>()
  for (const entry of threads) {
    const block = byId.get(entry.thread.block_id ?? "")
    if (block === undefined || !isBesideWords(entry)) continue
    const own = suggestions.filter(
      (each) => each.thread_id === entry.thread.id && each.block_id === block.id
    )
    for (const { id } of own) inThread.add(id)
    notes.push({
      kind: "thread",
      key: threadKey(entry.thread.id),
      block,
      entry,
      suggestions: own,
    })
  }
  for (const suggestion of suggestions) {
    const block = byId.get(suggestion.block_id)
    if (block === undefined || inThread.has(suggestion.id)) continue
    notes.push({
      kind: "suggestion",
      key: suggestionKey(suggestion.id),
      block,
      suggestion,
    })
  }
  for (const edit of edits) {
    const block = byId.get(edit.version.block_id)
    if (block === undefined) continue
    notes.push({
      kind: "agent-edit",
      key: `edit:${block.id}:${edit.version.version}`,
      block,
      edit,
    })
  }
  return notes
}

function suggestionsIn(note: MarginNote): readonly Suggestion[] {
  if (note.kind === "suggestion") return [note.suggestion]
  return note.kind === "thread" ? note.suggestions : []
}

export function suggestionsOnPage(
  suggestions: readonly Suggestion[],
  notes: readonly MarginNote[],
  active: string | null
): ReadonlyMap<string, Suggestion> {
  const chosen = notes.find(({ key }) => key === active)
  const first = chosen === undefined ? [] : suggestionsIn(chosen)
  const shown = new Map<string, Suggestion>()
  const oldestFirst = suggestions.toSorted((a, b) =>
    a.created_at.localeCompare(b.created_at)
  )
  for (const suggestion of [...first, ...oldestFirst]) {
    if (suggestion.out_of_date || shown.has(suggestion.block_id)) continue
    shown.set(suggestion.block_id, suggestion)
  }
  return shown
}

export type Spot = { key: string; top: number; height: number }

const gap = 12

export function stackCards(
  spots: readonly Spot[],
  active: string | null
): ReadonlyMap<string, number> {
  const tops = new Map<string, number>()
  const chosen = Math.max(
    0,
    spots.findIndex(({ key }) => key === active)
  )
  const above = spots.slice(0, chosen)
  const roomAbove = above.reduce((sum, { height }) => sum + height + gap, 0)
  let bottom = 0
  for (const spot of spots.slice(chosen)) {
    const least = tops.size === 0 ? roomAbove : bottom
    const top = Math.max(least, spot.top)
    tops.set(spot.key, top)
    bottom = top + spot.height + gap
  }
  let limit = tops.get(spots[chosen]?.key ?? "") ?? 0
  for (const spot of above.toReversed()) {
    const top = Math.min(spot.top, limit - gap - spot.height)
    tops.set(spot.key, top)
    limit = top
  }
  return tops
}

export type IconGroup = { top: number; keys: readonly string[] }

const iconHeight = 28

export function groupIcons(spots: readonly Spot[]): IconGroup[] {
  const groups: { top: number; keys: string[] }[] = []
  for (const { key, top } of spots) {
    const last = groups.at(-1)
    if (last !== undefined && top - last.top < iconHeight) last.keys.push(key)
    else groups.push({ top, keys: [key] })
  }
  return groups
}
