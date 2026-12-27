import { z } from "zod"

export const turnMetaKey = "observebase.com/turn"
export const runMetaKey = "observebase.com/run"
export const callMetaKey = "observebase.com/call"
export const codeRunMetaKey = "observebase.com/code_run"
export const conversationMetaKey = "observebase.com/conversation"

export type CallHints = { sweep?: boolean; step?: string }

export const defaultSessionRenewBytes = 256 << 10

export const loopFailureCodes = [
  "call_timeout",
  "rate_limited",
  "provider_auth",
  "provider_error",
  "output_limit",
  "no_tool_call",
  "no_finding",
  "refused",
  "no_fixture",
  "internal",
  "model_call_limit",
] as const
export type FailureCode = (typeof loopFailureCodes)[number]

export const guardFailureCodes = [
  "validation_exhausted",
  "no_progress",
  "restricted_answer",
  "call_ceiling",
] as const
export type GuardFailureCode = (typeof guardFailureCodes)[number]

export const briefReasons = [
  "restart",
  "output_limit",
  "pending",
  "conflict",
  "continue",
  "renewed",
  "call_timeout",
  "no_finding",
  "no_answer",
  "draft",
  "saved",
  "answered",
] as const
export type BriefReason = (typeof briefReasons)[number]

const count = z.number().int().nonnegative()

export const buildProgress = z.object({
  saves: count,
  panels: count,
  planned_panels: count,
})
export type BuildProgress = z.infer<typeof buildProgress>

export const settledKinds = [
  "saved",
  "proposed",
  "drafted",
  "finding",
  "results",
  "suggested",
  "restarted",
  "ended",
] as const
export type SettledKind = (typeof settledKinds)[number]

export const callMeta = z.object({
  edits: z
    .object({
      panels: z.array(z.string()),
      added: z.array(z.string()),
      deleted: z.array(z.string()),
      settings: z.boolean(),
    })
    .nullable(),
  refusal: z.string().nullable(),
  unchecked: z.string().nullable(),
  discovered: z
    .object({
      datasource: z.string(),
      of: z.string(),
      names: z.array(z.string()),
    })
    .nullable(),
  ranges: z.array(z.object({ from: z.string(), to: z.string() })),
})
export type CallMeta = z.infer<typeof callMeta>

export const runMeta = z.object({
  settled: z.enum(settledKinds).nullable(),
  build: buildProgress.nullable(),
  call: callMeta.optional(),
})
export type RunMeta = z.infer<typeof runMeta>

export const noRunMeta: RunMeta = { settled: null, build: null }

export const defaultMaxTokens = 16000
export const defaultRequestTimeoutSeconds = 600
export const defaultIdleTimeoutSeconds = 180

const privateNetworks = z.array(z.string()).nullable().default(null)

export const modelSettings = z
  .object({
    provider: z.string(),
    model: z.string().default(""),
    api_key: z.string().default(""),
    base_url: z.string().default(""),
    private_networks: privateNetworks,
    effort: z.string().default(""),
    max_tokens: count.default(0),
    request_timeout_seconds: count.default(defaultRequestTimeoutSeconds),
    idle_timeout_seconds: count.default(defaultIdleTimeoutSeconds),
    replay_dir: z.string().default(""),
    log_provider_errors: z.boolean().default(false),
    session_renew_bytes: count.default(0),
  })
  .transform((settings) => ({
    ...settings,
    max_tokens:
      settings.max_tokens === 0 ? defaultMaxTokens : settings.max_tokens,
  }))
export type ModelSettings = z.infer<typeof modelSettings>

export const offeredRun = z.object({
  id: z.string().min(1),
  attempt: z.number().int().min(1),
  claim_epoch: z.number().int().min(1).optional(),
  kind: z.string(),
  intent: z.string().default(""),
  prompt: z.string().default(""),
  dashboard_id: z.string().nullish(),
})
export type OfferedRun = z.infer<typeof offeredRun>

export const runSessionOffer = z.object({
  url: z.string().min(1),
  token: z.string().min(1),
  expires_at: z.string().optional(),
})
export type RunSessionOffer = z.infer<typeof runSessionOffer>

