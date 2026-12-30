import * as z from "zod/mini"

import type { components } from "@/api/schema.gen"
import { parsePayload } from "@/lib/parse"
import { apiBase } from "@/lib/workspace-base"

export type AuditEvent = components["schemas"]["AuditEvent"]

const streamPath = `${apiBase}/audit/stream`
const streamsPerCaller = 5
export const liveRowLimit = 500

export function auditStreamUrl(q: string): string {
  return q.trim() === ""
    ? streamPath
    : `${streamPath}?${new URLSearchParams({ q })}`
}

export function parseAuditFrame(
  data: string,
  event: z.ZodMiniType<AuditEvent>
): AuditEvent | null {
  return parsePayload(event, data, null)
}

const stopFrame = z.object({
  code: z.catch(z.string(), ""),
  error: z.catch(z.optional(z.string()), undefined),
})

export const forbiddenText =
  "Live tail stopped: only Admins can follow the audit log."
const tooManyText = `Live tail stopped: you already follow ${streamsPerCaller} audit streams in other tabs or tools. Close one and turn live tail on again.`
const tooExpensiveText =
  "Live tail stopped: this query is too slow to follow. Narrow it and turn live tail on again."

export function stopFrameText(name: "forbidden" | "error", data: string) {
  if (name === "forbidden") return forbiddenText
  const raw = parsePayload(stopFrame, data, null)
  if (raw?.code === "query_too_expensive") return tooExpensiveText
  return raw?.error === undefined
    ? "Live tail stopped: the stream reported an error."
    : `Live tail stopped: ${raw.error}`
}

export type StreamRefusal =
  { kind: "stop"; message: string } | { kind: "gap" } | { kind: "retry" }

export function streamRefusal(
  status: number,
  code: string,
  message: string
): StreamRefusal {
  switch (status) {
    case 400:
      return { kind: "gap" }
    case 401:
      return { kind: "stop", message: "Live tail stopped: sign in again." }
    case 403:
      return { kind: "stop", message: forbiddenText }
    case 422:
      return { kind: "stop", message: `Live tail stopped: ${message}` }
    case 429:
      return code === "too_many_streams"
        ? { kind: "stop", message: tooManyText }
        : { kind: "retry" }
    default:
      return { kind: "retry" }
  }
}

export type LiveRows = { anchor: number; live: readonly AuditEvent[] }

export function withLiveEvent(
  current: LiveRows,
  event: AuditEvent,
  loaded: ReadonlySet<string>,
  now: number
): LiveRows {
  if (loaded.has(event.id) || current.live.some((row) => row.id === event.id)) {
    return current
  }
  const live = [event, ...current.live]
  if (live.length <= liveRowLimit) return { anchor: current.anchor, live }
  return {
    anchor: now,
    live: live.filter((row) => Date.parse(row.occurred_at) >= now),
  }
}

export function notAStreamText(contentType: string): string {
  const answer = contentType === "" ? "no content type" : contentType
  return `Live tail stopped: the server answered with ${answer} instead of an event stream.`
}
