import { describe, expect, test } from "bun:test"
import { join } from "node:path"
import {
  causeSignals,
  scoredCauses,
  type Signals,
} from "../src/grounding/causes"
import { issueFacts } from "../src/grounding/facts"
import { blank, scan } from "../src/grounding/figures"
import {
  checkSave,
  noteResult,
  savedFinding,
  startGrounding,
} from "../src/grounding/grounding"
import { uncitedFigures } from "../src/grounding/needfact"
import {
  type Problem,
  sendBackProblems,
  type Unverified,
} from "../src/grounding/problems"
import {
  addRead,
  addSourced,
  type Fact,
  type GroundingRecord,
  newRecord,
  rounded,
  sourceNames,
} from "../src/grounding/record"
import { Ledger, render } from "../src/grounding/render"
import {
  type Answer,
  answerProblems,
  conflicts,
  ledgerOf,
  missingAnswers,
  review,
  unstated,
} from "../src/grounding/review"
import {
  isStoredRecord,
  packRecord,
  packWithin,
  unpackRecord,
} from "../src/grounding/stored"
import { formatTime, parseTime } from "../src/grounding/time"
import { traceIDProblems } from "../src/grounding/traceids"
import type { CallMeta } from "../src/protocol"
import type { Task } from "../src/route/route"
import { fixtureDir } from "./harness"

const dir = join(fixtureDir, "grounding")

async function fixture<T>(name: string): Promise<T> {
  return (await Bun.file(join(dir, name)).json()) as T
}

type Rendered = { text: string; problems: Problem[] }
type IsoRange = { from: string; to: string }

function ranges(list: IsoRange[] | undefined) {
  return (list ?? []).map((r) => ({
    from: parseTime(r.from)!,
    to: parseTime(r.to)!,
  }))
}

function enforced(): GroundingRecord {
  return newRecord("enforce")!
}

const figures = await fixture<{
  uncited: { name: string; text: string; question: string; want: string[] }[]
  steps: { text: string; step: number }[]
  rounded: { in: number; want: number }[]
  trace_ids: { known: string[]; cases: { text: string; want: Problem[] }[] }
  source_names: { name: string; text: string; want: string[] }[]
}>("figures.json")

describe("figures a finding states", () => {
  test.each(figures.uncited.map((c) => [c.name, c] as const))(
    "uncited figures: %s",
    (_, c) => {
      expect(uncitedFigures(c.text, c.question).map((f) => f.text)).toEqual(
        c.want
      )
    }
  )
  test.each(figures.steps.map((c) => [c.text, c] as const))(
    "%s is precise to its last digit",
    (_, c) => {
      expect(scan(blank(c.text))[0]?.step).toBe(c.step)
    }
  )
  test.each(figures.rounded.map((c) => [c.in, c] as const))(
    "%p is kept to three significant figures",
    (_, c) => {
      expect(rounded(c.in)).toBe(c.want)
    }
  )
  test.each(figures.trace_ids.cases.map((c) => [c.text, c] as const))(
    "trace ids in %p",
    (_, c) => {
      expect(traceIDProblems(c.text, figures.trace_ids.known)).toEqual(c.want)
    }
  )
  test.each(figures.source_names.map((c) => [c.name, c] as const))(
    "names in source text: %s",
    (_, c) => {
      expect(sourceNames(c.text)).toEqual(c.want)
    }
  )
})

const rendering = await fixture<{
  ledger: Fact[]
  render: { text: string; want: Rendered }[]
  answers: {
    ledger: Fact[]
    answer_problems: { name: string; answers: Answer[]; want: Problem[] }[]
    conflicts: { text: string; want: Problem[] }[]
    unstated: { text: string; want: Problem[] }[]
    unstated_answers: Answer[]
    send_back: Answer[]
    send_back_want: string
  }
  missing_answers: {
    question: string
    cases: { input: unknown; want: Problem | null }[]
  }
}>("render.json")

describe("citations", () => {
  const ledger = new Ledger(rendering.ledger)
  test.each(rendering.render.map((c) => [c.text, c] as const))(
    "%s renders from the ledger",
    (_, c) => {
      expect(ledger.render(c.text)).toEqual(c.want)
    }
  )
  test.each([
    ["took {{f2}} ms.", "took 1312.75 ms."],
    ["took {{f2:s}}s, then more", "took 1.31275s, then more"],
    ["a share of {{f3:%}}%", "a share of 41.67%"],
    ["{{f2}} msgs", "1312.75 ms msgs"],
  ])("a unit written after its figure shows once: %s", (text, want) => {
    expect(ledger.render(text)).toEqual({ text: want, problems: [] })
  })
  test("render without a ledger marks every citation unread", () => {
    expect(render(undefined, "{{f1}}").text).toBe("[figure not read]")
  })
})

