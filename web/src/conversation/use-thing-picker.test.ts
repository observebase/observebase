import { describe, expect, it } from "vitest"

import { rankThings } from "./thing-sources"
import type { Thing } from "./tokens"
import { thingPickerKey, type ThingPickerKey } from "./use-thing-picker"

describe("thingPickerKey", () => {
  const typed = { shift: false, composing: false, count: 2 }

  it.each<[string, Partial<typeof typed>, ThingPickerKey]>([
    ["ArrowDown", {}, "move-down"],
    ["ArrowUp", {}, "move-up"],
    ["ArrowDown", { count: 0 }, "pass"],
    ["Enter", {}, "pick"],
    ["Tab", {}, "pick"],
    ["Tab", { shift: true }, "pass"],
    ["Enter", { shift: true }, "pass"],
    ["Enter", { composing: true }, "pass"],
    ["Enter", { count: 0 }, "pass"],
    ["Escape", { count: 0 }, "close"],
    ["a", {}, "pass"],
  ])("reads %s with %o as %s", (key, patch, step) => {
    expect(thingPickerKey({ ...typed, ...patch, key })).toBe(step)
  })
})

describe("rankThings", () => {
  const thing = (kind: Thing["kind"], name: string, id = name): Thing => ({
    kind,
    id,
    name,
    detail: "",
  })

  it("orders by kind, then names that start with the term, and drops repeats", () => {
    expect(
      rankThings(
        [
          thing("datasource", "Checkout DB"),
          thing("dashboard", "All checkout"),
          thing("dashboard", "Checkout"),
          thing("service", "checkout"),
          thing("service", "checkout"),
          thing("panel", "Errors"),
        ],
        "check"
      ).map((found) => `${found.kind}:${found.name}`)
    ).toEqual([
      "service:checkout",
      "dashboard:Checkout",
      "dashboard:All checkout",
      "datasource:Checkout DB",
    ])
  })

  it("shows at most eight", () => {
    const many = Array.from({ length: 12 }, (_, index) =>
      thing("panel", `Panel ${index}`)
    )
    expect(rankThings(many, "")).toHaveLength(8)
  })
})
