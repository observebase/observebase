import { describe, expect, test } from "bun:test"
import { join } from "node:path"
import type { Hypothesis } from "../src/brief/hypotheses"
import { formatTime, parseTime } from "../src/grounding/time"
import type { Task } from "../src/route/route"
import { cluster } from "../src/triage/cluster"
import {
  candidateProblems,
  checkCandidates,
  concludedOf,
  leadsOf,
  noteTransient,
  seedLedger,
} from "../src/triage/conclude"
import { leads } from "../src/triage/leads"
import { median, onset, type Rule } from "../src/triage/onset"
import { type CallTool, type Reader, ToolReader } from "../src/triage/reader"
import { render } from "../src/triage/render"
import { type Source, sourcesOf, sweep, sweptStep } from "../src/triage/sweep"
import type {
  Candidate,
  Event,
  Findings,
  Lead,
  Origin,
  Pattern,
  Report,
  Row,
} from "../src/triage/types"
import { fixtureDir } from "./harness"

const dir = join(fixtureDir, "triage")

async function fixture<T>(name: string): Promise<T> {
  return (await Bun.file(join(dir, name)).json()) as T
}

type Iso = string | null
type RowJSON = Omit<Row, "onset"> & { onset: Iso }
type OriginJSON = Omit<Origin, "relayedBy"> & { relayed_by: string[] }
type EventJSON = Omit<Event, "at"> & { at: string }
type CandidateJSON = {
  id: string
  service: string
  onset: Iso
  rows: RowJSON[]
  knock_on: string[]
  origins: OriginJSON[]
  events: EventJSON[]
  patterns: Pattern[]
}
type FindingsJSON = {
  rows: RowJSON[] | null
  origins: OriginJSON[] | null
  events: EventJSON[] | null
  patterns: Pattern[] | null
}

const ms = (t: string) => parseTime(t)!
const maybeMs = (t: Iso) => (t === null ? undefined : ms(t))
const maybeIso = (t: number | undefined): Iso =>
  t === undefined ? null : formatTime(t)

const rowIn = (r: RowJSON): Row => ({
  ...r,
  rung: r.rung * 1000,
  onset: maybeMs(r.onset),
})
const rowOut = (r: Row): RowJSON => ({
  ...r,
  rung: r.rung / 1000,
  onset: maybeIso(r.onset),
})
const originIn = ({ relayed_by, ...o }: OriginJSON): Origin => ({
  ...o,
  relayedBy: relayed_by,
})
const originOut = ({ relayedBy, ...o }: Origin): OriginJSON => ({
  ...o,
  relayed_by: relayedBy,
})
const eventIn = (e: EventJSON): Event => ({ ...e, at: ms(e.at) })
const eventOut = (e: Event): EventJSON => ({ ...e, at: formatTime(e.at) })

const candidateIn = (c: CandidateJSON): Candidate => ({
  id: c.id,
  service: c.service,
  onset: maybeMs(c.onset),
  rows: c.rows.map(rowIn),
  knockOn: c.knock_on,
  origins: c.origins.map(originIn),
  events: c.events.map(eventIn),
  patterns: c.patterns,
})

const candidateOut = (c: Candidate): CandidateJSON => ({
  id: c.id,
  service: c.service,
  onset: maybeIso(c.onset),
  rows: c.rows.map(rowOut),
  knock_on: c.knockOn,
  origins: c.origins.map(originOut),
  events: c.events.map(eventOut),
  patterns: c.patterns,
})

const findingsIn = (f: FindingsJSON): Findings => ({
  rows: (f.rows ?? []).map(rowIn),
  origins: (f.origins ?? []).map(originIn),
  events: (f.events ?? []).map(eventIn),
  patterns: f.patterns ?? [],
})

const onsets = await fixture<{
  start: string
  onsets: {
    name: string
    values: number[]
    window_start: number
    rule: Rule
    want: number | null
  }[]
  medians: { in: number[]; want: number }[]
}>("onset.json")

