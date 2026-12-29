import { useCallback, useState } from "react"
import { useQuery } from "@tanstack/react-query"

import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { RunTrace } from "../run-panel/run-trace"

export function OneRunTrace({
  request,
  onCite,
}: {
  request: ObservebaseRequest
  onCite: (evidenceId: string) => void
}) {
  const [open, setOpen] = useState<ReadonlySet<number>>(() => new Set())
  const revealed = useCallback(() => undefined, [])
  const toggle = (index: number) =>
    setOpen((current) => {
      const next = new Set(current)
      if (next.has(index)) next.delete(index)
      else next.add(index)
      return next
    })
  return (
    <RunTrace
      request={request}
      open={open}
      citedIds={new Set()}
      reveal={null}
      onToggle={toggle}
      onCite={onCite}
      onRevealed={revealed}
    />
  )
}

export function ThreadTrace({
  latest,
  runId,
  onCite,
}: {
  latest: ObservebaseRequest | undefined
  runId: string | null
  onCite: (runId: string, evidenceId: string) => void
}) {
  const picked = useQuery({
    ...observebaseRequestQuery(runId ?? ""),
    enabled: runId !== null,
    retry: false,
  }).data
  const request = runId === null ? latest : picked
  if (request === undefined) return null
  return (
    <OneRunTrace
      key={request.id}
      request={request}
      onCite={(evidenceId) => onCite(request.id, evidenceId)}
    />
  )
}
