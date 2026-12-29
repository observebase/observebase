import type { Thread } from "@/comments/thread-queries"
import type { ObservebaseRequest } from "@/observebase/queries"
import type { ModelEntry } from "@/conversation/model-choice"
import { waitingWords, type RunQuestion } from "@/question/question-model"

import { isWorking, type ChatMessage } from "../chat-messages"
import {
  clockTime,
  messageKind,
  digestMood,
  digestTitle,
  durationText,
  outcomeWord,
  resumesAfter,
  runKindWord,
} from "../message-model"

export const queuedLineText = "Queued: starts when this step ends"

export type ThreadTab = "thread" | "trace" | "evidence"

export function threadWorking(
  request: Pick<ObservebaseRequest, "state"> | undefined
): boolean {
  return request !== undefined && isWorking(request.state)
}

export function isPaused(
  request: Pick<ObservebaseRequest, "state"> | undefined
): boolean {
  return request?.state === "input_required"
}

export function runAtText(
  root: ChatMessage,
  request: ObservebaseRequest | undefined
): string {
  const label =
    request === undefined && root.run == null ? "Thread at" : "Run at"
  return `${label} ${clockTime(request?.started_at ?? root.created_at)}`
}

export function threadStatusLine(
  root: ChatMessage,
  request: ObservebaseRequest | undefined
): string {
  const digest = root.thread?.digest
  const kind =
    request === undefined
      ? runKindWord(root.run?.kind)
      : requestKindWord(request, root.run?.kind)
  const progress =
    request !== undefined && isPaused(request)
      ? waitingWords(request.question)
      : request !== undefined && threadWorking(request)
        ? `step ${request.steps.length}`
        : digestMood(digest) === "working"
          ? null
          : outcomeWord(digest)
  return [runAtText(root, request), kind, progress]
    .filter((part) => part !== null)
    .join(" · ")
}

export function replyRunStatus(reply: {
  run?: { status: string } | null
}): "queued" | "running" | null {
  const status = reply.run?.status
  return status === "queued" || status === "running" ? status : null
}

export function repliesBesideRunCard(
  replies: readonly ChatMessage[],
  total: number,
  runId: string | null
): { messages: ChatMessage[]; total: number } {
  const messages = replies.filter(
    (reply) => runId === null || reply.kind !== "run" || reply.run?.id !== runId
  )
  return {
    messages,
    total: Math.max(
      total - (replies.length - messages.length),
      messages.length
    ),
  }
}

export function sharedRepliesBesideRunCard<
  Reply extends {
    actor: { run_id: string | null }
    question?: RunQuestion | null
  },
>(replies: readonly Reply[], runId: string | null): Reply[] {
  return replies.filter(
    (reply) =>
      runId === null || reply.actor.run_id !== runId || reply.question != null
  )
}

type AnsweringReply = {
  actor: {
    run_id: string | null
    agent?: { kind: string; name: string } | null
    label: string
  }
  answer?: unknown
}

export function answeredRun(reply: AnsweringReply): string | null {
  return (reply.answer ?? null) === null ? null : reply.actor.run_id
}

export function answeringAgent(reply: AnsweringReply): string | null {
  return reply.actor.agent?.kind === "custom" ? reply.actor.label : null
}

export function runCardAfter(
  replies: readonly {
    id: string
    actor: { run_id: string | null }
    run?: { id: string } | null
    question?: RunQuestion | null
  }[],
  runId: string | null
): string | null {
  if (runId === null) return null
  return (
    resumesAfter(replies, runId) ??
    replies.find((reply) => reply.question == null && reply.run?.id === runId)
      ?.id ??
    null
  )
}

export function runCardId(
  root: ChatMessage | undefined,
  runId: string | null
): string | null {
  if (root === undefined || messageKind(root) === "answer") return null
  return root.run === null || root.run.id === runId ? runId : null
}

export function threadTitle(
  root: ChatMessage,
  request: ObservebaseRequest | undefined
): string {
  return digestTitle(root, request)
}

export function runAuthorName(
  assignedTo: string | null | undefined,
  customAgent: string | null | undefined
): string {
  return assignedTo ?? customAgent ?? "Observer"
}

export function costText(request: ObservebaseRequest): string | null {
  const cost = request.usage?.cost_usd
  if (cost === null || cost === undefined) return null
  return cost > 0 && cost < 0.01 ? "<$0.01" : `$${cost.toFixed(2)}`
}

type ModelName = Pick<ModelEntry, "id" | "model" | "label" | "environment">

export function modelLabel(
  model: string,
  models: readonly ModelName[]
): string {
  const entry = models.find(
    (candidate) =>
      candidate.id === model ||
      (candidate.environment && candidate.model === model)
  )
  return entry?.label || model
}

function modelText(
  request: ObservebaseRequest,
  models: readonly ModelName[]
): string | null {
  if (request.model === undefined || request.model === null) return null
  const name = modelLabel(request.model, models)
  const effort = request.effort
  return effort === undefined || effort === null || effort === ""
    ? name
    : `${name}, ${effort.charAt(0).toUpperCase()}${effort.slice(1)}`
}