describe("answers", () => {
  const a = rendering.answers
  const ledger = new Ledger(a.ledger)
  test.each(a.answer_problems.map((c) => [c.name, c] as const))(
    "%s",
    (_, c) => {
      expect(answerProblems(ledger, c.answers)).toEqual(c.want)
    }
  )
  test.each(a.conflicts.map((c) => [c.text, c] as const))(
    "conflicting citations in %p",
    (_, c) => {
      expect(conflicts(ledger, c.text)).toEqual(c.want)
    }
  )
  test.each(a.unstated.map((c) => [c.text, c] as const))(
    "answers the markdown never gives in %p",
    (_, c) => {
      expect(unstated(ledger, a.unstated_answers, c.text)).toEqual(c.want)
    }
  )
  test("two facts for one quantity are sent back as one item", () => {
    expect(sendBackProblems(answerProblems(ledger, a.send_back))).toBe(
      a.send_back_want
    )
  })
  test.each(
    rendering.missing_answers.cases.map(
      (c) => [JSON.stringify(c.input), c] as const
    )
  )("missing answers for %s", (_, c) => {
    expect(
      missingAnswers(c.input, rendering.missing_answers.question) ?? null
    ).toEqual(c.want)
  })
})

type ScenarioStep = {
  read?: { content: string; names?: string[]; ranges?: IsoRange[] }
  issue?: {
    tool: string
    input: string
    content: string
    ranges?: IsoRange[]
    want: string
  }
  sourced?: { content: string }
}

type Scenario = {
  name: string
  steps: ScenarioStep[]
  reviews:
    | { name?: string; input: unknown; want: Problem[]; send_back: string }[]
    | null
  renders: { text: string; want: Rendered }[] | null
  signals:
    | {
        name?: string
        input: unknown
        want: {
          signals: Signals[]
          scored: { score: number; band: string; queries: string[] }[] | null
        } | null
      }[]
    | null
  record: Record<string, unknown> | null
}

function recordView(r: GroundingRecord) {
  return {
    reads: r.reads,
    names: r.names,
    discovered: r.discovered,
    sourced: r.sourced,
    ranges: r.ranges.map((x) => ({
      from: formatTime(x.from),
      to: formatTime(x.to),
    })),
    instants: r.instants.map(formatTime),
    ids: r.ids,
    facts: r.facts,
    next_fact: r.nextFact,
  }
}

const scenarios = await fixture<Scenario[]>("scenarios.json")

describe.each(scenarios.map((s) => [s.name, s] as const))(
  "grounding: %s",
  (_, s) => {
    const r = enforced()
    const issued: { got: string; want: string }[] = []
    for (const step of s.steps) {
      if (step.read)
        addRead(
          r,
          step.read.content,
          step.read.names ?? [],
          ranges(step.read.ranges)
        )
      if (step.sourced) addSourced(r, step.sourced.content)
      if (step.issue) {
        const i = step.issue
        issued.push({
          got: issueFacts(r, i.tool, i.input, i.content, ranges(i.ranges)),
          want: i.want,
        })
      }
    }

    if (issued.length > 0) {
      test("each read carries the ids of the facts it gave", () => {
        expect(issued.map((i) => i.got)).toEqual(issued.map((i) => i.want))
      })
    }
    if (s.record) {
      test("the record keeps what the reads showed", () => {
        expect(recordView(r)).toEqual(s.record as ReturnType<typeof recordView>)
      })
    }
    for (const [i, c] of (s.reviews ?? []).entries()) {
      test(`review: ${c.name ?? String(i)}`, () => {
        const problems = review(r, c.input, "")
        expect(problems).toEqual(c.want)
        expect(problems.length === 0 ? "" : sendBackProblems(problems)).toBe(
          c.send_back
        )
      })
    }
    for (const c of s.renders ?? []) {
      test(`renders ${c.text}`, () => {
        expect(render(ledgerOf(r), c.text)).toEqual(c.want)
      })
    }
    for (const [i, c] of (s.signals ?? []).entries()) {
      test(`cause signals: ${c.name ?? String(i)}`, () => {
        const signals = causeSignals(r, c.input)
        const scored = scoredCauses(r, c.input)
        expect(
          signals === undefined
            ? null
            : {
                signals,
                scored:
                  scored?.map(({ score, band, queries }) => ({
                    score,
                    band,
                    queries,
                  })) ?? null,
              }
        ).toEqual(c.want)
      })
    }
  }
)

