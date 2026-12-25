import { describe, expect, test } from "bun:test"
import { declarations, typeOf } from "../src/code/declare"
import {
  callableFromCode,
  codeModeIn,
  codeSpec,
  runCodeCall,
  runCodeTool,
  withCodeTool,
} from "../src/code/mode"
import {
  type Bridge,
  type CodeLimits,
  codeLimits,
  runCode,
} from "../src/code/sandbox"
import { agentSettings } from "../src/protocol"
import type { ToolCall, ToolSpec } from "../src/session/types"
import type { Admitted, Args, Watch } from "../src/turn"
import { FakeTools, reply } from "./harness"

const spec = (name: string, extra: Partial<ToolSpec> = {}): ToolSpec => ({
  name,
  description: "",
  inputSchema: {
    type: "object",
    properties: { query: { type: "string" } },
    required: ["query"],
  },
  readOnly: true,
  ...extra,
})

const echo: Bridge = (tool, input) =>
  Promise.resolve({ text: JSON.stringify({ tool, input }), status: "ok" })

function run(
  source: string,
  bridge: Bridge = echo,
  limits: Partial<CodeLimits> = {}
) {
  return runCode(
    source,
    ["query_range", "list_metrics"],
    bridge,
    new AbortController().signal,
    { ...codeLimits, ...limits }
  )
}

describe("where Code Mode runs", () => {
  test("only in investigations with the setting on", () => {
    const on = agentSettings.parse({ code_mode: true })
    expect(codeModeIn("investigate", on)).toBe(true)
    expect(codeModeIn("create", on)).toBe(false)
    expect(codeModeIn("investigate", agentSettings.parse({}))).toBe(false)
  })

  test.each([
    ["query_range", {}, true],
    ["trace_stats", {}, true],
    ["list_metrics", {}, true],
    ["get_panels", {}, true],
    ["lint_query", {}, false],
    ["save_answer", {}, false],
    ["add_block", { readOnly: false }, false],
    ["list_more_tools", {}, false],
    ["call_mcp_tool", {}, false],
    ["get_action_request", {}, false],
    [runCodeTool, {}, false],
  ] as const)("%s callable from code: %p %p", (name, extra, want) => {
    expect(callableFromCode(spec(name, extra))).toBe(want)
  })
})

describe("the run_code tool", () => {
  test("declares each callable read with its input and output types", () => {
    const tool = codeSpec([
      spec("query_range", {
        outputSchema: {
          type: "object",
          properties: { series: { type: "array" } },
        },
      }),
      spec("save_answer"),
    ])
    expect(tool?.name).toBe(runCodeTool)
    expect(tool?.description).toContain(
      "at most 20 calls, 4 at once, for 60 seconds with 64 MiB; output past 8 KiB is cut"
    )
    expect(tool?.description).toContain(
      "declare const tools: {\n  query_range(input: { query: string }): Promise<{ series?: unknown[] }>\n}"
    )
    expect(tool?.description).not.toContain("save_answer(")
  })

  test("is left out when nothing is callable, and offered once", () => {
    expect(codeSpec([spec("save_answer")])).toBeUndefined()
    expect(withCodeTool([spec("save_answer")]).map((s) => s.name)).toEqual([
      "save_answer",
    ])
    const offered = withCodeTool([spec("list_metrics"), spec(runCodeTool)])
    expect(offered.map((s) => s.name)).toEqual(["list_metrics", runCodeTool])
  })
})

describe("schema types for the program", () => {
  test.each([
    [{ const: "a" }, '"a"'],
    [{ enum: ["a", "b"] }, '"a" | "b"'],
    [{ enum: Array.from({ length: 13 }, (_, i) => i) }, "number"],
    [{ enum: [1, "a", null] }, '1 | "a" | null'],
    [{ type: ["string", "null"] }, "string | null"],
    [{ type: "integer" }, "number"],
    [{ type: "boolean" }, "boolean"],
    [
      { type: "array", items: { type: ["string", "number"] } },
      "(string | number)[]",
    ],
    [{ type: "array" }, "unknown[]"],
    [{ type: "object" }, "Record<string, unknown>"],
    [
      { type: "object", additionalProperties: { type: "number" } },
      "Record<string, number>",
    ],
    [
      { properties: { "a-b": { type: "string" } }, required: ["a-b"] },
      '{ "a-b": string }',
    ],
    [{ items: { type: "string" } }, "string[]"],
    [
      { anyOf: [{ type: "string" }, { description: "x" }, { type: "number" }] },
      "string | number",
    ],
    [{ oneOf: [{ description: "x" }] }, "unknown"],
    [{ type: "mystery" }, "unknown"],
    [{ enum: [{ a: 1 }, undefined] }, "unknown"],
    [
      { enum: [true, "a", 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11] },
      "boolean | string | number",
    ],
    [{ enum: [true, {}, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11] }, "unknown"],
    ["no schema", "unknown"],
  ] as const)("%j is %s", (schema, want) => {
    expect(typeOf(schema)).toBe(want)
  })

  test("nesting deeper than four levels is unknown", () => {
    let schema: Record<string, unknown> = { type: "string" }
    for (let i = 0; i < 6; i++) schema = { type: "array", items: schema }
    expect(typeOf(schema)).toBe("unknown[][][][][]")
  })

  test("a tool without an output schema resolves to any", () => {
    expect(declarations([{ name: "list_metrics", inputSchema: {} }])).toContain(
      "list_metrics(input: unknown): Promise<any>"
    )
  })
})

