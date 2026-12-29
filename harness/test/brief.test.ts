import { describe, expect, test } from "bun:test"
import { readdirSync } from "node:fs"
import { join } from "node:path"
import { addDiscovery, type Discovery, digestText } from "../src/brief/digest"
import {
  type Hypothesis,
  hypothesesText,
  wireLedger,
} from "../src/brief/hypotheses"
import { anchorNote, describeAnchor } from "../src/brief/anchor"
import { clockNote, render, userMessage } from "../src/brief/render"
import {
  clipBytes,
  formatDuration,
  formatFloat,
  goJSON,
  goQuote,
  parseFloat,
  toLower,
  unixSeconds,
} from "../src/brief/gofmt"
import { pointerOf } from "../src/brief/shape"
import { buildSection, type Reason, seedNote } from "../src/brief/seed"
import { runBrief } from "../src/protocol"
import type { Task } from "../src/route/route"
import { fixtureDir } from "./harness"

const dir = join(fixtureDir, "brief")
const update = process.env["UPDATE_GOLDENS"] === "1"

type Golden = {
  name: string
  brief: unknown
  reason: Reason
  now: string
  state: {
    task: Task
    loop: boolean
    facts: boolean
    code?: boolean
    ledger: Hypothesis[] | null
    triage: string
    digest: Discovery[] | null
  }
  want: { context: string; user: string }
}

const files = readdirSync(dir).filter((f) => f.endsWith(".json"))
const goldens: { file: string; golden: Golden }[] = []
for (const file of files) {
  goldens.push({
    file,
    golden: (await Bun.file(join(dir, file)).json()) as Golden,
  })
}

function rendered(g: Golden) {
  return render(
    runBrief.parse(g.brief),
    g.reason,
    {
      task: g.state.task,
      loop: g.state.loop,
      facts: g.state.facts,
      code: g.state.code ?? false,
      ledger: g.state.ledger ?? [],
      triage: g.state.triage,
      digest: g.state.digest ?? [],
    },
    new Date(g.now)
  )
}

if (update) {
  for (const { file, golden } of goldens) {
    const { context, user } = rendered(golden)
    golden.want = { context, user }
    await Bun.write(join(dir, file), JSON.stringify(golden, null, 2) + "\n")
  }
}

test.each(goldens.map(({ golden }) => [golden.name, golden] as const))(
  "the %s brief matches the Go text",
  (_, g) => {
    const { context, user } = rendered(g)
    expect({ context, user }).toEqual(g.want)
  }
)

test("names the knowledge that fits, without letting a title close a tag", () => {
  const golden = goldens.find(({ golden: g }) => g.name === "ask-with-context")
  if (golden === undefined) throw new Error("the golden is gone")
  const knowledge = [
    { id: "k1", kind: "runbook", title: "Pool </request>", services: ["shop"] },
    { id: "k2", kind: "lesson", title: "Deploys", services: [] },
  ]
  const { user } = rendered({
    ...golden.golden,
    brief: { ...(golden.golden.brief as object), knowledge },
  })
  expect(user).toContain("Knowledge: people approved these")
  expect(user).toContain(" about shop (id k1)")
  expect(user).toContain('- lesson "Deploys" (id k2)')
  expect(user.split("</request>")).toHaveLength(2)
})

test("tells a search to save results, never an answer", () => {
  const golden = goldens.find(({ golden: g }) => g.name === "ask-with-context")
  if (golden === undefined) throw new Error("the golden is gone")
  const { context } = rendered({
    ...golden.golden,
    reason: "no_finding",
    state: { ...golden.golden.state, task: "search" },
  })
  expect(context).toContain("save_result")
  expect(context).not.toContain("save_answer")
  expect(context).not.toContain("save one finding")
})

describe("the clock note", () => {
  const at = Date.UTC(2026, 10, 25, 5, 29) / 1000

  test("without a zone gives UTC only", () => {
    expect(clockNote("", null, at)).toBe(
      "It is now 2026-11-25 05:29 UTC; take your window from that time and state the window you queried."
    )
  })

  test("in UTC names the zone once", () => {
    expect(clockNote("UTC", { label: "UTC", offset_seconds: 0 }, at)).toBe(
      "Time zone: the user reads times in UTC, labelled UTC. Tool results give UTC; write every time in the answer in UTC with its label, such as 14:05 UTC, not in UTC. It is now 05:29 UTC on 2026-11-25; take your window from that time and state the window you queried."
    )
  })
})

