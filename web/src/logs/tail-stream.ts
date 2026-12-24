import * as z from "zod/mini"

import type { WireFrame } from "@/dashboards/queries"
import { parsePayload } from "@/lib/parse"
import { apiBase } from "@/lib/workspace-base"

export type TailEvent =
  | { type: "ready"; from: string }
  | { type: "lines"; frames: WireFrame[]; newest: string; truncated: boolean }
  | { type: "error"; code: string; error: string }

const linesPerEvent = 500
const firstStartMs = 10_000

export function tailUrl(
  uid: string,
  query: string,
  from: string | null,
  timezone: string | undefined
): string {
  const params = new URLSearchParams({ query })
  if (from !== null) params.set("from", from)
  params.set("limit", String(linesPerEvent))
  if (timezone !== undefined) params.set("timezone", timezone)
  return `${apiBase}/datasources/${encodeURIComponent(uid)}/tail?${params}`
}

const readyFrame = z.object({ from: z.string() })

const errorFrame = z.object({ code: z.string(), error: z.string() })

function linesFrame(frame: z.ZodMiniType<WireFrame>) {
  return z.object({
    frames: z.array(frame),
    newest: z.string(),
    truncated: z.catch(z.boolean(), false),
  })
}

export function parseTailEvent(
  name: string,
  data: string,
  frame: z.ZodMiniType<WireFrame>
): TailEvent | null {
  switch (name) {
    case "ready": {
      const raw = parsePayload(readyFrame, data, null)
      return raw === null ? null : { type: "ready", from: raw.from }
    }
    case "lines": {
      const raw = parsePayload(linesFrame(frame), data, null)
      return raw === null
        ? null
        : {
            type: "lines",
            frames: raw.frames,
            newest: raw.newest,
            truncated: raw.truncated,
          }
    }
    case "error": {
      const raw = parsePayload(errorFrame, data, null)
      return raw === null
        ? null
        : { type: "error", code: raw.code, error: raw.error }
    }
    default:
      return null
  }
}

export function tailStartFrom(newest: number | null, now: number): string {
  return new Date(newest ?? now - firstStartMs).toISOString()
}

const tailsPerUser = 5

export function tailFailureText(
  status: number,
  code: string,
  message: string
): string {
  if (status === 429 && code === "too_many_streams") {
    return `You have ${tailsPerUser} live tails open. Stop one to start another.`
  }
  return message
}
