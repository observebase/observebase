import { afterAll, beforeAll, describe, expect, it } from "bun:test"
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import type { Fields, Level } from "../src/log"
import { modelSettings } from "../src/protocol"
import { createSession } from "../src/session/factory"
import {
  FixtureError,
  parseFixture,
  promptKey,
  turnsFor,
} from "../src/session/replay/fixture"
import {
  ReplayProvider,
  promptKeyHash,
  replayProvider,
} from "../src/session/replay/replay"
import {
  CallError,
  NoFixtureError,
  ReplayError,
  SessionError,
} from "../src/session/types"
import { io, result, start } from "./sdk"

let root = ""

beforeAll(() => {
  root = mkdtempSync(join(tmpdir(), "harness-replay-"))
})

afterAll(() => {
  rmSync(root, { recursive: true, force: true })
})

function dirWith(files: Record<string, unknown>): string {
  const dir = mkdtempSync(join(root, "d-"))
  for (const [name, content] of Object.entries(files)) {
    writeFileSync(
      join(dir, name),
      typeof content === "string" ? content : JSON.stringify(content)
    )
  }
  return dir
}

function recorder() {
  const lines: Array<{ level: Level; msg: string; fields?: Fields }> = []
  const logger = (level: Level, msg: string, fields?: Fields) => {
    lines.push({ level, msg, ...(fields === undefined ? {} : { fields }) })
  }
  return { lines, logger }
}

async function sessionFor(
  fixture: Record<string, unknown>,
  maxTokens = 0,
  buildSaves = 0
) {
  const { logger, lines } = recorder()
  const provider = await ReplayProvider.load(
    dirWith({ "f.json": fixture }),
    maxTokens,
    logger
  )
  const session = provider.start(
    start({ prompt: String(fixture["prompt"]), buildSaves }),
    new AbortController().signal
  )
  return { session, lines }
}

describe("a fixture that changes the run's kind", () => {
  const fixture = {
    prompt: "why?",
    change_kind: "investigate",
    turns: [{ text: "done" }],
  }
  const offered = {
    name: "change_kind",
    description: "",
    inputSchema: { type: "object" as const },
  }

  it("asks once while the tool is offered, then plays its turns", async () => {
    const { session } = await sessionFor(fixture)
    const first = await session.next(undefined, { ...io(), tools: [offered] })
    expect(first.turn.toolCalls).toEqual([
      {
        id: "replay_kind",
        name: "change_kind",
        input: JSON.stringify({
          kind: "investigate",
          title: "Replayed work",
          message: "I'm starting a thread for this.",
        }),
      },
    ])
  })

  it("plays its turns at once when the run already has its kind", async () => {
    const { session } = await sessionFor(fixture)
    expect((await session.next(undefined, io())).turn.text).toBe("done")
  })
})

