import { useState } from "react"

import { LiveTailButton } from "@/components/live-tail-button"

import type { AuditEvent } from "./stream"
import { useAuditStream } from "./use-audit-stream"

const leftLiveText =
  "Live tail stopped because you left the first page. Go back to page 1 and turn it on again."

const restartedText =
  "Live tail restarted: the stream could not resume from the last event it showed, so the list was reloaded up to now."

function blockedReason(
  endsNow: boolean,
  onFirstPage: boolean
): string | undefined {
  if (!endsNow) return "Live tail needs a time range that ends now"
  if (!onFirstPage) return "Live tail works on the first page only"
  return undefined
}

export function useLiveFollow({
  q,
  canFollow,
  onFirstPage,
  failed,
  onEvent,
  refresh,
  onNotice,
}: {
  q: string
  canFollow: boolean
  onFirstPage: boolean
  failed: boolean
  onEvent: (event: AuditEvent) => void
  refresh: () => void
  onNotice: (notice: string | null) => void
}) {
  const [on, setOn] = useState(false)
  if (on && !onFirstPage) {
    setOn(false)
    onNotice(leftLiveText)
  }
  const following = on && canFollow && !failed
  const stream = useAuditStream({
    q,
    enabled: following,
    onEvent,
    onRestart: () => {
      refresh()
      onNotice(restartedText)
    },
    onStop: (message) => {
      setOn(false)
      onNotice(message)
    },
  })
  return {
    on,
    following,
    connected: stream.connected,
    toggle: (next: boolean) => {
      if (next) refresh()
      setOn(next)
      onNotice(null)
    },
  }
}

export function LiveTail({
  live,
  endsNow,
  onFirstPage,
}: {
  live: ReturnType<typeof useLiveFollow>
  endsNow: boolean
  onFirstPage: boolean
}) {
  const blocked = blockedReason(endsNow, onFirstPage)
  return (
    <>
      <LiveTailButton
        on={live.on && blocked === undefined}
        blocked={blocked}
        onToggle={() => live.toggle(!live.on)}
      />
      <span role="status" className="sr-only">
        {live.following && !live.connected ? "Connecting..." : null}
      </span>
    </>
  )
}
