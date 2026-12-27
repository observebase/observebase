import type { Node } from "@tiptap/pm/model"

import { clippedTitle } from "../block-rows"

export function textRowTitle(row: Node): string {
  const line = row.children
    .map((piece) =>
      piece.type.name === "rawMarkdown" ? "" : piece.textContent.trim()
    )
    .find((text) => text !== "")
  return line === undefined ? "Text" : clippedTitle(line)
}
