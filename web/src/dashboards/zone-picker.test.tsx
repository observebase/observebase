import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { quickRanges } from "@/lib/time"
import { renderAuthed } from "@/test/authed-render"
import { renderRouted } from "@/test/app-router"

import { RefreshControl } from "./refresh-picker"
import { TimeRangePicker } from "./time-range-picker"
import { ZonePicker } from "./zone-picker"

const dashboardPath = "/d/$dashboardId/{-$slug}"

describe("ZonePicker", () => {
  it("sizes the time zone box to its whole value at every toolbar step", async () => {
    renderRouted(<ZonePicker value="browser" dashboardZone={undefined} />)
    const input = await screen.findByRole("combobox", {
      name: "Time zone: Browser time",
    })
    const box = input.closest("[data-slot=input-group]")
    expect(box?.className).not.toMatch(/top-row:w-/)
    const sizer = box?.parentElement?.querySelector("[aria-hidden=true]")
    expect(sizer).toHaveTextContent("Browser time")
  })
})

describe("the time zone inside the time range picker", () => {
  function mountPicker(zone: string) {
    return renderAuthed(
      <TimeRangePicker
        dashboardId="d1"
        from="now-1h"
        to="now"
        quickRanges={quickRanges}
        zone={{ value: zone, dashboardZone: undefined }}
      />,
      { path: dashboardPath, url: "/d/d1" }
    )
  }

  it("names nothing extra on the button in the browser's zone", async () => {
    mountPicker("browser")
    const button = await screen.findByRole("button", {
      name: "Time range: Last 1 hour",
    })
    expect(button).toHaveTextContent(/^Last 1 hour$/)
  })

  it("names another zone on the button and offers the zone picker inside", async () => {
    const { user, router } = mountPicker("Asia/Tokyo")
    const button = await screen.findByRole("button", {
      name: "Time range: Last 1 hour, Asia/Tokyo",
    })
    expect(button).toHaveTextContent("Last 1 hourAsia/Tokyo")
    await user.click(button)
    const input = await screen.findByRole("combobox", {
      name: "Time zone: Asia/Tokyo",
    })
    await user.clear(input)
    await user.type(input, "UTC")
    await user.click(await screen.findByRole("option", { name: "UTC" }))
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ tz: "utc" })
    )
  })
})

describe("the refresh control", () => {
  it("refreshes from its icon and picks an auto-refresh interval by keyboard from its arrow", async () => {
    const { user, router } = renderAuthed(
      <RefreshControl
        dashboardId="d1"
        version={3}
        auto={{ value: "off", choices: ["off", "30s", "1m"] }}
      />,
      { path: dashboardPath, url: "/d/d1" }
    )
    expect(
      await screen.findByRole("button", { name: "Refresh now" })
    ).toHaveTextContent(/^$/)
    const arrow = screen.getByRole("button", { name: "Auto-refresh: Off" })
    arrow.focus()
    await user.keyboard("{Enter}")
    expect(
      await screen.findByRole("menuitemradio", { name: "Off" })
    ).toHaveAttribute("aria-checked", "true")
    await user.keyboard("{ArrowDown}")
    await waitFor(() =>
      expect(screen.getByRole("menuitemradio", { name: "30s" })).toHaveFocus()
    )
    await user.keyboard("{Enter}")
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ refresh: "30s" })
    )
  })

  it("shows the interval beside the icon while auto-refresh is on", async () => {
    renderAuthed(
      <RefreshControl
        dashboardId="d1"
        version={3}
        auto={{ value: "30s", choices: ["off", "30s", "1m"] }}
      />,
      { path: dashboardPath, url: "/d/d1" }
    )
    expect(
      await screen.findByRole("button", { name: "Refresh now" })
    ).toHaveTextContent("30s")
    expect(
      screen.getByRole("button", { name: "Auto-refresh: 30s" })
    ).toBeInTheDocument()
  })

  it("offers no auto-refresh when the dashboard hides its time picker", async () => {
    renderAuthed(<RefreshControl dashboardId="d1" version={3} auto={null} />, {
      path: dashboardPath,
      url: "/d/d1",
    })
    await screen.findByRole("button", { name: "Refresh now" })
    expect(screen.queryByRole("button", { name: /^Auto-refresh/ })).toBeNull()
  })
})