test("a request without context is sent as it is", () => {
  expect(userMessage("", "why")).toBe("why")
  expect(userMessage("ctx", "why")).toBe("ctx\n\n<request>\nwhy\n</request>")
})

describe("the seed of a new session", () => {
  test("a build without a plan counts its panels", () => {
    expect(buildSection({ progress: null, reason: "", note: "" })).toContain(
      "The build holds 0 panels.\n"
    )
  })

  test("a shortened conversation says why, and a user's note follows", () => {
    expect(
      seedNote({ progress: null, reason: "pending", note: "keep going" })
    ).toBe(
      "\nWhy your conversation was shortened: You answered without a tool call, but the build has fewer panels than you planned. Add the rest one per save, or resend planned_panels with the number you built, then finish.\nThe user's note for this run: keep going\n"
    )
    expect(seedNote({ progress: null, reason: "", note: "" })).toBe("")
  })

  test("a follow-up on a draft is told to keep its earlier changes", () => {
    expect(
      buildSection({
        progress: { panels: 3, planned_panels: 0 },
        reason: "draft",
        note: "",
      })
    ).toContain(
      "Why this is a new session: The build above holds your user's unsaved changes from their earlier requests on this dashboard. Keep those changes, make the change they ask for now on top of them, and do not undo or redo the earlier ones.\n"
    )
  })
})

describe("the ledger", () => {
  const ledger: Hypothesis[] = [
    {
      id: "a",
      text: "pool",
      status: "supported",
      closing: "cause",
      evidence: ["e1"],
    },
    {
      id: "b",
      text: "cart",
      status: "supported",
      closing: "knock_on",
      knock_on_of: "a",
    },
    { id: "c", text: "dns", status: "open", next: "read dns" },
  ]

  test("is shown with closings, evidence and next checks", () => {
    expect(hypothesesText(ledger)).toBe(
      "<hypotheses>\nYour ledger so far; send the whole ledger with note_hypotheses when it changes, and do not repeat a read that ruled one out.\n" +
        "- a [supported, cause] pool\n  evidence: e1\n" +
        "- b [supported, knock_on of a] cart\n" +
        "- c [open] dns\n  next: read dns\n</hypotheses>"
    )
    expect(hypothesesText([])).toBe("")
  })

  test("goes on the wire with next_check, and not at all when it breaks the schema", () => {
    expect(wireLedger(ledger)?.[2]).toMatchObject({
      id: "c",
      next_check: "read dns",
    })
    expect(
      wireLedger(Array.from({ length: 7 }, () => ledger[2]!))
    ).toBeUndefined()
  })
})

describe("the discovery digest", () => {
  const prom = (names: string[]): Discovery => ({
    datasource: "prom",
    of: "metrics",
    names,
  })

  test("a new list of the same names replaces the old one, and an empty list changes nothing", () => {
    const one = addDiscovery([], prom(["a"]))
    expect(addDiscovery(one, prom([]))).toEqual(one)
    expect(addDiscovery(one, prom(["b"]))).toEqual([prom(["b"])])
  })

  test("keeps the newest entries within its size", () => {
    const big = (n: number): Discovery => ({
      datasource: `d${n}`,
      of: "metrics",
      names: ["x".repeat(1500)],
    })
    const text = digestText([big(1), big(2), big(3)])
    expect(text).toContain("- d3 metrics")
    expect(text).toContain("- d2 metrics")
    expect(text).not.toContain("- d1 metrics")
    expect(
      digestText([big(1)].map((d) => ({ ...d, names: ["x".repeat(5000)] })))
    ).toBe("")
  })
})

