import { describe, expect, it } from "vitest"

import shared from "../../../internal/cronspec/testdata/words.json"

import { cronProblem, cronWords } from "./cron"

describe("cronWords", () => {
  it.each(shared)("reads $cron as the server does", ({ cron, words }) => {
    expect(cronProblem(cron)).toBeNull()
    expect(cronWords(cron, "Asia/Kolkata")).toBe(
      `${words.charAt(0).toUpperCase()}${words.slice(1)} (Asia/Kolkata)`
    )
  })
})

describe("cronProblem", () => {
  it.each([
    ["", "Give a cron expression, such as 0 9 * * *."],
    ["@every 5m", "Use @hourly, @daily, @weekly or @monthly, or five fields."],
    [
      "TZ=UTC 0 9 * * *",
      "Pick the time zone below, not inside the expression.",
    ],
    [
      "0 0 9 * * *",
      "Use five fields: minute, hour, day of month, month and day of week.",
    ],
    ["60 * * * *", "This is not a valid cron expression."],
    ["0 9 * * 5-1", "This is not a valid cron expression."],
    ["0 9 * * someday", "This is not a valid cron expression."],
    ["*/0 * * * *", "This is not a valid cron expression."],
    ["0 9 0 * *", "This is not a valid cron expression."],
    ["0,,5 * * * *", "This is not a valid cron expression."],
  ])("explains %s", (text, problem) => {
    expect(cronProblem(text)).toBe(problem)
  })

  it.each([" 5/15  9-17 * JAN-mar mon,3 ", "0 9 1-10/2 * *", "@daily"])(
    "takes %s",
    (text) => {
      expect(cronProblem(text)).toBeNull()
    }
  )
})
