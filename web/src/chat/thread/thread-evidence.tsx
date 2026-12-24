import { useQuery } from "@tanstack/react-query"

import type { Answer } from "@/answers/queries"
import { SavedEvidence } from "@/runs/evidence-rail"
import { useRailStore } from "@/runs/rail-store"
import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"

function useShownRequest(
  request: ObservebaseRequest | undefined,
  answered: readonly string[]
): ObservebaseRequest | undefined {
  const picked = useRailStore((state) => state.picked?.runId ?? null)
  const other =
    picked !== null && picked !== request?.id && answered.includes(picked)
      ? picked
      : null
  const pickedRequest = useQuery({
    ...observebaseRequestQuery(other ?? ""),
    enabled: other !== null,
    retry: false,
  }).data
  return other === null ? request : pickedRequest
}

export function ThreadEvidence({
  request,
  answered,
}: {
  request: ObservebaseRequest | undefined
  answered: readonly string[]
}) {
  const shown = useShownRequest(request, answered)
  const finding: Answer | null = shown?.finding ?? null
  if (shown === undefined || finding === null || finding.evidence.length === 0)
    return null
  return (
    <SavedEvidence
      run={{ id: shown.id, detail: shown }}
      finding={finding}
      layout="panel"
    />
  )
}