describe("a program in the sandbox", () => {
  test("prints what it logs and calls the tools it is given", async () => {
    const out = await run(`
      const a: { tool: string } = await tools.query_range({ query: "up" })
      const [b, c] = await Promise.all([tools.list_metrics(), tools.list_metrics({ q: 1 })])
      console.log(a.tool, b.input, c.input.q, undefined)
      console.warn("done")
    `)
    expect(out).toEqual({
      output: "query_range {} 1 undefined\ndone\n",
      printedBytes: 32,
      calls: [
        { tool: "query_range", status: "ok" },
        { tool: "list_metrics", status: "ok" },
        { tool: "list_metrics", status: "ok" },
      ],
    })
  })

  test("gets a text result back as text and a refused call as refused", async () => {
    const out = await run(`console.log(await tools.query_range({}))`, () =>
      Promise.resolve({ text: "not json", status: "refused" })
    )
    expect(out.output).toBe("not json\n")
    expect(out.calls).toEqual([{ tool: "query_range", status: "refused" }])
  })

  test("refuses tools it was not given and inputs that are not objects", async () => {
    const out = await run(`
      console.log(await globalThis.tools.save_answer?.({}))
      const call = (tools as any).query_range
      console.log((await call([1])).code)
    `)
    expect(out.output).toBe("undefined\ninvalid_arguments\n")
    expect(out.calls).toEqual([])
  })

  test("stops calling past its call limit and records the first call over it", async () => {
    const out = await run(
      `for (let i = 0; i < 4; i++) console.log((await tools.list_metrics({ i })).code ?? "ok")`,
      echo,
      { calls: 2 }
    )
    expect(out.output).toBe("ok\nok\ncode_call_limit\ncode_call_limit\n")
    expect(out.calls.map((c) => c.status)).toEqual(["ok", "ok", "over_limit"])
  })

  test("runs no more calls at once than its limit", async () => {
    let running = 0
    let most = 0
    const counting: Bridge = async (tool, input) => {
      most = Math.max(most, ++running)
      await Promise.resolve()
      running--
      return echo(tool, input, new AbortController().signal)
    }
    const out = await run(
      "await Promise.all([1, 2, 3].map((i) => tools.list_metrics({ i })))",
      counting,
      { inFlight: 1 }
    )
    expect(out.calls.length).toBe(3)
    expect(most).toBe(1)
  })

  test("a call that fails to complete is an error the program sees", async () => {
    const out = await run(
      `console.log((await tools.list_metrics({})).code)`,
      () => Promise.reject(new Error("gone"))
    )
    expect(out.output).toBe("tool_unavailable\n")
    expect(out.calls).toEqual([{ tool: "list_metrics", status: "error" }])
  })

  test("cuts output past its limit and counts what was printed", async () => {
    const out = await run(
      `console.log("x".repeat(20)); console.log("y".repeat(20))`,
      echo,
      {
        outputBytes: 25,
      }
    )
    expect(out.output).toBe("x".repeat(20) + "\n" + "yyyy")
    expect(out.printedBytes).toBe(42)
  })

  test.each([
    ["a syntax error", "const = 1", /^the code did not parse: /],
    [
      "a thrown error",
      'throw new TypeError("bad input")',
      /^TypeError: bad input$/,
    ],
    ["a thrown value", 'throw "plain"', /^plain$/],
    [
      "a promise that never settles",
      "await new Promise(() => {})",
      /^the code waited on a promise that never settles$/,
    ],
  ])("reports %s", async (_, source, want) => {
    const out = await run(source)
    expect(out.error).toMatch(want)
  })

  test("stops a program that runs past its time", async () => {
    const out = await run("for (;;) {}", echo, { timeMs: 50 })
    expect(out.error).toBe("the code ran past its 0.05 s limit")
  })

  test("stops when the run is stopped", async () => {
    const stop = new AbortController()
    const out = runCode(
      "await tools.list_metrics({})",
      ["list_metrics"],
      (_, __, signal) =>
        new Promise((_resolve, reject) => {
          signal.addEventListener("abort", () => {
            reject(new Error("stopped"))
          })
          stop.abort()
        }),
      stop.signal
    )
    expect((await out).error).toBe("the run stopped while the code ran")
  })
})

