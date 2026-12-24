import {
  isStoredRecord,
  packRecord,
  type StoredRecord,
  unpackRecord,
} from "./grounding/stored"
import { z } from "zod"
import { addDiscovery, type Discovery } from "./brief/digest"
import { codeModeIn, runCodeTool } from "./code/mode"
import { byteLength } from "./brief/gofmt"
import { wireLedger } from "./brief/hypotheses"
import { type Message, render } from "./brief/render"
import type { Reason } from "./brief/seed"
import {
  checkSave,
  type GroundingRecord,
  noteResult,
  type SaveCheck,
  savedFinding,
  startGrounding,
} from "./grounding/grounding"
import {
  type Admission,
  type Call,
  Guard,
  type GuardState,
  growthStep,
  type Mode,
  stepContinued,
  stepResumed,
  toolPhase,
} from "./guard"
import { log } from "./log"
import type { RunTools, ToolReply } from "./mcp"
import { isRecord, oneOf } from "./narrow"
import { isSave, readsData, sweepTools } from "./phase"
import {
  type AgentSettings,
  agentState,
  type BriefAnswer,
  briefReasons,
  maxAgentStateBytes,
  type ReportedStep,
  type RunBrief,
  type Usage,
} from "./protocol"
import type { AgentNotes } from "./reporter"
import { classify, full, type Task, taskName, tasks } from "./route/route"
import type { ToolCall, ToolSpec } from "./session/types"
import {
  checkCandidates,
  leadsOf,
  noteTransient,
  seedLedger,
} from "./triage/conclude"
import { ToolReader } from "./triage/reader"
import { defaultLimits, sourcesOf, sweep, sweptStep } from "./triage/sweep"
import type { Lead } from "./triage/types"
import {
  type Admitted,
  type Args,
  type Settled,
  type Stop,
  type Watch,
} from "./turn"

export function stepRouted(task: Task): string {
  return `Routed the question to the ${taskName(task)} task type`
}

const saveFinding = "save_answer"
const noteHypotheses = "note_hypotheses"
const maxStoredDigestBytes = 8 << 10
const sweepReadTimeoutMs = defaultLimits.time

const leadShape = z.object({
  id: z.string(),
  service: z.string(),
  text: z.string(),
  next: z.string(),
}) satisfies z.ZodType<Lead>

const triageShape = z.object({
  block: z.string(),
  leads: z.array(leadShape),
  calls: z.number(),
  duration: z.number(),
})

type Triage = z.infer<typeof triageShape>

const discoveryShape = z.object({
  datasource: z.string(),
  of: z.string(),
  names: z.array(z.string()),
}) satisfies z.ZodType<Discovery>

const storedShape = z.object({
  version: z.literal(1),
  task: z
    .enum([full, ...tasks])
    .nullish()
    .transform((t): Task => t ?? full),
  guard: z.custom<GuardState>((v) => typeof v === "object" && v !== null),
  grounding: z
    .custom<StoredRecord>(isStoredRecord)
    .nullish()
    .transform((g) => (g ? unpackRecord(g) : null)),
  triage: triageShape.nullish().transform((t) => t ?? null),
  digest: z.array(discoveryShape),
  dataReads: z.number(),
  transientAt: z.record(z.string(), z.number()),
})

type Stored = z.infer<typeof storedShape>

type Carried = { triage: Triage | null }

const carriedShape = z.object({ triage: triageShape.nullish() })

export type StartInput = {
  mode: Mode
  search?: boolean
  prompt: string
  agent: AgentSettings
  answer: BriefAnswer
  tools: RunTools
  signal: AbortSignal
}

function storedOf(raw: unknown): Stored | undefined {
  const parsed = storedShape.safeParse(raw)
  return parsed.success ? parsed.data : undefined
}

function carriedOf(raw: unknown): Carried {
  const parsed = carriedShape.safeParse(raw)
  return { triage: parsed.success ? (parsed.data.triage ?? null) : null }
}

function reasonOf(raw: string): Reason {
  return oneOf(briefReasons, raw) ? raw : ""
}

function timeOf(text: string | null | undefined): number | undefined {
  const at = Date.parse(text ?? "")
  return Number.isNaN(at) ? undefined : at
}

function keptDigest(entries: Discovery[]): Discovery[] {
  let bytes = 0
  let kept = 0
  for (const e of entries.toReversed()) {
    bytes += byteLength(e.datasource) + byteLength(e.of)
    for (const name of e.names) {
      bytes += byteLength(name)
    }
    if (bytes > maxStoredDigestBytes) {
      break
    }
    kept++
  }
  return entries.slice(entries.length - kept)
}

