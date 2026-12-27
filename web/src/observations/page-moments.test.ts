import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"

import type { BlockVersion } from "./page-history-queries"
import { changeTexts, momentsOf, needsOlder, pageAt } from "./page-moments"
import type { Block } from "./queries"

const people = {
  ada: { kind: "user" as const, id: "ada", name: "Ada", label: "Ada" },
  grace: { kind: "user" as const, id: "grace", name: "Grace", label: "Grace" },
}

function saved(
  id: string,
  version: number,
  minute: number,
  patch: Partially<BlockVersion> & { by?: keyof typeof people } = {}
): BlockVersion {
  const { by = "ada", ...rest } = patch
  return fixture(componentSchemas.ObservationBlockVersion, {
    block_id: id,
    version,
    kind: "text",
    state: "live",
    body: { markdown: `${id} ${version}` },
    position: 0,
    width: "full",
    snapshot_id: null,
    run_id: null,
    agent_text: false,
    removed: false,
    author: { ...people[by], origin: "web", run_id: null, client: null },
    created_at: new Date(Date.UTC(2026, 11, 4, 12, minute)).toISOString(),
    ...rest,
  })
}

function onPage(id: string, position: number): Block {
  return fixture(componentSchemas.ObservationBlock, {
    id,
    position,
    kind: "text",
    state: "live",
  })
}

function momentAt(versions: readonly BlockVersion[], index: number) {
  const moment = momentsOf(versions)[index]
  if (moment === undefined) throw new Error(`no moment ${index}`)
  return moment
}

function drawn(
  versions: readonly BlockVersion[],
  blocks: readonly Block[],
  index: number
) {
  return pageAt(versions, blocks, momentAt(versions, index)).map(
    ({ id, before, after }) =>
      `${id}: ${before?.version ?? "-"} to ${after?.version ?? "-"}`
  )
}

describe("momentsOf", () => {
  it("joins what one person saved within five minutes", () => {
    const moments = momentsOf([
      saved("a", 3, 20),
      saved("b", 2, 16),
      saved("a", 2, 14),
      saved("b", 1, 0, { by: "grace" }),
    ])
    expect(moments.map(({ versions }) => versions.length)).toEqual([2, 1, 1])
  })

  it("keeps two people apart", () => {
    expect(
      momentsOf([saved("a", 2, 1), saved("b", 1, 0, { by: "grace" })])
    ).toHaveLength(2)
  })
})

describe("pageAt", () => {
  it("shows the page after an entry, beside what it was before", () => {
    const versions = [
      saved("a", 3, 30),
      saved("b", 1, 20),
      saved("a", 2, 10),
      saved("a", 1, 0),
    ]
    const blocks = [onPage("a", 0), onPage("b", 1)]
    expect(drawn(versions, blocks, 0)).toEqual(["a: 2 to 3", "b: 1 to 1"])
    expect(drawn(versions, blocks, 1)).toEqual(["a: 2 to 2", "b: - to 1"])
    expect(drawn(versions, blocks, 2)).toEqual(["a: 1 to 2"])
  })

  it("puts a removed block back where it was", () => {
    const versions = [
      saved("b", 2, 30, { removed: true, position: 1 }),
      saved("c", 1, 2, { by: "grace", position: 2 }),
      saved("b", 1, 1, { position: 1 }),
      saved("a", 1, 0),
    ]
    expect(drawn(versions, [onPage("a", 0), onPage("c", 1)], 0)).toEqual([
      "a: 1 to 1",
      "b: 1 to -",
      "c: 1 to 1",
    ])
  })

  it("leaves out a block that was only suggested", () => {
    const versions = [
      saved("b", 1, 10, { state: "requested" }),
      saved("a", 1, 0),
    ]
    expect(drawn(versions, [onPage("a", 0), onPage("b", 1)], 0)).toEqual([
      "a: 1 to 1",
    ])
  })
})

type Save = readonly string[]

