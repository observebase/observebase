import { createContext } from "react"

export const KeptAnswerContext = createContext<(runId: string) => void>(
  () => {}
)
