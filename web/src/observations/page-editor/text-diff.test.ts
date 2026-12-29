import { DOMSerializer } from "@tiptap/pm/model"
import { describe, expect, it } from "vitest"

import { textDiff, textDiffSchema } from "./text-diff"

function shown(before: string, after: string): string[] {
  return textDiff(before, after).map((part) => {
    if (part.kind !== "changed") return `${part.kind}: ${part.markdown.trim()}`
    const host = document.createElement("div")
    host.append(
      DOMSerializer.fromSchema(textDiffSchema).serializeNode(part.piece)
    )
    return host.innerHTML
  })
}

describe("textDiff", () => {
  it("marks the words that changed and keeps the rest of the page", () => {
    expect(
      shown(
        "# Cause\n\nErrors rose at noon.",
        "# Cause\n\nErrors fell at noon."
      )
    ).toEqual([
      "same: # Cause",
      "<p>Errors <del>rose</del><ins>fell</ins> at noon.</p>",
    ])
  })

  it("still marks the words of a line after a line that was rewritten", () => {
    expect(
      shown(
        "# Cause\n\nErrors rose.",
        "# Timeline\n\nErrors rose. It was slow."
      )
    ).toEqual([
      "removed: # Cause",
      "added: # Timeline",
      "<p>Errors rose.<ins> It was slow.</ins></p>",
    ])
  })

  it("keeps bold and links inside a changed line", () => {
    const [line = ""] = shown(
      "Errors **rose** at noon today.",
      "Errors **rose** at one today."
    )
    expect(line).toContain("<strong>rose</strong>")
    expect(line).toContain("<del>noon</del><ins>one</ins>")
  })

  it("marks the items of a list one by one", () => {
    const [list = ""] = shown("- one\n- two", "- one\n- two\n- three")
    expect(list.match(/<ins>/g)).toHaveLength(1)
    expect(list).toContain("<ins>three</ins>")
  })

  it("shows a line with little in common as removed and added", () => {
    expect(shown("Cache was cold.", "The gateway timed out.")).toEqual([
      "removed: Cache was cold.",
      "added: The gateway timed out.",
    ])
  })

  it("shows changed code as a whole", () => {
    expect(shown("```\na = 1\n```", "```\na = 2\n```")).toEqual([
      "removed: ```\na = 1\n```",
      "added: ```\na = 2\n```",
    ])
  })

  it("shows a piece that the editor cannot format as a whole", () => {
    expect(shown("<details>Old</details>", "<details>New</details>")).toEqual([
      "removed: <details>Old</details>",
      "added: <details>New</details>",
    ])
  })
})
