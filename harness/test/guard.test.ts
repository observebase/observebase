import { describe, expect, test } from "bun:test"
import { readdirSync } from "node:fs"
import { join } from "node:path"
import {
  type Admission,
  type Call,
  type CallResult,
  Guard,
  type Hypothesis,
  type Mode,
  toolPhase,
} from "../src/guard"
import { countClaim, doubtsTitleCause, findingOf } from "../src/guard/answer"
import type { Streak } from "../src/guard/guard"
import { callKey, canonicalJSON } from "../src/guard/key"
import { usersText } from "../src/guard/text"
import { readsData } from "../src/phase"
import { type AgentSettings, agentSettings } from "../src/protocol"
import { fixtureDir } from "./harness"

const dir = join(fixtureDir, "guard")

type Json = Record<string, unknown>

type Cases = {
  write_tools: string[]
  keys: {
    name: string
    tool: string
    other_tool?: string
    a: string
    b: string
    same: boolean
  }[]
  count_claims: { match: string[]; no_match: string[] }
  title_causes: { name: string; title: string; text: string; want: boolean }[]
  conclusions: { input: Json; want: boolean }[]
  users_text: { reasons: string[]; want: string }[]
  data_reads: { yes: string[]; no: string[] }
}

const cases = (await Bun.file(join(dir, "cases.json")).json()) as Cases
const writeTools = new Set(cases.write_tools)

type Start = {
  mode: Mode
  task?: string
  agent?: Partial<AgentSettings>
  window_calls?: number
  streak?: Streak
  building?: boolean
  investigation?: boolean
}

type StepCall = {
  name: string
  input?: unknown
  raw?: string
  ungrounded?: string
  unclosed?: string
}

type StepResult = {
  content?: unknown
  is_error?: boolean
  settled?: CallResult["settled"]
  call?: CallResult["call"]
}

type Step = {
  turn?: { saves: number }
  call?: StepCall
  expect?: Json
  result?: StepResult
  settled?: Json
  end_turn?: Json
  check?: Json
  set?: Json
  forget?: StepCall
  seed_ledger?: Hypothesis[]
  code_call?: boolean
  restart?: Json
  session?: { building: boolean }
  end_read?: number
  settle?: number
}

type Trace = { name: string; start: Start; steps: Step[] }

function phaseOf(name: string) {
  return toolPhase(name, !writeTools.has(name))
}

function callOf(c: StepCall): Call {
  return {
    name: c.name,
    input: c.raw ?? JSON.stringify(c.input ?? {}),
    ...(c.ungrounded === undefined ? {} : { ungrounded: c.ungrounded }),
    ...(c.unclosed === undefined ? {} : { unclosed: c.unclosed }),
  }
}

function resultOf(r: StepResult, nth: number): CallResult {
  const content =
    typeof r.content === "string"
      ? r.content
      : JSON.stringify(r.content ?? { nth })
  return {
    isError: r.is_error ?? false,
    content,
    settled: r.settled ?? null,
    ...(r.call === undefined ? {} : { call: r.call }),
  }
}

function admissionView(adm: Admission, want: Json): Json {
  const refusal =
    adm.content === undefined ? {} : (JSON.parse(adm.content) as Json)
  const message =
    typeof refusal["message"] === "string" ? refusal["message"] : ""
  const fields: Json = {
    verdict: adm.verdict,
    step: adm.step,
    code: refusal["code"],
    message,
    message_has: [want["message_has"]]
      .flat()
      .every((part) => message.includes(String(part)))
      ? want["message_has"]
      : message,
    phase: adm.phase,
    reuse_of: adm.reuseOf,
    reads_refused: adm.readsRefused ?? 0,
    unchecked: adm.unchecked,
    checked: adm.checked,
    note: adm.note,
  }
  return pick(fields, want)
}

function pick(fields: Json, want: Json): Json {
  return Object.fromEntries(Object.keys(want).map((k) => [k, fields[k]]))
}