describe("replay fixtures", () => {
  it.each([
    ["{", "not valid JSON"],
    ["[]", "must be an object"],
    [{ prompt: "p", turns: [], extra: 1 }, 'unknown field "extra"'],
    [{ prompt: "  ", turns: [{ text: "x" }] }, "prompt is required"],
    [{ prompt: "p", turns: [] }, "turns needs at least one turn"],
    [{ prompt: "p", turns: [{}] }, "turns: turn 0: needs text or tool_calls"],
    [{ prompt: "p", turns: [{ text: 1 }] }, "turns[0].text: must be a string"],
    [
      { prompt: "p", turns: [{ tool_calls: [{ input: {} }] }] },
      "turn 0: tool_calls[0]: name is required",
    ],
    [
      { prompt: "p", turns: [{ tool_calls: [{ name: "a", input: [] }] }] },
      "turns[0].tool_calls[0].input: must be an object",
    ],
    [
      { prompt: "p", turns: [{ fault: { kind: "boom" } }] },
      'fault: kind "boom" is not one of',
    ],
    [
      { prompt: "p", turns: [{ fault: { kind: "delay", delay_ms: -1 } }] },
      "delay_ms must not be negative",
    ],
    [
      { prompt: "p", turns: [{ fault: { kind: "delay", delay_ms: 1.5 } }] },
      "turns[0].fault.delay_ms: must be a whole number",
    ],
    [
      { prompt: "p", turns: [{ text: "x", expect: [] }] },
      "expect is not allowed on the first turn",
    ],
    [
      {
        prompt: "p",
        turns: [{ tool_calls: [{ name: "a" }] }, { text: "x", expect: [] }],
      },
      "expect has 0 entries but the previous turn has 1 tool calls",
    ],
    [
      {
        prompt: "p",
        turns: [
          { tool_calls: [{ name: "a" }] },
          { text: "x", expect: [{ contains: "y" }] },
        ],
      },
      "expect[0]: is_error is required",
    ],
    [
      {
        prompt: "p",
        turns: [
          { tool_calls: [{ name: "a" }] },
          { text: "x", expect: [{ is_error: "no" }] },
        ],
      },
      "turns[1].expect[0].is_error: must be true or false",
    ],
    [
      { prompt: "p", turns: [{ text: "x" }], resumes: [] },
      "resumes: must be an object",
    ],
    [
      { prompt: "p", turns: [{ text: "x" }], resumes: { "0": { turns: [] } } },
      'resumes key "0" is not a positive integer',
    ],
    [
      {
        prompt: "p",
        turns: [{ text: "x" }],
        resumes: { "1": { turns: [{}] } },
      },
      'resumes."1".turns: turn 0: needs text or tool_calls',
    ],
    [
      {
        prompt: "p",
        turns: [{ text: "x" }],
        resumes: { "1": { turns: [{ text: "y" }] } },
        resume_after_saves: true,
      },
      "resume_after_saves cannot be combined with resumes",
    ],
    [
      {
        prompt: "p",
        turns: [
          {
            tool_calls: [{ name: "update_panels" }, { name: "update_panels" }],
          },
        ],
        resume_after_saves: true,
      },
      "turn 0 has 2 save calls",
    ],
    [
      {
        prompt: "p",
        turns: [
          { tool_calls: [{ name: "create_dashboard" }] },
          { text: "x", expect: [{ is_error: false }] },
        ],
        resume_after_saves: true,
      },
      "expect is not allowed on the turn after a save",
    ],
  ])("refuses %j: %s", (content, reason) => {
    const text = typeof content === "string" ? content : JSON.stringify(content)
    expect(() => parseFixture("bad.json", text)).toThrow(FixtureError)
    expect(() => parseFixture("bad.json", text)).toThrow(
      `replay fixture bad.json: `
    )
    expect(() => parseFixture("bad.json", text)).toThrow(reason)
  })

  it("matches prompts by lower-cased words", () => {
    expect(promptKey("  Make a\n DASHBOARD ")).toBe("make a dashboard")
    expect(promptKeyHash("make a dashboard")).toBe(
      promptKeyHash("Make  a dashboard")
    )
    expect(promptKeyHash("x")).toHaveLength(12)
  })

  it("picks the turns for a resumed build by segment or after the nth save", () => {
    const segments = parseFixture(
      "s.json",
      JSON.stringify({
        prompt: "p",
        turns: [{ text: "first" }],
        resumes: { "2": { turns: [{ text: "after two" }] } },
      })
    )
    expect(turnsFor(segments, 0)?.map((t) => t.text)).toEqual(["first"])
    expect(turnsFor(segments, 2)?.map((t) => t.text)).toEqual(["after two"])
    expect(turnsFor(segments, 1)).toBeUndefined()

    const afterSaves = parseFixture(
      "a.json",
      JSON.stringify({
        prompt: "p",
        resume_after_saves: true,
        turns: [
          { tool_calls: [{ name: "create_dashboard" }] },
          { text: "between" },
          { tool_calls: [{ name: "update_panels" }] },
          { text: "end" },
        ],
      })
    )
    expect(turnsFor(afterSaves, 1)?.map((t) => t.text)).toEqual([
      "between",
      "",
      "end",
    ])
    expect(turnsFor(afterSaves, 2)?.map((t) => t.text)).toEqual(["end"])
    expect(turnsFor(afterSaves, 3)).toBeUndefined()
  })
})

