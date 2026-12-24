import { describe, expect, it } from "vitest"

import {
  shortcutGroups,
  shortcutPlace,
  type ShortcutPlace,
} from "./shortcut-groups"

const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0)"

function descriptions(place: ShortcutPlace) {
  return shortcutGroups(mac, place).map((group) => [
    group.title,
    group.rows.map((row) => row.description),
  ])
}

describe("shortcutGroups", () => {
  it("lists only the keys that work everywhere on any other page", () => {
    const [only, ...rest] = descriptions("other")
    expect(rest).toEqual([])
    expect(only?.[0]).toBeNull()
    expect(only?.[1]).toEqual([
      "Open or close the Inbox",
      "Show keyboard shortcuts",
      "Open the command palette",
      "Collapse or expand the sidebar",
    ])
  })

  it("adds the dashboard keys under their own heading on a dashboard", () => {
    const groups = descriptions("dashboard")
    expect(groups.map(([title]) => title)).toEqual([
      "Everywhere",
      "On a dashboard",
    ])
    expect(groups[1]?.[1]).toContain("Edit the panel under the pointer")
    expect(groups[1]?.[1]).toContain("Change how chart hover is shared")
    expect(groups[1]?.[1]).not.toContain("Show keyboard shortcuts")
    expect(groups[0]?.[1]).not.toContain("Collapse or expand the sidebar")
  })

  it.each([
    ["logs", "On the logs page", "Open the line"],
    ["traces", "In the trace search", "Open the trace"],
    ["trace", "On a trace", "Move to the next or previous span"],
  ] as const)("adds the keys of %s", (place, title, key) => {
    const groups = descriptions(place)
    expect(groups.map(([name]) => name)).toEqual(["Everywhere", title])
    expect(groups[0]?.[1]).toContain("Collapse or expand the sidebar")
    expect(groups[1]?.[1]).toContain(key)
  })

  it.each([
    ["/_authed/d/$dashboardId/{-$slug}", "dashboard"],
    ["/_authed/_shell/logs/$datasourceUid", "logs"],
    ["/_authed/_shell/logs/", "other"],
    ["/_authed/_shell/traces/$datasourceUid", "traces"],
    ["/_authed/_shell/t/$traceId", "trace"],
    ["/_authed/_shell/", "other"],
  ])("names the page of %s as %s", (routeId, place) => {
    expect(shortcutPlace(["__root__", "/_authed", routeId])).toBe(place)
  })
})
