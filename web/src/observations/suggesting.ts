import { createContext, useContext } from "react"

import { markdownIn } from "./block-text"
import type { Block } from "./queries"
import type { Suggestion } from "./suggestion-queries"
import { changeDraftKey, useUnsent } from "./unsent-text"

export type Suggesting = {
  canSuggest: boolean
  shown: ReadonlyMap<string, Suggestion>
}

const SuggestingContext = createContext<Suggesting>({
  canSuggest: false,
  shown: new Map(),
})

export const SuggestingProvider = SuggestingContext.Provider

export function useSuggesting(): Suggesting {
  return useContext(SuggestingContext)
}

export function startSuggestion(
  block: Block,
  personId: string,
  lettersBefore: number | null = null
) {
  const text = markdownIn(block.body)
  useUnsent
    .getState()
    .open(
      changeDraftKey(personId, block.id),
      { text, startedFrom: text, version: block.version },
      lettersBefore
    )
}
