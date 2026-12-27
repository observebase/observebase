import { ApiError, problemText } from "@/api/errors"

import { blockTitle } from "./block-rows"
import type { Block } from "./queries"

function isLivePanel(block: Block): boolean {
  return block.kind === "panel" && block.state === "live"
}

export function makeDashboardProblem(
  error: unknown,
  blocks: readonly Block[]
): string {
  const issue = error instanceof ApiError ? error.issues[0] : undefined
  if (issue === undefined) return problemText(error)
  const index = /^\/panels\/(\d+)(?:\/|$)/.exec(issue.path)?.[1]
  const block =
    index === undefined ? undefined : blocks.filter(isLivePanel)[Number(index)]
  return block === undefined
    ? issue.message
    : `The panel "${blockTitle(block)}" cannot go on a dashboard: ${issue.message}`
}
