import { componentSchemas } from "@/api/schema.zod.gen"
import type { components } from "@/api/schema.gen"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { editor, type SentRequest } from "@/test/signed-in"

const agent = fixture(componentSchemas.AgentInfo, {
  available: true,
  model: "m1",
  effort: null,
})

export function request(
  patch: Partially<ObservebaseRequest> = {}
): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    kind: "investigate",
    state: "succeeded",
    status: "succeeded",
    started_at: "2026-12-09T13:41:00Z",
    finished_at: "2026-12-09T13:43:10Z",
    requested_by: { kind: "user", id: editor.id, name: "Ada" },
    steps: [
      fixture(componentSchemas.AgentStep, {
        message: "Queried checkout 5xx rate by route",
        status: "ok",
        duration_ms: 2100,
      }),
    ],
    live_text: null,
    usage: null,
    allowed_actions: ["rerun"],
    can_cancel: false,
    read_only: false,
    from: "2026-12-09T13:40:00Z",
    to: "2026-12-09T14:00:00Z",
    scope: null,
    finding: fixture(componentSchemas.Finding, {
      id: "f1",
      title: "payment timed out after its 13:40 deploy",
      markdown: "payment started timing out at 13:42",
      claims: [
        {
          text: "payment started timing out at 13:42",
          evidence: ["evidence-1"],
          inferred: false,
        },
      ],
      evidence: [{ id: "evidence-1", title: "payment request timeouts" }],
      evidence_windows: [],
      observation_id: null,
      ruled_out: ["Redis failover"],
      hypotheses: [],
      confidence: "high",
      from: "2026-12-09T13:40:00Z",
      to: "2026-12-09T14:00:00Z",
      as_of: null,
      checked: [],
      not_checked: [],
    }),
    ...patch,
  })
}

type Thread = components["schemas"]["ChatMessageThread"]

export function root(
  resolvedAt: string | null = null,
  queuedTurn: Thread["queued_turn"] = null,
  question: Thread["question"] = null
) {
  return chatMessage({
    id: "m1",
    body: "Why did checkout 5xx jump at 13:40?",
    created_at: "2026-12-09T13:41:00Z",
    run: { id: "r1", kind: "investigate", state: "succeeded" },
    thread: {
      replies: 1,
      last_reply_at: null,
      resolved_at: resolvedAt,
      queued_turn: queuedTurn,
      question,
      digest: {
        v: 1,
        root: "Why did checkout 5xx jump at 13:40?",
        run: { id: "r1", state: "succeeded", result_kind: "answer" },
        answer: { title: "payment timed out after its 13:40 deploy" },
      },
    },
  })
}

export function reply() {
  return fixture(componentSchemas.Message, {
    id: "m2",
    thread_id: "m1",
    is_root: false,
    body: "Rolled payment back",
    created_at: "2026-12-09T13:58:00Z",
    can_edit: false,
    can_delete: false,
    mentions: [],
    reactions: [],
  })
}

export function chatReply() {
  return chatMessage({
    id: "m2",
    body: "Rolled payment back",
    created_at: "2026-12-09T13:58:00Z",
  })
}

export function messagesRoute(rootOf: () => ReturnType<typeof root>) {
  return ({ search }: { search: URLSearchParams }) =>
    search.get("thread_id") === null
      ? chatMessages([rootOf()])
      : {
          ...chatMessages([chatReply()]),
          queued_turn: rootOf().thread?.queued_turn ?? null,
        }
}

function chatDetail(visibility: "private" | "shared") {
  return fixture(componentSchemas.ChatDetail, {
    chat: fixture(componentSchemas.Chat, {
      id: "c1",
      title: "Checkout incident",
      visibility,
      dashboard_id: null,
      observation_id: null,
      read_only: false,
      queued_turn: null,
      threads: { total: 1, running: 0, open: 1, resolved: 0 },
    }),
    turns: [],
  })
}

export function routes(
  run: ObservebaseRequest,
  extra: Record<string, unknown> = {},
  resolvedAt: string | null = null
) {
  return {
    "GET /agent": agent,
    "GET /chats/c1/messages": messagesRoute(() => root(resolvedAt)),
    "GET /chats/c1": chatDetail("private"),
    "GET /runs/r1": { request: run },
    ...extra,
  }
}

const sharedPageSize = 100

function sharedPages(
  thread: Partially<components["schemas"]["Thread"]>,
  messages: readonly components["schemas"]["Message"][]
) {
  return (asked: Request | SentRequest) => {
    const search =
      asked instanceof Request ? new URL(asked.url).searchParams : asked.search
    const cursor = search.get("cursor")
    const from = messages.findIndex((message) => message.id === cursor) + 1
    const page = messages.slice(from, from + sharedPageSize)
    return fixture(componentSchemas.ThreadPage, {
      threads: [fixture(componentSchemas.Thread, { id: "t1", ...thread })],
      messages: page,
      next_cursor:
        from + page.length < messages.length ? (page.at(-1)?.id ?? null) : null,
      can_comment: true,
    })
  }
}

export function sharedRoutes(
  run: ObservebaseRequest,
  thread: Partially<components["schemas"]["Thread"]> = {},
  messages: components["schemas"]["Message"][] = [reply()]
) {
  return routes(run, {
    "GET /chats/c1": chatDetail("shared"),
    "GET /threads/m1/messages": sharedPages(thread, messages),
  })
}
