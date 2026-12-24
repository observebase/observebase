import * as z from "zod/mini"

import { parseJson } from "@/lib/parse"
import { scopedKey } from "@/lib/scoped-storage"

const keptDraft = z.object({ id: z.string(), over: z.string() })

export type KeptDraft = z.infer<typeof keptDraft>

export type DraftPlace = {
  read: () => KeptDraft | null
  keep: (draft: KeptDraft) => void
  forget: () => void
}

export function draftPlace(name: string, storage: () => Storage): DraftPlace {
  const key = scopedKey(`observebase-draft-${name}`)
  function attempt<T>(act: (storage: Storage, key: string) => T, blocked: T) {
    if (key === null) return blocked
    try {
      return act(storage(), key)
    } catch {
      return blocked
    }
  }
  return {
    read: () =>
      attempt((s, at) => parseJson(keptDraft, s.getItem(at), null), null),
    keep: (draft) =>
      attempt((s, at) => s.setItem(at, JSON.stringify(draft)), undefined),
    forget: () => attempt((s, at) => s.removeItem(at), undefined),
  }
}
