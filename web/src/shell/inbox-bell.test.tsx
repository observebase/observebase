import { render, screen } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { must } from "@/test/must"
import { InboxBell } from "./inbox-bell"

const inboxCount = vi.hoisted(() => ({ value: null as number | null }))

vi.mock("@/inbox/queries", () => ({ useInboxCount: () => inboxCount.value }))

describe("InboxBell", () => {
  beforeEach(() => {
    inboxCount.value = null
  })

  it("is the square icon button with no count at zero unread", () => {
    inboxCount.value = 0
    render(<InboxBell />)
    const button = screen.getByRole("button", { name: "Inbox" })
    expect(button.className).toContain("size-8")
    expect(button.className).not.toContain("w-auto")
    expect(button.querySelector("[data-slot=count]")).toBeNull()
  })

  it("puts the count beside the bell inside a button that grows to fit", () => {
    inboxCount.value = 50
    render(<InboxBell />)
    const button = screen.getByRole("button", { name: "Inbox, 50 unread" })
    expect(button.className).toContain("w-auto")
    const count = button.querySelector("[data-slot=count]")
    expect(count).toHaveTextContent("50")
    expect(count?.className).not.toContain("absolute")
    expect(
      button
        .querySelector("svg")
        ?.compareDocumentPosition(must(count ?? undefined))
    ).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
  })

  it("caps the count at 99+ and keeps the touch height", () => {
    inboxCount.value = 150
    render(<InboxBell size="icon-touch" />)
    const button = screen.getByRole("button", { name: "Inbox, 99+ unread" })
    expect(button.className).toContain("size-11")
    expect(button.querySelector("[data-slot=count]")).toHaveTextContent("99+")
  })
})
