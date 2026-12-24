import { runCodeCall, runCodeTool } from "./code/mode"
import type { Stop } from "./guard"
import { type RunTools, type ToolReply } from "./mcp"
import { at, got, isRecord } from "./narrow"
import { isSave } from "./phase"
import {
  type CallHints,
  type RunMeta,
  type TurnMeta,
  type TurnUsage,
  type Usage,
} from "./protocol"
import type { ToolCall, ToolResult } from "./session/types"

export const maxParallelTools = 4
export const toolTimeoutMs = 300_000

export type { Stop }

export type Executed = {
  results: ToolResult[]
  metas: RunMeta[]
  stop?: Stop | undefined
}

export type Args = Record<string, unknown>

export type Admitted =
  | { refused: true; content: string }
  | { refused: false; args: Args; hints?: CallHints | undefined }

export type Settled = {
  content: string
  notes?: readonly string[] | undefined
  stop?: Stop | undefined
}

export interface Watch {
  beginTurn(saves: number): void
  admit(call: ToolCall, args: Args): Admitted
  settle(
    call: ToolCall,
    args: Args,
    admitted: Admitted,
    reply: ToolReply
  ): Settled
  failed(call: ToolCall, admitted: Admitted): void
  codeCall(): void
  endTurn(): { notes: string[]; stop?: Stop | undefined }
}

export const unwatched: Watch = {
  beginTurn: () => {},
  admit: (_call, args) => ({ refused: false, args }),
  settle: (_call, _args, _admitted, reply) => ({ content: reply.content }),
  failed: () => {},
  codeCall: () => {},
  endTurn: () => ({ notes: [] }),
}

type Dispatch = { index: number; call: ToolCall; args: Args }

function errorResult(call: ToolCall, code: string, message: string) {
  return {
    callId: call.id,
    content: JSON.stringify({ code, message }),
    isError: true,
    prunable: false,
  } satisfies ToolResult
}

function parseArguments(input: string): Args | undefined {
  try {
    const value: unknown = JSON.parse(input)
    return isRecord(value) ? value : undefined
  } catch {
    return undefined
  }
}

export function withNotes(content: string, notes: readonly string[]): string {
  return notes.reduce(
    (text, note) => text + "\n\n<note>" + note + "</note>",
    content
  )
}

async function inParallel<T>(
  items: T[],
  limit: number,
  work: (item: T) => Promise<void>
): Promise<void> {
  let next = 0
  const lane = async (): Promise<void> => {
    while (next < items.length) {
      const item = at(items, next++)
      await work(item)
    }
  }
  await Promise.all(
    Array.from({ length: Math.min(limit, items.length) }, () => lane())
  )
}

function turnUsageOf(usage: Usage): TurnUsage {
  const out = { ...usage }
  delete out.hypotheses
  return out
}

export async function executeTurn(
  tools: RunTools,
  calls: ToolCall[],
  turnId: string,
  usage: Usage,
  signal: AbortSignal,
  watch: Watch = unwatched,
  code?: ReadonlySet<string>
): Promise<Executed> {
  const results: Array<ToolResult | undefined> = calls.map(() => undefined)
  const metaAt: Array<RunMeta | undefined> = calls.map(() => undefined)
  const codeMetas: RunMeta[] = []
  const dispatches: Dispatch[] = []
  for (const [index, call] of calls.entries()) {
    const args = parseArguments(call.input)
    if (args === undefined) {
      results[index] = errorResult(
        call,
        "invalid_arguments",
        "the tool input is not a JSON object"
      )
    } else {
      dispatches.push({ index, call, args })
    }
  }
  const turn: TurnMeta = {
    id: turnId,
    calls: dispatches.length,
    saves: dispatches.filter((d) => isSave(d.call.name)).length,
    usage: turnUsageOf(usage),
  }
  let last: number | undefined
  let stop: Stop | undefined

  const dispatch = async (
    { index, call, args }: Dispatch,
    admitted: Admitted
  ): Promise<void> => {
    if (admitted.refused) {
      results[index] = {
        callId: call.id,
        content: admitted.content,
        isError: true,
        prunable: false,
      }
      last = index
      return
    }
    const save = isSave(call.name)
    let reply: ToolReply
    try {
      reply = await tools.callTool(
        call.name,
        admitted.args,
        turn,
        toolTimeoutMs,
        signal,
        admitted.hints
      )
    } catch (error) {
      if (signal.aborted) {
        throw error
      }
      watch.failed(call, admitted)
      results[index] = errorResult(
        call,
        "tool_unavailable",
        "the tool call did not complete"
      )
      last = index
      return
    }
    const settled = watch.settle(call, args, admitted, reply)
    stop ??= settled.stop
    metaAt[index] = reply.meta
    results[index] = {
      callId: call.id,
      content: withNotes(settled.content, settled.notes ?? []),
      isError: reply.isError,
      prunable: !save && !reply.isError,
    }
    last = index
  }

  const runsCode = (d: Dispatch) =>
    code !== undefined && d.call.name === runCodeTool

  const dispatchCode = async (
    { index, call, args }: Dispatch,
    callable: ReadonlySet<string>
  ): Promise<void> => {
    try {
      const ran = await runCodeCall(call, args, {
        tools,
        callable,
        turn,
        timeoutMs: toolTimeoutMs,
        signal,
        watch,
      })
      stop ??= ran.stop
      codeMetas.push(...ran.metas)
      results[index] = {
        callId: call.id,
        content: ran.content,
        isError: ran.isError,
        prunable: !ran.isError,
      }
    } catch (error) {
      if (signal.aborted) {
        throw error
      }
      results[index] = errorResult(
        call,
        "tool_unavailable",
        "the code did not complete"
      )
    }
    last = index
  }

  if (turn.calls > 0) {
    watch.beginTurn(turn.saves)
    const reads = dispatches.filter((d) => !isSave(d.call.name) && !runsCode(d))
    const admitted = new Map(
      reads.map((d) => [d.index, watch.admit(d.call, d.args)])
    )
    await inParallel(reads, maxParallelTools, (d) =>
      dispatch(d, got(admitted, d.index))
    )
    if (code !== undefined) {
      for (const coded of dispatches.filter(runsCode)) {
        if (stop !== undefined) {
          break
        }
        await dispatchCode(coded, code)
      }
    }
    for (const saving of dispatches.filter((d) => isSave(d.call.name))) {
      if (stop !== undefined) {
        break
      }
      await dispatch(saving, watch.admit(saving.call, saving.args))
    }
    if (stop === undefined) {
      const end = watch.endTurn()
      stop = end.stop
      const at = last
      const result = at === undefined ? undefined : results[at]
      if (result !== undefined && end.notes.length > 0) {
        result.content = withNotes(result.content, end.notes)
      }
    }
  }
  return {
    results: calls.map(
      (call, index) =>
        results[index] ??
        errorResult(call, "not_run", "the run stopped before this call ran")
    ),
    metas: [...metaAt.filter((meta) => meta !== undefined), ...codeMetas],
    stop,
  }
}
