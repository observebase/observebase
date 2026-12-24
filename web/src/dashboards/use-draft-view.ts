import { useState } from "react"

import type { DashboardDraft } from "@/observebase/draft"

import type { DraftView } from "./draft-bar"

export function useDraftView(
  draft: Pick<DashboardDraft, "run_id" | "saves"> | null
) {
  const key = draft === null ? null : `${draft.run_id}:${draft.saves}`
  const [pick, setPick] = useState<{ key: string | null; view: DraftView }>({
    key: null,
    view: "unsaved",
  })
  const view = pick.key === key ? pick.view : "unsaved"
  return [view, (next: DraftView) => setPick({ key, view: next })] as const
}
