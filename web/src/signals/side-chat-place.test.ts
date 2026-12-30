import { renderHook } from "@testing-library/react"
import { afterEach, expect, it } from "vitest"

import { useSideChatPlace } from "./side-chat-place"

afterEach(() => window.history.replaceState(null, "", "/"))

function leaveBy(href: string, how: MouseEventInit = {}) {
  const { result, unmount } = renderHook(() => useSideChatPlace("c1", "m1"))
  const link = document.createElement("a")
  link.href = href
  const label = link.appendChild(document.createElement("span"))
  link.addEventListener("click", (event) => event.preventDefault())
  document.body.append(link)
  result.current.keep({ index: 3, into: 0.5 })
  label.dispatchEvent(
    new MouseEvent("click", { bubbles: true, cancelable: true, ...how })
  )
  unmount()
  link.remove()
}

it("keeps the chat's place on the page a block opens", () => {
  leaveBy("/logs/loki?q=a&chat=c1&message=m1")
  window.history.replaceState(null, "", "/logs/loki?q=a&chat=c1&message=m1")
  const { result } = renderHook(() => useSideChatPlace("c1", "m1"))
  expect(result.current.kept()).toEqual({ index: 3, into: 0.5 })
})

it("goes to the linked message on any other page", () => {
  leaveBy("/logs/loki?q=a&chat=c1&message=m1")
  window.history.replaceState(null, "", "/logs/loki?q=b&chat=c1&message=m2")
  const { result } = renderHook(() => useSideChatPlace("c1", "m1"))
  expect(result.current.kept()).toBeUndefined()
})

const blockPage = "/logs/loki?q=a&chat=c1&message=m1"

it("uses a place once, so opening the block again goes to its message", () => {
  leaveBy(blockPage)
  window.history.replaceState(null, "", blockPage)
  renderHook(() => useSideChatPlace("c1", "m1")).unmount()
  const { result } = renderHook(() => useSideChatPlace("c1", "m1"))
  expect(result.current.kept()).toBeUndefined()
})

it("keeps no place for a block opened in a new tab", () => {
  leaveBy(blockPage, { metaKey: true })
  window.history.replaceState(null, "", blockPage)
  const { result } = renderHook(() => useSideChatPlace("c1", "m1"))
  expect(result.current.kept()).toBeUndefined()
})
