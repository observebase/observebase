import type { ReactNode } from "react"
import { useInfiniteQuery } from "@tanstack/react-query"

import { AnswerMarkdown } from "@/answers/answer-markdown"
import { Button } from "@/components/ui/button"

import { pageHistoryQuery } from "../page-history-queries"
import type { Block } from "../queries"
import { markdownOf } from "./page-rows"
import { usePageScreen } from "./page-screen"
import type { RowProblem } from "./page-session"

function Notice({ rowId, children }: { rowId: string; children: ReactNode }) {
  return (
    <div
      contentEditable={false}
      data-row-chrome=""
      data-row-problem={rowId}
      role="group"
      aria-label="This text is not saved"
      className="mt-2 flex flex-col gap-2 rounded-card border border-destructive p-3 text-13 select-text"
    >
      {children}
    </div>
  )
}

function useLastAuthor(rowId: string): string {
  const { observation, page } = usePageScreen()
  const history = useInfiniteQuery({
    ...pageHistoryQuery(observation.id),
    refetchOnMount: "always",
  })
  const blockId = page.session.blockOf(rowId)?.id
  return (
    history.data?.pages
      .flatMap(({ versions }) => versions)
      .find((version) => version.block_id === blockId)?.author.label ??
    "Someone"
  )
}

function Conflict({ rowId, theirs }: { rowId: string; theirs: Block | null }) {
  const { session } = usePageScreen().page
  const who = useLastAuthor(rowId)
  const change =
    theirs === null ? "removed this text from the page" : "changed this text"
  return (
    <Notice rowId={rowId}>
      <p role="alert">
        {`${who} ${change} while you were editing it. Your text is above, and it is not saved.`}
      </p>
      {theirs === null ? null : (
        <div className="rounded-control bg-muted p-2">
          <p className="mb-1 text-xs text-muted-foreground">
            The text now on the page
          </p>
          <AnswerMarkdown
            markdown={markdownOf(theirs)}
            agent={theirs.agent_text}
          />
        </div>
      )}
      <div className="flex gap-2">
        <Button size="sm" onClick={() => session.keepMine(rowId)}>
          Keep mine
        </Button>
        <Button
          variant="outline"
          size="sm"
          onClick={() => session.useTheirs(rowId)}
        >
          {theirs === null ? "Remove mine too" : "Use theirs"}
        </Button>
      </div>
    </Notice>
  )
}

export function RowProblemNotice({
  rowId,
  problem,
}: {
  rowId: string
  problem: RowProblem
}) {
  if (problem.kind === "conflict") {
    return <Conflict rowId={rowId} theirs={problem.theirs} />
  }
  return (
    <Notice rowId={rowId}>
      <p role="alert" className="text-destructive">
        This text is not saved. {problem.text}
      </p>
    </Notice>
  )
}