function changeOf(change: string, minute: number, version: number) {
  const [, sign, id = "", position] = /^([+-])(\w+)@(\d+)$/.exec(change) ?? []
  return saved(id, version, minute, {
    removed: sign === "-",
    position: Number(position),
    state: id === "asked" ? "requested" : "live",
  })
}

function versionsOf(saves: readonly Save[]): BlockVersion[] {
  const latest = new Map<string, number>()
  return saves
    .map((save, index) =>
      save.map((change) => {
        const id = change.slice(1, change.indexOf("@"))
        const version = (latest.get(id) ?? 0) + 1
        latest.set(id, version)
        return changeOf(change, index * 10, version)
      })
    )
    .reverse()
    .flat()
}

const created: Save = ["+a@0", "+b@1", "+c@2", "+d@3"]

describe("the page at a moment", () => {
  it.each<{
    name: string
    before?: readonly Save[]
    after: readonly Save[]
    now: string
    want: string
  }>([
    {
      name: "one save removes two blocks from the top down",
      after: [["-a@0", "-c@2"]],
      now: "b d",
      want: "a b c d",
    },
    {
      name: "one save removes two blocks from the bottom up",
      after: [["-c@2", "-a@0"]],
      now: "b d",
      want: "a b c d",
    },
    {
      name: "several saves remove blocks",
      after: [["-b@1"], ["-a@0", "-d@2"], ["-c@0"]],
      now: "",
      want: "a b c d",
    },
    {
      name: "the page was put together in several saves",
      before: [["+x@0"], ["+y@2"]],
      after: [["-a@1", "-y@2"]],
      now: "x b c d",
      want: "x a y b c d",
    },
    {
      name: "a block was added above before one was removed",
      after: [["+new@0"], ["-b@2"]],
      now: "new a c d",
      want: "a b c d",
    },
    {
      name: "a block was removed before one was added above",
      after: [["-b@1"], ["+new@0"]],
      now: "new a c d",
      want: "a b c d",
    },
    {
      name: "one save adds a block above the one it removes",
      after: [["+new@0", "-c@2"]],
      now: "new a b d",
      want: "a b c d",
    },
    {
      name: "a block came and went",
      after: [["+new@1"], ["-c@3"], ["-new@1"]],
      now: "a b d",
      want: "a b c d",
    },
    {
      name: "a block moved after one was removed",
      after: [["-b@1"]],
      now: "d a c",
      want: "d b a c",
    },
    {
      name: "a requested block came between",
      after: [["+asked@2"], ["-a@0", "-d@4"]],
      now: "b asked c",
      want: "a b c d",
    },
    {
      name: "a removal has a place past the end of the page",
      after: [["-d@40"]],
      now: "a b c",
      want: "a b c d",
    },
  ])("has the order that a restore gives: $name", (c) => {
    const { before = [], after, now, want } = c
    const versions = versionsOf([created, ...before, ...after])
    const blocks = now
      .split(" ")
      .filter((id) => id !== "")
      .map((id, position) => onPage(id, position))
    const page = pageAt(versions, blocks, momentAt(versions, after.length))
    expect(page.map(({ id }) => id).join(" ")).toBe(want)
  })

  it("does not undo what came before an edit", () => {
    const versions = [saved("a", 2, 30), ...versionsOf([created, ["-b@1"]])]
    const blocks = ["a", "c", "d"].map(onPage)
    expect(drawn(versions, blocks, 0)).toEqual([
      "a: 1 to 2",
      "c: 1 to 1",
      "d: 1 to 1",
    ])
  })

  it("keeps the blocks that a moment removed beside the ones it added", () => {
    const versions = versionsOf([
      created,
      ["+new@1", "-b@1", "-d@3"],
      ["-a@0", "+top@0"],
    ])
    const blocks = ["top", "new", "c"].map(onPage)
    expect(drawn(versions, blocks, 1)).toEqual([
      "a: 1 to 1",
      "b: 1 to -",
      "new: - to 1",
      "c: 1 to 1",
      "d: 1 to -",
    ])
  })
})