function savedPanels(answer: BriefAnswer): boolean {
  return (answer.brief?.build?.progress.saves ?? answer.build?.saves ?? 0) > 0
}

function argsOf(value: unknown): Args {
  return isRecord(value) ? value : {}
}

type CallState = {
  call: Call
  admission: Admission
  check?: SaveCheck
  candidates?: ReturnType<typeof checkCandidates>
}

export class RunState implements Watch {
  private readonly mode: Mode
  private readonly prompt: string
  private readonly agent: AgentSettings
  private readonly loop: boolean
  private readonly guard: Guard
  private task: Task
  private grounding: GroundingRecord | undefined
  private triage: Triage | null
  private digest: Discovery[]
  private dataReads: number
  private transientAt: Record<string, number>
  private specs: readonly ToolSpec[] = []
  private steps: ReportedStep[] = []
  private reportTask: Task = full
  private sentState = ""
  private readonly calls = new Map<string, CallState>()

  private constructor(
    input: StartInput,
    stored: Stored | undefined,
    brief: RunBrief | null
  ) {
    this.mode = input.mode
    this.prompt = input.prompt
    this.agent = input.agent
    this.loop =
      input.agent.loop &&
      input.mode === "investigate" &&
      (brief?.request.investigation ?? false)
    const phaseOf = (name: string) =>
      toolPhase(
        name,
        this.specs.find((spec) => spec.name === name)?.readOnly !== false
      )
    const mode = input.agent.grounding
    if (stored !== undefined) {
      this.task = stored.task
      this.guard = new Guard(stored.guard, phaseOf)
      this.grounding =
        input.mode === "suggest"
          ? undefined
          : (stored.grounding ?? startGrounding(mode))
      this.triage = stored.triage
      this.digest = stored.digest
      this.dataReads = stored.dataReads
      this.transientAt = stored.transientAt
      if (input.answer.agent_state?.continued === true) {
        this.continued(brief?.request.extra_calls ?? 0)
      }
      return
    }
    this.task =
      input.mode === "investigate" && brief !== null
        ? classify({
            investigation: brief.request.investigation,
            dashboard: brief.current != null,
            panel: brief.request.panel_id != null,
            observation: brief.request.observations.length > 0,
            search: input.search ?? false,
            types: brief.datasources.map((d) => d.type),
            text: brief.request.prompt,
          })
        : full
    this.guard = Guard.create(
      {
        mode: input.mode,
        agent: input.agent,
        ...(input.mode === "investigate" ? { task: this.task } : {}),
        investigation: brief?.request.investigation ?? false,
        building: savedPanels(input.answer),
      },
      phaseOf
    )
    this.grounding = input.mode === "suggest" ? undefined : startGrounding(mode)
    this.triage = carriedOf(input.answer.agent_state?.carry).triage
    this.digest = []
    this.dataReads = 0
    this.transientAt = {}
    if (input.mode === "investigate") {
      this.steps.push({
        phase: "discover",
        status: "ok",
        message: stepRouted(this.task),
      })
      this.reportTask = this.task
    }
  }

  static async start(input: StartInput): Promise<RunState> {
    const brief = input.answer.brief ?? null
    const stored = storedOf(input.answer.agent_state?.session)
    const state = new RunState(input, stored, brief)
    if (stored === undefined) {
      await state.preflight(input, brief)
      state.seed()
    }
    return state
  }

  private async preflight(
    input: StartInput,
    brief: RunBrief | null
  ): Promise<void> {
    if (
      brief === null ||
      input.mode !== "investigate" ||
      !brief.request.investigation ||
      !input.agent.brief_sweep ||
      this.triage !== null
    ) {
      return
    }
    const r = brief.request
    const from = timeOf(r.from)
    const to = timeOf(r.to)
    const sources = sourcesOf(brief.datasources).sort((a, b) =>
      a.uid < b.uid ? -1 : a.uid > b.uid ? 1 : 0
    )
    const reader = new ToolReader(async (name, args, abort) => {
      const reply = await input.tools.callTool(
        name,
        args,
        undefined,
        sweepReadTimeoutMs,
        AbortSignal.any([abort, input.signal]),
        { sweep: true }
      )
      return { content: reply.content, isError: reply.isError }
    })
    const out = await sweep(reader, {
      sources,
      end: to ?? timeOf(r.as_of) ?? Date.now(),
      question:
        from !== undefined && to !== undefined ? { from, to } : undefined,
    })
    input.signal.throwIfAborted()
    this.triage = {
      block: out.block,
      leads: out.leads,
      calls: out.calls,
      duration: out.duration,
    }
    this.steps.push({ phase: "query", status: "ok", message: sweptStep(out) })
  }

