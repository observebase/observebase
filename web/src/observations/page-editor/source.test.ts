import { expect, it } from "vitest"

import { constructSamples, realSamples } from "./samples"
import { splitText, writeNodes } from "./source"

function lockedPieces(markdown: string): string[] {
  return splitText(markdown).pieces.flatMap(({ node, source }) =>
    node === null ? [source] : []
  )
}

function rewritten(markdown: string): string {
  return splitText(markdown)
    .pieces.map(({ node, source, gap }) =>
      node === null ? source : gap + writeNodes([node])
    )
    .join("")
}

it("lets a person type in every text that the product writes", () => {
  expect(
    realSamples.filter(({ markdown }) => lockedPieces(markdown).length > 0)
  ).toEqual([])
})

it("locks only what it cannot write back", () => {
  expect(
    constructSamples
      .filter(({ markdown }) => lockedPieces(markdown).length > 0)
      .map(({ name }) => name)
  ).toEqual([
    "mixed task list",
    "reference link",
    "footnote",
    "image",
    "image in text",
    "entities",
    "inline html",
    "html line break",
    "html block",
    "details block",
    "html comment",
  ])
})

it.each([
  ["items apart", "- one\n\n- two"],
  ["numbered items apart", "1. one\n\n2. two\n\n3. three"],
  [
    "code under an item",
    "1. Run this:\n\n   ```sh\n   ls\n\n   pwd\n   ```\n\n2. Read it.",
  ],
  ["a list under an item", "- one\n\n  - inside\n  - too\n\n- two"],
  ["a numbered list from three", "3. three\n4. four"],
  ["bullets under a number", "1. one\n   - a\n   - b\n2. two"],
  ["a tight list with a paragraph", "- one\n\n  more\n- two"],
])("writes a list back with its blank lines: %s", (_name, markdown) => {
  expect(lockedPieces(markdown)).toEqual([])
  expect(rewritten(markdown)).toBe(markdown)
})

it("writes a fence that is longer than the fences inside the code", () => {
  const markdown = "````md\n```\nx\n```\n````"
  expect(lockedPieces(markdown)).toEqual([])
  expect(rewritten(markdown)).toBe(markdown)
})

it("locks a list that would join the list above it", () => {
  expect(lockedPieces("- one\n\n* two")).toEqual(["* two"])
})
