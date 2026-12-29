import "@testing-library/jest-dom/vitest"
import { cleanup } from "@testing-library/react"
import { afterEach, vi } from "vitest"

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
afterEach(() => {
  FakeEventSource.instances = []
})
afterEach(() => {
  if (typeof sessionStorage !== "undefined") sessionStorage.clear()
})
afterEach(() => useRevisionsAsked.setState(useRevisionsAsked.getInitialState()))
