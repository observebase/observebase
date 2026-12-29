import { isDataPanel, isPanelQuery } from "@/spec"

import type { EditablePanel } from "./draft"
import { maxQueryLength } from "./query-row"
import { maxContentLength } from "./query-rows"

function fits(text: string, limit: number): boolean {
  return Array.from(text).length <= limit
}

export function isComplete(panel: EditablePanel): boolean {
  if (panel.title !== undefined && panel.title.trim() === "") return false
  if (isDataPanel(panel)) {
    return panel.queries.every(
      (query) =>
        !isPanelQuery(query) ||
        (query.query.trim() !== "" && fits(query.query, maxQueryLength))
    )
  }
  return panel.type !== "text" || fits(panel.content, maxContentLength)
}

export function saveBlockedText({
  deleted,
  jsonBlocked,
  runBlocked,
}: {
  deleted: boolean
  jsonBlocked: boolean
  runBlocked: boolean
}): string | null {
  if (deleted)
    return "This dashboard was deleted, so this draft cannot be saved."
  if (jsonBlocked) return "Fix the JSON to save."
  if (runBlocked) return "Fix the query to save."
  return null
}
