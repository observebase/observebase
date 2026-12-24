import type { HistoryState } from "@tanstack/react-router"
import * as z from "zod/mini"

import { componentSchemas } from "@/api/schema.zod.gen"
import { isRecord } from "@/lib/parse"

import type { CustomAgent } from "./queries"
import type { CarriedSession, DescribeSession } from "./use-describe"

const carried = z.object({
  turns: z.array(
    z.object({ request: z.string(), draft: componentSchemas.CustomAgentDraft })
  ),
  staleRequests: z.optional(z.nullable(z.array(z.string()))),
  edited: z.optional(z.nullable(componentSchemas.CustomAgentDraft)),
  text: z.optional(z.string()),
})

export function carriedSession(
  value: unknown,
  agent: Pick<CustomAgent, "id" | "version">
): CarriedSession | undefined {
  const parsed = z.safeParse(carried, value)
  if (!parsed.success) return undefined
  const { turns, staleRequests = null, edited = null, text = "" } = parsed.data
  const drafts = edited === null ? turns.map((t) => t.draft) : [edited]
  if (!drafts.every((draft) => draft.change?.agent_id === agent.id)) {
    return undefined
  }
  const moved = drafts.at(-1)?.change?.base_version !== agent.version
  const kept = moved && turns.length === 0 ? null : edited
  const stale =
    staleRequests ??
    (moved && turns.length > 0 ? turns.map((turn) => turn.request) : null)
  if (turns.length === 0 && stale === null && kept === null && text === "") {
    return undefined
  }
  return { turns, edited: kept, text, staleRequests: stale }
}

export function carryState(
  session: Pick<DescribeSession, "turns" | "staleRequests" | "latest">,
  text: string
): HistoryState {
  const edited =
    session.latest === null || session.latest === session.turns.at(-1)?.draft
      ? null
      : session.latest
  const state: Record<string, unknown> = {
    modifyCarry: {
      turns: session.turns,
      staleRequests: session.staleRequests,
      edited,
      text,
    },
  }
  return state
}

export function carriedOf(state: unknown): unknown {
  return isRecord(state) ? state.modifyCarry : undefined
}