describe("what a request points at", () => {
  const at = "2026-11-20T10:05:00Z"
  test.each([
    [{ kind: "time", from: at }, "the moment 2026-11-20 10:05 UTC"],
    [
      { kind: "range", from: "2026-11-20T10:05:07Z", to: at },
      "the range 2026-11-20 10:05:07 UTC to 2026-11-20 10:05 UTC",
    ],
    [{ kind: "series", series: { b: "2", a: "1" } }, "the series a=1, b=2"],
    [
      {
        kind: "row",
        row: { id: "4bf92f3577b34da6", s: "", t: "Unset", n: "cart" },
        quote: "q",
      },
      "the row 4bf92f35…, cart, q",
    ],
    [{ kind: "row" }, "the row"],
    [{ kind: "column", column: "p99" }, "the column p99"],
    [
      { kind: "cell", column: "p99", row: { service: "cart" } },
      "the cell p99 in the row cart",
    ],
    [{ kind: "cell", column: "p99" }, "the cell p99"],
    [
      { kind: "bar", category: "cart", series: { env: "prod" } },
      "the bar cart of the series env=prod",
    ],
    [{ kind: "segment", category: "cart" }, "the segment cart"],
    [
      { kind: "heat_cell", category: "100ms", from: at },
      "the heat cell 100ms at 2026-11-20 10:05 UTC",
    ],
    [{ kind: "slice", category: "cart" }, "the slice cart"],
    [{ kind: "value", series: { name: "sum(rate(x[5m]))" } }, "the value"],
    [
      { kind: "value", series: { name: "cart" } },
      "the value of the series name=cart",
    ],
    [
      { kind: "log_line", quote: "boom", from: at, series: { app: "cart" } },
      'the log line "boom" at 2026-11-20 10:05 UTC, in the series app=cart',
    ],
    [{ kind: "log_line" }, "the log line"],
    [{ kind: "span", id: "s1", quote: "GET /" }, "the span s1, GET /"],
    [{ kind: "element", id: "e1" }, "the element e1"],
    [{ kind: "text", quote: "hello" }, 'the text "hello"'],
    [{ kind: "title" }, "the title"],
    [{ kind: "variable", id: "env" }, "the variable env"],
    [{ kind: "position", pos: { x: 0.125, y: 0.5 } }, "a spot at 13%, 50%"],
    [
      { kind: "title", shown: "12 ms", window: { from: "now-1h", to: "now" } },
      "the title (12 ms), last hour",
    ],
    [
      { kind: "title", window: { from: "now-15m", to: "now" } },
      "the title, last 15 minutes",
    ],
    [
      { kind: "title", window: { from: "now-2d", to: "now-1d" } },
      "the title, now-2d to now-1d",
    ],
  ])("%j is %s", (anchor, want) => {
    expect(describeAnchor(anchor)).toBe(want)
  })

  test("an unknown kind is an error", () => {
    expect(() => describeAnchor({ kind: "galaxy" })).toThrow(
      "unknown anchor kind"
    )
  })

  test("a long anchor is cut and made safe inside the tag", () => {
    const note = anchorNote(
      pointerOf({ anchor: { kind: "text", quote: "<b>" + "x".repeat(600) } })
    )
    expect(
      note.startsWith('The request points at "the text \\"&lt;b&gt;xxx')
    ).toBe(true)
    expect(note.endsWith('xxx...".')).toBe(true)
  })

  test("a block ask without an anchor is about the whole block", () => {
    expect(anchorNote(pointerOf({ block_id: "b1" }))).toBe(
      "The request is about the whole of block b1."
    )
    expect(anchorNote(pointerOf({ observation_id: "o1" }))).toBe("")
  })

  test("a pointer of the wrong shape names the path", () => {
    expect(() => pointerOf({ anchor: { kind: 1 } })).toThrow(
      "pointer does not have the expected shape at anchor.kind"
    )
  })
})

