import variant from "@jitl/quickjs-wasmfile-release-sync"
import wasmPath from "@jitl/quickjs-wasmfile-release-sync/wasm" with { type: "file" }
import {
  type QuickJSContext,
  type QuickJSDeferredPromise,
  type QuickJSHandle,
  memoizePromiseFactory,
  newQuickJSWASMModuleFromVariant,
  newVariant,
} from "quickjs-emscripten-core"
import { clipBytes } from "../brief/gofmt"
import { isRecord } from "../narrow"

export type CodeLimits = {
  calls: number
  inFlight: number
  timeMs: number
  memoryBytes: number
  stackBytes: number
  outputBytes: number
}

export const codeLimits: CodeLimits = {
  calls: 20,
  inFlight: 4,
  timeMs: 60_000,
  memoryBytes: 64 << 20,
  stackBytes: 512 << 10,
  outputBytes: 8 << 10,
}

export type CallStatus = "ok" | "error" | "refused" | "over_limit"

export type BridgeReply = {
  text: string
  status: Exclude<CallStatus, "over_limit">
}

export type Bridge = (
  tool: string,
  input: Record<string, unknown>,
  signal: AbortSignal
) => Promise<BridgeReply>

export type CodeCall = { tool: string; status: CallStatus }

export type CodeRun = {
  output: string
  printedBytes: number
  calls: CodeCall[]
  error?: string
}

export const loadQuickJS = memoizePromiseFactory(() =>
  newQuickJSWASMModuleFromVariant(
    newVariant(variant, {
      wasmBinary: () => Bun.file(wasmPath).arrayBuffer(),
    })
  )
)

const transpiler = new Bun.Transpiler({ loader: "ts", target: "browser" })

export function stripTypes(source: string): string {
  return transpiler.transformSync("(async () => {\n" + source + "\n})()")
}

function prelude(names: readonly string[]): string {
  return `"use strict";
(() => {
  const call = globalThis.__call
  const print = globalThis.__print
  delete globalThis.__call
  delete globalThis.__print
  const show = (v) => {
    if (typeof v === "string") return v
    try {
      const s = JSON.stringify(v)
      return s === undefined ? String(v) : s
    } catch {
      return String(v)
    }
  }
  const log = (...values) => { print(values.map(show).join(" ")) }
  globalThis.console = Object.freeze({ log, info: log, warn: log, error: log })
  const tools = {}
  for (const name of ${JSON.stringify(names)}) {
    tools[name] = (input) =>
      call(name, JSON.stringify(input === undefined ? {} : input)).then((text) => {
        try { return JSON.parse(text) } catch { return text }
      })
  }
  globalThis.tools = Object.freeze(tools)
})()`
}

function failure(code: string, message: string): string {
  return JSON.stringify({ code, message })
}

function errorText(context: QuickJSContext, handle: QuickJSHandle): string {
  const dumped: unknown = context.dump(handle)
  if (isRecord(dumped)) {
    const name = typeof dumped["name"] === "string" ? dumped["name"] : "Error"
    const message =
      typeof dumped["message"] === "string" ? dumped["message"] : ""
    return message === "" ? name : `${name}: ${message}`
  }
  return typeof dumped === "string" ? dumped : JSON.stringify(dumped)
}

function inputOf(text: string): Record<string, unknown> | undefined {
  try {
    const value: unknown = JSON.parse(text)
    return isRecord(value) ? value : undefined
  } catch {
    return undefined
  }
}

class Slots {
  private free: number
  private readonly waiting: Array<() => void> = []

  constructor(size: number) {
    this.free = size
  }

  async run<T>(work: () => Promise<T>): Promise<T> {
    if (this.free > 0) {
      this.free--
    } else {
      await new Promise<void>((resolve) => this.waiting.push(resolve))
    }
    try {
      return await work()
    } finally {
      const next = this.waiting.shift()
      if (next === undefined) {
        this.free++
      } else {
        next()
      }
    }
  }
}

