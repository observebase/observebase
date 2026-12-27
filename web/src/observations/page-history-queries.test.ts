import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { fakeApi } from "@/test/signed-in"

import { bringBackBlock, canReturnTo } from "./page-history-queries"

function version(number: number, partial: object = {}) {
  return fixture(componentSchemas.ObservationBlockVersion, {
    block_id: "b1",
    version: number,
    kind: "text",
    state: "live",
    body: { markdown: `Text ${number}` },
    ...partial,
  })
}

function block(markdown: string, state: "live" | "requested" = "live") {
  return fixture(componentSchemas.ObservationBlock, {
    id: "b1",
    state,
    body: { markdown },
  })
}

describe("bringing back a removed block", () => {
  it("names the removal and the newest content, over several pages", async () => {
    const restored = block("Text 2")
    const server = fakeApi({
      "GET /observations/o1/history": (request: { search: URLSearchParams }) =>
        request.search.get("cursor") === null
          ? {
              versions: [
                version(9, { block_id: "b2" }),
                version(4, { removed: true }),
              ],
              updated_at: "2026-12-04T12:00:00Z",
              next_cursor: "more",
            }
          : {
              versions: [version(2), version(1)],
              updated_at: "2026-12-04T12:00:00Z",
              next_cursor: null,
            },
      "POST /blocks/b1/restore": { block: restored },
    })
    await expect(bringBackBlock("o1", "b1")).resolves.toMatchObject({
      id: "b1",
    })
    expect(server.sent("POST", "/blocks/b1/restore")[0]?.body).toEqual({
      version: 4,
      to_version: 2,
    })
  })

  it("fails when the history does not hold the block", async () => {
    fakeApi({
      "GET /observations/o1/history": {
        versions: [version(1, { block_id: "b2" })],
        updated_at: "2026-12-04T12:00:00Z",
        next_cursor: null,
      },
    })
    await expect(bringBackBlock("o1", "b1")).rejects.toMatchObject({
      status: 404,
    })
  })
})

describe("the versions that a block can return to", () => {
  it.each([
    ["other text of a block on the page", version(1), block("Now"), true],
    ["the text that is on the page", version(1), block("Text 1"), false],
    [
      "a request for a block that was kept since",
      version(1, { state: "requested" }),
      block("Now"),
      false,
    ],
    ["the text of a removed block", version(1), undefined, true],
    ["the removal itself", version(1, { removed: true }), undefined, false],
  ])("decides on %s", (_, target, onPage, expected) => {
    expect(
      canReturnTo(target, onPage, version(5, { removed: onPage === undefined }))
    ).toBe(expected)
  })
})
