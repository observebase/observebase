import { useLayoutEffect, useState } from "react"

const endThreshold = 80

export type FeedPlace = "end" | { index: number; into: number }

export type FeedKeeper = {
  kept: () => FeedPlace | undefined
  keep: (place: FeedPlace) => void
  forget: () => void
}

export function feedPlace(scroller: HTMLElement, list: HTMLElement): FeedPlace {
  const below =
    scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight
  if (below <= endThreshold) return "end"
  const top = scroller.getBoundingClientRect().top
  const items = Array.from(list.children)
  const index = items.findIndex(
    (item) => item.getBoundingClientRect().bottom > top
  )
  const item = items[index]
  if (item === undefined) return "end"
  const box = item.getBoundingClientRect()
  return { index, into: box.height === 0 ? 0 : (top - box.top) / box.height }
}

export function showFeedPlace(
  scroller: HTMLElement,
  list: HTMLElement,
  place: FeedPlace
): void {
  const item = place === "end" ? undefined : list.children[place.index]
  if (place === "end" || item === undefined) {
    scroller.scrollTop = scroller.scrollHeight
    return
  }
  const box = item.getBoundingClientRect()
  scroller.scrollTop +=
    box.top + place.into * box.height - scroller.getBoundingClientRect().top
}

function feedKeeper(): FeedKeeper {
  let kept: FeedPlace | undefined
  return {
    kept: () => kept,
    keep: (place) => {
      kept = place
    },
    forget: () => {
      kept = undefined
    },
  }
}

export function useFeedKeeper(conversation: string): FeedKeeper {
  const [keeper] = useState(feedKeeper)
  useLayoutEffect(() => () => keeper.forget(), [keeper, conversation])
  return keeper
}
