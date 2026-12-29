import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"

import { saveFailure } from "./save-failure"

const attempt = {
  onDashboard: false,
  pointer: "/panel",
  panel: {
    id: "p",
    type: "text" as const,
    content: "",
    gridPos: { x: 0, y: 0, w: 6, h: 4 },
  },
  resolve: (ref: string) => ref,
}

describe("saveFailure", () => {
  it("shows nothing when an observation changed under the panel", () => {
    const error = new ApiError(409, "conflict", "Changed.")
    expect(saveFailure(error, attempt)).toBeNull()
  })

  it("shows the message of a block refused without issues", () => {
    const error = new ApiError(422, "invalid", "Not allowed.")
    expect(saveFailure(error, attempt)).toEqual({
      kind: "failed",
      message: "Not allowed.",
    })
  })

  it("lists an empty refusal of a dashboard as rejected", () => {
    const error = new ApiError(422, "invalid", "Not allowed.")
    expect(saveFailure(error, { ...attempt, onDashboard: true })).toEqual({
      kind: "rejected",
      issues: [],
      pointer: "/panel",
      refs: [],
    })
  })

  it("explains a failure that is not an error", () => {
    expect(saveFailure("lost", attempt)).toEqual({
      kind: "failed",
      message: "The save failed.",
    })
  })
})
