import { useId, useState } from "react"
import { ChevronDownIcon, ChevronRightIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { AnswerMarkdown } from "@/answers/answer-markdown"

import { markdownIn } from "./block-text"
import { foldAnswer } from "./blocks/answer-fold"
import { BlockWords } from "./block-words"
import type { Block } from "./queries"
import { useSuggesting } from "./suggesting"
import { TextCanvas } from "./text-canvas"

function FoldedAnswer({
  opening,
  rest,
  agent,
}: {
  opening: string
  rest: string
  agent: boolean
}) {
  const restId = useId()
  const [open, setOpen] = useState(false)
  const Chevron = open ? ChevronDownIcon : ChevronRightIcon
  return (
    <>
      <AnswerMarkdown markdown={opening} agent={agent} />
      <Button
        variant="ghost"
        size="sm"
        className="mt-1"
        aria-expanded={open}
        aria-controls={open ? restId : undefined}
        onClick={() => setOpen(!open)}
      >
        <Chevron aria-hidden="true" />
        The rest of the answer
      </Button>
      {open ? (
        <div id={restId} className="mt-1">
          <AnswerMarkdown markdown={rest} agent={agent} />
        </div>
      ) : null}
    </>
  )
}

function Answer({ block }: { block: Block }) {
  const markdown = markdownIn(block.body)
  const agent = block.agent_text
  const suggestion = useSuggesting().shown.get(block.id)
  if (suggestion !== undefined) {
    return (
      <BlockWords markdown={markdown} agent={agent} suggestion={suggestion} />
    )
  }
  const fold = block.run_id === null ? null : foldAnswer(markdown)
  if (fold === null) return <AnswerMarkdown markdown={markdown} agent={agent} />
  return <FoldedAnswer opening={fold.opening} rest={fold.rest} agent={agent} />
}

export function TextBlock({
  block,
  onCanvas = false,
}: {
  block: Block
  onCanvas?: boolean
}) {
  return onCanvas ? (
    <TextCanvas block={block} markdown={markdownIn(block.body)} />
  ) : (
    <Answer block={block} />
  )
}
