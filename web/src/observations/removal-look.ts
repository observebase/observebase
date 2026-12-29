import type { Suggestion } from "./suggestion-queries"

export const removalClass =
  "data-[removal]:bg-diff-del data-[removal]:text-diff-del-foreground data-[removal]:line-through data-[removal]:outline-2 data-[removal]:outline-dashed data-[removal]:outline-diff-del-foreground"

export function isRemoval(suggestion: Suggestion | undefined): "" | undefined {
  return suggestion?.action === "remove" ? "" : undefined
}
