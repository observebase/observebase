import type {
  LanguageModelV4,
  LanguageModelV4CallOptions,
  LanguageModelV4FunctionTool,
  LanguageModelV4Message,
  LanguageModelV4Usage,
} from "@ai-sdk/provider"
import { z } from "zod"
import type { Fields } from "../log"
import { isRecord } from "../narrow"
import { Pruner, tailStart } from "./mechanics/compact"
import { toCallError, type ErrorContext } from "./mechanics/errors"
import {
  assistantMessage,
  checkResults,
  cutToolResults,
  endsInPlainAnswer,
  isAssistant,
  pruneView,
  toolMessage,
  userMessage,
  weigh,
  withoutReasoning,
  withStubs,
  type ErrorStyle,
} from "./mechanics/history"
import { IdleWatch } from "./mechanics/idle"
import { realEnv, retry, type RetryEnv } from "./mechanics/retry"
import { parseToolSchema } from "./mechanics/schema"
import { estimateTokens } from "./mechanics/tokens"
import { cutOffEarly, forCall, type Tuning } from "./mechanics/tuning"
import {
  addSpend,
  CallError,
  noSpend,
  type Compaction,
  type Spend,
  type Session,
  type Start,
  type StopReason,
  type ToolCall,
  type ToolResult,
  type ToolSpec,
  type TurnAnswer,
  type TurnIO,
  type TurnUsage,
} from "./types"

export type ProviderOptions = NonNullable<
  LanguageModelV4CallOptions["providerOptions"]
>

type AssistantParts = Extract<
  LanguageModelV4Message,
  { role: "assistant" }
>["content"]

export type Finish = { raw: string | undefined; unified: string }

export type Adapter = {
  name: "anthropic" | "openai"
  model: LanguageModelV4
  apiKey: string
  logProviderErrors: boolean
  requestIdHeader: string
  errorStyle: ErrorStyle
  keepsReasoning: boolean
  instructions: (system: string) => LanguageModelV4Message | undefined
  providerOptions: (tuning: Tuning) => ProviderOptions
  breakpoint: (messages: LanguageModelV4Message[]) => LanguageModelV4Message[]
  stopReason: (
    finish: Finish,
    hasToolCalls: boolean,
    refused: boolean
  ) => StopReason
  refusalOf?: (raw: unknown) => string
  usageOf?: (raw: unknown) => Partial<Spend>
  usage: (usage: LanguageModelV4Usage) => Spend
}

export type SessionConfig = {
  effort: string
  maxTokens: number
  requestTimeoutMs: number
  idleTimeoutMs: number
}

type Streamed = {
  text: string
  calls: ToolCall[]
  parts: AssistantParts
  refusal: string
  finish: Finish
  usage: LanguageModelV4Usage
}

type Exchange = {
  streamed: Streamed
  stop: StopReason
  usage: TurnUsage
  attempts: number
}

type Mutable<T> = { -readonly [K in keyof T]: T[K] }

type ReasoningPart = Mutable<
  Extract<AssistantParts[number], { type: "reasoning" }>
>

type TextPart = Mutable<Extract<AssistantParts[number], { type: "text" }>>

function mergeMetadata(
  target: Record<string, Record<string, unknown>>,
  metadata: Record<string, Record<string, unknown>> | undefined
): void {
  for (const [provider, values] of Object.entries(metadata ?? {})) {
    target[provider] = { ...target[provider], ...values }
  }
}

function charged(error: unknown, spend: Spend): unknown {
  if (error instanceof CallError) {
    error.spent = addSpend(error.spent, spend)
  }
  return error
}

type Spent = { spend: Spend }

function buildTools(specs: readonly ToolSpec[]): LanguageModelV4FunctionTool[] {
  return specs.map((spec) => ({
    type: "function",
    name: spec.name,
    ...(spec.description === "" ? {} : { description: spec.description }),
    inputSchema: parseToolSchema(spec),
  }))
}

