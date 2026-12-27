import { useCallback } from "react"
import { create } from "zustand"

import { withoutKeys } from "@/lib/without-keys"

type Draft = { text: string; version: number }

type UnsentState = {
  drafts: Readonly<Record<string, Draft>>
  opened: string | null
  open: (key: string, draft: Draft) => void
  focused: () => void
  write: (key: string, draft: Draft | null) => void
}

export const useUnsent = create<UnsentState>()((set) => ({
  drafts: {},
  opened: null,
  open: (key, draft) =>
    set(({ drafts }) => ({
      opened: key,
      drafts: { ...drafts, [key]: drafts[key] ?? draft },
    })),
  focused: () => set({ opened: null }),
  write: (key, draft) =>
    set(({ drafts }) => ({
      drafts:
        draft === null
          ? withoutKeys(drafts, [key])
          : { ...drafts, [key]: draft },
    })),
}))

export function changeDraftKey(blockId: string): string {
  return `change:${blockId}`
}

export function useUnsentText(key: string): {
  value: string
  onChange: (text: string) => void
} {
  const value = useUnsent((state) => state.drafts[key]?.text ?? "")
  const onChange = useCallback(
    (text: string) =>
      useUnsent
        .getState()
        .write(key, text === "" ? null : { text, version: 0 }),
    [key]
  )
  return { value, onChange }
}
