import { describe, expect, it } from "vitest"

import { ApiError, NetworkError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { canSavePrompts } from "./access"
import { matchPrompts, pickerQuery, stepIndex } from "./match"
import { promptProblem } from "./queries"
import {
  invalidNameText,
  normalizePromptName,
  promptBodyError,
  promptNameError,
  suggestPromptName,
} from "./rules"
import { scopeOf } from "./scope"

function prompt(id: string, name: string, body: string, ownerId = "u1") {
  return fixture(componentSchemas.SavedPrompt, {
    id,
    name,
    body,
    owner: { id: ownerId, name: ownerId === "u1" ? "Ada" : "Grace" },
  })
}

describe("prompt names", () => {
  it.each([
    ["", "Enter a name."],
    ["   ", "Enter a name."],
    ["  latency   check ", null],
    ["p99_by-route 2", null],
    ["-leading", invalidNameText],
    ["trailing_", invalidNameText],
    ["has/slash", invalidNameText],
    ["ünïcødé names", null],
    ["a".repeat(64), null],
    ["a".repeat(65), "Use at most 64 characters."],
  ])("rejects %j with %j", (raw, expected) => {
    expect(promptNameError(raw)).toBe(expected)
  })

  it("collapses runs of whitespace into one space", () => {
    expect(normalizePromptName("  error \t rate\n now ")).toBe("error rate now")
  })

  it.each([
    ["why is checkout slow?\nmore detail", "Why is checkout"],
    ["/latency of the cart service", "Latency of the"],
    ["--- ___", ""],
    [`${"x".repeat(80)} tail`, "X".concat("x".repeat(63))],
    ["éclair déjà vu", "Éclair déjà vu"],
  ])("suggests a name from the first words of %j", (body, name) => {
    expect(suggestPromptName(body)).toBe(name)
  })

  it("cuts a long suggestion at the last whole word", () => {
    const word = "w".repeat(30)
    expect(suggestPromptName(`${word} ${word} ${word}`)).toBe(
      `${word.replace(/^w/, "W")} ${word}`
    )
  })
})

describe("prompt bodies", () => {
  it.each([
    ["", "Prompt must not be empty; enter 1 to 4000 characters."],
    ["show errors\nby route", null],
    ["x".repeat(4001), "Prompt must be at most 4000 characters; shorten it."],
  ])("checks %#", (raw, expected) => {
    expect(promptBodyError(raw)).toBe(expected)
  })
})

describe("matching saved prompts", () => {
  const prompts = [
    prompt("1", "Error budget", "burn rate for checkout"),
    prompt("2", "Checkout latency", "p99 of checkout"),
    prompt("3", "Slow queries", "which checkout queries are slow"),
    prompt("4", "Deploys", "recent deploys"),
  ]

  it.each([
    ["/", ""],
    ["/check", "check"],
    ["/two words", "two words"],
    ["no slash", null],
    ["/line\nbreak", null],
  ])("reads the picker query of %j", (value, query) => {
    expect(pickerQuery(value)).toBe(query)
  })

  it("puts name prefixes first, then name matches, then body matches", () => {
    expect(matchPrompts(prompts, "check").map((p) => p.id)).toEqual([
      "2",
      "1",
      "3",
    ])
    expect(matchPrompts(prompts, " LATENCY ").map((p) => p.id)).toEqual(["2"])
  })

  it("keeps every prompt for an empty query", () => {
    expect(matchPrompts(prompts, "  ")).toBe(prompts)
  })

  it.each([
    [0, 3, 1, 1],
    [2, 3, 1, 0],
    [0, 3, -1, 2],
    [5, 0, 1, 0],
  ] as const)(
    "steps from %i of %i by %i to %i",
    (index, count, delta, next) => {
      expect(stepIndex(index, count, delta)).toBe(next)
    }
  )
})

describe("who a prompt belongs to", () => {
  it("names the owner of someone else's prompt", () => {
    expect(scopeOf(prompt("1", "a", "b", "u2"), "u1")).toEqual({
      shared: true,
      text: "By Grace",
    })
  })

  it.each([
    [true, { shared: true, text: "Everyone" }],
    [false, { shared: false, text: "Only me" }],
  ])("describes one's own prompt shared %s", (shared, scope) => {
    expect(scopeOf({ ...prompt("1", "a", "b"), shared }, "u1")).toEqual(scope)
  })

  it.each([
    ["admin", true],
    ["editor", true],
    ["commenter", false],
    ["viewer", false],
  ] as const)("lets a %s save prompts: %s", (role, allowed) => {
    expect(canSavePrompts({ kind: "user", id: "u1", name: "Ada", role })).toBe(
      allowed
    )
  })
})

describe("prompt problems", () => {
  const attempt = { name: "Deploys", shared: false }

  it.each([
    [
      new ApiError(409, "name_taken", "taken"),
      { name: "Deploys", shared: true },
      {
        field: "name",
        text: 'Another shared prompt is named "Deploys". Pick another name, or keep it to yourself.',
      },
    ],
    [
      new ApiError(409, "name_taken", "taken"),
      attempt,
      { field: "name", text: 'You already have a prompt named "Deploys".' },
    ],
    [
      new ApiError(422, "invalid_name", "bad"),
      attempt,
      { field: "name", text: invalidNameText },
    ],
    [
      new ApiError(422, "invalid_body", "bad"),
      attempt,
      {
        field: "body",
        text: "Use 1 to 4000 characters, without control characters.",
      },
    ],
    [
      new ApiError(422, "too_many_prompts", "full"),
      attempt,
      {
        field: null,
        text: "You have 100 saved prompts, the most you can keep. Delete one first.",
      },
    ],
    [
      new ApiError(403, "not_owner", "no"),
      attempt,
      {
        field: null,
        text: "Only the owner or an admin can change this prompt.",
      },
    ],
    [
      new ApiError(403, "forbidden_role", "no"),
      attempt,
      { field: null, text: "Your role cannot save prompts." },
    ],
    [
      new ApiError(404, "not_found", "gone"),
      attempt,
      { field: null, text: "This prompt no longer exists." },
    ],
    [
      new NetworkError("offline"),
      attempt,
      {
        field: null,
        text: "Could not reach the server. Check your connection and try again.",
      },
    ],
  ])("explains %s", (error, tried, expected) => {
    expect(promptProblem(error, tried)).toEqual(expected)
  })
})
