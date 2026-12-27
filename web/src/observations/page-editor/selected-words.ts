import { getTextBetween, getTextSerializersFromSchema } from "@tiptap/core"
import type { EditorState } from "@tiptap/pm/state"

import type { Anchor, Point } from "@/panels/anchors"

import type { AskedAbout } from "../asked-about"
import { blockTitle } from "../block-rows"
import type { Block } from "../queries"
import { sectionId } from "../section-id"
import { quoteOf, textAnchor } from "../text-quote"
import type { KeptPage } from "./kept-pages"
import { findRow, rowOfSelection } from "./page-commands"
import { isTextRow } from "./page-rows"

type SelectedWords = {
  rowId: string
  quote: string
  from: number
  to: number
}

export function selectedWords(state: EditorState): SelectedWords | null {
  const { $from, from, to, empty } = state.selection
  if (empty || $from.depth === 0) return null
  const row = $from.node(1)
  if (!isTextRow(row)) return null
  const end = Math.min(to, $from.end(1))
  const quote = quoteOf(
    getTextBetween(
      state.doc,
      { from, to: end },
      {
        blockSeparator: " ",
        textSerializers: getTextSerializersFromSchema(state.schema),
      }
    )
  )
  return quote === ""
    ? null
    : { rowId: String(row.attrs.id), quote, from, to: end }
}

function textSurfaceOf(blockId: string): HTMLElement | null {
  return (
    document
      .getElementById(sectionId(blockId))
      ?.querySelector<HTMLElement>("[data-canvas-surface]") ?? null
  )
}

type WordsOnBlock = {
  block: Block
  quote: string
  anchor: Anchor
  at: Point
}

export async function wordsOnBlock({
  session,
}: KeptPage): Promise<WordsOnBlock | null> {
  const words = selectedWords(session.editor.state)
  if (words === null) return null
  await session.flush()
  const block = session.blockOf(words.rowId)
  const surface = block === undefined ? null : textSurfaceOf(block.id)
  if (block === undefined || surface === null) return null
  const box = surface.getBoundingClientRect()
  const { state, view } = session.editor
  const end = Math.min(words.to, state.doc.content.size)
  const below = view.coordsAtPos(end)
  const start = view.coordsAtPos(Math.min(words.from, end))
  const at = { x: start.left - box.left, y: below.bottom - box.top }
  return {
    block,
    quote: words.quote,
    at,
    anchor: textAnchor(words.quote, at, {
      width: surface.offsetWidth,
      height: surface.offsetHeight,
    }),
  }
}

export async function askedAboutOf(page: KeptPage): Promise<AskedAbout | null> {
  const { session, hasCursor } = page
  const words = await wordsOnBlock(page)
  if (words !== null) {
    return {
      blockId: words.block.id,
      label: `"${words.quote}"`,
      anchor: words.anchor,
    }
  }
  const { state } = session.editor
  const rowId = hasCursor ? rowOfSelection(state) : null
  if (rowId === null || findRow(state.doc, rowId) === null) return null
  await session.flush()
  const block = session.blockOf(rowId)
  return block?.state === "live"
    ? { blockId: block.id, label: blockTitle(block) }
    : null
}
