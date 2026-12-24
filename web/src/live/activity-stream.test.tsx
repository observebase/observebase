import { act, render } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { FakeEventSource } from "@/test/fake-event-source"
import { must } from "@/test/must"

const draftFinished = vi.hoisted(() => vi.fn())

vi.mock("@/drafts/draft-wake", () => ({ draftFinished }))

import type { ActivityFilter } from "./activity-match"
import {
  ActivityStreamProvider,
  useActivitySubscription,
} from "./activity-stream"

const event = fixture(componentSchemas.ActivityEvent, {
  seq: 7,
  type: "run.failed",
  target: { kind: "run", id: "r1" },
  folder_id: "f1",
  actor: { kind: "user", id: "u1", name: "Ada", label: "Ada" },
})

function Listener(
  props: ActivityFilter & { onEvent: () => void; onGap: () => void }
) {
  useActivitySubscription(props)
  return null
}

function setHidden(hidden: boolean) {
  Object.defineProperty(document, "hidden", {
    configurable: true,
    value: hidden,
  })
  act(() => {
    document.dispatchEvent(new Event("visibilitychange"))
  })
}

function only(): FakeEventSource {
  const open = FakeEventSource.open()
  expect(open).toHaveLength(1)
  return must(open[0])
}

function mount(filter: ActivityFilter = {}) {
  const onEvent = vi.fn()
  const onGap = vi.fn()
  render(
    <ActivityStreamProvider>
      <Listener {...filter} onEvent={onEvent} onGap={onGap} />
    </ActivityStreamProvider>
  )
  return { onEvent, onGap }
}

beforeEach(() => {
  FakeEventSource.instances = []
  vi.stubGlobal("EventSource", FakeEventSource)
})

afterEach(() => {
  vi.useRealTimers()
  draftFinished.mockClear()
  vi.unstubAllGlobals()
  setHidden(false)
})

describe("ActivityStreamProvider", () => {
  it("wakes the page that waits for a finished draft, and every waiting page after a gap", () => {
    const { onEvent } = mount()
    const stream = only()
    stream.emit("ready")
    stream.emit("draft.finished", { draft_id: "d1" })
    stream.emit("draft.finished", { nonsense: true })
    expect(draftFinished).toHaveBeenCalledExactlyOnceWith("d1")
    expect(onEvent).not.toHaveBeenCalled()

    stream.emit("reset", {})
    expect(draftFinished).toHaveBeenLastCalledWith(null)
  })

  it("opens the one activity stream and hands matching events to subscribers", () => {
    const { onEvent, onGap } = mount({ types: ["run.failed"] })
    const stream = only()
    expect(stream.url).toBe("/api/v1/activity/stream")

    stream.emit("ready")
    stream.emit("activity", event)
    stream.emit("activity", { ...event, type: "run.started" })
    stream.emit("activity", { nonsense: true })

    expect(onEvent).toHaveBeenCalledExactlyOnceWith(event)
    expect(onGap).not.toHaveBeenCalled()
  })

  it("skips events outside the subscriber's folder", () => {
    const { onEvent } = mount({ folderId: "f2" })
    only().emit("activity", event)
    expect(onEvent).not.toHaveBeenCalled()
  })

  it("reports a gap when the server resets the stream", () => {
    const { onGap } = mount()
    only().emit("reset")
    expect(onGap).toHaveBeenCalledOnce()
  })

  it("stops for good when the server closes it for lost access", () => {
    const { onGap } = mount()
    const stream = only()
    stream.emit("closed", { reason: "lifetime" })
    expect(stream.closed).toBe(false)
    stream.emit("closed", { reason: "access_lost" })
    expect(stream.closed).toBe(true)
    stream.emit("reset")
    expect(onGap).not.toHaveBeenCalled()
  })

  it("reconnects after an error with backoff and reports the gap once ready", () => {
    vi.useFakeTimers()
    const { onGap } = mount()
    const first = only()
    first.onerror?.()
    expect(first.closed).toBe(false)

    first.readyState = FakeEventSource.CLOSED
    first.onerror?.()
    expect(first.closed).toBe(true)
    expect(FakeEventSource.open()).toHaveLength(0)

    act(() => {
      vi.advanceTimersByTime(1_000)
    })
    const second = only()
    first.emit("ready")
    expect(onGap).not.toHaveBeenCalled()
    second.emit("ready")
    second.emit("ready")
    expect(onGap).toHaveBeenCalledOnce()
  })

  it("closes while the tab is hidden and catches up after it shows again", () => {
    const { onGap } = mount()
    const first = only()
    setHidden(true)
    expect(first.closed).toBe(true)
    expect(FakeEventSource.open()).toHaveLength(0)

    setHidden(false)
    only().emit("ready")
    expect(onGap).toHaveBeenCalledOnce()
  })

  it("closes when the page enters the back-forward cache and reopens when restored", () => {
    const { onGap } = mount()
    const first = only()
    act(() => {
      window.dispatchEvent(new Event("pagehide"))
    })
    expect(first.closed).toBe(true)

    act(() => {
      window.dispatchEvent(
        Object.assign(new Event("pageshow"), { persisted: false })
      )
    })
    expect(FakeEventSource.open()).toHaveLength(0)
    act(() => {
      window.dispatchEvent(
        Object.assign(new Event("pageshow"), { persisted: true })
      )
    })
    only().emit("ready")
    expect(onGap).toHaveBeenCalledOnce()
  })

  it("closes the stream on unmount", () => {
    const { unmount } = render(
      <ActivityStreamProvider>
        <p>child</p>
      </ActivityStreamProvider>
    )
    const stream = only()
    unmount()
    expect(stream.closed).toBe(true)
  })
})

describe("useActivitySubscription outside the provider", () => {
  it("does nothing", () => {
    render(<Listener onEvent={vi.fn()} onGap={vi.fn()} />)
    expect(FakeEventSource.instances).toHaveLength(0)
  })
})
