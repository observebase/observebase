import { useMutation, useQueryClient } from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, unwrap } from "@/api/errors"
import { inboxKeys, observebaseKeys, threadKeys } from "@/api/keys"
import { describeSubmitError } from "@/observebase/queries"

import type { QuestionAnswer } from "./question-model"

export function useAnswerQuestion(runId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (answers: QuestionAnswer[]) =>
      api
        .POST("/runs/{id}/question/answer", {
          params: { path: { id: runId } },
          body: { answers },
        })
        .then(unwrap)
        .then((body) => body.request.question ?? null),
    onSettled: () => {
      for (const queryKey of [
        observebaseKeys.request(runId),
        observebaseKeys.mineAll(),
        threadKeys.all,
        inboxKeys.all,
      ]) {
        void queryClient.invalidateQueries({ queryKey })
      }
    },
  })
}

export function answerProblem(error: unknown): string {
  return error instanceof ApiError && error.code === "question_settled"
    ? "This question is no longer open."
    : describeSubmitError(error).message
}
