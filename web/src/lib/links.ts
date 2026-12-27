import type { LogsSearch } from "@/logs/search"
import type { MetricsSearch } from "@/metrics/search"
import type { TraceSearch } from "@/traces/search"

import { stringifySearch } from "./search"
import { traceIdToken } from "./trace-id"

const maxSlugLength = 60
const historySegment = "versions"

export function slugOf(title: string): string {
  const slug = title
    .replace(/[A-Z]/g, (letter) => letter.toLowerCase())
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, maxSlugLength)
    .replace(/-+$/, "")
  return slug === historySegment ? "" : slug
}

function slugParam(title: string | undefined): string | undefined {
  return title === undefined ? undefined : slugOf(title) || undefined
}

export function dashboardLink(dashboardId: string, title?: string) {
  return {
    to: "/d/$dashboardId/{-$slug}",
    params: { dashboardId, slug: slugParam(title) },
  } as const
}

function path(...segments: string[]): string {
  return "/" + segments.map(encodeURIComponent).join("/")
}

export function dashboardPath(dashboardId: string, title?: string): string {
  const slug = slugParam(title)
  return slug === undefined
    ? path("d", dashboardId)
    : path("d", dashboardId, slug)
}

export function folderPath(folderId: string): string {
  return path("f", folderId)
}

export function runPath(requestId: string): string {
  return path("c", requestId)
}

export function chatPath(chatId: string): string {
  return path("chats", chatId)
}

export function chatMessagePath(chatId: string, messageId: string): string {
  return `${chatPath(chatId)}?message=${encodeURIComponent(messageId)}`
}

export function threadPath(chatId: string, threadId: string): string {
  return path("chats", chatId, "t", threadId)
}

export function runLink(requestId: string) {
  return { to: "/c/$requestId", params: { requestId } } as const
}

export function chatLink(chatId: string) {
  return { to: "/chats/$chatId", params: { chatId } } as const
}

export function chatThreadLink(chatId: string, threadId: string) {
  return {
    to: "/chats/$chatId/t/$threadId",
    params: { chatId, threadId },
  } as const
}

export function agentMessageLink(customAgentId: string, message: string) {
  return {
    to: "/agents/custom/$customAgentId",
    params: { customAgentId },
    search: { message },
  } as const
}

export function agentRunLink(customAgentId: string, threadId: string) {
  return {
    to: "/agents/custom/$customAgentId/runs/$threadId",
    params: { customAgentId, threadId },
  } as const
}

export function findingPath(findingId: string): string {
  return path("findings", findingId)
}

export function observationPath(observationId: string): string {
  return path("o", observationId)
}

export function askLink(prompt: string, dashboard?: string) {
  return {
    to: "/ask",
    search: {
      prompt,
      ...(dashboard === undefined ? {} : { dashboard }),
    },
  } as const
}

export function observationLink(observationId: string) {
  return { to: "/o/$observationId", params: { observationId } } as const
}

export function observationsLink(search?: { new?: "1" }) {
  return { to: "/observations", search: search ?? {} } as const
}

export function knowledgePath(knowledgeId: string): string {
  return path("knowledge", knowledgeId)
}

export function knowledgeLink(knowledgeId: string) {
  return { to: "/knowledge/$knowledgeId", params: { knowledgeId } } as const
}

export function knowledgeProposalLink(proposalId: string) {
  return {
    to: "/knowledge/proposals/$proposalId",
    params: { proposalId },
  } as const
}

export function proposalPath(proposalId: string): string {
  return path("proposals", proposalId)
}

export function proposalLink(proposalId: string) {
  return { to: "/proposals/$proposalId", params: { proposalId } } as const
}

export function actionRequestLink(requestId: string) {
  return { to: "/action-requests/$requestId", params: { requestId } } as const
}

export function proposalPreviewLink(proposalId: string) {
  return {
    to: "/proposals/$proposalId/preview",
    params: { proposalId },
  } as const
}

export function logsLink(uid: string, search: LogsSearch = {}) {
  return {
    to: "/logs/$datasourceUid",
    params: { datasourceUid: uid },
    search,
  } as const
}

export function tracesLink(uid: string, search: TraceSearch = {}) {
  return {
    to: "/traces/$datasourceUid",
    params: { datasourceUid: uid },
    search,
  } as const
}

export function metricsLink(uid: string, search: MetricsSearch = {}) {
  return {
    to: "/explore/metrics/$datasourceUid",
    params: { datasourceUid: uid },
    search,
  } as const
}

export function metricsPath(uid: string): string {
  return path("explore", "metrics", uid)
}

export function logsPath(uid: string): string {
  return path("logs", uid)
}

export function tracesPath(uid: string): string {
  return path("traces", uid)
}

export function logsUrl(uid: string, search: LogsSearch = {}): string {
  return logsPath(uid) + stringifySearch(search)
}

type TraceRange = { from: string; to: string }

function traceSearch(
  datasourceUid: string,
  range: TraceRange | undefined,
  span: string | undefined,
  observation: string | undefined
) {
  return {
    ds: datasourceUid,
    ...(range === undefined ? {} : { from: range.from, to: range.to }),
    ...(span === undefined ? {} : { span }),
    ...(observation === undefined ? {} : { observation }),
  }
}

export function traceLink(
  traceId: string,
  datasourceUid: string,
  range?: TraceRange,
  span?: string,
  observation?: string
) {
  return {
    to: "/t/$traceId",
    params: { traceId },
    search: traceSearch(datasourceUid, range, span, observation),
  } as const
}

export function traceUrl(
  traceId: string,
  datasourceUid: string,
  range?: TraceRange,
  span?: string,
  observation?: string
): string {
  return (
    path("t", traceId) +
    stringifySearch(traceSearch(datasourceUid, range, span, observation))
  )
}

const idSlot = "traceidslot"
const fromSlot = "fromslot"
const toSlot = "toslot"

export function traceUrlTemplate(datasourceUid: string): string {
  return traceUrl(idSlot, datasourceUid, { from: fromSlot, to: toSlot })
    .replace(idSlot, traceIdToken)
    .replace(fromSlot, "${__from}")
    .replace(toSlot, "${__to}")
}
