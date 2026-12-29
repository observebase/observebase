import { useId, useState } from "react"
import { CheckIcon, Undo2Icon, XIcon } from "lucide-react"

import { AnswerMarkdown } from "@/answers/answer-markdown"
import { Button } from "@/components/ui/button"

import { BlockBody } from "../block-list"
import { blockTitle } from "../block-rows"
import { markdownIn } from "../block-text"
import type { Block } from "../queries"
import {
  decisionProblem,
  useDecideSuggestion,
  type Decision,
  type Suggestion,
} from "../suggestion-queries"
import { changeWords } from "./change-words"
import { useMarginHost } from "./margin-context"
import { NoteByline } from "./note-byline"

const noHeaders = new Map()

const outOfDateText =
  "This is out of date, because the block changed after it was suggested. It cannot be accepted."

const buttons = {
  accept: { label: "Accept", icon: CheckIcon, variant: "default" },
  reject: { label: "Reject", icon: XIcon, variant: "outline" },
  withdraw: { label: "Withdraw", icon: Undo2Icon, variant: "outline" },
} as const

const order: readonly Decision[] = ["accept", "reject", "withdraw"]

function SuggestedBody({
  suggestion,
  block,
}: {
  suggestion: Suggestion
  block: Block
}) {
  const [isOpen, setIsOpen] = useState(false)
  const id = useId()
  const isText = block.kind === "text"
  const { body } = suggestion
  if (body === null || (isText && !suggestion.out_of_date)) return null
  const what = isText ? "suggested text" : "suggested panel"
  return (
    <>
      <Button
        variant="ghost"
        size="xs"
        className="-ml-2 self-start"
        aria-expanded={isOpen}
        aria-controls={isOpen ? id : undefined}
        onClick={() => setIsOpen(!isOpen)}
      >
        {isOpen ? `Hide the ${what}` : `Show the ${what}`}
      </Button>
      {isOpen ? (
        <div id={id} className="min-w-0 rounded-control border p-2 text-13">
          {isText ? (
            <AnswerMarkdown
              markdown={markdownIn(body)}
              agent={suggestion.agent_text}
            />
          ) : (
            <BlockBody
              block={{ ...block, body, width: "full" }}
              blocks={[]}
              headers={noHeaders}
              onCanvas={false}
            />
          )}
        </div>
      ) : null}
    </>
  )
}

export function SuggestedChange({
  suggestion,
  block,
}: {
  suggestion: Suggestion
  block: Block
}) {
  const { mayChangePage, beforeWrite, onReturn, onOpenThread } = useMarginHost()
  const decide = useDecideSuggestion(suggestion)
  const { action, out_of_date: isOld, thread_id: threadId } = suggestion
  const title = blockTitle(block)
  const allowed = order.filter(
    (each) =>
      suggestion.allowed_actions.includes(each) &&
      !(each === "withdraw" && suggestion.allowed_actions.includes("reject"))
  )
  const shown = allowed.filter((each) => each !== "accept" || mayChangePage)

  async function press(decision: Decision) {
    if (decide.isPending) return
    if (decision === "accept") await beforeWrite()
    decide.mutate(decision, { onSuccess: () => onReturn(block.id) })
  }

  return (
    <div className="flex flex-col gap-2">
      <NoteByline actor={suggestion.author} at={suggestion.created_at}>
        <span className="block wrap-anywhere text-muted-foreground">
          {action === "remove"
            ? `suggests removing ${title}`
            : `suggests a change to ${title}`}
        </span>
      </NoteByline>
      {block.kind === "text" && suggestion.body !== null && !isOld ? (
        <p className="sr-only">
          {changeWords(markdownIn(block.body), markdownIn(suggestion.body))}
        </p>
      ) : null}
      {isOld ? (
        <p className="text-xs text-muted-foreground">{outOfDateText}</p>
      ) : null}
      <SuggestedBody suggestion={suggestion} block={block} />
      {allowed.includes("accept") && !mayChangePage ? (
        <p className="text-xs text-muted-foreground">
          Switch to Editing to accept it.
        </p>
      ) : null}
      {decide.error === null ? null : (
        <p role="alert" className="text-xs text-destructive">
          {decisionProblem(decide.error)}
        </p>
      )}
      {shown.length === 0 ? null : (
        <div className="flex flex-wrap gap-2">
          {shown.map((decision) => {
            const { label, icon: Icon, variant } = buttons[decision]
            return (
              <Button
                key={decision}
                size="sm"
                variant={variant}
                aria-disabled={decide.isPending || undefined}
                aria-busy={
                  decide.isPending && decide.variables === decision
                    ? true
                    : undefined
                }
                onClick={() => void press(decision)}
              >
                <Icon aria-hidden="true" />
                {label}
              </Button>
            )
          })}
        </div>
      )}
      {threadId === null ? null : (
        <Button
          variant="ghost"
          size="xs"
          className="-ml-2 self-start"
          onClick={() => onOpenThread(threadId)}
        >
          Open the thread
        </Button>
      )}
    </div>
  )
}