function restoredAt(versions: readonly BlockVersion[], at: string): string[] {
  const latest = new Map<string, number>()
  for (const { block_id: id, version, created_at: saved } of versions) {
    if (Date.parse(saved) <= Date.parse(at) && !latest.has(id)) {
      latest.set(id, version)
    }
  }
  return [...latest].map(([id, version]) => `${id} ${version}`).toSorted()
}

describe("a save of two blocks before another save of one of them", () => {
  const first = [saved("a", 1, 0), saved("b", 1, 0)]
  const both = [saved("a", 2, 10), saved("b", 2, 10)]
  const again = saved("b", 3, 12)
  const blocks = [onPage("a", 0), onPage("b", 1)]

  it.each([
    { listed: "the other block first", save: both },
    { listed: "the same block first", save: both.toReversed() },
  ])("is one entry that shows what a restore gives, $listed", ({ save }) => {
    const versions = [again, ...save, ...first]
    const moments = momentsOf(versions)
    expect(moments.map((each) => each.versions.length)).toEqual([1, 2, 2])
    for (const moment of moments) {
      const shown = pageAt(versions, blocks, moment).map(
        ({ id, after }) => `${id} ${after?.version}`
      )
      expect(shown).toEqual(restoredAt(versions, moment.at))
    }
  })

  it("is whole once the page of history that cuts it is followed by the next", () => {
    const versions = [again, ...both, ...first]
    const cut = versions.slice(0, 2)
    expect(needsOlder(cut, blocks, momentAt(cut, 0))).toBe(true)
    expect(needsOlder(versions, blocks, momentAt(versions, 0))).toBe(false)
    expect(momentAt(versions, 0).key).toBe(momentAt(cut, 0).key)
    expect(drawn(versions, blocks, 0)).toEqual(["a: 2 to 2", "b: 2 to 3"])
    expect(drawn(versions, blocks, 1)).toEqual(["a: 1 to 2", "b: 1 to 2"])
  })
})

it("keeps two versions of one block from one save in one entry", () => {
  const versions = [saved("a", 3, 10), saved("a", 2, 10), saved("a", 1, 0)]
  expect(momentsOf(versions).map((each) => each.versions.length)).toEqual([
    2, 1,
  ])
  expect(drawn(versions, [onPage("a", 0)], 0)).toEqual(["a: 1 to 3"])
})

describe("needsOlder", () => {
  it("is true while the moment may go on in an entry that is not loaded", () => {
    const versions = [saved("a", 2, 30), saved("a", 1, 20)]
    const blocks = [onPage("a", 0)]
    expect(needsOlder(versions, blocks, momentAt(versions, 0))).toBe(false)
    expect(needsOlder(versions, blocks, momentAt(versions, 1))).toBe(true)
  })

  it("is true while the content of a block at that time is not loaded", () => {
    const versions = [saved("a", 3, 30), saved("b", 1, 0)]
    const blocks = [onPage("a", 0), onPage("b", 1)]
    expect(needsOlder(versions, blocks, momentAt(versions, 0))).toBe(true)
    const all = [saved("a", 3, 30), saved("a", 2, 10), saved("b", 1, 0)]
    expect(needsOlder(all, blocks, momentAt(all, 0))).toBe(false)
  })

  it("is true for a block on the page that no loaded entry names", () => {
    const versions = [saved("a", 1, 0)]
    const blocks = [onPage("a", 0), onPage("b", 1)]
    expect(needsOlder(versions, blocks, momentAt(versions, 0))).toBe(true)
  })
})

describe("changeTexts", () => {
  it("says what happened to each block", () => {
    const versions = [
      saved("a", 6, 60),
      saved("a", 5, 50, { removed: true }),
      saved("a", 4, 40),
      saved("a", 3, 30, { state: "live" }),
      saved("a", 2, 20, { state: "requested" }),
      saved("b", 1, 10),
    ]
    expect(
      momentsOf(versions).map(
        (moment) => changeTexts("o1", versions, moment)[0]?.text
      )
    ).toEqual([
      "Brought back a 6",
      "Removed a 5",
      "Edited a 4",
      "Kept a 3",
      "Suggested a 2",
      "Added b 1",
    ])
  })
})
