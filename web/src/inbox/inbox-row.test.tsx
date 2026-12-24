import { act, fireEvent, render } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { must } from "@/test/must"

import type { InboxItem } from "./inbox-item"
import { InboxRow } from "./inbox-row"

function item(): InboxItem {
  return fixture(componentSchemas.InboxItem, {
    type: "thread.mentioned",
    target: { kind: "thread", id: "t1" },
    actor: {
      kind: "user",
      id: "u2",
      name: "Ada",
      label: "Ada",
      run_id: null,
    },
    data: {},
    reason: null,
    unread: false,
    state: "read",
    target_title: "A very long dashboard title that fills the row",
    excerpt: "An excerpt that runs past two lines of the row",
    question: null,
    chat_id: null,
    thread_id: null,
    dashboard_id: null,
    folder_id: null,
    created_at: "2026-12-01T10:00:00Z",
  })
}

function cut(element: HTMLElement) {
  Object.defineProperty(element, "scrollHeight", {
    configurable: true,
    value: 60,
  })
  Object.defineProperty(element, "clientHeight", {
    configurable: true,
    value: 40,
  })
}

describe("an inbox row", () => {
  it("shows the whole text as a title only while a clamped line is cut", () => {
    const { container } = render(
      <InboxRow
        item={item()}
        selected={false}
        tabStop
        asLink={false}
        onSelect={vi.fn()}
      />
    )
    const lines = container.querySelectorAll<HTMLElement>(".line-clamp-2")
    const title = must(lines[0])
    const excerpt = must(lines[1])
    act(() => {
      fireEvent.pointerEnter(title)
    })
    expect(title).not.toHaveAttribute("title")
    cut(title)
    cut(excerpt)
    act(() => {
      fireEvent.pointerEnter(title)
      fireEvent.pointerEnter(excerpt)
    })
    expect(title).toHaveAttribute("title", title.textContent)
    expect(title.textContent).toContain("A very long dashboard title")
    expect(excerpt).toHaveAttribute(
      "title",
      "An excerpt that runs past two lines of the row"
    )
  })

  it("keeps the whole text and no title once expanded", () => {
    const { container } = render(
      <InboxRow
        item={item()}
        selected={false}
        tabStop
        asLink={false}
        expanded
        onSelect={vi.fn()}
      />
    )
    expect(container.querySelector(".line-clamp-2")).toBeNull()
  })
})
