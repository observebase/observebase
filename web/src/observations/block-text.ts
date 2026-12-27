import type { Block } from "./queries"

export function markdownIn(body: Block["body"]): string {
  return typeof body.markdown === "string" ? body.markdown : ""
}
