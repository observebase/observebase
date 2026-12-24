import { act, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { serve } from "@/test/web-app"

afterEach(() => {
  vi.unstubAllGlobals()
  vi.resetModules()
  Reflect.deleteProperty(document, "visibilityState")
  document.body.replaceChildren()
})

describe("main", () => {
  it("refuses to start without a root element", async () => {
    serve({}, null)
    await expect(import("./main")).rejects.toThrow("missing #root element")
  })

  it("shows a skeleton while the first page waits on a slow server", async () => {
    const root = document.createElement("div")
    root.id = "root"
    document.body.append(root)
    let resolve: (answer: unknown) => void = () => undefined
    const promise = new Promise((settle) => {
      resolve = settle
    })
    serve({ "GET /auth/session": () => promise }, null)
    await act(() => import("./main"))
    expect(
      screen.queryByRole("status", { name: "Loading the page" })
    ).toBeNull()
    expect(
      await screen.findByRole("status", { name: "Loading the page" })
    ).toBeInTheDocument()
    resolve({ authenticated: false })
    expect(
      await screen.findByRole("heading", { name: "Observebase", level: 1 })
    ).toBeInTheDocument()
  })

  it("boots the app and sends a signed-out visitor to sign in", async () => {
    const root = document.createElement("div")
    root.id = "root"
    document.body.append(root)
    const server = serve({}, null)
    await act(() => import("./main"))
    expect(
      await screen.findByRole("heading", { name: "Observebase", level: 1 })
    ).toBeInTheDocument()
    await waitFor(() => {
      expect(document.title).toBe("Sign in - Observebase")
    })
    const before = server.calls("GET", "/auth/session").length
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      value: "visible",
    })
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"))
    })
    await waitFor(() => {
      expect(server.calls("GET", "/auth/session").length).toBeGreaterThan(
        before
      )
    })
  })
})