export const agentSettings = z.object({
  investigation_calls: count.default(0),
  investigation_calls_max: count.default(0),
  default_calls: count.default(0),
  task_calls: z.record(z.string(), count).default({}),
  chat_calls: count.default(0),
  save_calls: count.default(0),
  suggest_calls: count.default(0),
  loop: z.boolean().default(false),
  grounding: z.enum(["off", "enforce"]).default("enforce"),
  brief_sweep: z.boolean().default(false),
  session_renew_bytes: count.default(0),
  max_model_calls: count.default(0),
  code_mode: z.boolean().default(false),
})
export type AgentSettings = z.infer<typeof agentSettings>

export const claimAnswer = z.object({
  run: offeredRun.nullable(),
  session: runSessionOffer.nullish(),
  lease_seconds: count.optional(),
  retry_after_seconds: count.optional(),
  model: modelSettings.nullish(),
  agent: agentSettings.nullish().catch(null),
})
export type ClaimAnswer = z.infer<typeof claimAnswer>

const unverified = z.object({
  panels: z.array(z.unknown()).nullish(),
  variables: z.array(z.unknown()).nullish(),
})

export const runInputVersion = "run_input.v1"

const runInputRef = z.object({
  kind: z.string(),
  id: z.string().optional(),
  parent_id: z.string().optional(),
  name: z.string().optional(),
  from: z.string().optional(),
  to: z.string().optional(),
})

const runInputCard = z.object({
  kind: z.string(),
  id: z.string(),
  parent: z.string().optional(),
  title: z.string(),
  text: z.string(),
  links: z.array(runInputRef),
})

const runInputMessage = z.object({
  id: z.string(),
  author: z.string(),
  kind: z.enum(["message", "wake", "run", "system"]),
  created_at: z.string(),
  body: z.string(),
  reactions: z.string(),
  digested: z.boolean(),
})

const runInputDigest = z.object({
  thread_id: z.string(),
  text: z.string(),
  state: z.string(),
  result_kind: z.string(),
  title: z.string(),
  leading_cause: z.string().default(""),
  first_line: z.string().optional(),
  run_id: z.string().optional(),
  step: z.string().optional(),
})

const runInputNote = z.object({
  id: z.string(),
  observation_id: z.string(),
  kind: z.enum(["text", "panel", "snapshot", "run"]),
  title: z.string(),
  text: z.string(),
  written_at: z.string(),
})

export const runInput = z.object({
  version: z.literal(runInputVersion),
  run: z.object({
    id: z.string(),
    kind: z.string(),
    intent: z.string(),
    place: z.object({
      chat_id: z.string(),
      thread_id: z.string().nullable(),
      message_id: z.string(),
    }),
  }),
  layers: z.object({
    definition: z.object({
      kind: z.enum([
        "observer",
        "custom_agent",
        "connected_agent",
        "service_account",
        "a2a",
      ]),
      name: z.string(),
      instructions: z.string(),
      scope: z.string(),
    }),
    subject: runInputCard.nullable(),
    cause: z.object({
      kind: z.enum(["message", "wake", "system"]),
      message: runInputMessage,
      refs: z.array(runInputRef),
      pointer: z.object({
        anchor: z.unknown().nullish(),
        block_id: z.string().nullable(),
        observation_id: z.string().nullable(),
        thread_ask: z.boolean(),
      }),
      wake: z
        .object({
          trigger: z.string(),
          rule: z.string(),
          value: z.string(),
          at: z.string(),
          hop: count,
        })
        .nullable(),
      continue_note: z.string(),
    }),
    thread: z.array(runInputMessage),
    chat: z.object({
      root: runInputMessage.nullable(),
      digests: z.array(runInputDigest),
      messages: z.array(runInputMessage),
    }),
    siblings: z.array(runInputDigest),
    references: z.array(runInputCard),
    notes: z.array(runInputNote),
    changes: z.array(z.string()),
  }),
  left_out: z.object({
    definition: count,
    subject: count,
    cause: count,
    thread: count,
    chat: count,
    siblings: count,
    references: count,
    notes: count,
    changes: count,
  }),
  finish: z.object({
    result: z.enum(["save_answer", "proposal", "version"]),
    tool: z.literal("finish_run"),
  }),
})
export type RunInput = z.infer<typeof runInput>

