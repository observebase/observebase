import { useContext, useEffect, type ReactNode } from "react"
import { createPortal } from "react-dom"

import { RailSlotContext } from "./evidence-context"

export function RailSpecDiff({
  requestId,
  header,
  children,
  fallback,
}: {
  requestId: string
  header: string
  children: ReactNode
  fallback: ReactNode
}) {
  const slot = useContext(RailSlotContext)
  const register = slot?.register

  useEffect(() => {
    if (register === undefined) return
    return register({ requestId, header })
  }, [register, requestId, header])

  if (slot === null || slot.shown !== requestId) return fallback
  return slot.target === null ? null : createPortal(children, slot.target)
}
