import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { observebaseRequestQuery } from "@/observebase/queries"
import { beforeFirstPanel, runPage } from "@/observebase/run-page"
import { useRunEvents } from "@/observebase/use-run-events"
import { useRunPageMove } from "@/observebase/use-run-page-move"

import type { ChatMessage } from "./chat-messages"
import { awaitsAnswer } from "./message-model"

export function useFollowBuild(messages: readonly ChatMessage[]) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const [followed, setFollowed] = useState<{
    runId: string
    sawWorking: boolean
  } | null>(null)
  const working = messages.findLast(awaitsAnswer)?.run?.id
  if (working !== undefined && working !== followed?.runId) {
    setFollowed({ runId: working, sawWorking: false })
  }
  const run = useQuery({
    ...observebaseRequestQuery(followed?.runId ?? ""),
    enabled: followed !== null,
  }).data
  useRunEvents(run)
  if (
    followed !== null &&
    !followed.sawWorking &&
    run?.id === followed.runId &&
    beforeFirstPanel(run)
  ) {
    setFollowed({ ...followed, sawWorking: true })
  }
  useRunPageMove(
    run === undefined
      ? { move: "stay" }
      : runPage(run, {
          place: {
            kind: "chat-page",
            own: run.requested_by.id === principal.id,
            sawWorking: followed?.sawWorking ?? false,
          },
        })
  )
}
