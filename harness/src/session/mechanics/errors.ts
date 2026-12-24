import { isRecord } from "../../narrow"
import { RefusedRequest } from "../../net/guarded-fetch"
import { ProxyFailed } from "../../net/proxy"
import type { Finish } from "../model"
import { CallError, type CallDetails, type CallFailure } from "../types"
import { parseRetryAfter } from "./retry"
import { truncateUtf8 } from "./compact"

export const maxProviderMessageBytes = 1024
export const redactedKey = "[redacted]"

const refusedKeyStatuses = new Set([401, 403])
const refusedKeyTypes = new Set([
  "authentication_error",
  "permission_error",
  "invalid_authentication",
])
const refusedKeyCodes = new Set([
  "invalid_api_key",
  "incorrect_api_key",
  "invalid_authentication",
  "authentication_error",
  "permission_denied",
  "permission_error",
])

const plainToken = /^[A-Za-z0-9_.:-]{1,128}$/
const loneSurrogates =
  /[\ud800-\udbff](?![\udc00-\udfff])|(?<![\ud800-\udbff])[\udc00-\udfff]/g
const notPrintable = /[^\p{L}\p{M}\p{N}\p{P}\p{S} ]/gu

export type ErrorContext = {
  provider: string
  apiKey: string
  logProviderErrors: boolean
  requestIdHeader: string
  turn: AbortSignal
  call: AbortSignal
}

export function isPlainToken(text: string): boolean {
  return plainToken.test(text)
}

function plain(value: unknown): string {
  const text =
    typeof value === "number" && Number.isInteger(value) ? String(value) : value
  return typeof text === "string" && isPlainToken(text) ? text : ""
}

export function scrubMessage(message: string, apiKey: string): string {
  const keyless =
    apiKey === "" ? message : message.split(apiKey).join(redactedKey)
  const printable = keyless
    .replace(loneSurrogates, "")
    .replace(notPrintable, " ")
    .trim()
  return truncateUtf8(printable, maxProviderMessageBytes)
}

function parsedBody(error: Record<string, unknown>): unknown {
  if (error["data"] !== undefined) {
    return error["data"]
  }
  const body = error["responseBody"]
  if (typeof body !== "string") {
    return undefined
  }
  try {
    return JSON.parse(body)
  } catch {
    return undefined
  }
}

function header(headers: unknown, name: string): string | undefined {
  if (!isRecord(headers)) {
    return undefined
  }
  for (const [key, value] of Object.entries(headers)) {
    if (key.toLowerCase() === name && typeof value === "string") {
      return value
    }
  }
  return undefined
}

function statusOf(error: unknown): number | undefined {
  if (!isRecord(error)) {
    return undefined
  }
  const status = error["statusCode"]
  return typeof status === "number" && Number.isInteger(status) && status > 0
    ? status
    : streamedStatusOf(error["code"])
}

function streamedStatusOf(code: unknown): number | undefined {
  return (typeof code === "number" || typeof code === "string") &&
    /^[45]\d\d$/.test(String(code))
    ? Number(code)
    : undefined
}

function detailsOf(error: Record<string, unknown>, ctx: ErrorContext) {
  const body = parsedBody(error)
  const envelope =
    isRecord(body) && isRecord(body["error"]) ? body["error"] : {}
  const requestId = plain(header(error["responseHeaders"], ctx.requestIdHeader))
  const retryAfterMs = parseRetryAfter(
    header(error["responseHeaders"], "retry-after")
  )
  const details: CallDetails = {
    type: plain(envelope["type"]),
    code: plain(envelope["code"]),
    param: plain(envelope["param"]),
    requestId,
    retryAfterMs,
  }
  const message = envelope["message"]
  if (typeof message === "string") {
    return { ...details, providerMessage: message }
  }
  return details
}

function failureOf(status: number, details: CallDetails): CallFailure {
  if (status === 429) {
    return "rate_limited"
  }
  const refusedKey =
    refusedKeyStatuses.has(status) ||
    refusedKeyTypes.has(details.type ?? "") ||
    refusedKeyCodes.has(details.code ?? "")
  return refusedKey ? "provider_auth" : "provider_error"
}

export function toCallError(
  error: unknown,
  ctx: ErrorContext,
  idle: CallError | undefined
): unknown {
  if (idle !== undefined) {
    return idle
  }
  if (ctx.turn.aborted) {
    return ctx.turn.reason
  }
  const status = statusOf(error)
  if (status !== undefined && isRecord(error)) {
    const { providerMessage, ...details } = detailsOf(error, ctx)
    const failure = failureOf(status, details)
    const loggable =
      ctx.logProviderErrors &&
      failure !== "provider_auth" &&
      providerMessage !== undefined
    return new CallError(
      ctx.provider,
      failure,
      status,
      false,
      loggable
        ? {
            ...details,
            providerMessage: scrubMessage(providerMessage, ctx.apiKey),
          }
        : details
    )
  }
  if (ctx.call.aborted) {
    return new CallError(ctx.provider, "call_timeout")
  }
  return new CallError(
    ctx.provider,
    "provider_error",
    0,
    false,
    unansweredDetails(error)
  )
}

function unansweredDetails(error: unknown): CallDetails {
  if (error instanceof RefusedRequest) {
    return { reason: "request_refused", reasonDetail: error.refusal }
  }
  if (error instanceof ProxyFailed) {
    return { reason: "proxy_failed", reasonDetail: error.detail }
  }
  if (error instanceof Error) {
    return { reason: "request_failed", reasonDetail: plain(error.name) }
  }
  if (isRecord(error)) {
    return { reason: "stream_error", reasonDetail: plain(error["type"]) }
  }
  return { reason: "stream_aborted" }
}

export function unknownFinish(provider: string, finish: Finish): CallError {
  return new CallError(provider, "provider_error", 0, false, {
    reason: "unknown_finish",
    reasonDetail: plain(finish.raw),
  })
}
