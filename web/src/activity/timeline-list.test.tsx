import { useRef } from "react"
import { fireEvent, render, screen } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import type { FeedKeeper, FeedPlace } from "@/lib/feed-place"

import { useStickToBottom } from "./timeline-list"

const viewHeight = 300
const messages = [100, 200, 400, 600]

function heightOf(element: Element): number {
  return Number(element.getAttribute("data-height"))
}

function heightOfAll(elements: Iterable<Element>): number {
  return [...elements].reduce((sum, each) => sum + heightOf(each), 0)
}

function pane(): HTMLElement {
  return screen.getByTestId("pane")
}

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(
    viewHeight
  )
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(
    function (this: HTMLElement) {
      return heightOfAll(this.querySelectorAll("li"))
    }
  )
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(
    function (this: HTMLElement) {
      if (this.tagName !== "LI") return new DOMRect(0, 0, 100, viewHeight)
      const siblings = [...(this.parentElement?.children ?? [])]
      const above = heightOfAll(siblings.slice(0, siblings.indexOf(this)))
      return new DOMRect(0, above - pane().scrollTop, 100, heightOf(this))
    }
  )
})

afterEach(() => {
  vi.restoreAllMocks()
})

function keeper(): FeedKeeper {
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

function Feed({
  heights,
  place,
  ownKey,
}: {
  heights: readonly number[] | null
  place: FeedKeeper
  ownKey?: string
}) {
  const list = useRef<HTMLOListElement>(null)
  const stick = useStickToBottom(
    String(heights?.length ?? 0),
    list,
    place,
    ownKey
  )
  return (
    <div ref={stick} data-testid="pane">
      {heights === null ? (
        <p>Loading</p>
      ) : (
        <ol ref={list}>
          {heights.map((height, index) => (
            <li key={index} data-height={height} />
          ))}
        </ol>
      )}
    </div>
  )
}

function readTo(top: number) {
  pane().scrollTop = top
  fireEvent.scroll(pane())
}

describe("the reading place of a feed", () => {
  function openedWhileLoading(place: FeedKeeper) {
    const view = render(<Feed heights={null} place={place} />)
    fireEvent.scroll(pane())
    view.rerender(<Feed heights={messages} place={place} />)
    return view
  }

  it("opens at the end once the feed has loaded", () => {
    openedWhileLoading(keeper())
    expect(pane().scrollTop).toBe(1300)
  })

  it("comes back after a feed that opened while it was loading", () => {
    const place = keeper()
    const first = openedWhileLoading(place)
    readTo(200)
    first.unmount()
    render(<Feed heights={messages} place={place} />)
    expect(pane().scrollTop).toBe(200)
  })

  it("comes back when the feed has to load again, and stays there", () => {
    const place = keeper()
    const first = openedWhileLoading(place)
    readTo(200)
    first.unmount()
    const again = openedWhileLoading(place)
    expect(pane().scrollTop).toBe(200)
    again.rerender(<Feed heights={[...messages, 100]} place={place} />)
    expect(pane().scrollTop).toBe(200)
  })

  it("goes to the end when a person sends a message", () => {
    const place = keeper()
    const view = render(
      <Feed heights={messages} place={place} ownKey="first" />
    )
    readTo(1000)
    readTo(200)
    view.rerender(
      <Feed heights={[...messages, 100]} place={place} ownKey="second" />
    )
    expect(pane().scrollTop).toBe(1400)
  })

  it("follows new messages for a person who was at the end", () => {
    const place = keeper()
    const first = openedWhileLoading(place)
    readTo(1000)
    first.unmount()
    const again = render(<Feed heights={messages} place={place} />)
    again.rerender(<Feed heights={[...messages, 100]} place={place} />)
    expect(pane().scrollTop).toBe(1400)
  })
})
