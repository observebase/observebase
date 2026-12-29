import { useState } from "react"

import type { RunQuestion } from "@/question/question-model"

export function useQuestionHere(
  question: RunQuestion | null,
  waits: boolean
): RunQuestion | null {
  const [askedId, setAskedId] = useState<string | null>(null)
  if (
    waits &&
    question?.state === "open" &&
    question.can_answer &&
    question.id !== askedId
  ) {
    setAskedId(question.id)
  }
  return question !== null && question.id === askedId ? question : null
}