describe("the replay provider", () => {
  it.each([
    ["", "replay fixture directory is not set"],
    ["/nonexistent/harness-replay", "no such file or directory"],
  ])("refuses the directory %j", async (dir, reason) => {
    await expect(ReplayProvider.load(dir, 0)).rejects.toThrow(reason)
  })

  it("names a file that is not a directory", async () => {
    const dir = dirWith({ "x.json": "{}" })
    await expect(ReplayProvider.load(join(dir, "x.json"), 0)).rejects.toThrow(
      "not a directory"
    )
  })

  it("reports every bad fixture and every duplicate prompt at once", async () => {
    const dir = dirWith({
      "a.json": { prompt: "Same prompt", turns: [{ text: "x" }] },
      "b.json": { prompt: "same  PROMPT", turns: [{ text: "y" }] },
      "c.json": "{",
      "ignored.txt": "{",
    })
    mkdirSync(join(dir, "sub.json"))
    const error: unknown = await ReplayProvider.load(dir, 0).catch(
      (e: unknown) => e
    )
    expect(error).toBeInstanceOf(SessionError)
    expect(String(error)).toContain(
      "replay fixtures a.json and b.json have the same prompt"
    )
    expect(String(error)).toContain("replay fixture c.json: not valid JSON")
    expect(String(error)).not.toContain("sub.json")
  })

  it("logs fixtures by hash and never by prompt", async () => {
    const { logger, lines } = recorder()
    const provider = await ReplayProvider.load(
      dirWith({
        "a.json": { prompt: "secret prompt", turns: [{ text: "x" }] },
      }),
      0,
      logger
    )
    expect(() =>
      provider.start(
        start({ prompt: "another secret" }),
        new AbortController().signal
      )
    ).toThrow(NoFixtureError)
    expect(() =>
      provider.start(
        start({ prompt: "secret prompt", buildSaves: 1 }),
        new AbortController().signal
      )
    ).toThrow(NoFixtureError)
    expect(JSON.stringify(lines)).not.toContain("secret")
    expect(lines.map((l) => l.msg)).toContain(
      "replay found no fixture for the prompt"
    )
  })

  it("quotes a value from the previous results in a call", async () => {
    const { session } = await sessionFor({
      prompt: "p",
      turns: [
        { tool_calls: [{ name: "find", input: {} }] },
        {
          tool_calls: [
            {
              name: "save",
              input: { id: "{{results.0.matches.0.id}}", note: "kept" },
            },
          ],
        },
      ],
    })
    await session.next(undefined, io())
    const { turn } = await session.next(
      [result("replay_0_0", JSON.stringify({ matches: [{ id: "d1" }] }))],
      io()
    )
    expect(JSON.parse(turn.toolCalls[0]?.input ?? "")).toEqual({
      id: "d1",
      note: "kept",
    })
  })

  it.each(['{"matches":[]}', '"text"', "not JSON"])(
    "stops when the quoted value is not in the result %j",
    async (content) => {
      const { session } = await sessionFor({
        prompt: "p",
        turns: [
          { tool_calls: [{ name: "find", input: {} }] },
          {
            tool_calls: [
              { name: "save", input: { id: "{{results.0.matches.0.id}}" } },
            ],
          },
        ],
      })
      await session.next(undefined, io())
      await expect(
        session.next([result("replay_0_0", content)], io())
      ).rejects.toThrow("names nothing in the results")
    }
  )

  it("plays tool calls, checks the results against expectations and ends after a plain answer", async () => {
    const { session, lines } = await sessionFor({
      prompt: "p",
      turns: [
        { text: "looking", tool_calls: [{ name: "list", input: { q: 1 } }] },
        {
          expect: [{ is_error: true, contains: "nope" }],
          text: "done",
        },
      ],
    })
    const turnIO = io()
    const first = await session.next(undefined, turnIO)
    expect(first.turn).toMatchObject({
      text: "looking",
      toolCalls: [{ id: "replay_0_0", name: "list", input: '{"q":1}' }],
      stop: "tool_use",
    })
    expect(turnIO.texts).toEqual(["looking"])
    await expect(
      session.next([result("replay_0_0", "fine")], io())
    ).rejects.toThrow(
      "replay fixture f.json: turn 1: tool call 0 (list): is_error was false, expected true"
    )
    await expect(
      session.next(
        [result("replay_0_0", '{"code":"bad_input"}', { isError: true })],
        io()
      )
    ).rejects.toThrow('result does not contain "nope"')
    expect(lines.at(-1)).toMatchObject({
      msg: "replay expectation failed",
      fields: { tool_error_code: "bad_input", expected_contains: "nope" },
    })
    const done = await session.next(
      [result("replay_0_0", "nope", { isError: true })],
      io()
    )
    expect(done.turn.stop).toBe("end_turn")
    await expect(session.next(undefined, io())).rejects.toThrow(
      "the session has ended"
    )
    await session.compact({
      message: "again",
      tailTurns: 4,
      tailBytes: 1 << 15,
      resultBytes: 1 << 11,
    })
    const after = await session.next(undefined, io())
    expect(after.turn).toMatchObject({ text: "", stop: "end_turn" })
  })

  it.each([
    [[], "got 0 tool results for 1 tool calls"],
    [[result("other")], 'tool result 0 answers "other", want "replay_0_0"'],
  ])("refuses results %j", async (results, reason) => {
    const { session } = await sessionFor({
      prompt: "p",
      turns: [{ tool_calls: [{ name: "a" }] }, { text: "x" }],
    })
    await session.next(undefined, io())
    await expect(session.next(results, io())).rejects.toThrow(ReplayError)
    await expect(session.next(results, io())).rejects.toThrow(reason)
  })

  it.each([
    ["rate_limited", "rate_limited", 429],
    ["server_error", "provider_error", 500],
    ["call_timeout", "call_timeout", 0],
  ])(
    "fails a %s fault once and then plays the turn",
    async (kind, failure, status) => {
      const { session } = await sessionFor({
        prompt: "p",
        turns: [{ fault: { kind }, text: "after" }],
      })
      const error: unknown = await session
        .next(undefined, io())
        .catch((e: unknown) => e)
      expect(error).toBeInstanceOf(CallError)
      expect(error).toMatchObject({ failure, status })
      expect((await session.next(undefined, io())).turn.text).toBe("after")
    }
  )

  it.each(["max_tokens", "refusal"])(
    "answers a %s fault every time",
    async (kind) => {
      const { session } = await sessionFor({
        prompt: "p",
        turns: [{ fault: { kind }, text: "never" }],
      })
      expect((await session.next(undefined, io())).turn.stop).toBe(kind)
      expect((await session.next(undefined, io())).turn.stop).toBe(kind)
    }
  )

  it("cuts off a turn whose tool input is larger than max tokens", async () => {
    const { session } = await sessionFor(
      {
        prompt: "p",
        turns: [
          { tool_calls: [{ name: "save", input: { body: "x".repeat(100) } }] },
        ],
      },
      5
    )
    const answer = await session.next(undefined, io())
    expect(answer.turn).toMatchObject({
      stop: "max_tokens",
      toolCalls: [],
      usage: { outputTokens: 5 },
    })
  })

  it("waits out a delay fault and stops waiting when the turn is aborted", async () => {
    const { session } = await sessionFor({
      prompt: "p",
      turns: [{ fault: { kind: "delay", delay_ms: 0 }, text: "late" }],
    })
    expect((await session.next(undefined, io())).turn.text).toBe("late")

    const slow = await sessionFor({
      prompt: "p",
      turns: [{ fault: { kind: "delay", delay_ms: 60_000 }, text: "late" }],
    })
    const controller = new AbortController()
    const waiting = slow.session.next(undefined, io(controller.signal))
    controller.abort(new Error("run ended"))
    await expect(waiting).rejects.toThrow("run ended")
  })

  it("starts a resumed build from its segment", async () => {
    const { session } = await sessionFor(
      {
        prompt: "p",
        turns: [{ text: "first" }],
        resumes: { "1": { turns: [{ text: "resumed" }] } },
      },
      0,
      1
    )
    expect((await session.next(undefined, io())).turn.text).toBe("resumed")
  })
})

