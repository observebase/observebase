import { randomUUID } from "node:crypto"
import { asksPerson, carrying, conversationToKeep, resumed } from "./asking"
import { callableFromCode, codeModeIn, withCodeTool } from "./code/mode"
import { log, type Fields } from "./log"
import { type Made, madeAnswer, madeBy, onlyStartedThreads } from "./made"
import {
  type ClaimApi,
  type RunTools,
  isRetryable,
  startReadTimeoutMs,
} from "./mcp"
import { isSave, offersWrite } from "./phase"
import {
  type AgentSettings,
  type BriefAnswer,
  type BriefReason,
  type BuildProgress,
  type FailureCode,
  type GuardFailureCode,
  type ModelSettings,
  type OfferedRun,
  type RunSessionOffer,
  type RunMeta,
  type RunRef,
  type Usage,
  ToolError,
  defaultSessionRenewBytes,
} from "./protocol"
import {
  type ReporterOptions,
  Reporter,
  RunEnded,
  heartbeatMs,
  textFlushMs,
} from "./reporter"
import { type RetryPolicy, finishRetry, retryWithin, startRetry } from "./retry"
import {
  CallError,
  NoFixtureError,
  ReplayError,
  SessionError,
  type Session,
  type SessionFactory,
  type Spend,
  type ToolCall,
  type ToolResult,
  type ToolSpec,
} from "./session/types"
import { RunState } from "./runstate"
import { settledOf } from "./settled"
import { executeTurn } from "./turn"

export const compactTailTurns = 4
export const compactTailBytes = 32 << 10
export const compactResultBytes = 2 << 10
export const pruneKeepTurns = 4
export const pruneStepBytes = 64 << 10
export const maxCutOffsInRow = 2
export const saveFindingTool = "save_answer"
export const moreToolsTool = "list_more_tools"

export type ClaimedRun = {
  run: OfferedRun
  session: RunSessionOffer
  model: ModelSettings
  agent: AgentSettings
}

export type RunOptions = Partial<ReporterOptions> & {
  startRetry?: RetryPolicy
  finishRetry?: RetryPolicy
}

type FinishBody =
  | { outcome: "succeeded"; commit?: boolean }
  | {
      outcome: "failed"
      failure_code?: FailureCode | GuardFailureCode
      message?: string
    }

type Mode = "create" | "revise" | "investigate" | "suggest"

class Failure extends Error {
  readonly code: FailureCode

  constructor(code: FailureCode) {
    super(`the run failed: ${code}`)
    this.name = "Failure"
    this.code = code
  }
}

export const briefUnavailableMessage =
  "the agent could not load the run's brief from the server"
export const toolsUnavailableMessage =
  "the agent could not load the run's tools from the server"

class StartUnavailable extends Error {
  constructor(message: string) {
    super(message)
    this.name = "StartUnavailable"
  }
}

type SessionEnd =
  | { kind: "finished" }
  | { kind: "restart" }
  | {
      kind: "compact"
      reason: BriefReason
      results: ToolResult[] | undefined
    }

type TurnStep =
  { kind: "continue"; results: ToolResult[] } | { kind: "end"; end: SessionEnd }

function modeOf(run: OfferedRun): Mode {
  if (run.kind === "investigate" || run.kind === "search") {
    return "investigate"
  }
  if (run.intent === "suggest") {
    return "suggest"
  }
  return run.dashboard_id == null ? "create" : "revise"
}

function sessionFailure(error: unknown): FailureCode {
  if (error instanceof CallError) {
    return error.failure
  }
  if (error instanceof NoFixtureError) {
    return "no_fixture"
  }
  if (error instanceof SessionError || error instanceof ReplayError) {
    return "internal"
  }
  return "provider_error"
}

