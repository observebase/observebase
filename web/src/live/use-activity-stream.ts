import { useEffect, useRef, useSyncExternalStore } from "react"
import * as z from "zod/mini"

import { withApiSchemas } from "@/api/schemas"
import { afterClosed, backoffDelay } from "@/dashboards/live/reconnect"
import { closeWhileCached } from "@/lib/page-cache"
import { parsePayload } from "@/lib/parse"
import { apiBase } from "@/lib/workspace-base"

import type { ActivityEvent } from "./activity-match"

function messageData(event: Event): string | undefined {
  return "data" in event && typeof event.data === "string"
    ? event.data
    : undefined
}

type ActivityStreamInput = {
  enabled: boolean
  onEvent: (event: ActivityEvent) => void
  onDraftFinished: (id: string) => void
  onGap: () => void
}

const finishedDraft = z.object({ draft_id: z.string() })

const streamPath = `${apiBase}/activity/stream`

function subscribeToVisibility(notify: () => void) {
  document.addEventListener("visibilitychange", notify)
  return () => document.removeEventListener("visibilitychange", notify)
}

export function useDocumentVisible(): boolean {
  return useSyncExternalStore(
    subscribeToVisibility,
    () => !document.hidden,
    () => true
  )
}

export function useActivityStream({
  enabled,
  onEvent,
  onDraftFinished,
  onGap,
}: ActivityStreamInput): void {
  const handlers = useRef({ onEvent, onDraftFinished, onGap })
  useEffect(() => {
    handlers.current = { onEvent, onDraftFinished, onGap }
  })
  const mayHaveMissed = useRef(false)

  useEffect(() => {
    if (!enabled) {
      mayHaveMissed.current = true
      return
    }
    let source: EventSource | undefined
    let retryTimer: ReturnType<typeof setTimeout> | undefined
    let attempt = 0
    let gapPending = mayHaveMissed.current
    mayHaveMissed.current = true

    function open() {
      const stream = new EventSource(streamPath)
      source = stream
      stream.addEventListener("ready", () => {
        if (source !== stream) return
        attempt = 0
        if (gapPending) {
          gapPending = false
          handlers.current.onGap()
        }
      })
      stream.addEventListener("activity", (message) => {
        if (source !== stream) return
        const data = messageData(message)
        withApiSchemas(({ componentSchemas }) => {
          if (source !== stream) return
          const event = parsePayload(componentSchemas.ActivityEvent, data, null)
          if (event !== null) handlers.current.onEvent(event)
        })
      })
      stream.addEventListener("draft.finished", (message) => {
        if (source !== stream) return
        const draft = parsePayload(finishedDraft, messageData(message), null)
        if (draft !== null) handlers.current.onDraftFinished(draft.draft_id)
      })
      stream.addEventListener("reset", () => {
        if (source !== stream) return
        handlers.current.onGap()
      })
      stream.addEventListener("closed", (message) => {
        if (source !== stream) return
        if (afterClosed(messageData(message) ?? "") !== "stop") {
          return
        }
        stream.close()
        source = undefined
        gapPending = true
      })
      stream.onerror = () => {
        if (source !== stream) return
        gapPending = true
        if (stream.readyState !== EventSource.CLOSED) return
        stream.close()
        source = undefined
        retryTimer = setTimeout(open, backoffDelay(attempt))
        attempt++
      }
    }

    function close() {
      clearTimeout(retryTimer)
      source?.close()
      source = undefined
    }

    const stopWatchingCache = closeWhileCached(
      () => {
        if (source !== undefined) gapPending = true
        close()
      },
      () => {
        if (source === undefined) open()
      }
    )
    open()
    return () => {
      stopWatchingCache()
      close()
    }
  }, [enabled])
}
