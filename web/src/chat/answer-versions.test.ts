import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  neighborVersionId,
  positionText,
  shownVersionId,
  versionIds,
  versionPosition,
} from "./answer-versions"

function version(id: string) {
  return fixture(componentSchemas.RunVersion, {
    id,
    state: "succeeded",
    from: null,
    to: null,
    as_of: null,
    created_at: "2026-11-25T14:00:00Z",
  })
}

describe("versionIds", () => {
  it("lists the runs oldest first", () => {
    expect(versionIds([version("a"), version("b"), version("c")])).toEqual([
      "a",
      "b",
      "c",
    ])
  })

  it("is empty when the server sent none", () => {
    expect(versionIds(undefined)).toEqual([])
    expect(versionIds([])).toEqual([])
  })
})

describe("shownVersionId", () => {
  it("shows the newest run until one is picked", () => {
    expect(shownVersionId("c", null)).toBe("c")
  })

  it("shows the pick made under the current newest run", () => {
    expect(shownVersionId("c", { runId: "a", newestId: "c" })).toBe("a")
  })

  it("drops a pick made under an older newest run", () => {
    expect(shownVersionId("d", { runId: "a", newestId: "c" })).toBe("d")
  })
})

describe("versionPosition", () => {
  it("counts from one", () => {
    expect(versionPosition(["a", "b", "c"], "a")).toBe(1)
    expect(versionPosition(["a", "b", "c"], "c")).toBe(3)
  })

  it("is null for a run that is not listed", () => {
    expect(versionPosition(["a", "b"], "z")).toBeNull()
  })
})

describe("positionText", () => {
  it("reads as a position of a total", () => {
    expect(positionText(2, 3)).toBe("2 of 3")
  })
})

describe("neighborVersionId", () => {
  const ids = ["a", "b", "c"]

  it("steps to the earlier and the later run", () => {
    expect(neighborVersionId(ids, "b", -1)).toBe("a")
    expect(neighborVersionId(ids, "b", 1)).toBe("c")
  })

  it("is null at either end", () => {
    expect(neighborVersionId(ids, "a", -1)).toBeNull()
    expect(neighborVersionId(ids, "c", 1)).toBeNull()
  })

  it("is null for a run that is not listed", () => {
    expect(neighborVersionId(ids, "z", 1)).toBeNull()
  })
})