export function failedCallFields(error: CallError): Fields {
  const retryAfterSeconds = error.retryAfterMs / 1_000
  const optional: Array<[string, string]> = [
    ["provider_error_type", error.type],
    ["provider_error_code", error.code],
    ["provider_error_param", error.param],
    ["request_id", error.requestId],
    ["retry_after", retryAfterSeconds > 0 ? String(retryAfterSeconds) : ""],
    ["provider_error_message", error.providerMessage],
    ["provider_error_reason", error.reason],
    ["provider_error_detail", error.reasonDetail],
  ]
  return {
    provider: error.provider,
    status: error.status,
    failure_code: error.failure,
    ...(error.idle ? { idle_timeout: true } : {}),
    ...Object.fromEntries(optional.filter(([, value]) => value !== "")),
  }
}

function failureOf(error: unknown): FailureCode {
  return error instanceof Failure ? error.code : "internal"
}

function sizeOfTurn(
  text: string,
  inputs: string[],
  results: ToolResult[]
): number {
  let bytes = Buffer.byteLength(text)
  for (const input of inputs) {
    bytes += Buffer.byteLength(input)
  }
  for (const result of results) {
    bytes += Buffer.byteLength(result.content)
  }
  return bytes
}

class RunLoop {
  private readonly claim: ClaimApi
  private readonly claimed: ClaimedRun
  private readonly factory: SessionFactory
  private readonly outer: AbortSignal
  private readonly options: ReporterOptions
  private readonly startRetry: RetryPolicy
  private readonly finishRetry: RetryPolicy
  private readonly tools: RunTools
  private readonly cancel = new AbortController()
  private readonly reporter: Reporter
  private readonly forgetShutdown: () => void
  private readonly mode: Mode
  private readonly runRef: RunRef
  private readonly renewBytes: number
  private readonly maxModelCalls: number
  private readonly codeMode: boolean
  private specs: ToolSpec[] = []
  private state: RunState | undefined
  private inWriteWindow = false
  private session: Session | undefined
  private build: BuildProgress | null = null
  private concludeAsked = false
  private buildSaves = 0
  private sessionBytes = 0
  private cutOffs = 0
  private answerNudged = false
  private made: Made[] = []
  private pendingNudged = false
  private modelCalls = 0
  private failedCalls = 0
  private retries = 0
  private compactions = 0
  private renewals = 0
  private modelMs = 0
  private maxSaveOutputTokens = 0
  private inputTokens = 0
  private outputTokens = 0
  private cacheReadTokens = 0
  private cacheWriteTokens = 0

  constructor(
    claim: ClaimApi,
    claimed: ClaimedRun,
    factory: SessionFactory,
    outer: AbortSignal,
    options: ReporterOptions,
    startRetry: RetryPolicy,
    finishRetry: RetryPolicy
  ) {
    this.claim = claim
    this.claimed = claimed
    this.factory = factory
    this.outer = outer
    this.options = options
    this.startRetry = startRetry
    this.finishRetry = finishRetry
    this.mode = modeOf(claimed.run)
    this.codeMode = codeModeIn(this.mode, claimed.agent)
    this.runRef = {
      run_id: claimed.run.id,
      attempt: claimed.run.attempt,
      ...(claimed.run.claim_epoch === undefined
        ? {}
        : { claim_epoch: claimed.run.claim_epoch }),
    }
    this.renewBytes =
      claimed.model.session_renew_bytes > 0
        ? claimed.model.session_renew_bytes
        : defaultSessionRenewBytes
    this.maxModelCalls = claimed.agent.max_model_calls
    this.tools = claim.openRun(claimed.session)
    this.reporter = new Reporter(
      claim,
      this.runRef,
      options,
      {
        onBuild: (build) => {
          this.build = build
        },
        onEnd: (ended) => {
          this.cancel.abort(ended)
        },
        onConclude: () => {
          this.concludeAsked = true
          this.state?.concludeNow()
        },
      },
      outer
    )
    const onShutdown = () => {
      this.cancel.abort(outer.reason)
    }
    outer.addEventListener("abort", onShutdown, { once: true })
    this.forgetShutdown = () => {
      outer.removeEventListener("abort", onShutdown)
    }
  }

  async run(): Promise<void> {
    log("info", "run started", {
      run_id: this.runRef.run_id,
      attempt: this.runRef.attempt,
      kind: this.claimed.run.kind,
      mode: this.mode,
    })
    this.reporter.startHeartbeat()
    try {
      await this.main()
      log("info", "run finished", this.counters())
    } catch (error) {
      await this.conclude(error)
    } finally {
      this.forgetShutdown()
      this.reporter.stop()
      await this.tools.close()
    }
  }

