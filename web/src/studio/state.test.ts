import { describe, expect, it } from "vitest"

import { budgetText, monthText } from "./state"

describe("an agent's limits in words", () => {
  it.each([
    [1.5, 40, "$1.50 a run, $40.00 a month"],
    [null, 50, "No limit per run, $50.00 a month"],
    [2, null, "$2.00 a run, no limit per month"],
    [null, null, "No limit per run, no limit per month"],
  ])("words %s a run and %s a month", (run, month, text) => {
    expect(budgetText(run, month)).toBe(text)
  })

  it("words the month's spend with and without a budget", () => {
    expect(monthText(4, 50)).toBe("$4.00 of $50.00")
    expect(monthText(4, null)).toBe("$4.00 this month, no limit")
  })
})