const askedQuestion = z.object({
  state: z.string(),
  questions: z.array(z.object({ label: z.string(), question: z.string() })),
  answers: z.array(
    z.object({
      choices: z.array(z.string()),
      text: z.string(),
      decide_for_me: z.boolean(),
    })
  ),
  reply: z.string().nullish(),
  answered_by: z.string().nullish(),
  waited_seconds: count,
})

export const runBrief = z.object({
  request: z.object({
    mode: z.string(),
    source: z.string(),
    prompt: z.string(),
    panel_id: z.string().nullish(),
    from: z.string().nullish(),
    to: z.string().nullish(),
    time_zone: z.string().nullish(),
    zone: z
      .object({ label: z.string(), offset_seconds: z.number().int() })
      .nullish(),
    as_of: z.string().nullish(),
    continue_note: z.string().nullish(),
    thread_context: z.string().nullish(),
    continues: z.boolean().default(false),
    extra_calls: count.optional(),
    attempt: z.number().int().min(1),
    investigation: z.boolean().default(false),
    observations: z.array(z.string()).default([]),
    pointer: z.object({
      anchor: z.unknown().nullish(),
      block_id: z.string().nullish(),
      observation_id: z.string().nullish(),
      thread_ask: z.boolean().default(false),
    }),
    datasource_uids: z.array(z.string()).default([]),
    services: z.array(z.string()).default([]),
    context: z
      .array(
        z.object({
          kind: z.enum([
            "dashboard",
            "panel",
            "observation",
            "saved_search",
            "datasource",
            "service",
            "time_range",
            "user",
            "agent",
            "query",
            "run",
          ]),
          id: z.string().nullish(),
          parent_id: z.string().nullish(),
          name: z.string().nullish(),
          from: z.string().nullish(),
          to: z.string().nullish(),
          language: z.string().nullish(),
          query: z.string().nullish(),
        })
      )
      .default([]),
    build_new: z.boolean().default(false),
    kind_changes: z
      .array(z.enum(["investigate", "build", "revise"]))
      .default([]),
    starts_threads: z.boolean().default(false),
    may_ask: z.boolean().optional(),
    questions: z.array(askedQuestion).default([]),
  }),
  current: z
    .object({
      dashboard_id: z.string(),
      number: count,
      spec: z.unknown(),
      unverified,
      conversion: z.array(z.unknown()).nullish(),
    })
    .nullish(),
  build: z
    .object({
      base_version: count,
      spec: z.unknown(),
      unverified,
      progress: buildProgress,
    })
    .nullish(),
  datasources: z.array(
    z.object({
      uid: z.string(),
      type: z.string(),
      name: z.string().default(""),
      spans: z.string().default(""),
      healthy: z.boolean(),
      everyone: z.boolean().default(false),
    })
  ),
  run_input: runInput.nullish().catch(null),
  knowledge: z
    .array(
      z.object({
        id: z.string(),
        kind: z.enum(["runbook", "lesson"]),
        title: z.string(),
        services: z.array(z.string()).default([]),
      })
    )
    .default([]),
  withheld: z.boolean().default(false),
  guide: z.object({ text: z.string(), schema: z.unknown() }),
  draft: z.unknown().nullish(),
})
export type RunBrief = z.infer<typeof runBrief>

export const agentState = z.object({
  session: z.unknown().optional(),
  carry: z.unknown().optional(),
  continued: z.boolean().optional(),
})

export const briefAnswer = z.object({
  reason: z.string().default(""),
  build: buildProgress.nullish(),
  brief: runBrief.nullish().catch(null),
  agent_state: agentState.nullish().catch(null),
  resume: z.object({ conversation: z.string() }).nullish().catch(null),
})
export type BriefAnswer = z.infer<typeof briefAnswer>

export const reportAnswer = z.object({
  state: z.string(),
  stop: z.boolean().default(false),
  conclude: z.boolean().optional(),
  lease_until: z.string().nullish(),
  server_time: z.string().nullish(),
  build: buildProgress.nullish(),
})
export type ReportAnswer = z.infer<typeof reportAnswer>

