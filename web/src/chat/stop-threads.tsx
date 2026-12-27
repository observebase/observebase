import { useMutation, useQueryClient } from "@tanstack/react-query"
import { SquareIcon } from "lucide-react"
import { toast } from "sonner"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { chatKeys, observebaseKeys } from "@/api/keys"
import { Button } from "@/components/ui/button"
import { cancelErrorText } from "@/observebase/build"

import { startersToStop, type StartedThread } from "./started-threads"

export function StopThreadsButton({
  chatId,
  threads,
}: {
  chatId: string
  threads: readonly StartedThread[]
}) {
  const queryClient = useQueryClient()
  const { runIds, threads: count } = startersToStop(threads)
  const stop = useMutation({
    mutationFn: () =>
      Promise.all(
        runIds.map((id) =>
          api
            .POST("/runs/{id}/cancel", { params: { path: { id } } })
            .then(unwrap)
        )
      ),
    onError: (error) => toast.error(cancelErrorText(error)),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: chatKeys.messages(chatId) }),
        queryClient.invalidateQueries({ queryKey: observebaseKeys.requests() }),
      ]),
  })
  if (count < 2) return null
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      disabled={stop.isPending}
      aria-busy={stop.isPending}
      onClick={() => stop.mutate()}
    >
      <SquareIcon aria-hidden="true" />
      Stop all {count}
    </Button>
  )
}
