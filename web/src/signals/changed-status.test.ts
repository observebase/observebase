import { describe, expect, it } from "vitest"

import { unavailableLines } from "./changed-status"

describe("unavailable sources", () => {
  it("name each source with its fixed sentence", () => {
    expect(
      unavailableLines(
        [
          {
            datasource: "loki",
            code: "busy",
            message: "The datasource is busy",
          },
          { datasource: "gone", code: "failed", message: "The read failed" },
        ],
        (uid) => (uid === "loki" ? "Loki" : uid)
      )
    ).toEqual(["Loki: The datasource is busy", "gone: The read failed"])
  })
})
