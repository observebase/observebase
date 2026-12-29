import { useEffect, useId, useLayoutEffect, useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import {
  CircleCheckIcon,
  MessageCircleIcon,
  MessageCircleQuestionIcon,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"
import {
  describeSubmitError,
  observebaseRequestQuery,
  useRetryRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { answerProblem, useAnswerQuestion } from "./answer-question"
import { forgetQuestionDrafts, questionDraftKey } from "./question-drafts"
import { QuestionForm } from "./question-form"
import {
  answerRows,
  expiredText,
  optionsText,
  settledAtText,
  withdrawnText,
  type RunQuestion,
} from "./question-model"
import type { QuestionCardProps } from "./question-slot"

const questionClass = "text-sm font-semibold wrap-anywhere"

function WaitingOnYou() {
  return (
    <span className="flex items-center gap-1 font-medium text-status-warning">
      <MessageCircleQuestionIcon aria-hidden="true" className="size-3.5" />
      Waiting on you
    </span>
  )
}

function stateWords(
  question: RunQuestion,
  viewerId: string,
  asked: string | null,
  now: number
): string {
  switch (question.state) {
    case "open":
      return asked === null ? "Waiting for an answer" : `Waiting on ${asked}`
    case "answered": {
      const by = question.answered_by
      return [
        "Answered",
        by === null || by.id === viewerId ? null : `by ${by.name}`,
        question.settled_at === null
          ? null
          : settledAtText(question.settled_at, now),
      ]
        .filter((part) => part !== null)
        .join(" ")
    }
    case "withdrawn":
      return "Closed"
    case "expired":
      return "Expired"
  }
}

function endText(question: RunQuestion): string {
  switch (question.state) {
    case "withdrawn":
      return withdrawnText
    case "expired":
      return expiredText(question)
    default:
      return ""
  }
}

function QuestionLines({
  question,
  options = false,
}: {
  question: RunQuestion
  options?: boolean
}) {
  return question.questions.map((item) => (
    <div key={item.label}>
      <p className={questionClass}>{item.question}</p>
      {options ? (
        <p className="text-13 wrap-anywhere text-muted-foreground">
          {optionsText(item)}
        </p>
      ) : null}
    </div>
  ))
}

function Answers({ question }: { question: RunQuestion }) {
  const rows = answerRows(question)
  if (question.questions.length === 1 || question.answers.length === 0) {
    return (
      <>
        <QuestionLines question={question} />
        {rows.map((row) => (
          <p
            key={row.label}
            className="text-13 wrap-anywhere whitespace-pre-wrap"
          >
            {row.answer}
          </p>
        ))}
      </>
    )
  }
  return (
    <dl className="flex flex-col gap-1.5">
      {rows.map((row, index) => (
        <div key={row.label} className="flex gap-2.5 text-13">
          <dt className="w-[84px] flex-none wrap-anywhere text-muted-foreground">
            {row.label}
          </dt>
          <dd className="min-w-0 wrap-anywhere whitespace-pre-wrap">
            <span className="block text-muted-foreground">
              {question.questions[index]?.question}
            </span>
            {row.answer}
          </dd>
        </div>
      ))}
    </dl>
  )
}

function RunAgain({ request }: { request: ObservebaseRequest }) {
  const retry = useRetryRequest(request.id)
  return (
    <>
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="self-start narrow:h-11"
        aria-busy={retry.isPending}
        onClick={() => {
          if (!retry.isPending && !retry.isSuccess) retry.mutate()
        }}
      >
        Run again
      </Button>
      {retry.isError ? (
        <p role="alert" className="text-13 text-destructive">
          {describeSubmitError(retry.error).message}
        </p>
      ) : null}
    </>
  )
}

function CardBody({
  question,
  draftKey,
  request,
  send,
}: {
  question: RunQuestion
  draftKey: string
  request: ObservebaseRequest | undefined
  send: ReturnType<typeof useAnswerQuestion>
}) {
  switch (question.state) {
    case "open":
      return question.can_answer ? (
        <QuestionForm
          draftKey={draftKey}
          questions={question.questions}
          sending={send.isPending}
          problem={send.isError ? answerProblem(send.error) : null}
          onSend={(answers) => {
            if (!send.isPending && !send.isSuccess) send.mutate(answers)
          }}
        />
      ) : (
        <QuestionLines question={question} options />
      )
    case "answered":
      return <Answers question={question} />
    default:
      return (
        <>
          <QuestionLines question={question} />
          <p className="text-13 text-muted-foreground">{endText(question)}</p>
          {question.state === "expired" &&
          request?.allowed_actions.includes("retry") === true ? (
            <RunAgain request={request} />
          ) : null}
        </>
      )
  }
}

function AskerName({
  agent,
  askedPerson,
}: {
  agent: string
  askedPerson: string | null
}) {
  return (
    <>
      <span className="sr-only">
        {askedPerson === null
          ? `${agent} asks`
          : `${agent} asks ${askedPerson}`}
      </span>
      <span aria-hidden="true">
        {askedPerson === null ? "Question" : `Question for ${askedPerson}`}
      </span>
    </>
  )
}

function useFocusKept(state: RunQuestion["state"]) {
  const card = useRef<HTMLDivElement>(null)
  const held = useRef(false)
  useLayoutEffect(() => {
    if (held.current && !card.current?.contains(document.activeElement)) {
      card.current?.focus({ preventScroll: true })
    }
  }, [state])
  return {
    ref: card,
    onFocus: () => {
      held.current = true
    },
    onBlur: (event: React.FocusEvent<HTMLDivElement>) => {
      held.current = event.currentTarget.contains(event.relatedTarget)
    },
  }
}

export function QuestionCard({ question, agent, thread }: QuestionCardProps) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const titleId = useId()
  const stateId = useId()
  const [now] = useState(Date.now)
  const [openAtFirst] = useState(question.state === "open")
  const send = useAnswerQuestion(question.run_id)
  const request = useQuery({
    ...observebaseRequestQuery(question.run_id),
    retry: false,
  }).data
  const sent = send.data
  const shown =
    question.state === "open" && sent?.id === question.id ? sent : question
  const focus = useFocusKept(shown.state)
  const draftKey = questionDraftKey(principal.id, question.id)
  const hasEnded = shown.state !== "open"
  useEffect(() => {
    if (hasEnded) forgetQuestionDrafts(draftKey)
  }, [hasEnded, draftKey])
  const mine = shown.state === "open" && shown.can_answer
  const asked =
    request === undefined || request.requested_by.id === principal.id
      ? null
      : request.requested_by.name
  const words = stateWords(shown, principal.id, asked, now)

  return (
    <>
      <div
        {...focus}
        role="group"
        aria-labelledby={`${titleId} ${stateId}`}
        tabIndex={-1}
        className={cn(
          "flex w-full max-w-[620px] flex-col gap-2 rounded-card border bg-background px-3.5 outline-none focus-visible:ring-2 focus-visible:ring-ring",
          mine ? "py-[11px]" : "py-2.5"
        )}
      >
        <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
          {shown.state === "answered" ? (
            <CircleCheckIcon
              aria-hidden="true"
              className="size-3.5 flex-none text-status-ok"
            />
          ) : (
            <MessageCircleIcon
              aria-hidden="true"
              className="size-3.5 flex-none"
            />
          )}
          <span id={titleId} className="min-w-0 truncate">
            {thread ?? (
              <AskerName
                agent={agent}
                askedPerson={shown.state === "open" && !mine ? asked : null}
              />
            )}
          </span>
          <span id={stateId} className="ml-auto flex-none">
            {mine ? <WaitingOnYou /> : words}
          </span>
        </div>
        <CardBody
          question={shown}
          draftKey={draftKey}
          request={request}
          send={send}
        />
      </div>
      <p role="status" className="sr-only">
        {openAtFirst && shown.state !== "open" ? endText(shown) || words : ""}
      </p>
    </>
  )
}