function orNull(value: unknown): unknown {
  return value === undefined ? null : value
}

function play(t: Trace): { got: unknown[]; want: unknown[] } {
  const agent = agentSettings.parse({ grounding: "off", ...t.start.agent })
  const guard = Guard.create(
    {
      mode: t.start.mode,
      agent,
      ...(t.start.task === undefined ? {} : { task: t.start.task }),
      investigation: t.start.investigation ?? t.start.mode === "investigate",
      building: t.start.building ?? false,
    },
    phaseOf
  )
  guard.state.window.calls = t.start.window_calls ?? 0
  guard.state.streak = t.start.streak ?? null
  const calls: { call: Call; adm: Admission }[] = []
  const got: unknown[] = []
  const want: unknown[] = []
  const compare = (at: number, actual: Json, expected: Json) => {
    got.push({ at, ...actual })
    want.push({ at, ...expected })
  }
  const settleWith = (at: number, i: number, step: Step) => {
    const made = calls[i]!
    const settled = guard.settle(made.call, made.adm, resultOf(step.result!, i))
    if (step.settled !== undefined) {
      compare(
        at,
        pick(
          { note: settled.note ?? "", stop: orNull(settled.stop) },
          step.settled
        ),
        step.settled
      )
    }
  }
  t.steps.forEach((step, at) => {
    if (step.turn) guard.beginTurn(step.turn)
    if (step.code_call) guard.countCodeCall()
    if (step.restart) guard.restart()
    if (step.session) guard.beginSession(step.session.building)
    if (step.seed_ledger) guard.seedLedger(step.seed_ledger)
    if (step.forget) guard.forget(callOf(step.forget))
    if (step.end_read !== undefined) guard.endRead(calls[step.end_read]!.call)
    if (step.settle !== undefined) settleWith(at, step.settle, step)
    for (const [key, value] of Object.entries(step.set ?? {})) {
      if (key === "window_calls") guard.state.window.calls = Number(value)
      else throw new Error(`no setter for ${key}`)
    }
    if (step.call) {
      const call = callOf(step.call)
      const adm = guard.admit(call)
      calls.push({ call, adm })
      if (step.expect) compare(at, admissionView(adm, step.expect), step.expect)
      if (step.result) settleWith(at, calls.length - 1, step)
    }
    if (step.end_turn) {
      const end = guard.endTurn()
      const fields = {
        stop: orNull(end.stop),
        nudge: end.nudge,
        stage_line: end.stageLine,
        stage_step: end.stageStep,
      }
      compare(at, pick(fields, step.end_turn), step.end_turn)
    }
    if (step.check) {
      const usage = guard.usage() as unknown as Json
      const wantUsage = (step.check["usage"] ?? {}) as Json
      const phases = (step.check["phase"] ?? {}) as Record<string, unknown>
      const fields: Json = {
        stage: guard.stage(),
        streak: guard.state.streak,
        writes: guard.state.writes,
        window_calls: guard.state.window.calls,
        usage: Object.fromEntries(
          Object.keys(wantUsage).map((k) => [k, orNull(usage[k])])
        ),
        phase: Object.fromEntries(
          Object.keys(phases).map((name) => [name, guard.phase(name)])
        ),
      }
      compare(at, pick(fields, step.check), step.check)
    }
  })
  return { got, want }
}

const traceFiles = readdirSync(dir).filter(
  (f) => f.endsWith(".json") && f !== "cases.json"
)

for (const file of traceFiles) {
  const fixture = (await Bun.file(join(dir, file)).json()) as {
    about: string
    traces: Trace[]
  }
  describe(`guard scenarios in ${file}: ${fixture.about}`, () => {
    test.each(fixture.traces.map((t) => [t.name, t] as const))("%s", (_, t) => {
      const { got, want } = play(t)
      expect(got).toEqual(want)
    })
  })
}

