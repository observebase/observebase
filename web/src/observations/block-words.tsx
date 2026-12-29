import { lazy, Suspense } from "react"

import { AnswerMarkdown } from "@/answers/answer-markdown"
import { guardLoad } from "@/panels/renderer-load"

import { markdownIn } from "./block-text"
import type { Suggestion } from "./suggestion-queries"

const ChangedText = lazy(guardLoad(() => import("./page-editor/changed-text")))

export function BlockWords({
  markdown,
  agent,
  suggestion,
}: {
  markdown: string
  agent: boolean
  suggestion: Suggestion | undefined
}) {
  const words = <AnswerMarkdown markdown={markdown} agent={agent} />
  if (suggestion === undefined || suggestion.body === null) return words
  return (
    <Suspense fallback={words}>
      <div data-suggestion={suggestion.id}>
        <ChangedText
          before={markdown}
          after={markdownIn(suggestion.body)}
          agent={agent || suggestion.agent_text}
        />
      </div>
    </Suspense>
  )
}
