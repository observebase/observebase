import { useEffect, useEffectEvent, useRef, useState } from "react"

import {
  askForDraft,
  resumeDraft,
  type DraftFollow,
  type DraftJob,
} from "@/drafts/draft-job"
import { draftPlace } from "@/drafts/draft-place"

import {
  answerOf,
  askForQuery,
  draftFailure,
  type DraftAnswer,
  type DraftFailure,
  type DraftSignal,
} from "./draft-query"

type AskProblem = Exclude<DraftFailure, { kind: "aborted" }>

type Answer = { explanation: string; warnings: string[] }

export type AskState = {
  question: string
  setQuestion: (text: string) => void
  asking: boolean
  answer: Answer | null
  problem: AskProblem | null
  fromQuestion: string | null
  ask: (text: string) => void
  cancel: () => void
  clearProblem: () => void
  askAgain: () => void
}

type AskInput = {
  uid: string
  signal: DraftSignal
  range: { from: string; to: string }
  ran: string
  typed: string
  initialQuestion: string | undefined
  initialFromQuestion: string | null
  onResume: () => void
  onAnswer: (answer: DraftAnswer, question: string) => void
  onCannotTranslate: () => void
}

export function useAsk(input: AskInput): AskState {
  const { uid, signal, range, initialQuestion, initialFromQuestion } = input
  const [question, setQuestion] = useState(initialQuestion ?? "")
  const [fromQuestion, setFromQuestion] = useState(initialFromQuestion)
  const [answer, setAnswer] = useState<Answer | null>(null)
  const [asking, setAsking] = useState(false)
  const [problem, setProblem] = useState<AskProblem | null>(null)
  const following = useRef<DraftFollow | null>(null)
  const latest = useRef(input)
  useEffect(() => {
    latest.current = input
  })

  const place = `${signal}-${uid}`

  const resume = useEffectEvent(() => {
    const asked = draftPlace(place, () => sessionStorage)
    const kept = asked.read()
    if (kept === null) return
    const { ran, typed } = input
    if (kept.over !== ran) {
      asked.forget()
      return
    }
    let shown = false
    void finish(
      resumeDraft(asked, kept, (job) => {
        if (shown) return
        shown = true
        setQuestion(job.request)
        latest.current.onResume()
      }),
      () => latest.current.ran === ran && latest.current.typed === typed
    )
  })

  useEffect(() => {
    resume()
    return () => {
      following.current?.leave()
      following.current = null
    }
  }, [place])

  async function finish(draft: DraftFollow, mayAnswer: () => boolean) {
    following.current = draft
    setAsking(true)
    setProblem(null)
    try {
      const job = await draft.job
      if (following.current !== draft) return
      draftPlace(place, () => sessionStorage).forget()
      if (mayAnswer()) show(job)
    } catch (error) {
      if (following.current !== draft) return
      const failure = draftFailure(error)
      if (failure.kind === "aborted") return
      setProblem(failure)
      if (failure.kind === "cannot_translate") {
        latest.current.onCannotTranslate()
      }
    } finally {
      if (following.current === draft) {
        following.current = null
        setAsking(false)
      }
    }
  }

  function show(job: DraftJob) {
    const drafted = answerOf(job)
    setAnswer({ explanation: drafted.explanation, warnings: drafted.warnings })
    setFromQuestion(job.request)
    latest.current.onAnswer(drafted, job.request)
  }

  function cancel() {
    following.current?.cancel()
    following.current = null
    setAsking(false)
  }

  return {
    question,
    setQuestion,
    asking,
    answer,
    problem,
    fromQuestion,
    ask: (text) => {
      cancel()
      const body = { question: text, from: range.from, to: range.to, signal }
      void finish(
        askForDraft(
          draftPlace(place, () => sessionStorage),
          input.ran,
          () => askForQuery(uid, body)
        ),
        () => true
      )
    },
    cancel,
    clearProblem: () => setProblem(null),
    askAgain: () => {
      if (fromQuestion !== null) setQuestion(fromQuestion)
    },
  }
}