describe("the session factory", () => {
  it("refuses an unknown provider", async () => {
    await expect(
      createSession(
        modelSettings.parse({ provider: "gemini" }),
        start(),
        new AbortController().signal
      )
    ).rejects.toThrow("harness cannot call provider gemini")
  })

  it("loads a replay directory once and retries one that failed", async () => {
    const dir = dirWith({ "a.json": { prompt: "p", turns: [{ text: "x" }] } })
    expect(await replayProvider(dir, 0)).toBe(await replayProvider(dir, 0))
    expect(await replayProvider(dir, 1)).not.toBe(await replayProvider(dir, 0))
    const missing = join(root, "later")
    await expect(replayProvider(missing, 0)).rejects.toThrow(SessionError)
    mkdirSync(missing)
    writeFileSync(
      join(missing, "a.json"),
      JSON.stringify({ prompt: "p", turns: [{ text: "x" }] })
    )
    await expect(replayProvider(missing, 0)).resolves.toBeInstanceOf(
      ReplayProvider
    )
  })

  it.each(["anthropic", "openai"])("opens a %s session", async (provider) => {
    const session = await createSession(
      modelSettings.parse({ provider, api_key: "k" }),
      start(),
      new AbortController().signal
    )
    expect(typeof session.next).toBe("function")
  })
})
