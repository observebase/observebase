import { describe, expect, it } from "vitest"

import { statusChip } from "./status-chip-label"

const fine = { version: 3, latest: 3, status: "live", failing: 0 } as const

describe("statusChip", () => {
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