describe("the onset of a change", () => {
  const start = ms(onsets.start)
  const step = 60_000
  test.each(onsets.onsets.map((c) => [c.name, c] as const))("%s", (_, c) => {
    const points = c.values.map((value, i) => ({ at: start + i * step, value }))
    const found = onset(points, start + c.window_start * step, c.rule)
    expect(found === undefined ? null : (found - start) / step).toBe(c.want)
  })
  test.each(onsets.medians.map((c) => [JSON.stringify(c.in), c] as const))(
    "the median of %s",
    (_, c) => {
      expect(median(c.in)).toBe(c.want)
    }
  )
  test("points that are not finite are left out", () => {
    const points = [1, Number.NaN, 1, 5, 5, 5].map((value, i) => ({
      at: i,
      value,
    }))
    expect(onset(points, 3, { factor: 2, floor: 0, sustain: 3 })).toBe(3)
    expect(
      onset(points, 10, { factor: 2, floor: 0, sustain: 3 })
    ).toBeUndefined()
  })
})

const clusters = await fixture<
  {
    name: string
    findings: FindingsJSON
    want: { candidates: CandidateJSON[]; background: RowJSON[]; leads: Lead[] }
  }[]
>("cluster.json")

test.each(clusters.map((c) => [c.name, c] as const))(
  "clustering: %s",
  (_, c) => {
    const out = cluster(findingsIn(c.findings))
    expect({
      candidates: out.candidates.map(candidateOut),
      background: out.background.map(rowOut),
      leads: leads(out.candidates),
    }).toEqual(c.want)
  }
)

type ReportJSON = {
  end: string
  question: { from: string; to: string } | null
  services: Report["services"]
  signals: string[]
  rates: RowJSON[]
  candidates: CandidateJSON[]
  background: RowJSON[]
  skipped: Report["skipped"]
  calls: number
  duration_ms: number
}

const renders =
  await fixture<
    { name: string; budget: number; report: ReportJSON; want: string }[]
  >("render.json")

test.each(renders.map((c) => [c.name, c] as const))(
  "the triage block: %s",
  (_, c) => {
    const r = c.report
    const report: Report = {
      end: ms(r.end),
      question:
        r.question === null
          ? undefined
          : { from: ms(r.question.from), to: ms(r.question.to) },
      services: r.services,
      signals: r.signals,
      rates: r.rates.map(rowIn),
      candidates: r.candidates.map(candidateIn),
      background: r.background.map(rowIn),
      skipped: r.skipped,
      calls: r.calls,
      duration: r.duration_ms,
    }
    expect(render(report, c.budget)).toBe(c.want)
  }
)

type SweepCall = {
  tool: string
  input: Record<string, unknown>
  content: string
  is_error?: boolean
}

const sweeps = await fixture<
  {
    name: string
    sources: Source[]
    end: string
    question?: { from: string; to: string }
    calls: SweepCall[]
    want: { block: string; leads: Lead[]; calls: number }
  }[]
>("sweep.json")

function sortedJSON(value: unknown): string {
  return JSON.stringify(value, (_, v: unknown) =>
    v !== null && typeof v === "object" && !Array.isArray(v)
      ? Object.fromEntries(
          Object.entries(v).sort(([a], [b]) => (a < b ? -1 : 1))
        )
      : v
  )
}

