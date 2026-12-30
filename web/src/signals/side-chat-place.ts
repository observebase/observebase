import { useEffect, useState } from "react"

import {
  useFeedKeeper,
  type FeedKeeper,
  type FeedPlace,
} from "@/lib/feed-place"

let handedOver: { to: string; place: FeedPlace } | null = null

function arrivedPlace(): FeedPlace | undefined {
  return handedOver?.to === window.location.href ? handedOver.place : undefined
}

function opensHere(event: MouseEvent): boolean {
  const elsewhere =
    event.metaKey || event.ctrlKey || event.shiftKey || event.altKey
  return event.button === 0 && !elsewhere
}

export function useSideChatPlace(
  chat: string,
  message: string | undefined
): FeedKeeper {
  const keeper = useFeedKeeper(chat)
  const [arrived] = useState(arrivedPlace)
  const [place] = useState<FeedKeeper>(() => ({
    ...keeper,
    kept: () => keeper.kept() ?? arrived,
  }))

  useEffect(() => {
    handedOver = null
  }, [message])

  useEffect(() => {
    function handOver(event: MouseEvent) {
      const link =
        event.target instanceof Element ? event.target.closest("a") : null
      const left = place.kept()
      if (link === null || left === undefined || !opensHere(event)) return
      handedOver = { to: link.href, place: left }
    }
    window.addEventListener("click", handOver, true)
    return () => window.removeEventListener("click", handOver, true)
  }, [place])

  return place
}
