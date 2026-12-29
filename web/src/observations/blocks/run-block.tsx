import { useId, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { ChevronDownIcon, ChevronRightIcon } from "lucide-react"

import { ApiError } from "@/api/errors"
import { answerQuery, type Answer } from "@/answers/queries"
import { placeInRecord } from "@/chat/answer-place"
import { RecordedAnswer } from "@/chat/recorded-answer"
import { AuthorMark } from "@/components/author-mark"
import { Button } from "@/components/ui/button"
import { StepTimeline } from "@/chat/step-timeline"
import { showsWorkingRow } from "@/chat/turn-model"
import { TurnFailure } from "@/chat/turn-failure"
import { RunLink } from "@/conversation/run-answer"
import { customAgentMark, observebaseAgentMark } from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import type { Block } from "@/observations/queries"
import {
  isTerminal,
  useObservebaseRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { CancelRequestButton } from "@/observebase/request-actions"
import { useRunEvents } from "@/observebase/use-run-events"

import { citeLabel } from "../block-rows"
import { runBlockBody } from "./block-data"

const unavailableText = "This run is no longer available."
const clearOfBlockToolbar = "pr-8"

type Props = {
  block: Block
  blocks: readonly Block[]
  onCite: (blockId: string) => void
}

function runHeading(name: string, state: ObservebaseRequest["state"]): string {
  switch (state) {
    case "succeeded":
      return `${name} finished`
    case "canceled":
      return `${name} stopped`
    case "failed":
      return `${name} could not finish`
    default:
      return `${name} is working`
  }
}

export function isQuietRun(
  folds: boolean,
  cites: readonly string[],
  answer: Pick<Answer, "no_incident"> | undefined
): boolean {
  return folds && cites.length === 0 && answer?.no_incident === true
}

export function quietRunText(
  answer: Pick<Answer, "title"> | undefined
): string {
  const title = answer?.title.trim() ?? ""
  return title === "" ? "nothing to report" : title
}

function Unavailable() {
  return (
    <p className="rounded-card border px-3.5 py-3 text-13 text-muted-foreground">
      {unavailableText}
    </p>
  )
}

function Cites({
  cites,
  blocks,
  onCite,
}: {
  cites: string[]
  blocks: readonly Block[]
  onCite: (blockId: string) => void
}) {
  if (cites.length === 0) return null
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <span className="text-xs text-muted-foreground">Cites</span>
      {cites.map((id, index) => (
        <Button
          key={id}
          variant="ghost"
          size="sm"
          className="h-7"
          onClick={() => onCite(id)}
        >
          {citeLabel(blocks, id, index)}
        </Button>
      ))}
    </div>
  )
}

function answerPlaceOf({ observation_id }: Answer) {
  return placeInRecord({ kind: "observation", id: observation_id })
}

function AnswerCard({ answer }: { answer: Answer }) {
  return (
    <div className="rounded-card border px-3.5 py-3">
      <RecordedAnswer
        finding={answer}
        from="from observation"
        runId={answer.agent_request_id}
        at={answerPlaceOf(answer)}
      />
    </div>
  )
}

function RunAnswerCard({ request }: { request: ObservebaseRequest }) {
  const answer = useQuery(answerQuery(request.id)).data?.finding
  if (answer === undefined) return null
  return (
    <RecordedAnswer
      finding={answer}
      from="from observation"
      request={request}
      at={answerPlaceOf(answer)}
    />
  )
}

function UnreadRun({
  error,
  answer,
}: {
  error: Error | null
  answer: Answer | undefined
}) {
  if (answer !== undefined && error !== null) {
    return <AnswerCard answer={answer} />
  }
  if (error instanceof ApiError && error.status === 404) return <Unavailable />
  return (
    <p className="rounded-card border px-3.5 py-3 text-13 text-muted-foreground">
      {error === null ? "Loading the run." : `${couldNotLoad("this run")}.`}
    </p>
  )
}

function DetailsButton({
  open,
  detailsId,
  onToggle,
}: {
  open: boolean
  detailsId: string
  onToggle: () => void
}) {
  return (
    <Button
      variant="ghost"
      size="sm"
      aria-expanded={open}
      aria-controls={open ? detailsId : undefined}
      onClick={onToggle}
    >
      {open ? (
        <ChevronDownIcon aria-hidden="true" />
      ) : (
        <ChevronRightIcon aria-hidden="true" />
      )}
      <span className="@max-lg:sr-only">Run details</span>
    </Button>
  )
}

function RunDetails({
  id,
  request,
  timeline,
  children,
}: {
  id: string
  request: ObservebaseRequest
  timeline: ReactNode
  children: ReactNode
}) {
  return (
    <div id={id} className="flex flex-col gap-3">
      {request.state === "failed" ? (
        <TurnFailure request={request} onRetried={ignoreRetried} />
      ) : null}
      <details>
        <summary className="cursor-pointer text-13 text-muted-foreground">
          Show steps
        </summary>
        <div className="flex flex-col gap-2.5 pt-2.5">{timeline}</div>
      </details>
      {children}
    </div>
  )
}

function runnerOf(answer: Answer | undefined) {
  const agent = answer?.actor.agent
  return agent?.kind === "custom"
    ? { name: agent.name, mark: customAgentMark(agent.name) }
    : { name: "Observer", mark: observebaseAgentMark }
}

function RunProgress({
  runId,
  cites,
  blocks,
  onCite,
  answer,
}: {
  runId: string
  cites: string[]
  blocks: readonly Block[]
  onCite: (blockId: string) => void
  answer?: Answer | undefined
}) {
  const detailsId = useId()
  const [open, setOpen] = useState(false)
  const query = useObservebaseRequest(runId)
  const request = query.data
  useRunEvents(request)
  if (request === undefined) {
    return <UnreadRun error={query.error} answer={answer} />
  }
  const finished = isTerminal(request)
  const folds = finished && request.state === "succeeded"
  const expanded = !folds || open
  const quiet = isQuietRun(folds, cites, answer)
  const { name, mark } = runnerOf(answer)
  const timeline = (working: boolean) => (
    <StepTimeline
      steps={request.steps}
      working={working}
      reconnecting={query.isError}
      requestId={runId}
    />
  )

  return (
    <section
      aria-label={`${name} run`}
      aria-busy={!finished}
      className={`flex flex-col gap-3 rounded-card border px-3.5 ${expanded ? "py-3" : "py-1.5"}`}
    >
      <div className={`flex items-center gap-2.5 ${clearOfBlockToolbar}`}>
        <AuthorMark mark={mark} size={24} />
        <h3 className="min-w-0 flex-1 truncate text-13 font-semibold">
          {runHeading(name, request.state)}
          {quiet && !open ? (
            <span className="font-normal text-muted-foreground">
              {` · ${quietRunText(answer)}`}
            </span>
          ) : null}
        </h3>
        {finished ? (
          <>
            <RunLink runId={runId} className="text-13 text-muted-foreground" />
            {folds ? (
              <DetailsButton
                open={open}
                detailsId={detailsId}
                onToggle={() => setOpen(!open)}
              />
            ) : null}
          </>
        ) : (
          <CancelRequestButton request={request} />
        )}
      </div>
      {folds && cites.length === 0 && (!quiet || open) ? (
        <RunAnswerCard request={request} />
      ) : null}
      {finished ? (
        expanded ? (
          <RunDetails
            id={detailsId}
            request={request}
            timeline={timeline(false)}
          >
            <Cites cites={cites} blocks={blocks} onCite={onCite} />
          </RunDetails>
        ) : null
      ) : (
        <div className="flex flex-col gap-2.5">
          {timeline(showsWorkingRow(request, query.isError))}
        </div>
      )}
    </section>
  )
}

function ignoreRetried() {}

function AnsweredRun({
  runId,
  blocks,
  onCite,
}: {
  runId: string
  blocks: readonly Block[]
  onCite: (blockId: string) => void
}) {
  const read = useQuery(answerQuery(runId))
  useObservebaseRequest(runId)
  const answer = read.data?.finding
  if (read.dataUpdatedAt === 0 && read.errorUpdatedAt === 0) {
    return (
      <p className="rounded-card border px-3.5 py-3 text-13 text-muted-foreground">
        Loading the run.
      </p>
    )
  }
  if (answer !== undefined && answer.agent_request_id === null) {
    return <AnswerCard answer={answer} />
  }
  return (
    <RunProgress
      runId={runId}
      cites={[]}
      blocks={blocks}
      onCite={onCite}
      answer={answer}
    />
  )
}

export function RunBlock({ block, blocks, onCite }: Props) {
  const body = runBlockBody(block)
  if (body === null || block.run_id === null) return <Unavailable />
  if (body.cites.length === 0) {
    return <AnsweredRun runId={body.runId} blocks={blocks} onCite={onCite} />
  }
  return (
    <RunProgress
      runId={body.runId}
      cites={body.cites}
      blocks={blocks}
      onCite={onCite}
    />
  )
}
