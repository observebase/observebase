import { componentSchemas } from "@/api/schema.zod.gen"
import type { ChatMessage } from "@/chat/chat-messages"
import type { StartedThread } from "@/chat/started-threads"

import { fixture, type Partially } from "./api-fixtures"
import { chatMessage } from "./chat-messages"
import { observerActor } from "./run-question"

export function startedThread(
  patch: Partially<StartedThread> = {}
): StartedThread {
  return fixture(componentSchemas.ChatThreadRun, {
    thread_id: "t1",
    title: "Compare p95 across 5 deploys",
    request: "Compare the p95 of checkout across the last 5 deploys",
    run_id: "r8",
    parent_id: "r1",
    kind: "investigate",
    state: "running",
    step: "Reading traces for 2026.12.02-1",
    resolved_at: null,
    started_at: "2026-11-25T14:00:30Z",
    finished_at: null,
    cost_usd: null,
    result: null,
    ...patch,
  })
}

export function answeredWith(
  threads: StartedThread[],
  extra: ChatMessage[] = []
): ChatMessage[] {
  return [
    chatMessage({
      id: "m1",
      run: { id: "r1", kind: "ask", state: "succeeded" },
      threads,
    }),
    chatMessage({
      id: "m2",
      kind: "run",
      body: "I started two threads.",
      actor: observerActor,
      created_at: "2026-11-25T14:01:00Z",
      run: { id: "r1", kind: "ask", state: "succeeded" },
    }),
    ...extra,
  ]
}
