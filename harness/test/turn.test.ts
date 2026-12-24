import { describe, expect, it } from "bun:test"
import type { ToolReply } from "../src/mcp"
import type { Usage } from "../src/protocol"
import type { ToolCall } from "../src/session/types"
import {
  type Admitted,
  type Args,
  type Watch,
  executeTurn,
  maxParallelTools,
  toolTimeoutMs,
  unwatched,
  withNotes,
} from "../src/turn"
import { FakeTools, meta, progress, reply } from "./harness"

const usage: Usage = {
  provider: "replay",
  model: "replay",
  input_tokens: 1,
  output_tokens: 2,
  cache_read_tokens: 0,
  cache_write_tokens: 0,
  model_calls: 1,
  failed_calls: 0,
  retries: 0,
  compactions: 0,
  renewals: 0,
  model_ms: 0,
  max_save_output_tokens: 0,
  hypotheses: [{ id: "h1", text: "a cause", status: "open" }],
}

function call(id: string, name: string, input = "{}"): ToolCall {
  return { id, name, input }
}

type Event = string

class Recorder implements Watch {
  readonly events: Event[] = []
  refuse = new Set<string>()
  stopAt = new Set<string>()
  endNotes: string[] = []
  endStop = false

  beginTurn(saves: number): void {
    this.events.push(`begin ${saves}`)
  }

  admit(c: ToolCall, args: Args): Admitted {
    this.events.push(`admit ${c.id}`)
    if (this.refuse.has(c.id)) {
      return { refused: true, content: `refused ${c.id}` }
    }
    return { refused: false, args: { ...args, admitted: true } }
  }

  settle(c: ToolCall, _args: Args, _admitted: Admitted, r: ToolReply) {
    this.events.push(`settle ${c.id}`)
    return {
      content: r.content.toUpperCase(),
      notes: [`seen ${c.id}`],
      ...(this.stopAt.has(c.id)
        ? {
            stop: {
              failure: "no_progress" as const,
              step: "stopped",
              message: "",
            },
          }
        : {}),
    }
  }

  failed(c: ToolCall): void {
    this.events.push(`failed ${c.id}`)
  }

  codeCall(): void {
    this.events.push("code")
  }

  endTurn() {
    this.events.push("end")
    return this.endStop
      ? {
          notes: [],
          stop: { failure: "call_ceiling" as const, step: "s", message: "m" },
        }
      : { notes: this.endNotes }
  }
}

function signal(): AbortSignal {
  return new AbortController().signal
}

