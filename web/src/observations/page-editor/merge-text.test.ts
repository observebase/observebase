import { describe, expect, it } from "vitest"

import { mergedText } from "./merge-text"

const base = "One.\n\nTwo.\n\nThree."

describe("mergedText", () => {
  it.each([
    [
      "edits next to each other",
      "One a.\n\nTwo.\n\nThree.",
      "One.\n\nTwo b.\n\nThree.",
      "One a.\n\nTwo b.\n\nThree.",
    ],
    [
      "a removed and an added paragraph",
      "Two.\n\nThree.",
      "One.\n\nTwo.\n\nThree.\n\nFour.",
      "Two.\n\nThree.\n\nFour.",
    ],
    [
      "a list after a paragraph",
      "One.\n\nTwo.\n\nThree a.",
      "One.\n\n- x\n- y\n\nTwo.\n\nThree.",
      "One.\n\n- x\n- y\n\nTwo.\n\nThree a.",
    ],
  ])("keeps %s", (_, mine, theirs, merged) => {
    expect(mergedText(base, mine, theirs)).toBe(merged)
    expect(mergedText(base, theirs, mine)).toBe(merged)
  })

  it.each([
    [
      "the same paragraph",
      "One a.\n\nTwo.\n\nThree.",
      "One b.\n\nTwo.\n\nThree.",
    ],
    ["the same place", `${base}\n\nMine.`, `${base}\n\nTheirs.`],
    ["everything", "Two.\n\nThree.", "One."],
  ])("refuses changes to %s", (_, mine, theirs) => {
    expect(mergedText(base, mine, theirs)).toBeNull()
  })

  it("refuses when two lists would become one", () => {
    expect(mergedText("One.\n\nTwo.", "- a\n\nTwo.", "One.\n\n- b")).toBeNull()
  })
})