const finishedVerbs: Record<string, string> = {
  ask: "Answered in",
  investigate: "Investigated for",
  revise: "Built in",
  build: "Built in",
  search: "Searched in",
}

function counted(count: number, one: string, many: string): string {
  return `${count} ${count === 1 ? one : many}`
}

function workText(kind: string, steps: ObservebaseRequest["steps"]): string {
  if (kind === "ask") {
    const queries = steps.filter((step) => step.query !== undefined).length
    if (queries > 0) return counted(queries, "query", "queries")
  }
  return counted(steps.length, "step", "steps")
}

function stoppedText(request: ObservebaseRequest): string {
  const by = request.canceled_by
  const bySomeoneElse =
    by != null && by.name !== "" && by.id !== request.requested_by.id
  return bySomeoneElse ? `Stopped by ${by.name}` : "Stopped"
}

function outcomeText(kind: string, request: ObservebaseRequest): string {
  const took = durationText(request.started_at, request.finished_at)
  if (request.state === "failed") {
    return took === null ? "Failed" : `Failed after ${took}`
  }
  if (request.state === "canceled") {
    const stopped = stoppedText(request)
    return took === null ? stopped : `${stopped} after ${took}`
  }
  const verb = finishedVerbs[kind] ?? "Ran for"
  return took === null ? verb.replace(/ (in|for)$/, "") : `${verb} ${took}`
}

function answeredKind(kind: string, request: ObservebaseRequest): string {
  return (request.result_kind === "answer" ||
    request.result_kind === "observation") &&
    (kind === "build" || kind === "revise")
    ? "ask"
    : kind
}

export function requestKindWord(
  request: ObservebaseRequest,
  kind: string = request.kind
): string | null {
  const shown = answeredKind(kind, request)
  const madeNoBuild = shown === "build" && request.build === null
  return madeNoBuild ? null : runKindWord(shown)
}

export function answerLineText(
  kind: string,
  request: ObservebaseRequest
): string {
  const shown = answeredKind(kind, request)
  return `${outcomeText(shown, request)} · ${workText(shown, request.steps)}`
}

function pausedText(request: ObservebaseRequest): string {
  const worked = durationText(
    request.started_at,
    request.question?.asked_at ?? null
  )
  const paused = worked === null ? "Paused" : `Paused after ${worked}`
  return `${paused} · ${counted(request.steps.length, "step", "steps")}`
}

export function liveLineText(request: ObservebaseRequest): string {
  if (isPaused(request)) return pausedText(request)
  if (request.state === "canceling") return "Stopping"
  const step = request.steps
    .findLast((each) => each.status === "ok")
    ?.message.trim()
  if (step) return step
  const live = request.live_text?.trim()
  return live ? live : "Thinking"
}

export function runCardMeta(
  request: ObservebaseRequest,
  models: readonly ModelName[] = []
): string {
  const steps = request.steps.length
  return [
    `${steps} ${steps === 1 ? "step" : "steps"}`,
    durationText(request.started_at, request.finished_at),
    costText(request),
    modelText(request, models),
  ]
    .filter((part) => part !== null)
    .join(" · ")
}

export function runLineText(
  request: ObservebaseRequest,
  models: readonly ModelName[] = []
): string {
  return [
    requestKindWord(request),
    modelText(request, models),
    durationText(request.started_at, request.finished_at),
    costText(request),
  ]
    .filter((part) => part !== null)
    .join(" · ")
}

type ThreadActions = {
  stop: boolean
  resolve: boolean
  reopen: boolean
  rerun: boolean
}

export function threadActions(
  root: ChatMessage,
  request: ObservebaseRequest | undefined,
  shared: Pick<Thread, "allowed_actions"> | undefined
): ThreadActions {
  const working = threadWorking(request)
  const resolved = root.thread?.resolved_at != null
  const may = (action: Thread["allowed_actions"][number]) =>
    shared === undefined
      ? root.thread?.digest?.run !== undefined ||
        request !== undefined ||
        (root.thread?.replies ?? 0) > 0
      : shared.allowed_actions.includes(action)
  return {
    stop: working && request?.can_cancel === true,
    resolve: !working && !resolved && may("resolve"),
    reopen: !working && resolved && may("reopen"),
    rerun: !working && request?.allowed_actions.includes("rerun") === true,
  }
}

const countNouns: Record<ThreadTab, readonly [string, string]> = {
  thread: ["reply", "replies"],
  trace: ["step", "steps"],
  evidence: ["item", "items"],
}

export function tabAriaLabel(
  label: string,
  tab: ThreadTab,
  count: number
): string {
  if (count <= 0) return label
  const [one, many] = countNouns[tab]
  return `${label}, ${count} ${count === 1 ? one : many}`
}

export function tabCounts(
  replies: number,
  request: ObservebaseRequest | undefined,
  traced: ObservebaseRequest | undefined
): Record<ThreadTab, number> {
  return {
    thread: replies,
    trace: traced?.steps.length ?? 0,
    evidence: request?.finding?.evidence.length ?? 0,
  }
}