  private counters() {
    return {
      run_id: this.runRef.run_id,
      model_calls: this.modelCalls,
      retries: this.retries,
      compactions: this.compactions,
      renewals: this.renewals,
      model_ms: this.modelMs,
    }
  }

  private async conclude(thrown: unknown): Promise<void> {
    if (this.outer.aborted) {
      return
    }
    const reason: unknown = this.cancel.signal.reason
    const error =
      this.cancel.signal.aborted && reason instanceof RunEnded ? reason : thrown
    if (error instanceof RunEnded) {
      log("info", "run ended by the server", {
        run_id: this.runRef.run_id,
        state: error.state,
      })
      if (error.state === "canceling") {
        await this.finishQuietly({ outcome: "failed" })
      }
      return
    }
    if (error instanceof ToolError && error.code === "not_your_run") {
      log("info", "run is no longer ours", { run_id: this.runRef.run_id })
      return
    }
    if (error instanceof StartUnavailable) {
      log("warn", "run failed", {
        ...this.counters(),
        failure_code: "agent_failed",
        error: error.name,
      })
      await this.finishQuietly({
        outcome: "failed",
        message: error.message,
      })
      return
    }
    const code = failureOf(error)
    log("warn", "run failed", {
      ...this.counters(),
      failure_code: code,
      error: error instanceof Error ? error.name : "unknown",
      ...(error instanceof ToolError ? { error_code: error.code } : {}),
    })
    await this.finishQuietly({ outcome: "failed", failure_code: code })
  }

  private async finishQuietly(body: FinishBody): Promise<void> {
    try {
      await this.finish(body)
    } catch (finishError) {
      if (!this.outer.aborted) {
        log("warn", "finish_run failed", {
          run_id: this.runRef.run_id,
          error: finishError instanceof Error ? finishError.name : "unknown",
          ...(finishError instanceof ToolError
            ? { error_code: finishError.code }
            : {}),
        })
      }
    }
  }

  private async main(): Promise<void> {
    const first = await this.loadBrief(undefined)
    const state = await RunState.start({
      mode: this.mode,
      search: this.claimed.run.kind === "search",
      prompt: this.claimed.run.prompt,
      agent: this.claimed.agent,
      answer: first,
      tools: this.tools,
      signal: this.cancel.signal,
    })
    this.state = state
    if (this.concludeAsked) {
      state.concludeNow()
    }
    if (state.startedWork()) {
      await this.reporter.report(this.usageBody(), state.notes())
    }
    this.specs = this.offered(
      await this.unavailableAs(
        toolsUnavailableMessage,
        retryWithin(
          (signal) => this.tools.listTools(startReadTimeoutMs, signal),
          this.cancel.signal,
          this.startRetry
        )
      )
    )
    let reason: BriefReason | undefined
    let carry: { results: ToolResult[] | undefined } | undefined
    let answer: BriefAnswer | undefined = first
    for (;;) {
      const end = await this.pass(state, reason, carry, answer)
      answer = undefined
      if (end.kind === "finished") {
        return
      }
      if (end.kind === "restart") {
        state.restart()
        this.cutOffs = 0
        this.answerNudged = false
        this.pendingNudged = false
        this.inWriteWindow = false
        this.session = undefined
        reason = "conflict"
        carry = undefined
        continue
      }
      reason = end.reason
      carry = { results: end.results }
    }
  }

