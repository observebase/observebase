import { useMemo, useState } from "react"
import { useQuery } from "@tanstack/react-query"

import type { ThreadWithMessages } from "@/comments/thread-queries"

import { useAgentEdits } from "./margin/agent-edits"
import { notesOf, suggestionsOnPage, threadKey } from "./margin/margin-notes"
import { useMarginStore } from "./margin/margin-store"
import type { Block, Observation } from "./queries"
import { noSuggestions, suggestionsQuery } from "./suggestion-queries"

const noThreads: readonly ThreadWithMessages[] = []
const noKeys: readonly string[] = []

export type PageNotes = ReturnType<typeof usePageNotes>

export function usePageNotes(
  observation: Observation,
  blocks: readonly Block[],
  threads: readonly ThreadWithMessages[],
  canSuggest: boolean
) {
  const { data: suggestions = noSuggestions } = useQuery(
    suggestionsQuery(observation.id)
  )
  const edits = useAgentEdits(observation, blocks)
  const activeNote = useMarginStore((state) => state.active)
  const notes = useMemo(
    () => notesOf({ blocks, threads, suggestions, edits }),
    [blocks, threads, suggestions, edits]
  )
  const [placedNotes, setPlacedNotes] = useState(noKeys)
  const suggesting = useMemo(
    () => ({
      canSuggest,
      shown: suggestionsOnPage(suggestions, notes, activeNote),
    }),
    [canSuggest, suggestions, notes, activeNote]
  )
  const threadsByBlock = useMemo(() => {
    const placed = new Set(placedNotes)
    const byBlock = new Map<string, readonly ThreadWithMessages[]>()
    for (const entry of threads) {
      const blockId = entry.thread.block_id
      if (blockId === null) continue
      if (entry.thread.status === "resolved") continue
      if (placed.has(threadKey(entry.thread.id))) continue
      byBlock.set(blockId, [...(byBlock.get(blockId) ?? noThreads), entry])
    }
    return byBlock
  }, [threads, placedNotes])
  return {
    notes,
    edits,
    suggesting,
    placedNotes,
    setPlacedNotes,
    threadsByBlock,
  }
}
