import { create } from "zustand"

import { sessionEnded, signedInPrincipalId, watchSession } from "@/lib/auth"
import { withoutKeys } from "@/lib/without-keys"

import type { Draft } from "./question-model"

type Drafts = Readonly<Record<number, Draft>>

export const noDrafts: Drafts = {}

export const useQuestionDrafts = create<Readonly<Record<string, Drafts>>>()(
  () => ({})
)

function ownedBy(personId: string): string {
  return `${personId}:`
}

export function questionDraftKey(personId: string, questionId: string): string {
  return `${ownedBy(personId)}${questionId}`
}

export function holdQuestionDraft(key: string, index: number, draft: Draft) {
  useQuestionDrafts.setState((held) => ({
    [key]: { ...held[key], [index]: draft },
  }))
}

export function forgetQuestionDrafts(key: string) {
  useQuestionDrafts.setState((held) => withoutKeys(held, [key]), true)
}

watchSession(() => {
  if (sessionEnded()) return
  const mine = ownedBy(signedInPrincipalId() ?? "")
  useQuestionDrafts.setState(
    (held) =>
      withoutKeys(
        held,
        Object.keys(held).filter((key) => !key.startsWith(mine))
      ),
    true
  )
})