  private async pass(
    state: RunState,
    reason: BriefReason | undefined,
    carry: { results: ToolResult[] | undefined } | undefined,
    loaded: BriefAnswer | undefined
  ): Promise<SessionEnd> {
    const brief = loaded ?? (await this.loadBrief(reason))
    this.build = brief.build ?? null
    this.buildSaves = brief.build?.saves ?? 0
    this.sessionBytes = 0
    log("debug", "run brief loaded", {
      run_id: this.runRef.run_id,
      reason: brief.reason,
    })
    if (brief.reason === "saved") {
      this.inWriteWindow = true
      if (!offersWrite(this.specs)) {
        await this.finish({ outcome: "succeeded" })
        return { kind: "finished" }
      }
    }
    state.beginSession(brief)
    const text = state.render(brief, new Date())
    let results: ToolResult[] | undefined
    if (carry === undefined || this.session === undefined) {
      this.session = await this.open(text.system, text.user)
      results = resumed(this.claimed.model, this.session, brief, new Date())
    } else {
      await this.compact(this.session, text.user, reason)
      results = carry.results
    }
    for (;;) {
      const step = await this.turn(state, this.session, results)
      if (step.kind === "end") {
        return step.end
      }
      results = step.results
    }
  }

  private loadBrief(reason: BriefReason | undefined) {
    return this.unavailableAs(
      briefUnavailableMessage,
      this.claim.getRunBrief(
        { ...this.runRef, ...(reason === undefined ? {} : { reason }) },
        this.cancel.signal
      )
    )
  }

  private async unavailableAs<T>(
    message: string,
    request: Promise<T>
  ): Promise<T> {
    try {
      return await request
    } catch (error) {
      if (!this.cancel.signal.aborted && isRetryable(error)) {
        throw new StartUnavailable(message)
      }
      throw error
    }
  }

  private async open(system: string, message: string): Promise<Session> {
    try {
      return await this.factory(
        this.claimed.model,
        {
          system,
          prompt: this.claimed.run.prompt,
          userMessage: message,
          buildSaves: this.buildSaves,
          pruning: { keepTurns: pruneKeepTurns, stepBytes: pruneStepBytes },
          logFields: { run_id: this.claimed.run.id },
        },
        this.cancel.signal
      )
    } catch (error) {
      this.throwIfQuiet(error)
      throw new Failure(sessionFailure(error))
    }
  }

  private async compact(
    session: Session,
    message: string,
    reason: BriefReason | undefined
  ): Promise<void> {
    try {
      await session.compact({
        message,
        tailTurns: compactTailTurns,
        tailBytes: compactTailBytes,
        resultBytes: compactResultBytes,
      })
    } catch (error) {
      this.throwIfQuiet(error)
      throw new Failure(sessionFailure(error))
    }
    this.compactions++
    if (reason === "renewed") {
      this.renewals++
    }
  }

  private async shorten(state: RunState, session: Session): Promise<void> {
    const brief = await this.loadBrief("renewed")
    const { user } = state.render(brief, new Date())
    await this.compact(session, user, "renewed")
  }

  private spend(usage: Spend): void {
    this.inputTokens += usage.inputTokens
    this.outputTokens += usage.outputTokens
    this.cacheReadTokens += usage.cacheReadTokens
    this.cacheWriteTokens += usage.cacheWriteTokens
  }

  private throwIfQuiet(error: unknown): void {
    const reason: unknown = this.cancel.signal.reason
    if (this.cancel.signal.aborted && reason instanceof RunEnded) {
      throw reason
    }
    if (this.outer.aborted) {
      throw error
    }
  }

