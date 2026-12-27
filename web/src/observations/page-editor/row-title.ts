import type { Node } from "@tiptap/pm/model"

import { clippedTitle } from "../block-rows"

function pieceText(piece: Node): string {
  switch (piece.type.name) {
    case "rawMarkdown":
      return ""
    case "table":
      return piece
        .child(0)
        .children.map((cell) => cell.textContent.trim())
        .join(", ")
    default:
      return piece.textContent.trim()
  }
}

export function textRowTitle(row: Node): string {
  const line = row.children.map(pieceText).find((text) => text !== "")
  return line === undefined ? "Text" : clippedTitle(line)
}
