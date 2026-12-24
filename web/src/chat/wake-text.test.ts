import { describe, expect, it } from "vitest"

import { wakeSummary, wakeTrigger, wakeValue } from "./wake-text"

const id = "e899c861-f1af-42fd-ab7a-3e09daf737fc"

describe("wake text", () => {
  it("names an event and the title of what it happened to", () => {
    expect(
      wakeSummary(
        "event",
        `annotation.created on annotation "Deploy payment v2" ${id} of dashboard ${id}`
      )
    ).toBe('Annotation added: "Deploy payment v2"')
  })

  it("names only the event when its target has no title", () => {
    expect(wakeSummary("event", `annotation.created on annotation ${id}`)).toBe(
      "Annotation added"
    )
  })

  it("leaves a rule's or a schedule's summary and an unknown event as written", () => {
    expect(wakeSummary("rule", "5xx rate above 2% for 5 minutes")).toBe(
      "5xx rate above 2% for 5 minutes"
    )
    expect(wakeSummary("event", "made.up on thing 1")).toBe(
      "made.up on thing 1"
    )
  })

  it("labels an event trigger and shows its value only when it is a title", () => {
    expect(wakeTrigger("event", "annotation.created")).toBe("Annotation added")
    expect(wakeTrigger("rule", "error_rate above 2")).toBe("error_rate above 2")
    expect(wakeValue("event", '"Deploy payment v2"')).toBe(
      '"Deploy payment v2"'
    )
    expect(wakeValue("event", `annotation ${id}`)).toBe("")
    expect(wakeValue("rule", "5.2")).toBe("5.2")
  })
})