function parsedInput(input: string): unknown {
  if (input.trim() === "") {
    return {}
  }
  try {
    return JSON.parse(input)
  } catch {
    return undefined
  }
}

const savedSession = z.object({
  history: z
    .array(
      z.custom<LanguageModelV4Message>(
        (m) => isRecord(m) && typeof m["role"] === "string"
      )
    )
    .min(1),
  calls: z.number(),
  pending: z.tuple([
    z.object({ id: z.string(), name: z.string(), input: z.string() }),
  ]),
  pruner: z.object({ prunable: z.array(z.string()), boundary: z.number() }),
})

export class ModelSession implements Session {
  private readonly adapter: Adapter
  private readonly config: SessionConfig
  private readonly env: RetryEnv
  private readonly instructions: LanguageModelV4Message | undefined
  private readonly system: string
  private readonly buildSaves: number
  private readonly logFields: Fields
  private readonly pruner: Pruner
  private history: LanguageModelV4Message[]
  private calls = 0
  private pending: ToolCall[] = []
  private ended = false

  constructor(
    adapter: Adapter,
    config: SessionConfig,
    start: Start,
    env: RetryEnv = realEnv
  ) {
    this.adapter = adapter
    this.config = config
    this.env = env
    this.instructions = adapter.instructions(start.system)
    this.system = start.system
    this.buildSaves = start.buildSaves
    this.logFields = start.logFields
    this.pruner = new Pruner(start.pruning)
    this.history = [userMessage(start.userMessage)]
  }

  async next(
    results: ToolResult[] | undefined,
    io: TurnIO
  ): Promise<TurnAnswer> {
    io.signal.throwIfAborted()
    const answered = results ?? []
    checkResults(
      this.adapter.name,
      this.ended,
      this.pending.map((call) => call.id),
      answered
    )
    this.pruner.note(answered)
    const messages =
      answered.length > 0
        ? [
            ...this.history,
            toolMessage(this.adapter.errorStyle, this.pending, answered),
          ]
        : this.history

    const { requestTimeoutMs } = this.config
    const timeout =
      requestTimeoutMs > 0 ? AbortSignal.timeout(requestTimeoutMs) : undefined
    const call = AbortSignal.any(
      timeout === undefined ? [io.signal] : [io.signal, timeout]
    )
    const deadline =
      requestTimeoutMs > 0 ? this.env.now() + requestTimeoutMs : undefined
    const scope = {
      turn: io.signal,
      call,
      deadline,
      onText: io.onText,
      onAttempt: io.onAttempt,
      tools: buildTools(io.tools),
      specs: io.tools,
    }

    const configured: Tuning = {
      effort: this.config.effort,
      maxTokens: this.config.maxTokens,
    }
    const tuning = forCall(
      configured,
      this.calls === 0 && this.buildSaves === 0
    )
    const sent = this.pruned(messages)
    let exchange = await this.exchange(sent, tuning, scope)
    if (cutOffEarly(configured, tuning, exchange.stop)) {
      const cutOff = exchange
      exchange = await this.exchange(sent, configured, scope).catch(
        (error: unknown) => {
          throw charged(error, cutOff.usage)
        }
      )
      exchange = {
        ...exchange,
        usage: { ...addSpend(cutOff.usage, exchange.usage), calls: 1 },
        attempts: cutOff.attempts + exchange.attempts,
      }
    }
    const turn = {
      text: exchange.streamed.text,
      toolCalls: exchange.streamed.calls,
      stop: exchange.stop,
      usage: exchange.usage,
    }
    if (exchange.stop === "max_tokens") {
      return { turn, attempts: exchange.attempts }
    }
    this.history = [
      ...messages,
      assistantMessage(exchange.streamed.parts, exchange.streamed.refusal),
    ]
    this.calls++
    this.pending = exchange.streamed.calls
    this.ended = this.pending.length === 0
    return { turn, attempts: exchange.attempts }
  }

