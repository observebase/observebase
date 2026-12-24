import { useCallback, useState } from "react"

import type { ObservebaseRequest } from "@/observebase/queries"

import { RunTrace } from "../run-panel/run-trace"

export function ThreadTrace({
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
