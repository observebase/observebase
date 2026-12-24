import * as z from "zod/mini"

import type { components } from "@/api/schema.gen"
import { validItems } from "@/lib/parse"
import { lowerFirst } from "@/lib/text"

type MergeConflict = components["schemas"]["MergeConflict"]
export type ApiIssue = { path: string; code: string; message: string }

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly issues: ApiIssue[]
  readonly latestVersion: number | undefined
  readonly retryAfterMs: number | undefined
  readonly ref: string | undefined
  readonly conflicts: MergeConflict[]
  readonly requestedAt: string | undefined

  constructor(
    status: number,
    code: string,
    message: string,
    issues: ApiIssue[] = [],
    latestVersion?: number,
    retryAfterMs?: number,
    ref?: string,
    conflicts: MergeConflict[] = [],
    requestedAt?: string
  ) {
    super(message)
    this.name = "ApiError"
    this.status = status
    this.code = code
    this.issues = issues
    this.latestVersion = latestVersion
    this.retryAfterMs = retryAfterMs
    this.ref = ref
    this.conflicts = conflicts
    this.requestedAt = requestedAt
  }
}

export function failedQueryText(error: ApiError): string {
  return error.ref === undefined
    ? error.message
    : `Query ${error.ref} failed: ${lowerFirst(error.message)}`
}

export const unreachableText =
  "Could not reach the server. Check your connection and try again."

export class NetworkError extends Error {
  constructor(message: string, options?: ErrorOptions) {
    super(message, options)
    this.name = "NetworkError"
  }
}

export function sentence(text: string): string {
  const trimmed = text.trimEnd()
  if (trimmed === "") return ""
  const capitalized = trimmed.charAt(0).toUpperCase() + trimmed.slice(1)
  return /[.!?]$/.test(capitalized) ? capitalized : `${capitalized}.`
}

export type ProblemTexts = {
  codes?: Readonly<Record<string, string | ((error: ApiError) => string)>>
  notFound?: string
  fallback?: string
}

const sharedCodes: Readonly<Record<string, string>> = {
  unexpected_response:
    "The server sent a response this page does not understand. Reload the page and try again.",
}

export function problemText(
  error: unknown,
  {
    codes = {},
    notFound,
    fallback = "Something went wrong. Try again.",
  }: ProblemTexts = {}
): string {
  if (error instanceof NetworkError) return unreachableText
  if (!(error instanceof ApiError)) return fallback
  const coded = Object.hasOwn(codes, error.code)
    ? codes[error.code]
    : Object.hasOwn(sharedCodes, error.code)
      ? sharedCodes[error.code]
      : undefined
  if (coded !== undefined) {
    return typeof coded === "string" ? coded : coded(error)
  }
  if (error.status === 404 && notFound !== undefined) return notFound
  return sentence(error.message) || fallback
}

export function loadProblemText(error: unknown): string {
  return problemText(error)
}

const text = z.catch(z.optional(z.string().check(z.minLength(1))), undefined)

const issueBody = z.object({
  path: z.string(),
  code: z.string(),
  message: z.string(),
})

const conflictBody = z.object({
  kind: z.enum(["panel", "variable", "setting"]),
  id: z.string(),
  reason: z.enum(["both_changed", "changed_and_removed", "invalid"]),
  message: z.string(),
})

const accessLevelNames = {
  view: "View",
  comment: "Comment",
  edit: "Edit",
  manage: "Manage",
} as const

const errorBody = z.catch(
  z.object({
    code: text,
    error: text,
    needed_access: z.catch(
      z.optional(z.enum(["view", "comment", "edit", "manage"])),
      undefined
    ),
    needed_role: text,
    folder_title: text,
    latest_version: z.catch(z.optional(z.int()), undefined),
    ref: text,
    requested_at: text,
    issues: z.catch(validItems<ApiIssue>(issueBody), []),
    conflicts: z.catch(validItems<MergeConflict>(conflictBody), []),
  }),
  { issues: [], conflicts: [] }
)

type ErrorBody = z.output<typeof errorBody>

function readRetryAfterMs(response: Response): number | undefined {
  const header = response.headers.get("Retry-After")
  if (header === null || header.trim() === "") return undefined
  const seconds = Number(header)
  if (!Number.isFinite(seconds) || seconds < 0) return undefined
  return seconds * 1000
}

function neededText(fields: ErrorBody): string {
  const access = fields.needed_access
  if (access !== undefined) {
    return fields.folder_title !== undefined
      ? `it needs ${accessLevelNames[access]} on ${fields.folder_title}`
      : `it needs ${accessLevelNames[access]} on the folder`
  }
  const role = fields.needed_role
  if (role !== undefined) {
    return `it needs the ${role.charAt(0).toUpperCase()}${role.slice(1)} role`
  }
  return ""
}

export function toApiError(response: Response, body: unknown): ApiError {
  const fields = z.parse(errorBody, body)
  const code = fields.code ?? "unknown"
  const base = fields.error ?? `Request failed (${response.status})`
  const needed = code === "forbidden_role" ? neededText(fields) : ""
  const message = needed === "" ? base : `${base}; ${needed}`
  return new ApiError(
    response.status,
    code,
    message,
    fields.issues,
    fields.latest_version,
    readRetryAfterMs(response),
    fields.ref,
    fields.conflicts,
    fields.requested_at
  )
}

export function unwrap<T>(result: {
  data?: T
  error?: unknown
  response: Response
}): T {
  if (!result.response.ok || result.error !== undefined) {
    throw toApiError(result.response, result.error)
  }
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- openapi-fetch types data optional on every result; validateResponses has checked a success body against its route's schema
  return result.data as T
}

const retryableStatuses = new Set([429, 502, 503, 504])

export const maxRetryDelayMs = 30_000

export function isRetryable(error: unknown): boolean {
  if (error instanceof NetworkError) return true
  if (
    !(error instanceof ApiError) ||
    !retryableStatuses.has(error.status) ||
    error.code === "query_timeout"
  ) {
    return false
  }
  return (
    error.retryAfterMs === undefined || error.retryAfterMs <= maxRetryDelayMs
  )
}

export async function resendOnceOffline<T>(
  clientId: string | undefined,
  send: () => Promise<T>
): Promise<T> {
  try {
    return await send()
  } catch (error) {
    if (clientId === undefined || !(error instanceof NetworkError)) throw error
    return send()
  }
}
