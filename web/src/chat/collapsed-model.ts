type CollapsibleTurn = {
  status: "queued" | "running" | "succeeded" | "failed"
  result_kind: string | null
}

export function collapsesTurn(
  turn: CollapsibleTurn,
  where: {
    behind: number
    earlierOnLoad: boolean
    opened: boolean
    expanded: boolean
  }
): boolean {
  if (where.behind === 0 || where.opened || where.expanded) return false
  if (!where.earlierOnLoad && where.behind < 2) return false
  return turn.status === "succeeded" && turn.result_kind !== "proposal"
}

function counted(count: number, one: string, many: string): string {
  return `${count} ${count === 1 ? one : many}`
}

export function collapsedMetaText(parts: {
  steps?: number | undefined
  took?: string | undefined
  claims?: number | undefined
}): string {
  return [
    parts.steps === undefined
      ? undefined
      : counted(parts.steps, "step", "steps"),
    parts.took,
    parts.claims === undefined || parts.claims === 0
      ? undefined
      : counted(parts.claims, "claim", "claims"),
  ]
    .filter((item) => item !== undefined)
    .join(" · ")
}