describe("result cards", () => {
  function searching() {
    return Guard.create(
      {
        mode: "investigate",
        agent: agentSettings.parse({}),
        task: "search",
        investigation: false,
        building: false,
      },
      phaseOf
    )
  }

  test("a turn may save several, each once", () => {
    const guard = searching()
    guard.beginTurn({ saves: 2 })
    const card = (query: string) => ({
      name: "save_result",
      input: JSON.stringify({ query }),
    })
    expect(guard.admit(card("a")).verdict).toBe("dispatch")
    expect(guard.admit(card("b")).verdict).toBe("dispatch")
    expect(guard.admit(card("a")).verdict).toBe("refuse")
  })

  test("do not use up the one answer a turn may save", () => {
    const guard = searching()
    guard.beginTurn({ saves: 2 })
    expect(
      guard.admit({ name: "save_result", input: '{"query":"a"}' }).verdict
    ).toBe("dispatch")
    expect(
      guard.admit({ name: "save_answer", input: '{"markdown":"x"}' }).verdict
    ).toBe("dispatch")
  })

  const built = { isError: false, content: "{}", settled: null }
  const answerCall = { name: "save_answer", input: '{"markdown":"x"}' }

  test("leave the run free to save its answer in a later turn", () => {
    const guard = Guard.create(
      {
        mode: "create",
        agent: agentSettings.parse({}),
        investigation: false,
        building: false,
      },
      phaseOf
    )
    guard.beginTurn({ saves: 1 })
    const card = { name: "save_result", input: '{"query":"a"}' }
    guard.settle(card, guard.admit(card), built)
    guard.endTurn()
    guard.beginTurn({ saves: 1 })
    expect(guard.state.building).toBe(false)
    expect(guard.admit(answerCall).verdict).toBe("dispatch")
  })

  test("stand in for the evidence panels of an answer that gives counts", () => {
    const counting = {
      name: "save_answer",
      input: '{"markdown":"Checkout logged 12 errors."}',
    }
    const verdictAfter = (saved: string[]) => {
      const guard = Guard.create(
        {
          mode: "create",
          agent: agentSettings.parse({}),
          investigation: false,
          building: false,
        },
        phaseOf
      )
      for (const name of ["query_range", ...saved]) {
        const call = { name, input: '{"query":"a"}' }
        guard.beginTurn({ saves: name === "save_result" ? 1 : 0 })
        guard.settle(call, guard.admit(call), built)
        guard.endTurn()
      }
      guard.beginTurn({ saves: 1 })
      return guard.admit(counting).verdict
    }
    expect(verdictAfter([])).toBe("refuse")
    expect(verdictAfter(["save_result"])).toBe("dispatch")
  })

  test("differ from built panels, after which no answer can be saved", () => {
    const guard = searching()
    guard.beginTurn({ saves: 1 })
    const panels = { name: "update_panels", input: '{"panels":[]}' }
    guard.settle(panels, guard.admit(panels), built)
    guard.endTurn()
    guard.beginTurn({ saves: 1 })
    expect(guard.admit(answerCall).verdict).toBe("refuse")
  })
})

describe("a requester's conclude request", () => {
  test("refuses every later read of an investigation and asks once for the finding", () => {
    const guard = Guard.create(
      {
        mode: "investigate",
        agent: agentSettings.parse({ loop: true }),
        investigation: true,
        building: false,
      },
      phaseOf
    )
    expect(guard.concludeNow()).toBe(true)
    expect(guard.concludeNow()).toBe(false)
    expect(guard.stage()).toBe("conclude")
    guard.beginTurn({ saves: 0 })
    const read = guard.admit({ name: "list_metrics", input: "{}" })
    expect(read.verdict).toBe("refuse")
    expect(read.step).toBe(
      "Refused list_metrics: the requester asked the run to conclude"
    )
    const first = guard.endTurn()
    expect(first.stageStep).toBe("Asked to conclude: saving the answer now")
    expect(first.nudge).toContain("wants the answer now")
    guard.beginTurn({ saves: 1 })
    expect(
      guard.admit({ name: "save_answer", input: '{"markdown":"x"}' }).verdict
    ).toBe("dispatch")
    expect(guard.endTurn().stageStep).toBe("")
  })

  test("is not taken by a run that builds a dashboard", () => {
    const guard = Guard.create(
      {
        mode: "create",
        agent: agentSettings.parse({}),
        investigation: false,
        building: false,
      },
      phaseOf
    )
    expect(guard.concludeNow()).toBe(false)
  })
})

