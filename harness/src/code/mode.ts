import type { Stop } from "../guard"
import type { RunTools } from "../mcp"
import { isSave, readsData } from "../phase"
import type { AgentSettings, RunMeta, TurnMeta } from "../protocol"
import type { ToolCall, ToolSpec } from "../session/types"
import type { Args, Watch } from "../turn"
import { declarations } from "./declare"
import {
  type Bridge,
  type CodeLimits,
  type CodeRun,
  codeLimits,
  runCode,
} from "./sandbox"

export const runCodeTool = "run_code"

const widenTool = "list_more_tools"
const outsideTools: ReadonlySet<string> = new Set([
  "call_mcp_tool",
  "get_action_request",
])
const discovery = /^(list|get)_/

export function codeModeIn(
  mode: string,
  agent: Pick<AgentSettings, "code_mode">
): boolean {
  return agent.code_mode && mode === "investigate"
}

export function callableFromCode(spec: ToolSpec): boolean {
  if (
    spec.readOnly === false ||
    isSave(spec.name) ||
    spec.name === runCodeTool ||
    spec.name === widenTool ||
    outsideTools.has(spec.name)
  ) {
    return false
  }
  return readsData(spec.name) || discovery.test(spec.name)
}

function describe(callable: readonly ToolSpec[], limits: CodeLimits): string {
  return [
    "Runs a short TypeScript program and returns only what it prints with console.log, with the list of calls it made and any error.",
    "Use it for a step that needs several reads, or one large read you only need part of: the program awaits the read tools below, filters, joins or compares their results, and prints what you need.",
    "Each tool takes the same input as the direct tool of that name and resolves to its result as an object, or to { code, message } when the call fails or is refused; a call is never retried for you.",
    `The program has no network, files or timers, and runs at most ${limits.calls} calls, ${limits.inFlight} at once, for ${limits.timeMs / 1000} seconds with ${limits.memoryBytes >> 20} MiB; output past ${limits.outputBytes >> 10} KiB is cut.`,
    "Every call passes the same checks as a direct call, and each call after the first in a turn counts as one model call toward this run's limit.",
    "A number the program computes is not a fact: print the fact ids in a result's facts beside the values you will cite.",
    "Saves and writes are not callable here; make them as direct calls.",
    "",
    "```ts",
    declarations(callable),
    "```",
  ].join("\n")
}

export function codeSpec(
  specs: readonly ToolSpec[],
  limits: CodeLimits = codeLimits
): ToolSpec | undefined {
  const callable = specs.filter(callableFromCode)
  if (callable.length === 0) {
    return undefined
  }
  return {
    name: runCodeTool,
    description: describe(callable, limits),
    inputSchema: {
      type: "object",
      properties: {
        code: {
          type: "string",
          description:
            "The TypeScript program; top-level await works, and nothing it returns is sent back, only what it prints.",
        },
      },
      required: ["code"],
      additionalProperties: false,
    },
    readOnly: true,
  }
}

export function withCodeTool(specs: readonly ToolSpec[]): ToolSpec[] {
  const spec = codeSpec(specs.filter((s) => s.name !== runCodeTool))
  const offered = specs.filter((s) => s.name !== runCodeTool)
  return spec === undefined ? offered : [...offered, spec]
}

export type CodeContext = {
  tools: RunTools
  callable: ReadonlySet<string>
  turn: TurnMeta
  timeoutMs: number
  signal: AbortSignal
  watch: Watch
}

export type CodeOutcome = {
  content: string
  isError: boolean
  metas: RunMeta[]
  stop?: Stop | undefined
}

function rendered(
  run: CodeRun,
  notes: readonly string[],
  limits: CodeLimits
): string {
  const out: Record<string, unknown> = { output: run.output }
  if (run.printedBytes > limits.outputBytes) {
    out["truncated"] =
      `the program printed ${run.printedBytes} bytes; only the first ${limits.outputBytes} are shown`
  }
  out["calls"] = run.calls.map((c) => `${c.tool} ${c.status}`)
  if (run.error !== undefined) {
    out["error"] = run.error
  }
  const unique = [...new Set(notes)]
  if (unique.length > 0) {
    out["notes"] = unique
  }
  return JSON.stringify(out)
}

export async function runCodeCall(
  call: ToolCall,
  args: Args,
  ctx: CodeContext,
  limits: CodeLimits = codeLimits
): Promise<CodeOutcome> {
  const source = args["code"]
  if (typeof source !== "string" || source.trim() === "") {
    return {
      content: JSON.stringify({
        code: "invalid_arguments",
        message: "code must be a TypeScript program",
      }),
      isError: true,
      metas: [],
    }
  }
  const notes: string[] = []
  const metas: RunMeta[] = []
  let stop: Stop | undefined
  let made = 0
  const codeRun = crypto.randomUUID()
  const bridge: Bridge = async (tool, input, signal) => {
    ctx.watch.codeCall()
    const bridged: ToolCall = {
      id: `${call.id}/${String(made++)}`,
      name: tool,
      input: JSON.stringify(input),
    }
    const admitted = ctx.watch.admit(bridged, input)
    if (admitted.refused) {
      return { text: admitted.content, status: "refused" }
    }
    let reply
    try {
      reply = await ctx.tools.callTool(
        tool,
        admitted.args,
        ctx.turn,
        ctx.timeoutMs,
        signal,
        admitted.hints,
        codeRun
      )
    } catch (error) {
      ctx.watch.failed(bridged, admitted)
      throw error
    }
    const settled = ctx.watch.settle(bridged, input, admitted, reply)
    notes.push(...(settled.notes ?? []))
    stop ??= settled.stop
    metas.push(reply.meta)
    return { text: settled.content, status: reply.isError ? "error" : "ok" }
  }
  const run = await runCode(
    source,
    [...ctx.callable],
    bridge,
    ctx.signal,
    limits
  )
  ctx.signal.throwIfAborted()
  return {
    content: rendered(run, notes, limits),
    isError: run.error !== undefined,
    metas,
    stop,
  }
}
