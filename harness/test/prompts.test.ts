import { describe, expect, test } from "bun:test"
import { createHash } from "node:crypto"
import { join } from "node:path"
import {
  buildSystem,
  changeKindText,
  compactJSON,
  investigateBody,
  investigateFor,
  scope,
  startsThreadsText,
  system,
} from "../src/prompts/run"
import type { Task } from "../src/route/route"
import { fixtureDir } from "./harness"

const dir = join(fixtureDir, "prompts")
const update = process.env["UPDATE_GOLDENS"] === "1"

type Hashed = { guide: string; bytes: number; sha256: string }
type InvestigateCase = Hashed & {
  task: Task
  facts: boolean
  ledger: boolean
  code: boolean
}
type Cases = { investigate: InvestigateCase[]; build: Hashed[] }

const casesFile = join(dir, "cases.json")
const cases = (await Bun.file(casesFile).json()) as Cases
const guides = new Map<string, string>()
for (const c of [...cases.investigate, ...cases.build]) {
  guides.set(c.guide, await Bun.file(join(dir, c.guide)).text())
}

function hashed(text: string): { bytes: number; sha256: string } {
  return {
    bytes: Buffer.byteLength(text),
    sha256: createHash("sha256").update(text).digest("hex"),
  }
}

function investigateText(c: InvestigateCase): string {
  return investigateFor(
    { task: c.task, facts: c.facts, ledger: c.ledger, code: c.code },
    guides.get(c.guide) ?? ""
  )
}

const goldens: { file: string; text: () => string }[] = [
  {
    file: "build-prometheus.md",
    text: () => buildSystem(guides.get("guide-prometheus.md") ?? ""),
  },
  {
    file: "investigate-full-facts-ledger-prometheus.md",
    text: () =>
      investigateFor(
        { task: "", facts: true, ledger: true, code: true },
        guides.get("guide-prometheus.md") ?? ""
      ),
  },
]

if (update) {
  for (const c of cases.investigate)
    Object.assign(c, hashed(investigateText(c)))
  for (const c of cases.build) {
    Object.assign(c, hashed(buildSystem(guides.get(c.guide) ?? "")))
  }
  await Bun.write(casesFile, JSON.stringify(cases, null, 2) + "\n")
  for (const g of goldens) await Bun.write(join(dir, g.file), g.text())
}

describe("the investigation system text matches the Go text", () => {
  test.each(
    cases.investigate.map(
      (c) =>
        [
          `${c.task || "full"} facts=${c.facts} ledger=${c.ledger} code=${c.code}`,
          c,
        ] as const
    )
  )("%s", (_, c) => {
    expect(hashed(investigateText(c))).toEqual({
      bytes: c.bytes,
      sha256: c.sha256,
    })
  })
})

test.each(cases.build.map((c) => [c.guide, c] as const))(
  "the build system text with %s matches the Go text",
  (_, c) => {
    expect(hashed(buildSystem(guides.get(c.guide) ?? ""))).toEqual({
      bytes: c.bytes,
      sha256: c.sha256,
    })
  }
)

test.each(goldens.map((g) => [g.file, g] as const))(
  "%s is the text the harness sends",
  async (file, g) => {
    expect(g.text()).toBe(await Bun.file(join(dir, file)).text())
  }
)

describe("the parts of the system text", () => {
  test("a narrowed task carries only its own playbook, the full run every one", () => {
    const measure = investigateBody({
      task: "measure",
      facts: false,
      ledger: false,
      code: false,
    })
    const full = investigateBody({
      task: "",
      facts: false,
      ledger: false,
      code: false,
    })
    expect(full.length).toBeGreaterThan(measure.length)
    expect(measure.endsWith("\n")).toBe(true)
    expect(measure.endsWith("\n\n")).toBe(false)
  })

  test("enforced grounding drops the rules the server checks", () => {
    const plain = investigateBody({
      task: "measure",
      facts: false,
      ledger: false,
      code: false,
    })
    const facts = investigateBody({
      task: "measure",
      facts: true,
      ledger: false,
      code: false,
    })
    expect(plain).toContain("Give one value per quantity")
    expect(facts).not.toContain("Give one value per quantity")
  })

  test("the build text opens with the system text and the scope text", () => {
    const text = buildSystem("guide")
    expect(text.startsWith(system().trimEnd())).toBe(true)
    expect(text).toContain(scope().trimEnd())
    expect(text).toContain("# Authoring guide\nguide\n")
  })

  test("compact JSON drops whitespace outside strings only", () => {
    expect(compactJSON('{ "a b": "x \\" y",\n\t"c": [1, 2] }\r\n')).toBe(
      '{"a b":"x \\" y","c":[1,2]}'
    )
  })
})

describe("the rules for threads", () => {
  test("only a run that may start threads gets them", () => {
    expect(startsThreadsText(false)).toBe("")
    expect(startsThreadsText(true)).toContain("`start_threads`")
  })
})

describe("the kind a run may change to", () => {
  test("a run that keeps its kind gets no such section", () => {
    expect(changeKindText([])).toBe("")
    expect(buildSystem("guide", [])).toBe(buildSystem("guide"))
  })

  test("only the offered kinds are explained, before the scope", () => {
    const one = changeKindText(["investigate"])
    expect(one).not.toContain("- `build`:")
    expect(changeKindText(["build"])).toContain("- `build`:")
    expect(one).toContain("- `investigate`:")
    expect(one).not.toContain("- `revise`:")
    expect(changeKindText(["investigate", "revise"])).toContain("- `revise`:")
    const text = buildSystem("guide", ["investigate"])
    expect(text).toContain(one)
    expect(text.indexOf(one)).toBeLessThan(text.indexOf("# Authoring guide"))
  })
})
