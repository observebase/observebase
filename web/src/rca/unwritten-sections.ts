import { blockTitle } from "@/observations/block-rows"
import type { Block } from "@/observations/queries"

const headingThenPrompt = /^#+ [^\n]+\n+_[^\n]+_\s*$/

export function unwrittenSections(blocks: readonly Block[]): string[] {
  return blocks
    .filter(
      ({ kind, body }) =>
        kind === "text" &&
        typeof body.markdown === "string" &&
        headingThenPrompt.test(body.markdown)
    )
    .map(blockTitle)
}