describe("executeTurn", () => {
  it("runs reads in parallel first, then saves one at a time, with the turn's meta", async () => {
    const tools = new FakeTools()
    const order: string[] = []
    tools.handler = async (record) => {
      order.push(`start ${record.name}`)
      await Promise.resolve()
      order.push(`end ${record.name}`)
      return reply({ content: record.name })
    }
    const executed = await executeTurn(
      tools,
      [
        call("s1", "create_dashboard", '{"title":"t"}'),
        call("r1", "list_metrics"),
        call("r2", "list_labels"),
        call("s2", "update_panels"),
      ],
      "turn-1",
      usage,
      signal()
    )
    expect(order).toEqual([
      "start list_metrics",
      "start list_labels",
      "end list_metrics",
      "end list_labels",
      "start create_dashboard",
      "end create_dashboard",
      "start update_panels",
      "end update_panels",
    ])
    const turn = tools.calls[0]?.turn
    expect(turn).toMatchObject({ id: "turn-1", calls: 4, saves: 2 })
    expect(turn?.usage).not.toHaveProperty("hypotheses")
    expect(turn?.usage?.output_tokens).toBe(2)
    expect(executed.results.map((r) => [r.callId, r.prunable])).toEqual([
      ["s1", false],
      ["r1", true],
      ["r2", true],
      ["s2", false],
    ])
  })

  it(`never runs more than ${maxParallelTools} reads at once`, async () => {
    const tools = new FakeTools()
    let running = 0
    let peak = 0
    tools.handler = async () => {
      running++
      peak = Math.max(peak, running)
      await Promise.resolve()
      await Promise.resolve()
      running--
      return reply()
    }
    const calls = Array.from({ length: 9 }, (_, i) => call(`r${i}`, "list"))
    await executeTurn(tools, calls, "t", usage, signal())
    expect(peak).toBe(maxParallelTools)
    expect(tools.calls).toHaveLength(9)
  })

  it("answers a call whose input is not a JSON object without sending it", async () => {
    const tools = new FakeTools()
    const executed = await executeTurn(
      tools,
      [call("a", "list", "[1]"), call("b", "list", "nope"), call("c", "list")],
      "t",
      usage,
      signal()
    )
    expect(tools.calls.map((c) => c.args)).toEqual([{}])
    expect(tools.calls[0]?.turn?.calls).toBe(1)
    expect(executed.results.slice(0, 2)).toEqual(
      ["a", "b"].map((callId) => ({
        callId,
        content: JSON.stringify({
          code: "invalid_arguments",
          message: "the tool input is not a JSON object",
        }),
        isError: true,
        prunable: false,
      }))
    )
  })

  it("sends nothing when no call can be parsed", async () => {
    const tools = new FakeTools()
    const watch = new Recorder()
    await executeTurn(
      tools,
      [call("a", "list", "x")],
      "t",
      usage,
      signal(),
      watch
    )
    expect(watch.events).toEqual([])
    expect(tools.calls).toEqual([])
  })

  it("never sends a refused call, and adds turn-end notes to the call that finished last", async () => {
    const tools = new FakeTools()
    tools.handler = (record) => Promise.resolve(reply({ content: record.name }))
    const watch = new Recorder()
    watch.refuse.add("r2")
    watch.endNotes = ["stage line"]
    const executed = await executeTurn(
      tools,
      [call("r1", "list", '{"q":1}'), call("r2", "query_range")],
      "t",
      usage,
      signal(),
      watch
    )
    expect(tools.calls.map((c) => [c.name, c.args])).toEqual([
      ["list", { q: 1, admitted: true }],
    ])
    expect(executed.results).toEqual([
      {
        callId: "r1",
        content: "LIST\n\n<note>seen r1</note>\n\n<note>stage line</note>",
        isError: false,
        prunable: true,
      },
      {
        callId: "r2",
        content: "refused r2",
        isError: true,
        prunable: false,
      },
    ])
    expect(watch.events).toEqual([
      "begin 0",
      "admit r1",
      "admit r2",
      "settle r1",
      "end",
    ])
  })

  it("turns a call that did not complete into an error result and tells the watch", async () => {
    const tools = new FakeTools()
    tools.handler = () => Promise.reject(new Error("connection reset"))
    const watch = new Recorder()
    const executed = await executeTurn(
      tools,
      [call("r1", "list")],
      "t",
      usage,
      signal(),
      watch
    )
    expect(watch.events).toContain("failed r1")
    expect(executed.results[0]).toEqual({
      callId: "r1",
      content: JSON.stringify({
        code: "tool_unavailable",
        message: "the tool call did not complete",
      }),
      isError: true,
      prunable: false,
    })
  })

  it("rethrows a failed call once the run is aborted", async () => {
    const controller = new AbortController()
    const tools = new FakeTools()
    tools.handler = () => {
      controller.abort()
      return Promise.reject(new Error("aborted"))
    }
    await expect(
      executeTurn(tools, [call("r1", "list")], "t", usage, controller.signal)
    ).rejects.toThrow("aborted")
  })

  it("stops before the next save when a call stops the run, and marks the rest not run", async () => {
    const tools = new FakeTools()
    tools.handler = (record) =>
      Promise.resolve(
        reply({
          content: record.name,
          isError: record.name === "update_panels",
          meta: meta(null, progress(1)),
        })
      )
    const watch = new Recorder()
    watch.stopAt.add("s1")
    const executed = await executeTurn(
      tools,
      [
        call("s1", "update_panels"),
        call("s2", "update_dashboard"),
        call("r1", "list"),
      ],
      "t",
      usage,
      signal(),
      watch
    )
    expect(executed.stop).toEqual({
      failure: "no_progress",
      step: "stopped",
      message: "",
    })
    expect(tools.calls.map((c) => c.name)).toEqual(["list", "update_panels"])
    expect(executed.results[0]?.prunable).toBe(false)
    expect(executed.results[1]?.content).toContain('"code":"not_run"')
    expect(executed.metas).toHaveLength(2)
    expect(watch.events).not.toContain("end")
  })

  it("returns the watch's turn-end stop", async () => {
    const watch = new Recorder()
    watch.endStop = true
    const executed = await executeTurn(
      new FakeTools(),
      [call("r1", "list")],
      "t",
      usage,
      signal(),
      watch
    )
    expect(executed.stop?.failure).toBe("call_ceiling")
  })

  it("passes the reply through unchanged without a watch", async () => {
    const tools = new FakeTools()
    tools.handler = () =>
      Promise.resolve(reply({ content: "body", meta: meta("saved") }))
    const executed = await executeTurn(
      tools,
      [call("s", "save_answer")],
      "t",
      usage,
      signal(),
      unwatched
    )
    expect(executed).toEqual({
      results: [
        { callId: "s", content: "body", isError: false, prunable: false },
      ],
      metas: [meta("saved")],
      stop: undefined,
    })
    expect(toolTimeoutMs).toBe(300_000)
  })

  it("runs run_code after the reads and before the saves, with its calls through the watch", async () => {
    const tools = new FakeTools()
    tools.handler = () =>
      Promise.resolve(
        reply({ content: JSON.stringify({ n: 1 }), meta: meta(null, null) })
      )
    const watch = new Recorder()
    const executed = await executeTurn(
      tools,
      [
        call("s1", "update_panels"),
        call(
          "c1",
          "run_code",
          JSON.stringify({
            code: "const r = await tools.list_metrics({}); console.log(JSON.stringify(r))",
          })
        ),
        call("c2", "run_code", "{}"),
        call("r1", "list_labels"),
      ],
      "t",
      usage,
      signal(),
      watch,
      new Set(["list_metrics"])
    )
    expect(tools.calls.map((c) => c.name)).toEqual([
      "list_labels",
      "list_metrics",
      "update_panels",
    ])
    expect(tools.calls.map((c) => c.codeRun !== undefined)).toEqual([
      false,
      true,
      false,
    ])
    expect(watch.events).toContain("code")
    expect(watch.events).toContain("admit c1/0")
    expect(executed.results[1]?.isError).toBe(false)
    expect(executed.results[1]?.content).toContain("list_metrics ok")
    expect(executed.results[2]).toMatchObject({
      isError: true,
      prunable: false,
    })
    expect(executed.metas).toHaveLength(3)
  })

  it("skips run_code once a read stops the run", async () => {
    const watch = new Recorder()
    watch.stopAt.add("r1")
    const executed = await executeTurn(
      new FakeTools(),
      [
        call("r1", "list_labels"),
        call("c1", "run_code", JSON.stringify({ code: "1" })),
      ],
      "t",
      usage,
      signal(),
      watch,
      new Set(["list_metrics"])
    )
    expect(executed.results[1]?.content).toContain('"code":"not_run"')
  })

  it("rethrows when the run is aborted while code runs", async () => {
    const controller = new AbortController()
    const tools = new FakeTools()
    tools.handler = () => {
      controller.abort(new Error("run ended"))
      return Promise.reject(new Error("gone"))
    }
    await expect(
      executeTurn(
        tools,
        [
          call(
            "c1",
            "run_code",
            JSON.stringify({ code: "await tools.list_metrics({})" })
          ),
        ],
        "t",
        usage,
        controller.signal,
        new Recorder(),
        new Set(["list_metrics"])
      )
    ).rejects.toThrow("run ended")
  })

  it("appends notes in order", () => {
    expect(withNotes("x", [])).toBe("x")
    expect(withNotes("x", ["a", "b"])).toBe(
      "x\n\n<note>a</note>\n\n<note>b</note>"
    )
  })
})