  private seed(): void {
    const seeded = seedLedger(this.leads(), this.guard.state.ledger)
    if (seeded !== undefined) {
      this.guard.seedLedger(seeded)
    }
  }

  private leads(): Lead[] {
    return leadsOf(this.loop, this.task, this.triage?.leads)
  }

  offer(specs: readonly ToolSpec[]): ToolSpec[] {
    const offered = specs.filter(
      (spec) => !sweepTools.has(spec.name) && spec.name !== runCodeTool
    )
    this.specs = offered
    return offered
  }

  beginSession(answer: BriefAnswer): void {
    this.guard.beginSession(savedPanels(answer))
  }

  restart(): void {
    this.guard.restart()
  }

  render(answer: BriefAnswer, now: Date): Pick<Message, "system" | "user"> {
    if (!answer.brief) {
      return { system: "", user: "" }
    }
    return render(
      answer.brief,
      reasonOf(answer.reason),
      {
        task: this.task,
        loop: this.loop,
        facts: this.grounding !== undefined,
        code: codeModeIn(this.mode, this.agent),
        ledger: this.guard.state.ledger,
        triage: this.triage?.block ?? "",
        digest: this.digest,
      },
      now
    )
  }

  usage(base: Usage): Usage {
    const g = this.guard.usage()
    const out: Usage = {
      ...base,
      nudges: g.nudges,
      save_now_refusals: g.save_now_refusals,
      stalled_turns: g.stalled_turns,
      one_panel_refusals: g.one_panel_refusals,
      repair_rounds: g.repair_rounds,
    }
    if (g.call_limit !== undefined) {
      out.call_limit = g.call_limit
    }
    if (g.call_ceiling !== undefined) {
      out.call_ceiling = g.call_ceiling
    }
    if (g.calls_used !== undefined) {
      out.calls_used = g.calls_used
    }
    if (g.stage !== undefined) {
      out.stage = g.stage
    }
    if (g.focus !== undefined) {
      out.focus = g.focus
    }
    if (g.stage_at_save !== undefined) {
      out.stage_at_save = g.stage_at_save
    }
    if (g.hypotheses !== undefined) {
      const wire = wireLedger(g.hypotheses)
      if (wire === undefined) {
        log("warn", "hypothesis ledger left out of usage", {
          hypotheses: g.hypotheses.length,
        })
      } else {
        out.hypotheses = wire
      }
    }
    return out
  }

  startedWork(): boolean {
    return this.reportTask !== full || this.steps.length > 0
  }

  closing(): AgentNotes {
    const notes: AgentNotes = {}
    if (this.steps.length > 0) {
      notes.steps = this.steps
      this.steps = []
    }
    return notes
  }

  notes(): AgentNotes {
    const notes: AgentNotes = {}
    if (this.steps.length > 0) {
      notes.steps = this.steps
      this.steps = []
    }
    if (this.reportTask !== full) {
      notes.task = this.reportTask
      this.reportTask = full
    }
    const state = this.agentState()
    if (state !== this.sentState) {
      this.sentState = state
      notes.agent_state = agentState.parse(JSON.parse(state))
    }
    return notes
  }

  noteStop(stop: Stop): void {
    this.steps.push({ phase: "save", status: "error", message: stop.step })
  }

  private agentState(): string {
    const stored: z.input<typeof storedShape> = {
      version: 1,
      task: this.task,
      guard: this.guard.snapshot(),
      grounding: this.grounding ? packRecord(this.grounding) : null,
      triage: this.triage,
      digest: this.digest,
      dataReads: this.dataReads,
      transientAt: this.transientAt,
    }
    const carry: Carried = { triage: this.triage }
    let text = JSON.stringify({ session: stored, carry })
    if (byteLength(text) > maxAgentStateBytes) {
      log("warn", "agent state too large, grounding record left out", {
        bytes: byteLength(text),
      })
      text = JSON.stringify({ session: { ...stored, grounding: null }, carry })
    }
    return text
  }

  beginTurn(saves: number): void {
    this.guard.beginTurn({ saves })
  }