type Session = {
  name: string
  mode: "off" | "enforce"
  task?: Task
  question: string
  calls: {
    tool: string
    input: unknown
    content: string
    want: string
    is_error?: boolean
    ranges?: IsoRange[]
    discovered?: CallMeta["discovered"]
  }[]
  saves: {
    input: unknown
    want: { send_back: string; unverified: Unverified[]; saved: unknown }
  }[]
}

const sessions = await fixture<Session[]>("sessions.json")

describe.each(sessions.map((s) => [s.name, s] as const))(
  "a run's grounding: %s",
  (_, s) => {
    const r = startGrounding(s.mode)
    const returned = s.calls.map((c) =>
      noteResult(r, c.tool, c.input, {
        content: c.content,
        isError: c.is_error ?? false,
        meta: {
          ...(c.ranges ? { ranges: c.ranges } : {}),
          ...(c.discovered ? { discovered: c.discovered } : {}),
        } as CallMeta,
      })
    )

    test("each tool result reaches the model with its fact ids", () => {
      expect(returned).toEqual(s.calls.map((c) => c.want))
    })

    test.each(s.saves.map((save, i) => [i, save] as const))(
      "save %i is checked and saved rendered",
      (_, save) => {
        const check = checkSave(r, save.input, s.question, s.task ?? "")
        expect({
          send_back: check.sendBack,
          unverified: check.unverified,
          saved: savedFinding(r, save.input, check),
        }).toEqual({
          send_back: save.want.send_back,
          unverified: save.want.unverified,
          saved: save.want.saved,
        })
      }
    )
  }
)

describe("the stored record", () => {
  test("packs repeated query texts once and unpacks to the same record", () => {
    const r = enforced()
    const content =
      '{"op":"total","query":"sum(x)","from":"2026-11-20T09:00:00Z","to":"2026-11-20T11:00:00Z","values":[{"value":1},{"value":2}]}'
    issueFacts(r, "measure_aggregate", '{"query":"x"}', content, [])
    const packed = packRecord(r)
    expect(packed.texts).toEqual(["sum(x)", "x"])
    expect(isStoredRecord(JSON.parse(JSON.stringify(packed)))).toBe(true)
    expect(isStoredRecord({ facts: [] })).toBe(false)
    expect(unpackRecord(packed)).toEqual(r)
  })

  test("leaves out query texts first, then the oldest figures nothing cites", () => {
    const r = enforced()
    for (let i = 0; i < 10; i++) {
      issueFacts(
        r,
        "measure_aggregate",
        "",
        JSON.stringify({ query: `sum(x${i})`, values: [{ value: i + 1 }] }),
        []
      )
    }
    const size = (value: unknown) => JSON.stringify(value).length
    const whole = packRecord(r)
    const none = new Set<string>()
    expect(packWithin(r, size(whole), none)).toEqual(whole)

    const bare = packWithin(r, size(whole) - 1, none)
    expect(bare?.texts).toEqual([])
    expect(bare?.facts.map((f) => f.id)).toEqual(whole.facts.map((f) => f.id))

    const less = packWithin(r, size(bare) - 1, new Set(["f1"]))
    expect(less?.facts.map((f) => f.id)).toEqual([
      "f1",
      "f3",
      "f4",
      "f5",
      "f6",
      "f7",
      "f8",
      "f9",
      "f10",
    ])
    expect(packWithin(r, 10, none)).toBeNull()
  })
})

describe("a run without grounding", () => {
  test("checks nothing and saves the finding with an empty unverified list", () => {
    const check = checkSave(undefined, { markdown: "9.3 s" }, "", "measure")
    expect(check).toEqual({ sendBack: "", unverified: [], causes: undefined })
    expect(savedFinding(undefined, "text", check)).toBe("text")
    expect(startGrounding("off")).toBeUndefined()
  })

  test("returns an errored read as the tool gave it", () => {
    expect(
      noteResult(
        enforced(),
        "query_range",
        {},
        { content: '{"series":[]}', isError: true }
      )
    ).toBe('{"series":[]}')
  })
})

describe("times", () => {
  test.each([
    ["2026-11-20T10:05:00Z", "2026-11-20T10:05:00Z"],
    ["2026-11-20T15:35:00+05:30", "2026-11-20T10:05:00Z"],
    ["2026-11-20T10:05:00.987-01:00", "2026-11-20T11:05:00Z"],
  ])("%s is %s", (text, want) => {
    expect(formatTime(parseTime(text)!)).toBe(want)
  })

  test.each([
    "2026-02-30T10:00:00Z",
    "2026-11-20T24:00:00Z",
    "2026-11-20T10:00:00+24:00",
    "2026-11-20",
  ])("%s is no time", (text) => {
    expect(parseTime(text)).toBeUndefined()
  })
})

