import { describe, expect, it } from "vitest"

import {
  failingQueriesText,
  liveUpdatesText,
  statusChip,
} from "./status-chip-label"

const fine = { version: 3, latest: 3, status: "live", failing: 0 } as const

describe("statusChip", () => {
  it("names the version in words with a green dot when all is fine", () => {
    expect(statusChip(fine)).toEqual({
      mark: "live",
      text: "Version 3",
      short: "v3",
      older: false,
      tooltip: null,
      label: "Version 3. Live. Choose a version",
    })
  })

  it("turns the mark into the error icon and puts the words in the tooltip when queries fail", () => {
    const chip = statusChip({ ...fine, failing: 2 })
    expect(chip.mark).toBe("failing")
    expect(chip.text).toBe("Version 3")
    expect(chip.tooltip).toBe("2 queries failing")
    expect(chip.label).toBe("Version 3. 2 queries failing. Choose a version")
  })

  it.each([
    ["reconnecting", "Reconnecting"],
    ["connecting", "Connecting"],
  ] as const)("shows an amber dot and the word while %s", (status, word) => {
    const chip = statusChip({ ...fine, status })
    expect(chip.mark).toBe("waiting")
    expect(chip.text).toBe(word)
    expect(chip.short).toBe(word)
    expect(chip.tooltip).toBe(`${word} to live updates`)
    expect(chip.label).toBe(
      `Version 3. ${word} to live updates. Choose a version`
    )
  })

  it("lets failing queries win the mark and names both in the tooltip", () => {
    const chip = statusChip({ ...fine, status: "reconnecting", failing: 1 })
    expect(chip.mark).toBe("failing")
    expect(chip.text).toBe("Reconnecting")
    expect(chip.tooltip).toBe("1 query failing. Reconnecting to live updates")
  })

  it("marks an older version by its outline and names how far behind it is", () => {
    const chip = statusChip({ ...fine, version: 2 })
    expect(chip).toEqual({
      mark: "none",
      text: "Version 2 of 3",
      short: "v2 of 3",
      older: true,
      tooltip: null,
      label: "Version 2 of 3. Choose a version",
    })
  })

  it("keeps the older version's text while queries fail", () => {
    const chip = statusChip({ ...fine, version: 2, failing: 1 })
    expect(chip.mark).toBe("failing")
    expect(chip.text).toBe("Version 2 of 3")
    expect(chip.older).toBe(true)
  })
})

describe("the status words", () => {
  it("counts failing queries in the singular and plural", () => {
    expect(failingQueriesText(1)).toBe("1 query failing")
    expect(failingQueriesText(3)).toBe("3 queries failing")
  })

  it("names the live updates state", () => {
    expect(liveUpdatesText("live")).toBe("Live updates on")
    expect(liveUpdatesText("reconnecting")).toBe("Reconnecting to live updates")
  })
})