export const releaseAnswer = z.object({
  state: z.string(),
})
export type ReleaseAnswer = z.infer<typeof releaseAnswer>

export const finishAnswer = z.object({
  state: z.string(),
  result_kind: z.string().nullish(),
  restarted: z.boolean().default(false),
})
export type FinishAnswer = z.infer<typeof finishAnswer>

export const hypothesisInput = z.strictObject({
  id: z.string().min(1).max(16),
  text: z.string().min(1).max(160),
  status: z.enum(["open", "supported", "ruled_out"]),
  closing: z
    .enum(["cause", "knock_on", "background", "transient", "unrelated"])
    .optional(),
  knock_on_of: z.string().max(16).optional(),
  evidence: z.array(z.string().max(200)).max(3).optional(),
  next_check: z.string().max(160).optional(),
})
export type HypothesisInput = z.infer<typeof hypothesisInput>

export const usage = z.strictObject({
  provider: z.string(),
  model: z.string(),
  effort: z.string().optional(),
  input_tokens: count,
  output_tokens: count,
  cache_read_tokens: count,
  cache_write_tokens: count,
  cost_usd: z.number().nonnegative().optional(),
  model_calls: count,
  failed_calls: count,
  retries: count,
  compactions: count,
  renewals: count,
  model_ms: count,
  max_save_output_tokens: count,
  nudges: count.optional(),
  save_now_refusals: count.optional(),
  stalled_turns: count.optional(),
  one_panel_refusals: count.optional(),
  repair_rounds: count.optional(),
  hypotheses: z.array(hypothesisInput).max(6).optional(),
  call_limit: count.optional(),
  stage_at_save: z
    .enum(["orient", "hypothesize", "test", "conclude"])
    .optional(),
  call_ceiling: count.optional(),
  calls_used: count.optional(),
  stage: z.enum(["orient", "hypothesize", "test", "conclude"]).optional(),
  focus: z.string().max(16).optional(),
})
export type Usage = z.infer<typeof usage>

export const turnUsage = usage.omit({ hypotheses: true })
export type TurnUsage = z.infer<typeof turnUsage>

export const turnMeta = z.strictObject({
  id: z.string().min(1),
  calls: z.number().int().min(1),
  saves: count,
  usage: turnUsage.optional(),
})
export type TurnMeta = z.infer<typeof turnMeta>

export const claimInput = z.strictObject({
  wait_seconds: z.number().int().min(0).max(30),
})

const runRef = {
  run_id: z.string().min(1),
  attempt: z.number().int().min(1),
  claim_epoch: z.number().int().min(1).optional(),
}
export type RunRef = z.infer<z.ZodObject<typeof runRef>>

export const briefInput = z.strictObject({
  ...runRef,
  reason: z.enum(briefReasons).optional(),
})
export type BriefInput = z.infer<typeof briefInput>

export const maxAgentStateBytes = 1 << 20
export const maxReportedSteps = 20

export const stepPhases = [
  "discover",
  "lint",
  "query",
  "save",
  "write",
  "ledger",
  "repair",
  "stage",
] as const

export const reportedStep = z.strictObject({
  phase: z.enum(stepPhases),
  tool: z.string().max(64).optional(),
  status: z.enum(["ok", "error"]),
  message: z.string().max(500),
  budget: z
    .strictObject({
      from: z.number().int().nonnegative(),
      to: z.number().int().positive(),
      ceiling: z.number().int().positive(),
      hypotheses: z.array(z.string().max(16)).max(6).optional(),
    })
    .optional(),
})
export type ReportedStep = z.infer<typeof reportedStep>

export const reportInput = z.strictObject({
  ...runRef,
  text: z.string().optional(),
  usage: usage.optional(),
  agent_state: agentState.optional(),
  steps: z.array(reportedStep).max(maxReportedSteps).optional(),
  task: z
    .enum([
      "measure",
      "logs",
      "traces",
      "incident",
      "inventory",
      "explain",
      "search",
    ])
    .optional(),
})
export type ReportInput = z.infer<typeof reportInput>

