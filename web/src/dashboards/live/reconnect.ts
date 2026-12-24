import * as z from "zod/mini"

import type { ApiError } from "@/api/errors"
import { parsePayload } from "@/lib/parse"

const minBackoffMs = 1_000
const maxBackoffMs = 30_000
const checkEveryFailures = 3

export const reconnectingGraceMs = 2_000

export function backoffDelay(
  attempt: number,
  random: () => number = Math.random
): number {
  const base = Math.min(minBackoffMs * 2 ** attempt, maxBackoffMs)
  return base / 2 + random() * (base / 2)
}

export function shouldCheckDashboard(failures: number): boolean {
  return failures > 0 && failures % checkEveryFailures === 0
}

export type AfterClosed = "reopen" | "stop" | "retry"

const closedFrame = z.object({ reason: z.string() })

export function afterClosed(data: string): AfterClosed {
  switch (parsePayload(closedFrame, data, null)?.reason) {
    case "lifetime":
      return "reopen"
    case "access_lost":
      return "stop"
    default:
      return "retry"
  }
}

export type GoneOutcome = "deleted" | "reload" | "keep"

function isGone(error: ApiError): boolean {
  return error.status === 404 || error.status === 403
}

export function goneOutcome(
  error: ApiError,
  announcedDeleted: boolean
): GoneOutcome {
  if (!isGone(error)) return "keep"
  return error.status === 404 && announcedDeleted ? "deleted" : "reload"
}
