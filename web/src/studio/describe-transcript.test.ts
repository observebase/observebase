import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { backtestLine, replyText } from "./describe-transcript"
import type { CustomAgentDraft } from "./queries"

const week = 7 * 24 * 3600

function replayed(
  wakes: number,
  spend: number | null,
  upper: number | null = 0.5
) {
  return {
    trigger_index: 0,
    problem: null,
    backtest: fixture(componentSchemas.CustomAgentTriggerBacktest, {
      would_wake: wakes,
      estimated_spend_usd: spend,
      upper_bound_spend_usd: upper,
    }),
  }
}

function draft(patch: Partial<CustomAgentDraft> = {}): CustomAgentDraft {
  return fixture(componentSchemas.CustomAgentDraft, {
    number: 1,
    name: "Checkout watcher",
    changed: [],
    ...patch,
  })
}

describe("what Observer says of a backtest", () => {
  it("adds the wakes and the spend over the window", () => {
    const backtests = [replayed(3, 1.2), replayed(1, 0.2)]
    expect(backtestLine(draft({ window_seconds: week, backtests }))).toBe(
      "In the last 7 days it would have woken 4 times, for about $1.40."
    )
  })

  it("names no spend when a run has no cost limit and no past runs", () => {
    const backtests = [replayed(3, null, null), replayed(1, 0.2)]
    expect(backtestLine(draft({ window_seconds: week, backtests }))).toBe(
      "In the last 7 days it would have woken 4 times."
    )
  })

  it("counts one wake in the singular and a short window in hours", () => {
    expect(
      backtestLine(
        draft({ window_seconds: 6 * 3600, backtests: [replayed(1, 0.18)] })
      )
    ).toBe("In the last 6 hours it would have woken 1 time, for about $0.18.")
  })

  it("names a window under an hour in minutes and from 48 hours in days", () => {
    expect(
      backtestLine(
        draft({ window_seconds: 20 * 60, backtests: [replayed(1, 0.1)] })
      )
    ).toBe(
      "In the last 20 minutes it would have woken 1 time, for about $0.10."
    )
    expect(
      backtestLine(
        draft({ window_seconds: 48 * 3600, backtests: [replayed(1, 0.1)] })
      )
    ).toBe("In the last 2 days it would have woken 1 time, for about $0.10.")
    expect(
      backtestLine(
        draft({ window_seconds: 47 * 3600, backtests: [replayed(1, 0.1)] })
      )
    ).toBe("In the last 47 hours it would have woken 1 time, for about $0.10.")
  })

  it("gives an upper bound when a wake has no estimate", () => {
    expect(
      backtestLine(
        draft({
          window_seconds: week,
          backtests: [replayed(2, null, 0.75), replayed(1, 0.2, 0.3)],
        })
      )
    ).toBe("In the last 7 days it would have woken 3 times, for up to $1.05.")
  })

  it("says it would not have woken when nothing matched", () => {
    expect(
      backtestLine(draft({ window_seconds: week, backtests: [replayed(0, 0)] }))
    ).toBe("In the last 7 days it would not have woken.")
  })

  it("says nothing without a replayed trigger or a window", () => {
    const failed = { trigger_index: 0, backtest: null, problem: "No data" }
    expect(backtestLine(draft())).toBe("")
    expect(backtestLine(draft({ backtests: [replayed(1, 0.1)] }))).toBe("")
    expect(backtestLine(draft({ window_seconds: week }))).toBe("")
    expect(
      backtestLine(draft({ window_seconds: week, backtests: [failed] }))
    ).toBe("")
  })
})

describe("what Observer says of a draft", () => {
  const withBacktest = draft({
    window_seconds: week,
    backtests: [replayed(4, 1.4)],
  })

  it("states the backtest in the first reply only", () => {
    expect(replyText(withBacktest, true)).toBe(
      "Drafted Checkout watcher. In the last 7 days it would have woken 4 times, for about $1.40."
    )
    expect(replyText({ ...withBacktest, number: 2 }, false)).toBe(
      "Made draft 2."
    )
  })

  it("puts what changed before the backtest", () => {
    expect(replyText({ ...withBacktest, changed: ["triggers"] }, true)).toBe(
      "Drafted Checkout watcher. Changed: triggers. In the last 7 days it would have woken 4 times, for about $1.40."
    )
  })

  it("keeps the old reply when the draft has no backtest", () => {
    expect(replyText(draft(), true)).toBe("Drafted Checkout watcher.")
  })
})