  private async turn(
    state: RunState,
    session: Session,
    results: ToolResult[] | undefined
  ): Promise<TurnStep> {
    if (
      this.maxModelCalls > 0 &&
      this.modelCalls + this.failedCalls >= this.maxModelCalls
    ) {
      throw new Failure("model_call_limit")
    }
    await this.reporter.report(this.usageBody(), this.notes())
    const started = Date.now()
    let answer
    try {
      this.reporter.startMessage()
      answer = await session.next(results, {
        signal: this.cancel.signal,
        tools: this.specs,
        onText: (text) => {
          this.reporter.push(text)
        },
        onAttempt: () => {
          this.reporter.restartMessage()
        },
      })
    } catch (error) {
      this.modelMs += Date.now() - started
      if (error instanceof CallError) {
        this.spend(error.spent)
      }
      this.throwIfQuiet(error)
      this.failedCalls++
      if (error instanceof CallError) {
        log("warn", "llm call finished", {
          run_id: this.runRef.run_id,
          ...failedCallFields(error),
        })
      }
      if (
        error instanceof CallError &&
        error.failure === "call_timeout" &&
        !this.cutOff()
      ) {
        return this.compaction("call_timeout", results)
      }
      throw new Failure(sessionFailure(error))
    }
    this.modelMs += Date.now() - started
    this.modelCalls++
    this.retries += Math.max(0, answer.attempts - 1)
    const { turn } = answer
    this.spend(turn.usage)
    if (turn.toolCalls.some((call) => isSave(call.name))) {
      this.maxSaveOutputTokens = Math.max(
        this.maxSaveOutputTokens,
        turn.usage.outputTokens
      )
    }
    if (turn.stop === "refusal") {
      throw new Failure("refused")
    }
    if (turn.stop === "max_tokens") {
      if (this.cutOff()) {
        throw new Failure("output_limit")
      }
      return this.compaction("output_limit", results)
    }
    if (turn.toolCalls.length === 0) {
      return this.finishWithoutCall()
    }
    const conversation = asksPerson(turn.toolCalls)
      ? await conversationToKeep(this.claimed.model, session, () =>
          this.shorten(state, session)
        )
      : undefined
    const executed = await executeTurn(
      carrying(this.tools, conversation),
      turn.toolCalls,
      randomUUID(),
      this.usageBody(),
      this.cancel.signal,
      this.state,
      this.codeTools()
    ).catch((error: unknown) => {
      this.throwIfQuiet(error)
      throw error
    })
    this.made.push(...madeBy(this.specs, turn.toolCalls, executed.results))
    if (executed.stop !== undefined && settledOf(executed.metas) === null) {
      const { failure, message } = executed.stop
      await this.finish({
        outcome: "failed",
        failure_code: failure,
        ...(message === "" ? {} : { message }),
      })
      return { kind: "end", end: { kind: "finished" } }
    }
    if (widened(turn.toolCalls, executed.results)) {
      const listed = await retryWithin(
        (signal) => this.tools.listTools(startReadTimeoutMs, signal),
        this.cancel.signal,
        this.startRetry
      )
      this.specs = this.offered(listed)
    }
    this.sessionBytes += sizeOfTurn(
      turn.text,
      turn.toolCalls.map((call) => call.input),
      executed.results
    )
    return this.settle(executed.metas, executed.results)
  }

  private async settle(
    metas: RunMeta[],
    results: ToolResult[]
  ): Promise<TurnStep> {
    let built = false
    for (const meta of metas) {
      if (meta.build === null) {
        continue
      }
      this.build = meta.build
      if (meta.build.saves > this.buildSaves) {
        built = true
        this.cutOffs = 0
        this.buildSaves = meta.build.saves
      }
    }
    const settled = settledOf(metas)
    if (settled === "saved" && offersWrite(this.specs)) {
      this.inWriteWindow = true
      return { kind: "continue", results }
    }
    switch (settled) {
      case "saved":
      case "proposed":
      case "drafted":
      case "finding":
      case "results":
      case "suggested":
        await this.finish({ outcome: "succeeded" })
        return { kind: "end", end: { kind: "finished" } }
      case "restarted":
        return { kind: "end", end: { kind: "restart" } }
      case "ended":
        throw new RunEnded("ended")
    }
    if (built && this.sessionBytes > this.renewBytes) {
      return this.compaction("renewed", results)
    }
    return { kind: "continue", results }
  }

  private compaction(
    reason: BriefReason,
    results: ToolResult[] | undefined
  ): TurnStep {
    return { kind: "end", end: { kind: "compact", reason, results } }
  }

  private cutOff(): boolean {
    this.cutOffs++
    return this.mode === "suggest" || this.cutOffs >= maxCutOffsInRow
  }

