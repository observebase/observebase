import { panelRequestLimiter } from "@/dashboards/limiter"
import { afterClosed, backoffDelay } from "@/dashboards/live/reconnect"
import { closeWhileCached } from "@/lib/page-cache"
import { apiBase } from "@/lib/workspace-base"

const returnDelayMs = 1_000

type KeptStream = {
  path: string
  frames: Record<string, (data: string) => void>
  onLive: (live: boolean) => void
  onCut: () => void
}

export function keepStreamOpen({
  path,
  frames,
  onLive,
  onCut,
}: KeptStream): () => void {
  let source: EventSource | undefined
  let releaseConnection: (() => void) | undefined
  let openTimer: ReturnType<typeof setTimeout> | undefined
  let attempt = 0

  function closeSource() {
    clearTimeout(openTimer)
    source?.close()
    source = undefined
    onLive(false)
  }

  function disconnect() {
    closeSource()
    releaseConnection?.()
    releaseConnection = undefined
  }

  function retry() {
    disconnect()
    openAfter(backoffDelay(attempt++))
  }

  function openAfter(delayMs: number) {
    clearTimeout(openTimer)
    openTimer = setTimeout(open, delayMs)
  }

  function open() {
    if (document.hidden || source) return
    releaseConnection ??= panelRequestLimiter.reserve()
    const stream = new EventSource(`${apiBase}${path}`)
    source = stream
    const on = (name: string, handle: (data: string) => void) => {
      stream.addEventListener(name, (message) => {
        if (source === stream) handle(messageData(message))
      })
    }
    on("ready", () => {
      attempt = 0
      onLive(true)
    })
    for (const [name, handle] of Object.entries(frames)) on(name, handle)
    on("closed", (data) => {
      if (afterClosed(data) === "reopen") {
        closeSource()
        open()
        return
      }
      onCut()
      retry()
    })
    stream.onerror = () => {
      if (source !== stream) return
      if (stream.readyState === EventSource.CONNECTING) {
        onLive(false)
        return
      }
      onCut()
      retry()
    }
  }

  function onVisibilityChange() {
    if (document.hidden) {
      disconnect()
      return
    }
    attempt = 0
    openAfter(returnDelayMs)
  }

  document.addEventListener("visibilitychange", onVisibilityChange)
  const stopWatchingCache = closeWhileCached(disconnect, onVisibilityChange)
  openAfter(0)

  return () => {
    document.removeEventListener("visibilitychange", onVisibilityChange)
    stopWatchingCache()
    disconnect()
  }
}

function messageData(message: Event): string {
  return message instanceof MessageEvent && typeof message.data === "string"
    ? message.data
    : ""
}