export async function runCode(
  source: string,
  names: readonly string[],
  bridge: Bridge,
  signal: AbortSignal,
  limits: CodeLimits = codeLimits
): Promise<CodeRun> {
  const run: CodeRun = { output: "", printedBytes: 0, calls: [] }
  let js: string
  try {
    js = stripTypes(source)
  } catch (error) {
    run.error = `the code did not parse: ${error instanceof Error ? error.message : "syntax error"}`
    return run
  }
  const quickjs = await loadQuickJS()
  const deadline = Date.now() + limits.timeMs
  const stop = new AbortController()
  const abort = AbortSignal.any([stop.signal, signal])
  const runtime = quickjs.newRuntime({
    memoryLimitBytes: limits.memoryBytes,
    maxStackSizeBytes: limits.stackBytes,
    interruptHandler: () => Date.now() > deadline || abort.aborted,
  })
  const context = runtime.newContext()
  const known = new Set(names)
  const deferreds = new Set<QuickJSDeferredPromise>()
  const pending = new Set<Promise<void>>()
  const slots = new Slots(limits.inFlight)
  let alive = true
  let made = 0
  const stopped = new Promise<void>((resolve) => {
    abort.addEventListener(
      "abort",
      () => {
        resolve()
      },
      { once: true }
    )
  })

  const print = context.newFunction("__print", (text) => {
    const line = context.getString(text) + "\n"
    const bytes = Buffer.byteLength(line)
    const kept = Buffer.byteLength(run.output)
    if (kept < limits.outputBytes) {
      run.output += clipBytes(line, limits.outputBytes - kept)
    }
    run.printedBytes += bytes
  })
  const call = context.newFunction("__call", (nameHandle, inputHandle) => {
    const tool = context.getString(nameHandle)
    const input = inputOf(context.getString(inputHandle))
    const deferred = context.newPromise()
    deferreds.add(deferred)
    const settle = (text: string) => {
      if (!alive || !deferred.alive) {
        return
      }
      const value = context.newString(text)
      deferred.resolve(value)
      value.dispose()
      deferreds.delete(deferred)
    }
    if (!known.has(tool)) {
      settle(failure("unknown_tool", `${tool} cannot be called from code`))
      return deferred.handle
    }
    if (input === undefined) {
      settle(failure("invalid_arguments", "the input is not an object"))
      return deferred.handle
    }
    if (made >= limits.calls) {
      if (made++ === limits.calls) {
        run.calls.push({ tool, status: "over_limit" })
      }
      settle(
        failure(
          "code_call_limit",
          `the code made more than ${limits.calls} calls`
        )
      )
      return deferred.handle
    }
    made++
    const record: CodeCall = { tool, status: "ok" }
    run.calls.push(record)
    const job = slots
      .run(async () => {
        if (abort.aborted) {
          throw abort.reason
        }
        return bridge(tool, input, abort)
      })
      .then(
        (reply) => {
          record.status = reply.status
          settle(reply.text)
        },
        () => {
          record.status = "error"
          settle(failure("tool_unavailable", "the tool call did not complete"))
        }
      )
      .finally(() => pending.delete(job))
    pending.add(job)
    return deferred.handle
  })
  context.setProp(context.global, "__print", print)
  context.setProp(context.global, "__call", call)
  print.dispose()
  call.dispose()

  try {
    const set = context.evalCode(prelude(names), "prelude.js", {
      type: "global",
      strict: true,
    })
    if (set.error) {
      run.error = errorText(context, set.error)
      set.error.dispose()
      return run
    }
    set.value.dispose()
    const evaluated = context.evalCode(js, "code.ts", {
      type: "global",
      strict: true,
    })
    if (evaluated.error) {
      run.error = describe(errorText(context, evaluated.error))
      evaluated.error.dispose()
      return run
    }
    const promise = evaluated.value
    try {
      const error = await settleMain(promise)
      if (error !== undefined) {
        run.error = error
      }
    } finally {
      promise.dispose()
    }
    return run
  } finally {
    alive = false
    stop.abort()
    await Promise.allSettled([...pending])
    for (const deferred of deferreds) {
      deferred.dispose()
    }
    context.dispose()
    runtime.dispose()
  }

  function describe(text: string): string {
    if (Date.now() > deadline) {
      return `the code ran past its ${limits.timeMs / 1000} s limit`
    }
    if (signal.aborted) {
      return "the run stopped while the code ran"
    }
    return text
  }

  async function settleMain(
    promise: QuickJSHandle
  ): Promise<string | undefined> {
    for (;;) {
      const jobs = runtime.executePendingJobs()
      if (jobs.error) {
        const text = errorText(context, jobs.error)
        jobs.error.dispose()
        return describe(text)
      }
      const state = context.getPromiseState(promise)
      if (state.type === "fulfilled") {
        state.value.dispose()
        return undefined
      }
      if (state.type === "rejected") {
        const text = errorText(context, state.error)
        state.error.dispose()
        return describe(text)
      }
      if (pending.size === 0) {
        return "the code waited on a promise that never settles"
      }
      const left = deadline - Date.now()
      if (left <= 0 || signal.aborted) {
        return describe("")
      }
      let timer: ReturnType<typeof setTimeout> | undefined
      await Promise.race([
        ...pending,
        new Promise<void>((resolve) => {
          timer = setTimeout(resolve, left + 1)
        }),
        stopped,
      ])
      clearTimeout(timer)
    }
  }
}
