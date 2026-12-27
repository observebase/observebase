import { sectionId } from "../section-id"
import { quotedRange } from "../text-quote"
import type { MarginNote, Spot } from "./margin-notes"
import type { MarkedWords } from "./word-highlights"

export type Measured = { spots: Spot[]; words: MarkedWords[] }

function sectionOf(blockId: string): HTMLElement | null {
  return document.getElementById(sectionId(blockId))
}

function changeIn(section: HTMLElement, suggestionId: string): Element | null {
  const mark = section.querySelector(
    `[data-suggestion="${CSS.escape(suggestionId)}"]`
  )
  return mark?.querySelector("ins, del") ?? mark
}

function wordsOf(note: MarginNote, section: HTMLElement): Range | null {
  if (note.kind !== "thread") return null
  const { anchor } = note.entry.thread
  if (anchor === null) return null
  const surface =
    section.querySelector<HTMLElement>("[data-canvas-surface]") ?? section
  return quotedRange(surface, anchor)
}

export function measureNotes(
  page: HTMLElement,
  notes: readonly MarginNote[],
  heightOf: (key: string) => number
): Measured {
  const origin = page.getBoundingClientRect().top
  const words: MarkedWords[] = []
  const spots = notes.flatMap((note): Spot[] => {
    const section = sectionOf(note.block.id)
    if (section === null) return []
    const range = wordsOf(note, section)
    if (range !== null) words.push({ key: note.key, range })
    const suggestion =
      note.kind === "suggestion"
        ? note.suggestion
        : note.kind === "thread"
          ? note.suggestions[0]
          : undefined
    if (note.kind === "thread" && range === null && suggestion === undefined) {
      return []
    }
    const target =
      range ??
      (suggestion === undefined ? null : changeIn(section, suggestion.id)) ??
      section
    const { top } = target.getBoundingClientRect()
    return [
      {
        key: note.key,
        top: Math.max(0, Math.round(top - origin)),
        height: heightOf(note.key),
      },
    ]
  })
  return { spots: spots.toSorted((a, b) => a.top - b.top), words }
}