describe.each(sweeps.map((s) => [s.name, s] as const))(
  "the sweep: %s",
  (_, s) => {
    test("reads each source once and renders what moved", async () => {
      const answers = new Map(
        s.calls.map((c) => [`${c.tool} ${sortedJSON(c.input)}`, c])
      )
      const asked: string[] = []
      const call: CallTool = (name, args) => {
        const key = `${name} ${sortedJSON(args)}`
        asked.push(key)
        const c = answers.get(key)
        return Promise.resolve(
          c === undefined
            ? { content: '{"code":"no_fixture"}', isError: true }
            : { content: c.content, isError: c.is_error ?? false }
        )
      }
      const out = await sweep(
        new ToolReader(call),
        {
          sources: s.sources,
          end: ms(s.end),
          question: s.question && {
            from: ms(s.question.from),
            to: ms(s.question.to),
          },
        },
        undefined,
        () => 0
      )
      expect(asked.filter((k) => !answers.has(k))).toEqual([])
      expect(asked.toSorted()).toEqual([...answers.keys()].toSorted())
      expect({
        block: out.block.replace(
          / reads in [^.]+\.\n<\/triage>$/,
          " reads in TIME.\n</triage>"
        ),
        leads: out.leads,
        calls: out.calls,
      }).toEqual(s.want)
    })
  }
)

describe("the sweep's limits", () => {
  const sources: Source[] = [{ uid: "prom", type: "prometheus" }]
  const services: CallTool = (name) =>
    Promise.resolve(
      name === "list_services"
        ? {
            content:
              '{"sources":[{"field":"service_name","services":["cart"]}]}',
            isError: false,
          }
        : { content: '{"metrics":[]}', isError: false }
    )

  test("a call budget of one reads the service map only", async () => {
    const out = await sweep(
      new ToolReader(services),
      { sources, end: 0 },
      { calls: 1, time: 20_000, concurrency: 1 },
      () => 0
    )
    expect(out.calls).toBe(1)
    expect(out.block).toContain("the sweep's call budget was spent first")
  })

  test("limits of zero fall back to the defaults", async () => {
    const out = await sweep(
      new ToolReader(services),
      { sources, end: 0 },
      { calls: 0, time: 0, concurrency: 0 },
      () => 0
    )
    expect(out.calls).toBeGreaterThan(1)
  })

  test("a time limit that runs out stops the reads in flight", async () => {
    const hang: CallTool = (_, __, abort) =>
      new Promise((_resolve, reject) => {
        abort.addEventListener("abort", () => {
          reject(new Error("aborted"))
        })
      })
    const out = await sweep(
      new ToolReader(hang),
      { sources, end: 0 },
      { calls: 40, time: 1, concurrency: 4 },
      () => 0
    )
    expect(out.block).toContain(
      "the sweep's time limit ran out during the read"
    )
  })

  test("the step says how many reads ran and how long", () => {
    expect(sweptStep({ calls: 14, duration: 3200 })).toBe(
      "Swept the datasources before the first model call: 14 reads in 3.2s"
    )
  })
})

test("only everyone's datasources with services are swept, never the audit log", () => {
  expect(
    sourcesOf([
      { uid: "tempo", type: "tempo", everyone: true },
      { uid: "audit", type: "loki", everyone: false },
      { uid: "observebase-audit", type: "clickhouse", everyone: true },
      { uid: "pg", type: "postgres", everyone: true },
      { uid: "ch", type: "clickhouse", everyone: true },
    ])
  ).toEqual([
    { uid: "ch", type: "clickhouse" },
    { uid: "tempo", type: "tempo" },
  ])
})

const conclude = await fixture<{
  leads: Lead[]
  seed: {
    name: string
    loop: boolean
    task: Task
    swept: boolean
    ledger: Hypothesis[]
    want: Hypothesis[]
  }[]
  problems: {
    name: string
    ledger: Hypothesis[]
    transient_at: Record<string, number>
    finding: unknown
    want: {
      problems: string[]
      open: string[]
      unclosed: string
      unverified: { kind: string; text: string }[]
    }
  }[]
  transient: {
    name: string
    steps: { reads: number; ledger: Hypothesis[] }[]
    want: Record<string, number>
  }[]
}>("conclude.json")

