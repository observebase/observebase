import { describe, expect, it } from "vitest"

import {
  neighborVersionId,
  shownVersionId,
  versionPosition,
} from "./answer-versions"

describe("shownVersionId", () => {
  it("drops a pick made under an older newest run", () => {
    expect(shownVersionId("d", { runId: "a", newestId: "c" })).toBe("d")
  })
})

describe("versionPosition", () => {
  it("is null for a run that is not listed", () => {
    expect(versionPosition(["a", "b"], "z")).toBeNull()
  })
})

describe("neighborVersionId", () => {
  const ids = ["a", "b", "c"]

  it("is null for a run that is not listed", () => {
    expect(neighborVersionId(ids, "z", 1)).toBeNull()
  })
})