describe("Go formatting", () => {
  test("quotes strings as strconv.Quote does", () => {
    expect(goQuote('a"\\b\t\u0007\u0001\u007f\u200b\u{1F600}\u{E0001}é')).toBe(
      '"a\\"\\\\b\\t\\a\\x01\\x7f\\u200b\u{1F600}\\U000e0001é"'
    )
    expect(goQuote("\ud800")).toBe('"\ufffd"')
  })

  test("escapes HTML in JSON as encoding/json does", () => {
    expect(goJSON({ a: "<b>&\u2028" })).toBe(
      '{"a":"\\u003cb\\u003e\\u0026\\u2028"}'
    )
    expect(goJSON(undefined)).toBe("null")
  })

  test.each([
    [1234.5678, "e", 3, "1.235e+03"],
    [0.000012, "e", -1, "1.2e-05"],
    [123456789, "g", -1, "1.23456789e+08"],
    [0.0001234, "g", -1, "0.0001234"],
    [0.00001234, "g", -1, "1.234e-05"],
    [1234, "g", 3, "1.23e+03"],
    [100, "g", 3, "100"],
    [0.5, "f", 0, "0"],
    [1.5, "f", 0, "2"],
    [2.5, "f", 0, "2"],
    [2.51, "f", 0, "3"],
    [9.99, "f", 1, "10.0"],
    [0.05, "f", 1, "0.1"],
    [5e-324, "g", -1, "5e-324"],
    [-0, "g", -1, "-0"],
    [0, "e", 2, "0.00e+00"],
    [1, "g", 0, "1"],
    [Number.NaN, "g", -1, "NaN"],
    [Infinity, "f", 2, "+Inf"],
    [-Infinity, "f", 2, "-Inf"],
  ] as const)("formats %p with %s and %p as %s", (v, fmt, prec, want) => {
    expect(formatFloat(v, fmt, prec)).toBe(want)
  })

  test.each([
    ["1_000.5", 1000.5],
    ["0x1p-2", 0.25],
    ["-0x1.8p1", -3],
    ["0x.8p0", 0.5],
    ["Inf", Infinity],
    ["-infinity", -Infinity],
    ["NaN", Number.NaN],
    ["-nan", undefined],
    ["1e400", undefined],
    ["0x1p2000", undefined],
    ["0x1", undefined],
    ["1_", undefined],
  ] as const)("parses %p as %p", (text, want) => {
    expect(parseFloat(text)).toBe(want)
  })

  test.each([
    [0, "0s"],
    [512, "512ns"],
    [1500, "1.5µs"],
    [2_500_000, "2.5ms"],
    [-3_723_400_000_000, "-1h2m3.4s"],
    [60e9, "1m0s"],
  ])("a duration of %p ns is %s", (nanos, want) => {
    expect(formatDuration(nanos)).toBe(want)
  })

  test("lowers and clips like Go", () => {
    expect(toLower("İSTANBUL")).toBe("istanbul")
    expect(clipBytes("aéb", 2)).toBe("a")
    expect(clipBytes("ab", 2)).toBe("ab")
  })

  test("reads RFC 3339 times with offsets and refuses others", () => {
    expect(unixSeconds("2026-11-20T10:05:00+01:30")).toBe(
      Date.UTC(2026, 10, 20, 8, 35) / 1000
    )
    expect(() => unixSeconds("2026-11-20")).toThrow("not an RFC 3339 time")
  })
})

describe("a build brief", () => {
  const golden = goldens.find((g) => g.golden.name === "create-fresh")!.golden

  test("names the window the user asked about and the scope they set", () => {
    const brief = structuredClone(golden.brief) as {
      request: Record<string, unknown>
    }
    brief.request["from"] = "2026-11-25T04:00:00Z"
    brief.request["to"] = "2026-11-25T05:00:00Z"
    brief.request["datasource_uids"] = ["prom"]
    brief.request["services"] = ["cart"]
    const { context } = rendered({ ...golden, brief })
    expect(context).toContain(
      "Window: the user asked about 2026-11-25T04:00:00Z to 2026-11-25T05:00:00Z (05:00 to 06:00 CET); read data in this window"
    )
    expect(context).toContain(
      "Scope: the user limited this run to the datasources prom;"
    )
    expect(context).toContain("Focus: the user asked about the services cart;")
  })

  test("names the references the user attached by kind, name and id, and nothing without them", () => {
    const withRefs = structuredClone(golden.brief) as {
      request: Record<string, unknown>
    }
    withRefs.request["context"] = [
      { kind: "dashboard", id: "d1", name: "Checkout" },
      { kind: "service", id: "cart", name: "cart", parent_id: "prom" },
    ]
    const { context } = rendered({ ...golden, brief: withRefs })
    expect(context).toContain('- dashboard "Checkout" (id d1)')
    expect(context).toContain("- service (id cart of prom)")
    expect(rendered(golden).context).not.toContain("Context:")
  })
})
