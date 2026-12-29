import { useId, useState } from "react"

import { Label } from "@/components/ui/label"
import { Switch } from "@/components/ui/switch"

import type { AuditEvent } from "./stream"
import { useAuditStream } from "./use-audit-stream"

const leftLiveText =
  "Live stopped because you left the first page. Go back to page 1 and turn it on again."

const restartedText =
  "Live follow restarted: the stream could not resume from the last event it showed, so the list was reloaded up to now."

function liveStatus(state: {
  endsNow: boolean
  onFirstPage: boolean
  following: boolean
  connected: boolean
}): string | null {
  if (!state.endsNow) return "Needs a range ending now"
  if (!state.onFirstPage) return "First page only"
  return state.following && !state.connected ? "Connecting..." : null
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

export function LiveSwitch({
  live,
  endsNow,
  onFirstPage,
}: {
  live: ReturnType<typeof useLiveFollow>
  endsNow: boolean
  onFirstPage: boolean
}) {
  const liveId = useId()
  const canFollow = endsNow && onFirstPage
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
      <div className="flex items-center gap-2">
        <Switch
          id={liveId}
          checked={live.on && canFollow}
          disabled={!canFollow}
          aria-describedby={`${liveId}-hint`}
          onCheckedChange={live.toggle}
        />
        <Label htmlFor={liveId}>Live</Label>
      </div>
      <p
        id={`${liveId}-hint`}
        role="status"
        className="text-xs text-muted-foreground"
      >
        {liveStatus({
          endsNow,
          onFirstPage,
          following: live.following,
          connected: live.connected,
        })}
      </p>
    </div>
  )
}
