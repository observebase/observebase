import { createOpenAICompatible } from "@ai-sdk/openai-compatible"
import { z } from "zod"
import { log } from "../log"
import { providerFetch } from "../net/guarded-fetch"
import type { ModelSettings } from "../protocol"
import { isPlainToken } from "./mechanics/errors"
import { ModelSession, type Adapter, type Finish } from "./model"
import type { SessionDeps } from "./anthropic"
import {
  knownSpend,
  type Session,
  type Spend,
  type Start,
  type StopReason,
} from "./types"

export const openaiName = "openai"
export const openaiApiRoot = "https://api.openai.com/v1"

function stopReason(
  finish: Finish,
  hasToolCalls: boolean,
  refused: boolean
): StopReason {
  if (hasToolCalls && finish.raw !== "length") {
    return "tool_use"
  }
  if (refused) {
    return "refusal"
  }
  switch (finish.raw) {
    case "stop":
    case "tool_calls":
      return "end_turn"
    case "length":
      return "max_tokens"
    case "content_filter":
      return "refusal"
    default:
      log("warn", "llm finish reason treated as end of turn", {
        provider: openaiName,
        ...(finish.raw !== undefined && isPlainToken(finish.raw)
          ? { finish_reason: finish.raw }
          : {}),
      })
      return "end_turn"
  }
}

const refusalChunk = z.object({
  choices: z.tuple(
    [z.object({ delta: z.object({ refusal: z.string() }) })],
    z.unknown()
  ),
})

function refusalOf(raw: unknown): string {
  const parsed = refusalChunk.safeParse(raw)
  return parsed.success ? parsed.data.choices[0].delta.refusal : ""
}

const tokens = z.number().int().nonnegative()

const usageChunk = z.object({
  usage: z.object({
    prompt_tokens: tokens,
    completion_tokens: tokens.nullish(),
    prompt_tokens_details: z
      .object({ cached_tokens: tokens.nullish() })
      .nullish(),
  }),
})

export function openaiUsageOf(raw: unknown): Partial<Spend> {
  const parsed = usageChunk.safeParse(raw)
  if (!parsed.success) {
    return {}
  }
  const { usage } = parsed.data
  const cached = usage.prompt_tokens_details?.cached_tokens ?? 0
  return knownSpend({
    inputTokens: Math.max(0, usage.prompt_tokens - cached),
    outputTokens: usage.completion_tokens,
    cacheReadTokens: cached,
    cacheWriteTokens: undefined,
  })
}

function withCompletionTokens(
  body: Record<string, unknown>
): Record<string, unknown> {
  const { max_tokens: maxTokens, ...rest } = body
  return maxTokens === undefined
    ? rest
    : { ...rest, max_completion_tokens: maxTokens }
}

export function createOpenAISession(
  settings: ModelSettings,
  start: Start,
  signal: AbortSignal,
  deps: SessionDeps = {}
): Session {
  signal.throwIfAborted()
  const model =
    deps.model ??
    createOpenAICompatible({
      name: openaiName,
      baseURL: settings.base_url === "" ? openaiApiRoot : settings.base_url,
      ...(settings.api_key === "" ? {} : { apiKey: settings.api_key }),
      includeUsage: true,
      transformRequestBody: withCompletionTokens,
      fetch: deps.fetch ?? providerFetch(settings),
    }).chatModel(settings.model)
  const adapter: Adapter = {
    name: openaiName,
    model,
    apiKey: settings.api_key,
    logProviderErrors: settings.log_provider_errors,
    requestIdHeader: "x-request-id",
    errorStyle: "label",
    keepsReasoning: false,
    instructions: (system) =>
      system === "" ? undefined : { role: "system", content: system },
    providerOptions: (tuning) => ({
      [openaiName]:
        tuning.effort === "" ? {} : { reasoningEffort: tuning.effort },
    }),
    breakpoint: (messages) => messages,
    stopReason,
    refusalOf,
    usageOf: openaiUsageOf,
    usage: (usage) => ({
      inputTokens: Math.max(
        0,
        usage.inputTokens.noCache ?? usage.inputTokens.total ?? 0
      ),
      outputTokens: usage.outputTokens.total ?? 0,
      cacheReadTokens: usage.inputTokens.cacheRead ?? 0,
      cacheWriteTokens: 0,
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
