import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  emptyTrashTitle,
  parseTrashSearch,
  purgeDescription,
  restoreTarget,
  trashItemTitle,
} from "./trash-items"

const observationId = "0a1b2c3d-0000-4000-8000-0000000000e1"
const itemId = "0a1b2c3d-0000-4000-8000-0000000000f1"

function item(patch: Record<string, unknown>) {
  return fixture(componentSchemas.TrashItem, {
    id: itemId,
    title: "Checkout",
    observation_id: null,
    revision: null,
    ...patch,
  })
}

describe("parseTrashSearch", () => {
  it("keeps a known kind and the paging", () => {
    expect(
      parseTrashSearch({ kind: "rca", page: "2", page_size: "100" })
    ).toEqual({ kind: "rca", page: 2, page_size: 100 })
  })

  it("drops an unknown kind", () => {
    expect(parseTrashSearch({ kind: "folder" }).kind).toBeUndefined()
  })
})

describe("restoreTarget", () => {
  it("restores a dashboard and an observation by their id", () => {
    expect(restoreTarget(item({ kind: "dashboard" }))).toEqual({
      kind: "dashboard",
      id: itemId,
    })
    expect(restoreTarget(item({ kind: "observation" }))).toEqual({
      kind: "observation",
      id: itemId,
    })
  })

  it("restores an RCA revision through its observation and number", () => {
    expect(
      restoreTarget(
        item({ kind: "rca", observation_id: observationId, revision: 3 })
      )
    ).toEqual({ kind: "rca", observationId, revision: 3 })
  })

  it("offers no restore for an RCA revision without its observation", () => {
    expect(restoreTarget(item({ kind: "rca", revision: 3 }))).toBeNull()
  })
})

describe("trash texts", () => {
  it("names an RCA revision by its observation and number", () => {
    expect(
      trashItemTitle(
        item({ kind: "rca", observation_id: observationId, revision: 2 })
      )
    ).toBe("Checkout, revision 2")
    expect(trashItemTitle(item({ kind: "dashboard" }))).toBe("Checkout")
  })

  it("says what a permanent delete removes and keeps", () => {
    expect(purgeDescription("dashboard")).toBe(
      "Its versions and comments are deleted for good. Its agent runs and their cost are kept. This cannot be undone."
    )
    expect(purgeDescription("observation")).toBe(
      "Its blocks and RCA revisions are deleted for good. Its runs and their cost are kept. This cannot be undone."
    )
  })

  it("names what is empty", () => {
    expect(emptyTrashTitle(undefined)).toBe("The trash is empty.")
    expect(emptyTrashTitle("observation")).toBe("No deleted observations.")
  })
})
