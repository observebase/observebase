import { useCallback } from "react"
import { useRouteContext } from "@tanstack/react-router"
import { create } from "zustand"

import { signedInPrincipalId } from "@/lib/auth"
import { withoutKeys } from "@/lib/without-keys"

type Draft = { text: string; startedFrom: string; version: number }

type UnsentState = {
  drafts: Readonly<Record<string, Draft>>
  opened: { key: string; lettersBefore: number | null } | null
  open: (key: string, draft: Draft, lettersBefore: number | null) => void
  focused: () => void
  write: (key: string, draft: Draft | null) => void
}

export const useUnsent = create<UnsentState>()((set) => ({
  drafts: {},
  opened: null,
  open: (key, draft, lettersBefore) =>
    set(({ drafts }) => ({
      opened: { key, lettersBefore },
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

function keyOf(personId: string, place: string): string {
  return `${personId}:${place}`
}

function askBeforeUnload(event: BeforeUnloadEvent) {
  const mine = keyOf(signedInPrincipalId() ?? "", "")
  const isUnsent = Object.entries(useUnsent.getState().drafts).some(
    ([key, { text, startedFrom }]) =>
      key.startsWith(mine) && text.trim() !== startedFrom.trim()
  )
  if (isUnsent) event.preventDefault()
}

useUnsent.subscribe(({ drafts }) => {
  if (Object.keys(drafts).length === 0) {
    window.removeEventListener("beforeunload", askBeforeUnload)
  } else window.addEventListener("beforeunload", askBeforeUnload)
})

export function changeDraftKey(personId: string, blockId: string): string {
  return keyOf(personId, `change:${blockId}`)
}

export function usePersonId(): string {
  return useRouteContext({
    from: "/_authed",
    select: ({ principal }) => principal.id,
  })
}

export function useUnsentText(place: string): {
  value: string
  onChange: (text: string) => void
} {
  const key = keyOf(usePersonId(), place)
  const value = useUnsent((state) => state.drafts[key]?.text ?? "")
  const onChange = useCallback(
    (text: string) =>
      useUnsent
        .getState()
        .write(key, text === "" ? null : { text, startedFrom: "", version: 0 }),
    [key]
  )
  return { value, onChange }
}
