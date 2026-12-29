import type { Node } from "@tiptap/pm/model"

function letterCount(text: string): number {
  return text.replace(/\s/g, "").length
}

export function lettersBeforePoint(
  root: Element,
  x: number,
  y: number
): number | null {
  if (!("caretPositionFromPoint" in document)) return null
  const caret = document.caretPositionFromPoint(x, y)
  if (caret === null || !root.contains(caret.offsetNode)) return null
  const before = document.createRange()
  before.setStart(root, 0)
  before.setEnd(caret.offsetNode, caret.offset)
  return letterCount(before.toString())
}

export function positionAfterLetters(doc: Node, letters: number): number {
  let left = letters
  let position = doc.content.size
  let isFound = false
  doc.descendants((node, pos) => {
    if (isFound || !node.isText) return !isFound
    const text = node.text ?? ""
    const inNode = letterCount(text)
    if (inNode < left) {
      left -= inNode
      return false
    }
    let at = 0
    for (; left > 0; at += 1) left -= letterCount(text.charAt(at))
    position = pos + at
    isFound = true
    return false
  })
  return position
}
