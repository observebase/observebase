import { useState } from "react"

import { remapTokens, type TokenState } from "./tokens"
import { holdUnsentText, unsentText } from "./unsent-text"
import type { ComposerInput } from "./use-composer"

export function useDraftText(
  { place, draft, initialText }: ComposerInput,
  key: string
): [string, (next: string) => void] {
  const [text, setText] = useState(
    () => initialText ?? unsentText(place, key) ?? ""
  )
  if (draft !== undefined) return [draft.value, draft.onChange]
  return [
    text,
    (next) => {
      setText(next)
      holdUnsentText(place, key, next)
    },
  ]
}

export function useTokens(text: string) {
  const [stored, setStored] = useState<TokenState>(() => ({
    text,
    tokens: [],
    dismissed: [],
  }))
  const state = remapTokens(stored, text)
  if (state !== stored) setStored(state)
  return [state, setStored] as const
}
