import { createAnthropic } from "@ai-sdk/anthropic"
import type { LanguageModelV4, LanguageModelV4Message } from "@ai-sdk/provider"
import { z } from "zod"
import { providerFetch } from "../net/guarded-fetch"
import type { ModelSettings } from "../protocol"
import { ModelSession, type Adapter, type Finish } from "./model"
import { unknownFinish } from "./mechanics/errors"
import type { RetryEnv } from "./mechanics/retry"
import {
  knownSpend,
  type Session,
  type Spend,
  type Start,
  type StopReason,
} from "./types"

export const anthropicName = "anthropic"
export const anthropicApiRoot = "https://api.anthropic.com"

const ephemeral = { anthropic: { cacheControl: { type: "ephemeral" } } }

export type SessionDeps = {
  model?: LanguageModelV4
  fetch?: typeof fetch
  env?: RetryEnv
}

const tokens = z.number().int().nonnegative()

const reportedUsage = z.object({
  input_tokens: tokens.nullish(),
  output_tokens: tokens.nullish(),
  cache_creation_input_tokens: tokens.nullish(),
  cache_read_input_tokens: tokens.nullish(),
})

const usageChunk = z.union([
  z.object({
    type: z.literal("message_start"),
    message: z.object({ usage: reportedUsage }),
  }),
  z.object({ type: z.literal("message_delta"), usage: reportedUsage }),
])

export function anthropicUsageOf(raw: unknown): Partial<Spend> {
  const parsed = usageChunk.safeParse(raw)
  if (!parsed.success) {
    return {}
  }
  const usage =
    parsed.data.type === "message_start"
      ? parsed.data.message.usage
      : parsed.data.usage
  return knownSpend({
    inputTokens: usage.input_tokens,
    outputTokens: usage.output_tokens,
    cacheReadTokens: usage.cache_read_input_tokens,
    cacheWriteTokens: usage.cache_creation_input_tokens,
  })
}

export function anthropicBaseUrl(baseUrl: string): string {
  const root = baseUrl === "" ? anthropicApiRoot : baseUrl.replace(/\/+$/, "")
  return `${root}/v1`
}

function stopReason(finish: Finish): StopReason {
  switch (finish.raw) {
    case "tool_use":
      return "tool_use"
    case "end_turn":
    case "stop_sequence":
      return "end_turn"
    case "max_tokens":
    case "model_context_window_exceeded":
      return "max_tokens"
    case "refusal":
      return "refusal"
    default:
      throw unknownFinish(anthropicName, finish)
  }
}

export function withCacheBreakpoint(
  messages: LanguageModelV4Message[]
): LanguageModelV4Message[] {
  const last = messages.at(-1)
  if (last === undefined) {
    return messages
  }
  const head = messages.slice(0, -1)
  if (last.role === "user") {
    const end = last.content.at(-1)
    if (end?.type !== "text") {
      return messages
    }
    return [
      ...head,
      {
        ...last,
        content: [
          ...last.content.slice(0, -1),
          { ...end, providerOptions: ephemeral },
        ],
      },
    ]
  }
  if (last.role === "tool") {
    const end = last.content.at(-1)
    if (end?.type !== "tool-result") {
      return messages
    }
    return [
      ...head,
      {
        ...last,
        content: [
          ...last.content.slice(0, -1),
          { ...end, providerOptions: ephemeral },
        ],
      },
    ]
  }
  return messages
}

export function createAnthropicSession(
  settings: ModelSettings,
  start: Start,
  signal: AbortSignal,
  deps: SessionDeps = {}
): Session {
  signal.throwIfAborted()
  const model =
    deps.model ??
    createAnthropic({
      apiKey: settings.api_key,
      baseURL: anthropicBaseUrl(settings.base_url),
      fetch: deps.fetch ?? providerFetch(settings),
    })(settings.model)
  const adapter: Adapter = {
    name: anthropicName,
    model,
    apiKey: settings.api_key,
    logProviderErrors: settings.log_provider_errors,
    requestIdHeader: "request-id",
    errorStyle: "flag",
    keepsReasoning: true,
    instructions: (system) =>
      system === ""
        ? undefined
        : { role: "system", content: system, providerOptions: ephemeral },
    providerOptions: (tuning) => ({
      anthropic: {
        toolStreaming: false,
        ...(tuning.effort === "" ? {} : { effort: tuning.effort }),
      },
    }),
    breakpoint: withCacheBreakpoint,
    stopReason: (finish) => stopReason(finish),
    usageOf: anthropicUsageOf,
    usage: (usage) => ({
      inputTokens: usage.inputTokens.noCache ?? usage.inputTokens.total ?? 0,
      outputTokens: usage.outputTokens.total ?? 0,
      cacheReadTokens: usage.inputTokens.cacheRead ?? 0,
      cacheWriteTokens: usage.inputTokens.cacheWrite ?? 0,
    }),
  }
  return new ModelSession(
    adapter,
    {
      effort: settings.effort,
      maxTokens: settings.max_tokens,
      requestTimeoutMs: settings.request_timeout_seconds * 1_000,
      idleTimeoutMs: settings.idle_timeout_seconds * 1_000,
    },
    start,
    deps.env
  )
}
