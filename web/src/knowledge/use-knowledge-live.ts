import { useQueryClient } from "@tanstack/react-query"

import { useActivitySubscription } from "@/live/activity-stream"

import { refreshKnowledge } from "./queries"

const knowledgeEvents = [
  "knowledge.created",
  "knowledge.updated",
  "knowledge.deleted",
]

export function useKnowledgeLive() {
  const queryClient = useQueryClient()
  const refresh = () => void refreshKnowledge(queryClient)
  useActivitySubscription({
    types: knowledgeEvents,
    onEvent: refresh,
    onGap: refresh,
  })
}