test("a continued investigation leaves the conclude stage and its rejections behind", () => {
  const guard = Guard.create(
    {
      mode: "investigate",
      agent: agentSettings.parse({ loop: true }),
      investigation: true,
      building: false,
    },
    phaseOf
  )
  guard.state.streak = { kind: "generic", count: 2 }
  guard.concludeNow()
  guard.continueRun()
  expect(guard.state.streak).toBeNull()
  expect(guard.stage()).toBe("orient")
  guard.beginTurn({ saves: 0 })
  expect(guard.admit({ name: "list_metrics", input: "{}" }).verdict).toBe(
    "dispatch"
  )
})

test("a snapshot is a copy the guard no longer changes", () => {
  const guard = Guard.create(
    {
      mode: "create",
      agent: agentSettings.parse({}),
      investigation: false,
      building: false,
    },
    phaseOf
  )
  const before = guard.snapshot()
  guard.beginTurn({ saves: 0 })
  expect(before.window.calls).toBe(0)
  expect(guard.state.window.calls).toBe(1)
})

describe("call keys", () => {
  test.each(cases.keys.map((k) => [k.name, k] as const))("%s", (_, k) => {
    expect(callKey(k.tool, k.a) === callKey(k.other_tool ?? k.tool, k.b)).toBe(
      k.same
    )
  })

  test("canonical JSON sorts keys, keeps escapes and leaves text that is not JSON alone", () => {
    expect(
      canonicalJSON('{ "b": [1, {"d":"\\u00e9","c":null}], "a": true }')
    ).toBe('{"a":true,"b":[1,{"c":null,"d":"é"}]}')
    expect(canonicalJSON("{")).toBeUndefined()
  })
})

describe("what a finding claims", () => {
  test.each(cases.count_claims.match)("%p is a count claim", (text) => {
    expect(countClaim.test(text)).toBe(true)
  })
  test.each(cases.count_claims.no_match)("%p is no count claim", (text) => {
    expect(countClaim.test(text)).toBe(false)
  })
  test.each(cases.title_causes.map((c) => [c.name, c] as const))(
    "title cause: %s",
    (_, c) => {
      expect(doubtsTitleCause(c.title, c.text)).toBe(c.want)
    }
  )
  test.each(
    cases.conclusions.map((c) => [JSON.stringify(c.input), c] as const)
  )("conclusion of %s", (_, c) => {
    expect(findingOf(JSON.stringify(c.input)).conclusion).toBe(c.want)
  })
  test("a finding that is not a JSON object has no fields", () => {
    expect(findingOf("[1]")).toEqual({
      title: "",
      markdown: "",
      evidence: 0,
      conclusion: false,
    })
    expect(findingOf("{")).toEqual({
      title: "",
      markdown: "",
      evidence: 0,
      conclusion: false,
    })
  })
})

test.each(cases.users_text.map((c) => [c.want, c] as const))(
  "the reasons read %p",
  (_, c) => {
    expect(usersText(c.reasons)).toBe(c.want)
  }
)

test("data reads are the query and data tools only", () => {
  expect(cases.data_reads.yes.filter((t) => !readsData(t))).toEqual([])
  expect(cases.data_reads.no.filter(readsData)).toEqual([])
})
