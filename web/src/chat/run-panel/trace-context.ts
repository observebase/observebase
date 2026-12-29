import { createContext, useContext } from "react"

import type { components } from "@/api/schema.gen"
import type { Answer } from "@/answers/queries"

import { aimRun } from "./run-target"

export type TracedAnswer = {
  runId: string | null
  answer: Answer
  summary: components["schemas"]["AnswerRunSummary"] | null
  from: string
}

export const OpenTraceContext = createContext<(traced: TracedAnswer) => void>(
  () => undefined
)

export function useOpenAnswerTrace(traced: TracedAnswer) {
  const open = useContext(OpenTraceContext)
  return (evidenceId: string | null) => {
    aimRun(traced.runId ?? traced.answer.id, evidenceId)
    open(traced)
  }
}
