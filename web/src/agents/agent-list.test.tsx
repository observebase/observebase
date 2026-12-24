import { describe, expect, it } from "vitest"

import { agentColumns } from "./agent-list"

function shownIn(width: number): string[] {
  return agentColumns(new Map(), () => "", true, false)
    .filter(
      (column) => column.hideBelow === undefined || width >= column.hideBelow
    )
    .map((column) => column.id)
}

function fixedWidth(ids: string[]): number {
  return agentColumns(new Map(), () => "", true, false)
    .filter((column) => ids.includes(column.id))
    .reduce(
      (total, column) => total + (column.width ?? column.minWidth ?? 0),
      0
    )
}

describe("agentColumns", () => {
  it("keeps State beside a side panel and drops Owner, Last run and This month first", () => {
    const shown = shownIn(512)
    expect(shown).toEqual(["mark", "agent", "state", "actions"])
    expect(fixedWidth(shown)).toBeLessThanOrEqual(512)
  })

  it("adds Owner, then Last run, then This month as the grid widens", () => {
    expect(shownIn(620)).toEqual(["mark", "agent", "owner", "state", "actions"])
    expect(shownIn(760)).toEqual([
      "mark",
      "agent",
      "owner",
      "state",
      "last-run",
      "actions",
    ])
    expect(shownIn(984)).toEqual([
      "mark",
      "agent",
      "owner",
      "state",
      "last-run",
      "month",
      "actions",
    ])
  })
})
