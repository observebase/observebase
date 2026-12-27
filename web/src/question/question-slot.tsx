import { lazy, Suspense } from "react"

import { questionText, type RunQuestion } from "./question-model"

export type QuestionCardProps = {
  question: RunQuestion
  agent: string
  thread?: string | undefined
}

function PlainQuestion({ question }: QuestionCardProps) {
  return (
    <p className="text-sm leading-[1.55] wrap-anywhere whitespace-pre-wrap">
      {questionText(question)}
    </p>
  )
}

const QuestionCard = lazy(() =>
  import("./question-card")
    .then((loaded) => ({ default: loaded.QuestionCard }))
    .catch(() => ({ default: PlainQuestion }))
)

export function QuestionSlot(props: QuestionCardProps) {
  return (
    <Suspense fallback={<PlainQuestion {...props} />}>
      <QuestionCard key={props.question.id} {...props} />
    </Suspense>
  )
}