  compact(c: Compaction): Promise<void> {
    let rest = this.history.slice(1)
    if (endsInPlainAnswer(rest)) {
      rest = rest.slice(0, -1)
      this.ended = false
    }
    const kept = rest.slice(
      tailStart(weigh(rest, c.resultBytes), c.tailTurns, c.tailBytes)
    )
    const lastAssistant = kept.findLastIndex(isAssistant)
    this.history = [
      userMessage(c.message),
      ...kept.map((message, i) => {
        if (message.role === "tool") {
          return cutToolResults(message, c.resultBytes)
        }
        return i === lastAssistant ? message : withoutReasoning(message)
      }),
    ]
    this.pruner.reset()
    return Promise.resolve()
  }

  save(): unknown {
    return {
      history: this.history,
      calls: this.calls,
      pending: this.pending,
      pruner: this.pruner.save(),
    }
  }

  restore(state: unknown): ToolCall | undefined {
    const saved = savedSession.safeParse(state)
    if (!saved.success) {
      return undefined
    }
    this.history = saved.data.history
    this.calls = saved.data.calls
    this.pending = saved.data.pending
    this.pruner.restore(saved.data.pruner)
    return saved.data.pending[0]
  }

  private pruned(messages: LanguageModelV4Message[]): LanguageModelV4Message[] {
    const boundary = this.pruner.boundary(pruneView(messages))
    return withStubs(messages, boundary, this.pruner, this.adapter.errorStyle)
  }

  private async exchange(
    messages: LanguageModelV4Message[],
    tuning: Tuning,
    scope: Scope
  ): Promise<Exchange> {
    const sent = this.adapter.breakpoint(messages)
    const failed: Spent = { spend: noSpend }
    const retried = await retry(
      () => this.streamOnce(sent, tuning, scope, failed),
      scope.call,
      scope.deadline === undefined
        ? { env: this.env, logFields: this.logFields }
        : { deadline: scope.deadline, env: this.env, logFields: this.logFields }
    ).catch((error: unknown) => {
      scope.turn.throwIfAborted()
      throw charged(error, failed.spend)
    })
    const { value: streamed, attempts } = retried
    const usage = addSpend(this.adapter.usage(streamed.usage), failed.spend)
    let stop: StopReason
    try {
      stop = this.adapter.stopReason(
        streamed.finish,
        streamed.calls.length > 0,
        streamed.refusal !== ""
      )
    } catch (error) {
      throw charged(error, usage)
    }
    return { streamed, stop, attempts, usage: { ...usage, calls: 1 } }
  }

  private spendOf(
    usage: LanguageModelV4Usage | undefined,
    reported: Partial<Spend>,
    started: boolean,
    messages: LanguageModelV4Message[],
    scope: Scope
  ): Spend {
    if (
      usage !== undefined &&
      (usage.inputTokens.total !== undefined ||
        usage.outputTokens.total !== undefined)
    ) {
      return this.adapter.usage(usage)
    }
    if (Object.keys(reported).length > 0) {
      return { ...noSpend, ...reported }
    }
    if (!started) {
      return noSpend
    }
    return {
      ...noSpend,
      inputTokens: estimateTokens([
        this.system,
        JSON.stringify(messages),
        JSON.stringify(scope.specs),
      ]),
    }
  }

