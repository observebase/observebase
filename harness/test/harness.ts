import { join } from "node:path"
import type { ClaimApi, RunTools, ToolReply } from "../src/mcp"
import {
  type AgentSettings,
  agentSettings,
  type BriefAnswer,
  type BriefInput,
  type BuildProgress,
  type CallHints,
  type ClaimAnswer,
  type FinishAnswer,
  type FinishInput,
  type ReleaseAnswer,
  type ReleaseInput,
  type ReportAnswer,
  type ReportInput,
  type RunMeta,
  type TurnMeta,
  ToolError,
  defaultIdleTimeoutSeconds,
  defaultRequestTimeoutSeconds,
  noRunMeta,
} from "../src/protocol"
import type { ClaimedRun } from "../src/run"
import { createSession } from "../src/session/factory"
import type { ToolSpec } from "../src/session/types"
import { checkClaimInput } from "./claimSchemas"

export const fixtureDir = join(import.meta.dir, "fixtures")

export const factory = createSession

export type ToolCallRecord = {
  name: string
  args: Record<string, unknown>
  turn: TurnMeta | undefined
  hints: CallHints | undefined
  codeRun: string | undefined
  conversation: string | undefined
  started: number
}

export type ToolHandler = (
  call: ToolCallRecord,
  nth: number
) => Promise<ToolReply>

export function reply(extra: Partial<ToolReply> = {}): ToolReply {
  return {
    content: "{}",
    isError: false,
    structured: undefined,
    meta: noRunMeta,
    ...extra,
  }
}

export function meta(
  settled: RunMeta["settled"],
  build: BuildProgress | null = null
): RunMeta {
  return { settled, build }
}

export function progress(
  saves: number,
  panels = saves,
  planned = panels
): BuildProgress {
  return { saves, panels, planned_panels: planned }
}

export class FakeTools implements RunTools {
  readonly calls: ToolCallRecord[] = []
  handler: ToolHandler = () => Promise.resolve(reply())
  closed = false
  specs: ToolSpec[] = [
    { name: "create_dashboard", description: "", inputSchema: {} },
  ]

  listFailures: Error[] = []
  listCalls = 0

  listTools(): Promise<ToolSpec[]> {
    this.listCalls += 1
    const failure = this.listFailures.shift()
    if (failure !== undefined) {
      return Promise.reject(failure)
    }
    return Promise.resolve(this.specs)
  }

  async callTool(
    name: string,
    args: Record<string, unknown>,
    turn: TurnMeta | undefined,
    _timeoutMs?: number,
    _signal?: AbortSignal,
    hints?: CallHints,
    codeRun?: string,
    conversation?: string
  ): Promise<ToolReply> {
    const record = {
      name,
      args,
      turn,
      hints,
      codeRun,
      conversation,
      started: performance.now(),
    }
    this.calls.push(record)
    return this.handler(record, this.calls.length - 1)
  }

  close(): Promise<void> {
    this.closed = true
    return Promise.resolve()
  }
}

export class FakeClaim implements ClaimApi {
  readonly tools = new FakeTools()
  readonly briefs: BriefInput[] = []
  readonly reports: ReportInput[] = []
  readonly finishes: FinishInput[] = []
  readonly releases: ReleaseInput[] = []
  brief: (input: BriefInput, nth: number) => Partial<BriefAnswer> = () => ({})
  report: (input: ReportInput, nth: number) => Partial<ReportAnswer> =
    () => ({})
  finish: (input: FinishInput, nth: number) => Partial<FinishAnswer> =
    () => ({})
  reportError:
    ((input: ReportInput, nth: number) => Error | undefined) | undefined

  claimRun(): Promise<ClaimAnswer> {
    return Promise.reject(new Error("claimRun is not used by the run loop"))
  }

  getRunBrief(input: BriefInput): Promise<BriefAnswer> {
    this.briefs.push(input)
    checkClaimInput("get_run_brief", input)
    return Promise.resolve({
      reason: input.reason ?? "",
      build: null,
      ...this.brief(input, this.briefs.length - 1),
    })
  }

  reportRun(input: ReportInput): Promise<ReportAnswer> {
    this.reports.push(input)
    checkClaimInput("report_run", input)
    const failure = this.reportError?.(input, this.reports.length - 1)
    if (failure !== undefined) {
      return Promise.reject(failure)
    }
    return Promise.resolve({
      state: "running",
      stop: false,
      ...this.report(input, this.reports.length - 1),
    })
  }

  finishRun(input: FinishInput): Promise<FinishAnswer> {
    this.finishes.push(input)
    checkClaimInput("finish_run", input)
    return Promise.resolve({
      state: "succeeded",
      restarted: false,
      ...this.finish(input, this.finishes.length - 1),
    })
  }

  releaseRun(input: ReleaseInput): Promise<ReleaseAnswer> {
    this.releases.push(input)
    checkClaimInput("release_run", input)
    return Promise.resolve({ state: "queued" })
  }

  openRun(): RunTools {
    return this.tools
  }
}

export function claimed(
  prompt: string,
  extra: {
    kind?: string
    intent?: string
    dashboard_id?: string | null
    renew?: number
    maxTokens?: number
    agent?: Partial<AgentSettings>
    claim_epoch?: number
  } = {}
): ClaimedRun {
  return {
    agent: agentSettings.parse(extra.agent ?? {}),
    run: {
      id: "11111111-1111-4111-8111-111111111111",
      attempt: 1,
      kind: extra.kind ?? "build",
      intent: extra.intent ?? "ask",
      prompt,
      dashboard_id: extra.dashboard_id ?? null,
      ...(extra.claim_epoch === undefined
        ? {}
        : { claim_epoch: extra.claim_epoch }),
    },
    session: { url: "http://127.0.0.1:1/mcp", token: "obt_test" },
    model: {
      provider: "replay",
      model: "",
      api_key: "",
      base_url: "",
      private_networks: null,
      effort: "",
      max_tokens: extra.maxTokens ?? 0,
      request_timeout_seconds: defaultRequestTimeoutSeconds,
      idle_timeout_seconds: defaultIdleTimeoutSeconds,
      replay_dir: fixtureDir,
      log_provider_errors: false,
      session_renew_bytes: extra.renew ?? 0,
    },
  }
}

export function notYourRun(): ToolError {
  return new ToolError("not_your_run", "that run is not yours")
}