describe("the conclude rule", () => {
  test.each(conclude.seed.map((c) => [c.name, c] as const))(
    "seeding the ledger: %s",
    (_, c) => {
      const found = leadsOf(
        c.loop,
        c.task,
        c.swept ? conclude.leads : undefined
      )
      expect(seedLedger(found, c.ledger) ?? c.ledger).toEqual(c.want)
    }
  )

  test.each(conclude.problems.map((c) => [c.name, c] as const))(
    "candidates: %s",
    (_, c) => {
      const { problems, open } = candidateProblems(
        conclude.leads,
        c.ledger,
        c.transient_at,
        concludedOf(c.finding)
      )
      const check = checkCandidates(
        conclude.leads,
        c.ledger,
        c.transient_at,
        c.finding
      )
      expect({
        problems,
        open: open.map((l) => l.id),
        unclosed: check.unclosed,
        unverified: check.unverified,
      }).toEqual(c.want)
    }
  )

  test.each(conclude.transient.map((c) => [c.name, c] as const))(
    "transient: %s",
    (_, c) => {
      let ledger: Hypothesis[] = []
      let marks: Record<string, number> = {}
      for (const step of c.steps) {
        marks = noteTransient(
          conclude.leads,
          ledger,
          step.ledger,
          marks,
          step.reads
        )
        ledger = step.ledger
      }
      expect(marks).toEqual(c.want)
    }
  )

  test("no leads check nothing, and a long service name is clipped", () => {
    expect(checkCandidates([], [], {}, {})).toEqual({
      unclosed: "",
      unverified: [],
    })
    const lead: Lead = {
      id: "c1",
      service: "é".repeat(80),
      text: "t",
      next: "n",
    }
    const text = checkCandidates([lead], [], {}, {}).unverified[0]?.text ?? ""
    expect(text.endsWith("...")).toBe(true)
    expect(Buffer.byteLength(text)).toBeLessThanOrEqual(123)
  })

  test("a finding of the wrong shape concludes nothing", () => {
    expect(concludedOf({ causes: "x" })).toEqual({
      noIncident: false,
      names: [],
    })
    expect(concludedOf({ root_cause: { component: " Cart " } })).toEqual({
      noIncident: false,
      names: ["cart"],
    })
  })
})

describe("a sweep over logs alone", () => {
  const end = ms("2026-11-20T12:00:00Z")
  const level = (service: string, lvl: string, jump: number) => ({
    labels: { service_name: service, detected_level: lvl },
    points: Array.from({ length: 120 }, (_, i) => ({
      at: end - 2 * 3_600_000 + i * 60_000,
      value: i >= 100 ? jump : 1,
    })),
  })
  const reader: Reader = {
    services: (uid) =>
      Promise.resolve(
        uid === "loki"
          ? { field: "service_name", names: ["cart", "payment"] }
          : { field: "", names: [] }
      ),
    metricNames: () => Promise.resolve([]),
    range: (_, query) =>
      Promise.resolve(
        query.includes("detected_level")
          ? [
              level("payment", "ERROR", 40),
              level("cart", "info", 40),
              level("", "error", 9),
            ]
          : []
      ),
    traceStats: () => Promise.resolve({ groups: [], buckets: [] }),
    errorOrigins: () => Promise.resolve([]),
    patterns: () => Promise.resolve([]),
    annotations: () => Promise.resolve([]),
  }

  test("compares error-level lines per service and names the service whose errors jumped", async () => {
    const out = await sweep(
      reader,
      { sources: [{ uid: "loki", type: "loki" }], end },
      undefined,
      () => 0
    )
    expect(out.block).toContain(
      "Signal: error-level log lines per service on loki from log levels in detected_level"
    )
    expect(out.leads.map((l) => l.service)).toEqual(["payment"])
    expect(out.leads[0]?.text).toContain("onset 2026-11-20T11:40:00Z")
  })

  test("a service field that is no stream label is skipped", async () => {
    const dotted: Reader = {
      ...reader,
      services: () =>
        Promise.resolve({ field: "service.name", names: ["cart"] }),
    }
    const out = await sweep(
      dotted,
      { sources: [{ uid: "loki", type: "loki" }], end },
      undefined,
      () => 0
    )
    expect(out.block).toContain(
      "Skipped: log rates on loki: the service field is not a stream label."
    )
  })
})