  admit(call: ToolCall, args: Args): Admitted {
    const guarded: Call = { name: call.name, input: call.input }
    let check: SaveCheck | undefined
    let candidates: CallState["candidates"]
    if (call.name === saveFinding) {
      check = checkSave(this.grounding, args, this.prompt, this.task)
      if (check.sendBack !== "") {
        guarded.ungrounded = check.sendBack
      }
      candidates = checkCandidates(
        this.leads(),
        this.guard.state.ledger,
        this.transientAt,
        args
      )
      if (candidates.unclosed !== "") {
        guarded.unclosed = candidates.unclosed
      }
    }
    const adm = this.guard.admit(guarded)
    const state: CallState = {
      call: guarded,
      admission: adm,
      ...(check === undefined ? {} : { check }),
      ...(candidates === undefined ? {} : { candidates }),
    }
    this.calls.set(call.id, state)
    if (adm.verdict === "refuse") {
      this.steps.push({
        phase: adm.phase,
        tool: call.name,
        status: "error",
        message: adm.step ?? "",
      })
      return { refused: true, content: adm.content ?? "" }
    }
    const hints = adm.step === undefined ? undefined : { step: adm.step }
    if (call.name !== saveFinding || state.check === undefined) {
      return { refused: false, args, hints }
    }
    const sent = argsOf(
      savedFinding(
        this.grounding,
        args,
        state.check,
        state.candidates?.unverified ?? []
      )
    )
    if (adm.readsRefused !== undefined) {
      sent["reads_refused"] = adm.readsRefused
    }
    if (adm.unchecked !== undefined) {
      sent["unchecked"] = adm.unchecked
    }
    if (adm.checked !== undefined) {
      sent["checked"] = adm.checked
    }
    return { refused: false, args: sent, hints }
  }

  private continued(extra: number): void {
    this.reportTask = this.task
    const grown = this.guard.continueWith(extra)
    if (grown === null) {
      this.steps.push({ phase: "stage", status: "ok", message: stepResumed })
      return
    }
    this.steps.push({
      phase: "stage",
      status: "ok",
      message: stepContinued(extra, grown.from, grown.to),
      budget: { from: grown.from, to: grown.to, ceiling: grown.ceiling },
    })
  }

  concludeNow(): void {
    this.guard.concludeNow()
  }

  settle(
    call: ToolCall,
    args: Args,
    _admitted: Admitted,
    reply: ToolReply
  ): Settled {
    const state = this.calls.get(call.id)
    if (state === undefined) {
      return { content: reply.content }
    }
    this.calls.delete(call.id)
    let content = reply.content
    if (!reply.isError) {
      content = noteResult(this.grounding, call.name, args, {
        content,
        isError: false,
        meta: reply.meta.call,
      })
      if (readsData(call.name)) {
        this.dataReads++
      }
    }
    const before = this.guard.state.ledger
    const settled = this.guard.settle(state.call, state.admission, {
      isError: reply.isError,
      content: reply.content,
      settled: reply.meta.settled,
      ...(reply.meta.call === undefined ? {} : { call: reply.meta.call }),
    })
    if (call.name === noteHypotheses && !reply.isError) {
      this.transientAt = noteTransient(
        this.leads(),
        before,
        this.guard.state.ledger,
        this.transientAt,
        this.dataReads
      )
    }
    const found = reply.meta.call?.discovered
    if (found && !reply.isError && !isSave(call.name)) {
      this.digest = keptDigest(addDiscovery(this.digest, found))
    }
    const notes = [state.admission.note, settled.note].filter(
      (note): note is string => note !== undefined && note !== ""
    )
    if (settled.growth !== undefined) {
      const { from, to, ceiling, hypotheses } = settled.growth
      this.steps.push({
        phase: "stage",
        status: "ok",
        message: growthStep(settled.growth),
        budget: { from, to, ceiling, hypotheses },
      })
    }
    if (settled.stop !== undefined) {
      this.noteStop(settled.stop)
    }
    return { content, notes, stop: settled.stop }
  }

  codeCall(): void {
    this.guard.countCodeCall()
  }

  failed(call: ToolCall): void {
    const state = this.calls.get(call.id)
    if (state === undefined) {
      return
    }
    this.calls.delete(call.id)
    this.guard.endRead(state.call)
    this.guard.forget(state.call)
  }

  endTurn(): { notes: string[]; stop?: Stop | undefined } {
    const end = this.guard.endTurn()
    if (end.stop !== undefined) {
      this.noteStop(end.stop)
      return { notes: end.notes, stop: end.stop }
    }
    if (end.stageStep !== "") {
      this.steps.push({ phase: "stage", status: "ok", message: end.stageStep })
    }
    return { notes: end.notes }
  }
}