describe("a saved finding", () => {
  test("renders claims, hypotheses and causes and drops the scores the model wrote", () => {
    const r = enforced()
    issueFacts(r, "get_trace", "", '{"duration_ms":523.4,"spans":12}', [])
    const input = {
      markdown: "Peak {{f2:ms}}.",
      root_cause: { component: "checkout", summary: "{{f2:s}}", score: 9 },
      claims: [
        {
          text: "p99 {{f2:ms}} and {{f2:ms}}, {{f1}} calls",
          figures: [{ text: "mine" }],
        },
        { text: 5 },
      ],
      hypotheses: [{ text: "{{f2}}", detail: "at {{f2:ms:3}}" }],
      causes: [{ mechanism: "{{f1}}", band: "high" }, "loose"],
    }
    const saved = savedFinding(r, input, checkSave(r, input, "", ""))
    expect(saved).toMatchObject({
      markdown: "Peak 523.4 ms.",
      root_cause: { component: "checkout", summary: "0.5234 s" },
      claims: [
        {
          text: "p99 523.4 ms and 523.4 ms, 12 calls",
          figures: [
            { text: "523.4 ms", value: 523.4, unit: "ms" },
            { text: "12", value: 12 },
          ],
        },
        { text: 5 },
      ],
      hypotheses: [{ text: "523.4 ms", detail: "at 523 ms" }],
      causes: [{ mechanism: "12" }, "loose"],
    })
    expect(saved).not.toHaveProperty("root_cause.score")
    expect(saved).not.toHaveProperty("causes.0.band")
  })
})

describe("the record stays bounded", () => {
  const numbers = (n: number) =>
    JSON.stringify(Array.from({ length: n }, (_, i) => 100 + i))

  test("a read keeps 500 values and the record the newest 2000", () => {
    const r = enforced()
    for (let i = 0; i < 4; i++) addRead(r, numbers(600), [], [])
    addRead(r, numbers(100), [], [])
    expect(r.reads.map((read) => read.length)).toEqual([
      400, 500, 500, 500, 100,
    ])
    expect(r.reads[0]?.[0]).toBe(200)
    addRead(r, numbers(500), [], [])
    expect(r.reads.map((read) => read.length)).toEqual([
      400, 500, 500, 100, 500,
    ])
  })

  test("text past 4 KiB is not read", () => {
    const r = enforced()
    addRead(
      r,
      JSON.stringify({ line: "a ".repeat(2100) + "4,321 rows" }),
      [],
      []
    )
    expect(r.reads).toEqual([])
  })

  test("names, ranges, times, ids and source names keep the newest", () => {
    const r = enforced()
    const labels = Object.fromEntries(
      Array.from({ length: 410 }, (_, i) => [
        `k${String(i).padStart(3, "0")}`,
        `name${i}`,
      ])
    )
    addRead(r, JSON.stringify({ labels }), [], [])
    expect(r.names.length).toBe(400)
    expect(r.names.at(-1)).toBe("name409")
    addRead(
      r,
      "{}",
      [],
      Array.from({ length: 70 }, (_, i) => ({ from: i, to: i + 1 }))
    )
    expect(r.ranges.length).toBe(64)
    const times = Array.from({ length: 260 }, (_, i) => formatTime(i * 1000))
    addRead(r, JSON.stringify(times), [], [])
    expect(r.instants.length).toBe(256)
    const ids = Array.from(
      { length: 1010 },
      (_, i) => `f${i.toString(16).padStart(15, "0")}`
    )
    addRead(r, JSON.stringify(ids), [], [])
    expect(r.ids.length).toBe(1000)
    for (let i = 0; i < 5; i++) {
      const words = Array.from({ length: 500 }, (_, j) => `w${i}x${j}`).join(
        " "
      )
      addSourced(r, JSON.stringify({ text: words }))
    }
    expect(r.sourced.length).toBe(2000)
  })

  test("every figure of a long run can still be cited", () => {
    const r = enforced()
    for (let i = 0; i < 9; i++) {
      const values = Array.from({ length: 120 }, (_, j) => ({
        value: i * 1000 + j + 1,
      }))
      issueFacts(r, "measure_aggregate", "", JSON.stringify({ values }), [])
    }
    expect(r.facts.length).toBe(1080)
    expect(render(ledgerOf(r), "{{f1}} and {{f1080}}")).toEqual({
      text: "1 and 8120",
      problems: [],
    })
  })

  test("source text that is not a string or not JSON adds nothing", () => {
    const r = enforced()
    addSourced(r, '{"text":5}')
    addSourced(r, "not json")
    addSourced(r, '{"text":null}')
    expect(r.sourced).toEqual([])
  })
})