  private async finishWithoutCall(): Promise<TurnStep> {
    switch (this.mode) {
      case "suggest":
        throw new Failure("no_tool_call")
      case "investigate":
        if (this.claimed.run.kind === "search") {
          throw new Failure("no_finding")
        }
        return this.unanswered("no_finding", "no_finding")
    }
    if (this.inWriteWindow) {
      await this.finish({ outcome: "succeeded" })
      return { kind: "end", end: { kind: "finished" } }
    }
    const build = this.build
    if (build === null || (build.saves === 0 && this.made.length > 0)) {
      return this.unanswered("no_answer", "no_tool_call")
    }
    if (build.planned_panels - build.panels > 0 && !this.pendingNudged) {
      this.pendingNudged = true
      return this.compaction("pending", undefined)
    }
    const finished = await this.finish({ outcome: "succeeded", commit: true })
    return {
      kind: "end",
      end: { kind: finished.restarted ? "restart" : "finished" },
    }
  }

  private async unanswered(
    reason: BriefReason,
    failure: FailureCode
  ): Promise<TurnStep> {
    if (!this.answerNudged && !onlyStartedThreads(this.made)) {
      this.answerNudged = true
      return this.compaction(reason, undefined)
    }
    if (
      this.made.length === 0 ||
      !this.specs.some((spec) => spec.name === saveFindingTool)
    ) {
      throw new Failure(failure)
    }
    const executed = await executeTurn(
      this.tools,
      [
        {
          id: randomUUID(),
          name: saveFindingTool,
          input: JSON.stringify({ markdown: madeAnswer(this.made) }),
        },
      ],
      randomUUID(),
      this.usageBody(),
      this.cancel.signal,
      this.state
    ).catch((error: unknown) => {
      this.throwIfQuiet(error)
      throw error
    })
    const step = await this.settle(executed.metas, executed.results)
    if (step.kind === "end") {
      return step
    }
    throw new Failure(failure)
  }

  private async finish(body: FinishBody) {
    const notes = this.state?.closing() ?? {}
    if (notes.steps !== undefined) {
      await this.reporter.report(this.usageBody(), notes).catch(() => {
        if (!this.outer.aborted) {
          log("warn", "the agent's steps were not reported", {
            run_id: this.runRef.run_id,
          })
        }
      })
    }
    await this.reporter.flush()
    return retryWithin(
      (signal) =>
        this.claim.finishRun(
          { ...this.runRef, ...body, usage: this.usageBody() },
          signal
        ),
      this.outer,
      this.finishRetry
    )
  }

  private notes() {
    return this.state?.notes() ?? {}
  }

  private offered(listed: ToolSpec[]): ToolSpec[] {
    const specs = this.state?.offer(listed) ?? listed
    return this.codeMode ? withCodeTool(specs) : specs
  }

  private codeTools(): ReadonlySet<string> | undefined {
    if (!this.codeMode) {
      return undefined
    }
    return new Set(this.specs.filter(callableFromCode).map((s) => s.name))
  }

  private usageBody(): Usage {
    const base = this.baseUsage()
    return this.state?.usage(base) ?? base
  }

  private baseUsage(): Usage {
    const { provider, model, effort } = this.claimed.model
    return {
      provider,
      model: model !== "" ? model : provider,
      ...(effort !== "" ? { effort } : {}),
      input_tokens: this.inputTokens,
      output_tokens: this.outputTokens,
      cache_read_tokens: this.cacheReadTokens,
      cache_write_tokens: this.cacheWriteTokens,
      model_calls: this.modelCalls,
      failed_calls: this.failedCalls,
      retries: this.retries,
      compactions: this.compactions,
      renewals: this.renewals,
      model_ms: this.modelMs,
      max_save_output_tokens: this.maxSaveOutputTokens,
    }
  }
}

export async function runLoop(
  claim: ClaimApi,
  claimed: ClaimedRun,
  factory: SessionFactory,
  signal: AbortSignal,
  options: RunOptions = {}
): Promise<void> {
  await new RunLoop(
    claim,
    claimed,
    factory,
    signal,
    {
      heartbeatMs: options.heartbeatMs ?? heartbeatMs,
      textFlushMs: options.textFlushMs ?? textFlushMs,
    },
    options.startRetry ?? startRetry,
    options.finishRetry ?? finishRetry
  ).run()
}

export function widened(
  calls: readonly ToolCall[],
  results: readonly ToolResult[]
): boolean {
  return calls.some(
    (call, index) =>
      call.name === moreToolsTool && results[index]?.isError === false
  )
}
