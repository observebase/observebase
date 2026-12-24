import { QuoteIcon } from "lucide-react"

import { plainText } from "@/search/plain-text"

import { blockSubject } from "./discussion-changes"
import type { Block } from "./queries"

const quoteLimit = 200

function quoteOf(block: Block): string {
  if (block.kind !== "text") return blockSubject(block)
  const { markdown } = block.body
  const text = plainText(typeof markdown === "string" ? markdown : "")
    .replace(/\s+/g, " ")
    .trim()
  return Array.from(text).length <= quoteLimit
    ? text
    : `${Array.from(text).slice(0, quoteLimit).join("")}...`
}

export function BlockQuote({ block }: { block: Block }) {
  return (
    <blockquote
      aria-label="The block this thread is on"
      className="mb-2 flex gap-2 rounded-card bg-muted px-2.5 py-2 text-13"
    >
      <QuoteIcon
        aria-hidden="true"
        className="mt-0.5 size-3.5 flex-none text-muted-foreground"
      />
      <span className="min-w-0 wrap-anywhere">{quoteOf(block)}</span>
    </blockquote>
  )
}