class FakeWatch implements Watch {
  codeCalls = 0
  refuse = new Set<string>()
  failedCalls: string[] = []
  beginTurn(): void {}
  admit(call: ToolCall, args: Args): Admitted {
    return this.refuse.has(call.name)
      ? { refused: true, content: '{"code":"invalid_request"}' }
      : {
          refused: false,
          args: { ...args, admitted: true },
          hints: { step: call.id },
        }
  }
  settle(
    call: ToolCall,
    _args: Args,
    _admitted: Admitted,
    r: { content: string }
  ) {
    return call.name === "query_range"
      ? {
          content: r.content,
          notes: ["a note", "a note"],
          stop: { failure: "no_progress" as const, step: "s", message: "" },
        }
      : { content: r.content }
  }
  failed(call: ToolCall): void {
    this.failedCalls.push(call.id)
  }
  codeCall(): void {
    this.codeCalls++
  }
  endTurn() {
    return { notes: [] }
  }
}

describe("a run_code call in a turn", () => {
  const call: ToolCall = { id: "c1", name: runCodeTool, input: "" }
  const context = (tools: FakeTools, watch: Watch) => ({
    tools,
    callable: new Set(["query_range", "list_metrics", "get_panels"]),
    turn: { id: "t1", calls: 1, saves: 0 },
    timeoutMs: 1000,
    signal: new AbortController().signal,
    watch,
  })

  test("refuses a call without a program", async () => {
    const out = await runCodeCall(
      call,
      { code: " " },
      context(new FakeTools(), new FakeWatch())
    )
    expect(out).toEqual({
      content:
        '{"code":"invalid_arguments","message":"code must be a TypeScript program"}',
      isError: true,
      metas: [],
    })
  })

  test("passes each call through the turn's watch and reports the calls, notes and stop", async () => {
    const tools = new FakeTools()
    tools.handler = (c) =>
      Promise.resolve(
        reply({
          content: JSON.stringify({ seen: c.args }),
          isError: c.name === "list_metrics",
        })
      )
    const watch = new FakeWatch()
    watch.refuse.add("get_panels")
    const out = await runCodeCall(
      call,
      {
        code: `
          console.log((await tools.query_range({ q: 1 })).seen)
          console.log(await tools.list_metrics({}))
          console.log(await tools.get_panels({}))
        `,
      },
      context(tools, watch)
    )
    expect(watch.codeCalls).toBe(3)
    expect(tools.calls.map((c) => [c.name, c.args, c.hints])).toEqual([
      ["query_range", { q: 1, admitted: true }, { step: "c1/0" }],
      ["list_metrics", { admitted: true }, { step: "c1/1" }],
    ])
    expect(JSON.parse(out.content)).toEqual({
      output:
        '{"q":1,"admitted":true}\n{"seen":{"admitted":true}}\n{"code":"invalid_request"}\n',
      calls: ["query_range ok", "list_metrics error", "get_panels refused"],
      notes: ["a note"],
    })
    expect(out.isError).toBe(false)
    expect(out.metas.length).toBe(2)
    expect(out.stop).toEqual({ failure: "no_progress", step: "s", message: "" })
  })

  test("tags every call of one program with the same fresh id and another program with its own", async () => {
    const tools = new FakeTools()
    const program = {
      code: `
        await Promise.all([tools.query_range({ q: 1 }), tools.list_metrics({})])
        await tools.query_range({ q: 2 })
      `,
    }
    await runCodeCall(call, program, context(tools, new FakeWatch()))
    await runCodeCall(call, program, context(tools, new FakeWatch()))
    const ids = tools.calls.map((c) => c.codeRun)
    expect(ids).toHaveLength(6)
    for (const id of ids) {
      expect(id).toMatch(
        /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/
      )
    }
    expect(new Set(ids.slice(0, 3)).size).toBe(1)
    expect(new Set(ids.slice(3)).size).toBe(1)
    expect(ids[0]).not.toBe(ids[3])
  })

  test("tells the watch about a call that failed and reports the program's error", async () => {
    const tools = new FakeTools()
    tools.handler = () => Promise.reject(new Error("transport"))
    const watch = new FakeWatch()
    const out = await runCodeCall(
      call,
      {
        code: "const r = await tools.list_metrics({}); throw new Error(r.code)",
      },
      context(tools, watch),
      { ...codeLimits, outputBytes: 1 }
    )
    expect(watch.failedCalls).toEqual(["c1/0"])
    expect(out.isError).toBe(true)
    expect(JSON.parse(out.content)).toEqual({
      output: "",
      calls: ["list_metrics error"],
      error: "Error: tool_unavailable",
    })
  })

  test("reports output it cut", async () => {
    const out = await runCodeCall(
      call,
      { code: 'console.log("abc")' },
      context(new FakeTools(), new FakeWatch()),
      { ...codeLimits, outputBytes: 2 }
    )
    expect(JSON.parse(out.content)).toEqual({
      output: "ab",
      truncated: "the program printed 4 bytes; only the first 2 are shown",
      calls: [],
    })
  })
})