export const releaseInput = z.strictObject(runRef)
export type ReleaseInput = z.infer<typeof releaseInput>

export const finishInput = z.strictObject({
  ...runRef,
  outcome: z.enum(["succeeded", "failed"]),
  failure_code: z.enum([...loopFailureCodes, ...guardFailureCodes]).optional(),
  message: z.string().optional(),
  commit: z.boolean().optional(),
  usage,
})
export type FinishInput = z.infer<typeof finishInput>

export const draftJob = z.object({
  id: z.string().min(1),
  system: z.string(),
  prompt: z.string(),
  context: z.string(),
  tools: z.array(
    z.object({
      name: z.string().min(1),
      description: z.string(),
      input_schema: z.record(z.string(), z.unknown()),
    })
  ),
  model: modelSettings,
  timeout_seconds: count,
})
export type DraftJob = z.infer<typeof draftJob>

export const claimDraftAnswer = z.object({ draft: draftJob.nullable() })
export type ClaimDraftAnswer = z.infer<typeof claimDraftAnswer>

export const draftFailures = [
  "call_timeout",
  "rate_limited",
  "provider_auth",
  "provider_error",
  "no_fixture",
  "error",
] as const
export type DraftFailure = (typeof draftFailures)[number]

export const finishDraftInput = z.strictObject({
  id: z.string().min(1),
  turn: z
    .strictObject({
      stop: z.enum(["tool_use", "end_turn", "max_tokens", "refusal"]),
      tool_calls: z.array(
        z.strictObject({
          id: z.string(),
          name: z.string(),
          input: z.unknown(),
        })
      ),
    })
    .optional(),
  failure: z.enum(draftFailures).optional(),
  usage: z
    .strictObject({
      input_tokens: count,
      output_tokens: count,
      cache_read_tokens: count,
      cache_write_tokens: count,
    })
    .optional(),
  duration_ms: count,
})
export type FinishDraftInput = z.infer<typeof finishDraftInput>

export const finishDraftAnswer = z.object({
  done: z.boolean(),
  results: z
    .array(
      z.object({
        call_id: z.string(),
        content: z.string(),
        is_error: z.boolean(),
      })
    )
    .default([]),
})
export type FinishDraftAnswer = z.infer<typeof finishDraftAnswer>

export const modelListJob = z.object({
  id: z.string().min(1),
  provider: z.string(),
  base_url: z.string(),
  private_networks: privateNetworks,
  api_key: z.string(),
  timeout_seconds: count,
})
export type ModelListJob = z.infer<typeof modelListJob>

export const claimModelListAnswer = z.object({
  request: modelListJob.nullable(),
})
export type ClaimModelListAnswer = z.infer<typeof claimModelListAnswer>

export const modelListFailures = [
  "unauthorized",
  "forbidden",
  "rate_limited",
  "not_found",
  "unreachable",
  "timeout",
  "bad_response",
  "error",
] as const
export type ModelListFailure = (typeof modelListFailures)[number]

export const finishModelListInput = z.strictObject({
  id: z.string().min(1),
  models: z
    .array(z.strictObject({ id: z.string(), label: z.string() }))
    .max(1000)
    .optional(),
  failure: z.enum(modelListFailures).optional(),
})
export type FinishModelListInput = z.infer<typeof finishModelListInput>

export const finishModelListAnswer = z.object({ done: z.boolean() })
export type FinishModelListAnswer = z.infer<typeof finishModelListAnswer>

export class ToolError extends Error {
  readonly code: string

  constructor(code: string, message: string) {
    super(message)
    this.name = "ToolError"
    this.code = code
  }
}

const toolErrorBody = z.object({
  code: z.string().min(1),
  message: z.string().default(""),
})

function parseJson(text: string): unknown {
  try {
    return JSON.parse(text)
  } catch {
    return undefined
  }
}

export function parseToolError(text: string): ToolError {
  const body = toolErrorBody.safeParse(parseJson(text))
  return body.success
    ? new ToolError(body.data.code, body.data.message)
    : new ToolError("tool_error", text.trim())
}
