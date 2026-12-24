import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"

import { activitySections } from "./activity-sections"

describe("activitySections", () => {
  it("lists the chosen kinds first and the rest under their object", () => {
    const sections = activitySections(["annotation.created", "run.failed"], "")
    expect(sections[0]).toEqual({
      key: "chosen",
      label: "Chosen",
      types: ["annotation.created", "run.failed"],
    })
    expect(sections[1]).toMatchObject({
      key: "dashboard",
      label: "Dashboards",
    })
    const annotations = sections.find((section) => section.key === "annotation")
    expect(annotations?.label).toBe("Annotations")
    expect(annotations?.types).toEqual([
      "annotation.updated",
      "annotation.deleted",
    ])
  })

  it("offers every kind a trigger can read and no other", () => {
    expect(
      activitySections([], "")
        .flatMap((section) => section.types)
        .toSorted()
    ).toEqual(componentSchemas.WakingActivityType.options.toSorted())
  })

  it("has no chosen section when nothing is chosen", () => {
    expect(activitySections([], "")[0]?.key).toBe("dashboard")
  })

  it("narrows by label, kind or object name, ignoring case", () => {
    expect(activitySections([], "  ANNOTATION add")).toEqual([
      {
        key: "annotation",
        label: "Annotations",
        types: ["annotation.created"],
      },
    ])
    expect(activitySections([], "run.fail")).toEqual([
      { key: "run", label: "Agent runs", types: ["run.failed"] },
    ])
    expect(
      activitySections([], "comment threads").flatMap(
        (section) => section.types
      )
    ).toEqual([
      "thread.opened",
      "thread.replied",
      "thread.edited",
      "thread.deleted",
      "thread.resolved",
      "thread.reopened",
      "thread.mentioned",
    ])
    expect(activitySections([], "webhooks")).toEqual([])
  })

  it("keeps a chosen kind in the chosen section only while it matches", () => {
    expect(activitySections(["annotation.created"], "run failed")).toEqual([
      { key: "run", label: "Agent runs", types: ["run.failed"] },
    ])
    expect(
      activitySections(["annotation.created"], "annotation added")
    ).toEqual([
      { key: "chosen", label: "Chosen", types: ["annotation.created"] },
    ])
  })

  it("is empty when nothing matches", () => {
    expect(activitySections([], "nothing like this")).toEqual([])
  })
})
