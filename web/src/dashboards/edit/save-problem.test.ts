import { describe, expect, it } from "vitest"

import { ApiError, NetworkError, unreachableText } from "@/api/errors"

import { saveProblemFrom, type Problem } from "./save-problem"

const timeout = { path: "panels.p1", code: "query_timeout", message: "slow" }
const invalid = { path: "title", code: "required", message: "Add a title." }

describe("save problems", () => {
  it.each<[string, unknown, Problem]>([
    [
      "a newer version as a conflict",
      new ApiError(409, "version_conflict", "stale", [], 4),
      { kind: "conflict", latest: 4, conflicts: [] },
    ],
    [
      "a conflict without its version as a failure",
      new ApiError(409, "version_conflict", "stale"),
      { kind: "failed", message: "stale" },
    ],
    [
      "queries that could not be checked as a failure",
      new ApiError(422, "invalid_spec", "bad", [timeout]),
      {
        kind: "failed",
        message: "The panel queries could not be checked right now.",
      },
    ],
    [
      "rejected fields under the heading",
      new ApiError(422, "invalid_spec", "bad", [timeout, invalid]),
      {
        kind: "invalid",
        heading: "Not saved",
        lines: [
          "This version could not be checked right now. Try again later.",
          "Add a title.",
        ],
      },
    ],
    [
      "a rejection without issues by its message",
      new ApiError(422, "invalid_spec", "The Spec is invalid."),
      {
        kind: "invalid",
        heading: "Not saved",
        lines: ["The Spec is invalid."],
      },
    ],
    [
      "any other API error by its message",
      new ApiError(403, "forbidden", "No access."),
      { kind: "failed", message: "No access." },
    ],
    [
      "a lost connection",
      new NetworkError("fetch failed"),
      { kind: "failed", message: unreachableText },
    ],
    [
      "an error by its message",
      new Error("boom"),
      { kind: "failed", message: "boom" },
    ],
    [
      "anything else as a failed save",
      "boom",
      { kind: "failed", message: "The save failed." },
    ],
  ])("reports %s", (_name, error, problem) => {
    expect(saveProblemFrom(error, "Not saved")).toEqual(problem)
  })
})
