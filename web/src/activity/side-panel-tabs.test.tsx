import { createRef } from "react"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import type { SidePanelTab } from "@/dashboards/search"

import { SidePanelTabs } from "./side-panel-tabs"

function renderTabs(tab: SidePanelTab, openThreads?: number) {
  const onTabChange = vi.fn()
  const onClose = vi.fn()
  render(
    <SidePanelTabs
      headingId="h"
      headingRef={createRef()}
      tab={tab}
      {...(openThreads === undefined ? {} : { openThreads })}
      onTabChange={onTabChange}
      onClose={onClose}
    >
      <div>The tab's content</div>
    </SidePanelTabs>
  )
  return { onTabChange, onClose }
}

describe("SidePanelTabs", () => {
  it("lists Chat, Discussion and Activity", () => {
    renderTabs("chat")
    expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual([
      "Chat",
      "Discussion",
      "Activity",
    ])
    expect(screen.getByRole("tab", { name: "Chat" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
  })

  it("counts the open threads on the Discussion tab and says so to a screen reader", () => {
    renderTabs("chat", 3)
    expect(
      screen.getByRole("tab", { name: "Discussion 3 open" })
    ).toBeInTheDocument()
  })

  it("draws no count without open threads", () => {
    renderTabs("chat", 0)
    expect(screen.getByRole("tab", { name: "Discussion" })).toBeInTheDocument()
  })

  it("lifts the count off the selected tab with a border", () => {
    renderTabs("discussion", 3)
    const count = screen.getByText("3")
    expect(count.className).toContain("border-border")
    expect(count.className).toContain("bg-background")
  })

  it("keeps the count flat on an unselected tab", () => {
    renderTabs("chat", 3)
    expect(screen.getByText("3").className).toContain("bg-muted")
  })

  it("moves between tabs and closes", async () => {
    const user = userEvent.setup()
    const { onTabChange, onClose } = renderTabs("chat")
    await user.click(screen.getByRole("tab", { name: "Activity" }))
    expect(onTabChange).toHaveBeenCalledWith("activity")
    await user.click(screen.getByRole("button", { name: "Close panel" }))
    expect(onClose).toHaveBeenCalledOnce()
  })
})
