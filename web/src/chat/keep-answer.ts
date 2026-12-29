import { useContext } from "react"
import { useNavigate } from "@tanstack/react-router"
import { toast } from "sonner"

import { observationLink } from "@/lib/links"
import { useSaveAnswer } from "@/observebase/queries"

import type { AnswerSubject } from "./answer-place"
import { KeptAnswerContext } from "./kept-answer-context"

export function useKeepAnswer(requestId: string, subject: AnswerSubject) {
  const navigate = useNavigate()
  const save = useSaveAnswer(requestId)
  const onKept = useContext(KeptAnswerContext)
  const discussed = subject?.kind === "observation" ? subject.id : null
  return {
    busy: save.isPending || save.isSuccess,
    keep: () =>
      save.mutate(undefined, {
        onSuccess: (saved) => {
          if (saved.observation_id === discussed) {
            toast.success("Added to the observation")
            onKept(requestId)
          } else {
            void navigate(observationLink(saved.observation_id))
          }
        },
        onError: () =>
          toast.error("The answer could not be saved to an observation"),
      }),
  }
}
