import { act, fireEvent, render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, describe, expect, it, vi } from "vitest"

import { Toaster } from "@/components/ui/sonner"
import { asRole, renderPage } from "@/test/web-app"

import { BreakableName } from "./breakable-name"
import { CopyButton } from "./copy-button"
import { DateCalendar } from "./date-calendar"
import { RelativeTime } from "./relative-time"
import { RoleGate } from "./role-gate"

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("DateCalendar", () => {
  it("marks the picked span and moves between months", async () => {
    const user = userEvent.setup()
    const onPick = vi.fn()
    render(
      <DateCalendar
        initial={{ year: 2026, month: 1 }}
        selection={{ start: "2026-02-10", end: "2026-02-12" }}
        onPick={onPick}
      />
    )
    const month = screen.getByRole("table", { name: "February 2026" })
    expect(within(month).getAllByRole("columnheader")).toHaveLength(7)
    const pressed = within(month)
      .getAllByRole("button")
      .filter((button) => button.getAttribute("aria-pressed") === "true")
    expect(pressed.map((button) => button.textContent)).toEqual([
      "10",
      "11",
      "12",
    ])
    await user.click(pressed[0] ?? month)
    expect(onPick).toHaveBeenCalledWith("2026-02-10")
    await user.click(screen.getByRole("button", { name: "Next month" }))
    expect(
      screen.getByRole("table", { name: "March 2026" })
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Previous month" }))
    await user.click(screen.getByRole("button", { name: "Previous month" }))
    expect(
      screen.getByRole("table", { name: "January 2026" })
    ).toBeInTheDocument()
  })
})

describe("CopyButton", () => {
  it("copies and says so for a while", async () => {
    const user = userEvent.setup()
    render(<CopyButton text="secret" label="Copy the key" />)
    await user.click(screen.getByRole("button", { name: "Copy the key" }))
    expect(await navigator.clipboard.readText()).toBe("secret")
    expect(screen.getByText("Copied")).toBeInTheDocument()
  })

  it("shows its own text and goes back to it", async () => {
    userEvent.setup()
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] })
    render(
      <CopyButton text="x" label="Copy" icon={false}>
        Copy command
      </CopyButton>
    )
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Copy command" }))
      await Promise.resolve()
    })
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument()
    act(() => {
      vi.advanceTimersByTime(2000)
    })
    expect(
      screen.getByRole("button", { name: "Copy command" })
    ).toBeInTheDocument()
  })

  it("says when copying fails", async () => {
    const user = userEvent.setup()
    const failed = vi.fn()
    render(
      <>
        <CopyButton text="x" label="Copy" onCopyFailed={failed} />
        <Toaster />
      </>
    )
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(
      new Error("denied")
    )
    await user.click(screen.getByRole("button", { name: "Copy" }))
    expect(await screen.findByText(/Could not copy/)).toBeInTheDocument()
    expect(failed).toHaveBeenCalledOnce()
  })
})

describe("RoleGate", () => {
  it("shows the page to a role that reaches it", async () => {
    renderPage(
      <RoleGate min="editor">
        <p>Editor page</p>
      </RoleGate>,
      { principal: asRole("admin") }
    )
    expect(await screen.findByText("Editor page")).toBeInTheDocument()
  })

  it.each([
    [undefined, false, "Only Admins can open this page."],
    ["Ask an Admin.", false, "Ask an Admin."],
    [undefined, true, "Only Admins can open this page."],
  ])("refuses a lower role with note %j", async (note, hideCrumb, text) => {
    renderPage(
      <RoleGate
        min="admin"
        hideCrumb={hideCrumb}
        {...(note === undefined ? {} : { note })}
      >
        <p>Admin page</p>
      </RoleGate>,
      { principal: asRole("viewer") }
    )
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(screen.queryByText("Admin page")).not.toBeInTheDocument()
  })
})

describe("BreakableName", () => {
  it("lets a long name break between its parts", () => {
    const { container } = render(
      <BreakableName name="checkout.service.latency" />
    )
    expect(container.textContent).toBe("checkout.service.latency")
    expect(container.querySelectorAll("wbr").length).toBeGreaterThan(0)
  })
})

describe("RelativeTime", () => {
  it("shows the fallback without a time", () => {
    render(<RelativeTime iso={null} fallback="Not yet" />)
    expect(screen.getByText("Not yet")).toBeInTheDocument()
  })

  it("counts up while it is shown", () => {
    vi.useFakeTimers({ now: Date.parse("2026-12-04T12:00:00Z") })
    const { unmount } = render(<RelativeTime iso="2026-12-04T11:59:50Z" />)
    const time = screen.getByText("10 s ago")
    expect(time).toHaveAttribute("dateTime", "2026-12-04T11:59:50Z")
    act(() => {
      vi.advanceTimersByTime(60_000)
    })
    expect(screen.getByText("1 min ago")).toBeInTheDocument()
    act(() => {
      vi.advanceTimersByTime(120_000)
    })
    expect(screen.getByText("3 min ago")).toBeInTheDocument()
    unmount()
  })
})
