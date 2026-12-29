import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { modesFor } from "../page-mode"
import { agentEditsIn } from "./agent-edits"
import { changeWords } from "./change-words"
import {
  groupIcons,
  notesOf,
  stackCards,
  suggestionsOnPage,
} from "./margin-notes"

const block = fixture(componentSchemas.ObservationBlock, {
  id: "b1",
  kind: "text",
  state: "live",
})

function thread(id: string, quote: string | null, status: "open" | "resolved") {
  return {
    thread: fixture(componentSchemas.Thread, {
      id,
      status,
      block_id: "b1",
      anchor:
        quote === null ? null : { kind: "text", pos: { x: 0, y: 0 }, quote },
    }),
    messages: [],
  }
}

function suggestion(id: string, patch: object = {}) {
  return fixture(componentSchemas.ObservationSuggestion, {
    id,
    block_id: "b1",
    thread_id: null,
    out_of_date: false,
    created_at: "2026-12-01T10:00:00Z",
    ...patch,
  })
}

describe("the notes beside a page", () => {
  it("takes open comments on words, and puts a suggestion with its thread", () => {
    const notes = notesOf({
      blocks: [block],
      threads: [
        thread("t1", "latency", "open"),
        thread("t2", null, "open"),
        thread("t3", "latency", "resolved"),
      ],
      suggestions: [
        suggestion("s1", { thread_id: "t1" }),
        suggestion("s2", { thread_id: "t2" }),
        suggestion("s3", { block_id: "gone" }),
      ],
      edits: [],
    })
    expect(notes.map(({ key }) => key)).toEqual(["thread:t1", "suggestion:s2"])
    expect(notes[0]).toMatchObject({ suggestions: [{ id: "s1" }] })
  })

  it("draws the chosen suggestion of a block, else the oldest up to date", () => {
    const suggestions = [
      suggestion("new", { created_at: "2026-12-03T10:00:00Z" }),
      suggestion("old", { created_at: "2026-12-02T10:00:00Z" }),
      suggestion("stale", { out_of_date: true }),
    ]
    const notes = notesOf({
      blocks: [block],
      threads: [],
      suggestions,
      edits: [],
    })
    const drawn = (active: string | null) =>
      suggestionsOnPage(suggestions, notes, active).get("b1")?.id
    expect(drawn(null)).toBe("old")
    expect(drawn("suggestion:new")).toBe("new")
    expect(drawn("suggestion:stale")).toBe("old")
  })
})

describe("the places of the cards", () => {
  const spots = [
    { key: "a", top: 100, height: 80 },
    { key: "b", top: 110, height: 50 },
    { key: "c", top: 400, height: 50 },
  ]

  it("keeps cards apart and beside their words", () => {
    expect(Object.fromEntries(stackCards(spots, null))).toEqual({
      a: 100,
      b: 192,
      c: 400,
    })
  })

  it("puts the chosen card beside its words and moves those above it up", () => {
    expect(Object.fromEntries(stackCards(spots, "b"))).toEqual({
      a: 18,
      b: 110,
      c: 400,
    })
  })

  it("never puts a card above the page", () => {
    const tops = stackCards(
      [
        { key: "a", top: 0, height: 80 },
        { key: "b", top: 5, height: 50 },
      ],
      "b"
    )
    expect(Object.fromEntries(tops)).toEqual({ a: 0, b: 92 })
  })

  it("puts icons that would overlap in one", () => {
    expect(groupIcons(spots)).toEqual([
      { top: 100, keys: ["a", "b"] },
      { top: 400, keys: ["c"] },
    ])
  })
})

describe("the words for a change", () => {
  it("names what goes and what comes", () => {
    expect(changeWords("Errors **rose** at noon", "Errors fell at noon")).toBe(
      'Removes "rose". Adds "fell".'
    )
    expect(changeWords("Errors rose", "Errors **rose**")).toBe(
      "Changes only the formatting."
    )
  })
})

describe("the edits of agents", () => {
  const now = Date.parse("2026-12-02T12:00:00Z")
  const person = { agent: null, run_id: null }
  const agent = {
    kind: "agent" as const,
    agent: { kind: "builtin" as const, name: "Observer", client: null },
    run_id: "r1",
  }
  const version = (
    block_id: string,
    number: number,
    author: object,
    patch: object = {}
  ) =>
    fixture(componentSchemas.ObservationBlockVersion, {
      block_id,
      version: number,
      state: "live",
      removed: false,
      created_at: "2026-12-02T10:00:00Z",
      author,
      ...patch,
    })

  it("goes back to the text before the run, past the run's own versions", () => {
    const [edit] = agentEditsIn(
      [
        version("b1", 3, agent),
        version("b1", 2, agent),
        version("b1", 1, person),
      ],
      true,
      now
    )
    expect(edit).toMatchObject({
      version: { version: 3 },
      before: { kind: "version", version: { version: 1 } },
    })
  })

  it("knows an added block only when it has read the whole history", () => {
    const versions = [version("b1", 1, agent)]
    expect(agentEditsIn(versions, true, now)[0]?.before.kind).toBe("nothing")
    expect(agentEditsIn(versions, false, now)[0]?.before.kind).toBe("unknown")
  })

  it("leaves out people's edits, removed blocks and old edits", () => {
    expect(
      agentEditsIn(
        [
          version("b1", 2, person),
          version("b1", 1, agent),
          version("b2", 1, agent, { removed: true }),
          version("b3", 1, agent, { created_at: "2026-12-01T10:00:00Z" }),
        ],
        true,
        now
      )
    ).toEqual([])
  })
})

describe("the modes of a page", () => {
  it("gives each person the modes that they may use, the widest first", () => {
    expect(modesFor({ write: true, comment: true })).toEqual([
      "editing",
      "suggesting",
      "viewing",
    ])
    expect(modesFor({ write: false, comment: true })).toEqual([
      "suggesting",
      "viewing",
    ])
    expect(modesFor({ write: false, comment: false })).toEqual(["viewing"])
  })
})
