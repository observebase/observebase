import { useContext } from "react"
import { useNavigate } from "@tanstack/react-router"
import { toast } from "sonner"

import { observationLink } from "@/lib/links"
import { useSaveAnswer } from "@/observebase/queries"

import { KeptAnswerContext } from "./kept-answer-context"

type Subject = { kind: string; id: string | null } | undefined

export function useKeepAnswer(requestId: string, subject: Subject) {
  const navigate = useNavigate()
  const save = useSaveAnswer(requestId)
  const onKept = useContext(KeptAnswerContext)
  const discussed = subject?.kind === "observation" ? subject.id : null
  return {
    label: discussed === null ? "Save as observation" : "Add to observation",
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
          toast.error(
            discussed === null
              ? "The observation could not be saved"
              : "The answer could not be added"
          ),
      }),
  }
}
