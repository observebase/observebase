import * as z from "zod/mini"

import { parsePayload } from "@/lib/parse"

export type DashboardEvent =
  | { type: "ready"; dashboardId: string; latestVersion: number }
  | { type: "resync"; dashboardId: string }
  | { type: "role.changed"; dashboardId: string }
  | {
      type: "version.created"
      dashboardId: string
      version: number
      summary: string
      authorName: string
    }
  | { type: "dashboard.deleted"; dashboardId: string; authorName: string }
  | {
      type:
        | "dashboard.moved"
        | "comment.created"
        | "comment.updated"
        | "revision.updated"
        | "proposal.updated"
      dashboardId: string
    }

const text = z.string().check(z.minLength(1))

const versionNumber = z.int().check(z.positive())

const authorName = z.catch(
  z.pipe(
    z.object({ name: z.string() }),
    z.transform((author) => author.name)
  ),
  ""
)

const frame = z.object({ dashboard_id: text })

const frames = {
  ready: z.object({ dashboard_id: text, latest_version: versionNumber }),
  "version.created": z.object({
    dashboard_id: text,
    version: versionNumber,
    summary: z.catch(z.string(), ""),
    author: authorName,
  }),
  "dashboard.deleted": z.object({ dashboard_id: text, author: authorName }),
}

const plainEvents = new Set([
  "resync",
  "role.changed",
  "dashboard.moved",
  "comment.created",
  "comment.updated",
  "revision.updated",
  "proposal.updated",
] as const)

type PlainEvent = typeof plainEvents extends Set<infer T> ? T : never

function isPlain(name: string): name is PlainEvent {
  const known: ReadonlySet<string> = plainEvents
  return known.has(name)
}

export function parseEvent(
  eventName: string,
  data: string
): DashboardEvent | null {
  switch (eventName) {
    case "ready": {
      const raw = parsePayload(frames.ready, data, null)
      return raw === null
        ? null
        : {
            type: "ready",
            dashboardId: raw.dashboard_id,
            latestVersion: raw.latest_version,
          }
    }
    case "version.created": {
      const raw = parsePayload(frames["version.created"], data, null)
      return raw === null
        ? null
        : {
            type: "version.created",
            dashboardId: raw.dashboard_id,
            version: raw.version,
            summary: raw.summary,
            authorName: raw.author,
          }
    }
    case "dashboard.deleted": {
      const raw = parsePayload(frames["dashboard.deleted"], data, null)
      return raw === null
        ? null
        : {
            type: "dashboard.deleted",
            dashboardId: raw.dashboard_id,
            authorName: raw.author,
          }
    }
    default: {
      if (!isPlain(eventName)) return null
      const raw = parsePayload(frame, data, null)
      return raw === null
        ? null
        : { type: eventName, dashboardId: raw.dashboard_id }
    }
  }
}
