import { useEffect, useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"

import { webhookKeys } from "@/api/keys"
import { unannouncedPollMs } from "@/api/poll"
import type { ActivityEvent } from "@/live/activity-match"
import { useActivitySubscription } from "@/live/activity-stream"
import { useLiveInvalidation } from "@/live/use-live-invalidation"

import { webhooksPageQuery, type Webhook } from "./queries"

const deliveringPollMs = 5_000
const deliveryWindowMs = 30_000

function sends(webhook: Webhook, type: ActivityEvent["type"]): boolean {
  return webhook.enabled && webhook.event_types.includes(type)
}

export function useWebhooksPage(page: number, pageSize: number) {
  const [delivering, setDelivering] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])

  function pollMsFor(webhooks: readonly Webhook[] | undefined): number {
    return delivering || webhooks?.some(({ state }) => state === "retrying")
      ? deliveringPollMs
      : unannouncedPollMs
  }

  function expectDeliveries() {
    setDelivering(true)
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setDelivering(false), deliveryWindowMs)
  }

  const query = useQuery({
    ...webhooksPageQuery(page, pageSize),
    refetchInterval: ({ state }) => pollMsFor(state.data?.webhooks),
  })
  const webhooks = query.data?.webhooks

  useLiveInvalidation(
    [
      "webhook.created",
      "webhook.updated",
      "webhook.secret_rotated",
      "webhook.deleted",
    ],
    [webhookKeys.pages()]
  )
  useActivitySubscription({
    onEvent: ({ type }) => {
      if (webhooks?.some((webhook) => sends(webhook, type))) expectDeliveries()
    },
    onGap: expectDeliveries,
  })

  return { query, pollMs: pollMsFor(webhooks) }
}
