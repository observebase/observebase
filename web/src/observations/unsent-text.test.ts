import { afterEach, describe, expect, it, vi } from "vitest"

import { changeDraftKey, useUnsent } from "./unsent-text"

const signedIn = vi.hoisted(() => ({ id: "u1" }))
vi.mock("@/lib/auth", () => ({ signedInPrincipalId: () => signedIn.id }))

function asksToStay(): boolean {
  const event = new Event("beforeunload", { cancelable: true })
  window.dispatchEvent(event)
  return event.defaultPrevented
}

const key = changeDraftKey("u1", "b1")
const draft = { startedFrom: "Errors rose.", version: 1 }

afterEach(() => {
  signedIn.id = "u1"
  useUnsent.setState({ drafts: {}, opened: null })
})

describe("leaving the page with unsent text", () => {
  it("asks only while the text differs from where it started", () => {
    const { open, write } = useUnsent.getState()
    expect(asksToStay()).toBe(false)
    open(key, { ...draft, text: "Errors rose." }, null)
    expect(asksToStay()).toBe(false)
    write(key, { ...draft, text: "Errors fell." })
    expect(asksToStay()).toBe(true)
    write(key, null)
    expect(asksToStay()).toBe(false)
  })

  it("does not ask one person about the text of another", () => {
    useUnsent.getState().write(key, { ...draft, text: "Errors fell." })
    signedIn.id = "u2"
    expect(asksToStay()).toBe(false)
  })
})