  private async streamOnce(
    messages: LanguageModelV4Message[],
    tuning: Tuning,
    scope: Scope,
    failed: Spent
  ): Promise<Streamed> {
    const { adapter } = this
    scope.onAttempt()
    const watch = new IdleWatch(this.config.idleTimeoutMs)
    watch.touch()
    const signal = AbortSignal.any([scope.call, watch.signal])
    let text = ""
    let refusal = ""
    const calls: ToolCall[] = []
    const parts: AssistantParts = []
    const open = new Map<string, TextPart | ReasoningPart>()
    let finish: Finish | undefined
    let usage: LanguageModelV4Usage | undefined
    let reported: Partial<Spend> = {}
    let started = false
    let broken = false
    let failure: unknown
    try {
      const { stream } = await adapter.model.doStream({
        prompt:
          this.instructions === undefined
            ? messages
            : [this.instructions, ...messages],
        ...(scope.tools.length > 0 ? { tools: scope.tools } : {}),
        toolChoice: { type: "auto" },
        ...(tuning.maxTokens > 0 ? { maxOutputTokens: tuning.maxTokens } : {}),
        providerOptions: adapter.providerOptions(tuning),
        abortSignal: signal,
        includeRawChunks: true,
      })
      for await (const part of stream) {
        watch.touch()
        switch (part.type) {
          case "text-start": {
            started = true
            const textPart: TextPart = { type: "text", text: "" }
            open.set(part.id, textPart)
            parts.push(textPart)
            break
          }
          case "text-delta": {
            const textPart = open.get(part.id)
            if (textPart?.type === "text") {
              textPart.text += part.delta
            }
            text += part.delta
            if (part.delta !== "") {
              scope.onText(part.delta)
            }
            break
          }
          case "reasoning-start": {
            started = true
            const reasoning: ReasoningPart = {
              type: "reasoning",
              text: "",
              providerOptions: {},
            }
            mergeMetadata(
              reasoning.providerOptions ?? {},
              part.providerMetadata
            )
            open.set(part.id, reasoning)
            if (adapter.keepsReasoning) {
              parts.push(reasoning)
            }
            break
          }
          case "reasoning-delta":
          case "reasoning-end": {
            const reasoning = open.get(part.id)
            if (reasoning?.type === "reasoning") {
              if (part.type === "reasoning-delta") {
                reasoning.text += part.delta
              }
              mergeMetadata(
                reasoning.providerOptions ?? {},
                part.providerMetadata
              )
            }
            break
          }
          case "raw":
            started = true
            refusal += adapter.refusalOf?.(part.rawValue) ?? ""
            reported = { ...reported, ...adapter.usageOf?.(part.rawValue) }
            break
          case "tool-call": {
            started = true
            if (part.providerExecuted === true) {
              break
            }
            const input = parsedInput(part.input)
            const offered = scope.tools.some(
              (tool) => tool.name === part.toolName
            )
            calls.push({
              id: part.toolCallId,
              name: part.toolName,
              input: input === undefined ? part.input : JSON.stringify(input),
            })
            parts.push({
              type: "tool-call",
              toolCallId: part.toolCallId,
              toolName: part.toolName,
              input: offered && input !== undefined ? input : {},
            })
            break
          }
          case "finish":
            finish = part.finishReason
            usage = part.usage
            break
          case "error":
            if (!broken) {
              broken = true
              failure = part.error
            }
            break
        }
      }
    } catch (error) {
      broken = true
      failure = error
    } finally {
      watch.stop()
    }

    const context = this.errorContext(scope)
    if (
      broken ||
      signal.aborted ||
      finish === undefined ||
      usage === undefined
    ) {
      failed.spend = addSpend(
        failed.spend,
        this.spendOf(usage, reported, started, messages, scope)
      )
    }
    if (broken || signal.aborted) {
      throw toCallError(
        failure,
        context,
        watch.failure(scope.turn, scope.call, adapter.name)
      )
    }
    if (finish === undefined || usage === undefined) {
      throw new CallError(adapter.name, "provider_error", 0, false, {
        reason: "no_finish",
      })
    }
    return {
      text,
      calls,
      parts: parts.filter((part) => part.type !== "text" || part.text !== ""),
      refusal,
      finish,
      usage,
    }
  }

  private errorContext(scope: Scope): ErrorContext {
    return {
      provider: this.adapter.name,
      apiKey: this.adapter.apiKey,
      logProviderErrors: this.adapter.logProviderErrors,
      requestIdHeader: this.adapter.requestIdHeader,
      turn: scope.turn,
      call: scope.call,
    }
  }
}

type Scope = {
  turn: AbortSignal
  call: AbortSignal
  deadline: number | undefined
  onText: (text: string) => void
  onAttempt: () => void
  tools: LanguageModelV4FunctionTool[]
  specs: readonly ToolSpec[]
}
