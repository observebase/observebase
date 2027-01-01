import "@testing-library/jest-dom/vitest"
import { cleanup } from "@testing-library/react"
import { afterAll, afterEach, vi } from "vitest"

import { loadApiSchemas } from "@/api/schemas"
import { useRevisionsAsked } from "@/conversation/revisions-asked"

import { FakeEventSource } from "./fake-event-source"
import { VisibleObserver } from "./visible-observer"

vi.mock("@/message-field/load-rich-field", () => ({
  loadRichField: () => new Promise(() => undefined),
}))

await loadApiSchemas()

if (typeof document !== "undefined" && !("fonts" in document)) {
  Object.defineProperty(document, "fonts", {
    value: { status: "loaded", ready: Promise.resolve() },
  })
}

if (typeof ResizeObserver === "undefined") {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
}

Object.defineProperty(globalThis, "IntersectionObserver", {
  value: VisibleObserver,
  writable: true,
  configurable: true,
})

if (typeof EventSource === "undefined") {
  Object.defineProperty(globalThis, "EventSource", {
    value: FakeEventSource,
    writable: true,
    configurable: true,
  })
}

afterEach(cleanup)

const toastExitMs = 250
const waitFor = globalThis.setTimeout
let aToastWasLeaving = false

afterEach(function noticeLeavingToasts() {
  if (typeof document === "undefined") return
  aToastWasLeaving ||=
    document.querySelector('[data-sonner-toast][data-removed="true"]') !== null
})
afterAll(async function outliveTheTimersOfLeavingToasts() {
  if (aToastWasLeaving) await new Promise((done) => waitFor(done, toastExitMs))
})

afterEach(() => {
  FakeEventSource.instances = []
})
afterEach(() => {
  if (typeof sessionStorage !== "undefined") sessionStorage.clear()
})
afterEach(() => useRevisionsAsked.setState(useRevisionsAsked.getInitialState()))
