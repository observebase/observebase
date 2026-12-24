import { useState } from "react"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import { effortNote } from "@/settings/format"

import { EffortSlider } from "./effort-slider"
import { effortHeading, nearestStop, stopPercent } from "./effort-stops"

const five = ["low", "medium", "high", "xhigh", "max"]

function Held({
  efforts,
  start,
  defaultEffort = null,
  compact = false,
  seen,
  outer,
}: {
  efforts: string[]
  start: string | null
  defaultEffort?: string | null
  compact?: boolean
  seen?: (effort: string | null) => void
  outer?: (key: string) => void
}) {
  const [effort, setEffort] = useState(start)
  return (
    <div
      onKeyDown={(event) => {
        outer?.(event.key)
      }}
    >
      <EffortSlider
        efforts={efforts}
        effort={effort ?? defaultEffort}
        defaultEffort={defaultEffort}
        compact={compact}
        onChange={(next) => {
          seen?.(next)
          setEffort(next)
        }}
      />
    </div>
  )
}

describe("effort stops", () => {
  it.each<[number, number[]]>([
    [2, [0, 100]],
    [3, [0, 50, 100]],
    [5, [0, 25, 50, 75, 100]],
  ])("places %i levels at even positions", (count, want) => {
    expect(
      Array.from({ length: count }, (_, i) => stopPercent(i, count))
    ).toEqual(want)
  })

  it("puts a single level at the start", () => {
    expect(stopPercent(0, 1)).toBe(0)
  })

  it.each<[number, number, number]>([
    [0, 5, 0],
    [0.1, 5, 0],
    [0.13, 5, 1],
    [0.6, 5, 2],
    [0.9, 3, 2],
    [1.4, 3, 2],
    [-0.2, 3, 0],
    [Number.NaN, 3, 0],
    [0.7, 1, 0],
  ])("finds the stop nearest %f of %i levels", (fraction, count, want) => {
    expect(nearestStop(fraction, count)).toBe(want)
  })

  it("names the chosen level or Default", () => {
    const upper = (effort: string) => effort.toUpperCase()
    expect(effortHeading(null, null, upper)).toBe("Default")
    expect(effortHeading(null, "high", upper)).toBe("Default")
    expect(effortHeading("xhigh", null, upper)).toBe("XHIGH")
    expect(effortHeading("xhigh", "high", upper)).toBe("XHIGH")
    expect(effortHeading("high", "high", upper)).toBe("Default · HIGH")
  })

  it.each([
    ["low", "Quick and cheapest."],
    ["medium", "Balanced speed and depth."],
    ["high", "Thinks longer on each step."],
    ["xhigh", "For hard problems."],
    ["max", "Deepest and slowest."],
    ["minimal", null],
  ])("has a note for %s", (effort, note) => {
    expect(effortNote(effort)).toBe(note)
  })
})

describe("EffortSlider", () => {
  it("shows the chosen level, its note, the end labels and the hint", () => {
    render(<Held efforts={five} start="medium" />)
    const slider = screen.getByRole("slider", { name: "Effort" })
    expect(slider).toHaveAttribute("aria-valuetext", "Medium")
    expect(slider).toHaveAttribute("min", "0")
    expect(slider).toHaveAttribute("max", "4")
    expect(slider).toHaveValue("1")
    expect(screen.getByText("Medium")).toBeVisible()
    expect(screen.getByText("Low")).toBeVisible()
    expect(screen.getByText("Max")).toBeVisible()
    expect(screen.queryByText("High")).toBeNull()
    expect(screen.getByText("Balanced speed and depth.")).toBeVisible()
  })

  it("shows no note for a level without one", () => {
    render(<Held efforts={["minimal", "deep"]} start="deep" />)
    expect(screen.getByRole("slider")).toHaveAttribute("aria-valuetext", "Deep")
    expect(
      screen.queryByText(/Quick|Balanced|Thinks|For hard|Deepest/)
    ).toBeNull()
  })

  it("has one stop for each of three levels", () => {
    render(<Held efforts={["low", "medium", "high"]} start="high" />)
    expect(screen.getByRole("slider")).toHaveAttribute("max", "2")
    expect(screen.getByText("Low")).toBeVisible()
    expect(screen.getAllByText("High")).toHaveLength(2)
  })

  it("steps with the arrow keys, Home and End and keeps them from the menu", async () => {
    const user = userEvent.setup()
    const seen = vi.fn<(effort: string | null) => void>()
    const outer = vi.fn<(key: string) => void>()
    render(<Held efforts={five} start="medium" seen={seen} outer={outer} />)
    const slider = screen.getByRole("slider")
    slider.focus()
    await user.keyboard("{ArrowRight}")
    expect(slider).toHaveAttribute("aria-valuetext", "High")
    await user.keyboard("{End}")
    expect(slider).toHaveAttribute("aria-valuetext", "Max")
    expect(screen.getByText("Deepest and slowest.")).toBeVisible()
    await user.keyboard("{ArrowLeft}")
    expect(slider).toHaveAttribute("aria-valuetext", "Extra high")
    await user.keyboard("{Home}")
    expect(slider).toHaveAttribute("aria-valuetext", "Low")
    expect(seen.mock.calls.map(([effort]) => effort)).toEqual([
      "high",
      "max",
      "xhigh",
      "low",
    ])
    expect(outer).not.toHaveBeenCalled()
  })

  it("reads Default with the thumb unset, and offers Use default only after a pick", async () => {
    const user = userEvent.setup()
    const seen = vi.fn<(effort: string | null) => void>()
    render(
      <Held efforts={["low", "medium", "high"]} start={null} seen={seen} />
    )
    const slider = screen.getByRole("slider")
    expect(slider).toHaveAttribute("aria-valuetext", "Default")
    expect(screen.getByText("Default")).toBeVisible()
    expect(screen.queryByRole("button", { name: "Use default" })).toBeNull()
    slider.focus()
    await user.keyboard("{ArrowRight}")
    expect(seen).toHaveBeenLastCalledWith("medium")
    expect(slider).toHaveAttribute("aria-valuetext", "Medium")
    await user.click(screen.getByRole("button", { name: "Use default" }))
    expect(seen).toHaveBeenLastCalledWith(null)
    expect(slider).toHaveAttribute("aria-valuetext", "Default")
    expect(screen.queryByRole("button", { name: "Use default" })).toBeNull()
  })

  it("picks the first level from Home or ArrowLeft while on Default", async () => {
    const user = userEvent.setup()
    const seen = vi.fn<(effort: string | null) => void>()
    render(
      <Held efforts={["low", "medium", "high"]} start={null} seen={seen} />
    )
    screen.getByRole("slider").focus()
    await user.keyboard("{Home}")
    expect(seen).toHaveBeenLastCalledWith("low")
  })

  it("names the model's own default level and resets to it", async () => {
    const user = userEvent.setup()
    const seen = vi.fn<(effort: string | null) => void>()
    render(
      <Held efforts={five} start="medium" defaultEffort="medium" seen={seen} />
    )
    const slider = screen.getByRole("slider")
    expect(slider).toHaveAttribute("aria-valuetext", "Default · Medium")
    expect(screen.getByText("Default · Medium")).toBeVisible()
    expect(screen.queryByRole("button", { name: "Use default" })).toBeNull()
    slider.focus()
    await user.keyboard("{ArrowRight}")
    expect(slider).toHaveAttribute("aria-valuetext", "High")
    expect(screen.queryByText(/^Default/)).toBeNull()
    await user.click(screen.getByRole("button", { name: "Use default" }))
    expect(seen).toHaveBeenLastCalledWith(null)
  })

  it("shows only the level for a model with a single effort", () => {
    render(<Held efforts={["high"]} start="high" />)
    expect(screen.queryByRole("slider")).toBeNull()
    expect(screen.getByText("High")).toBeVisible()
  })

  it("lets a model with one effort and no default be set to it and back", async () => {
    const user = userEvent.setup()
    const seen = vi.fn<(effort: string | null) => void>()
    render(<Held efforts={["high"]} start={null} seen={seen} />)
    expect(screen.queryByRole("slider")).toBeNull()
    expect(screen.getByText("Default")).toBeVisible()
    expect(screen.queryByRole("button", { name: "Use default" })).toBeNull()
    await user.click(screen.getByRole("button", { name: "Use High" }))
    expect(seen).toHaveBeenLastCalledWith("high")
    expect(screen.getByText("High")).toBeVisible()
    expect(screen.queryByRole("button", { name: "Use High" })).toBeNull()
    await user.click(screen.getByRole("button", { name: "Use default" }))
    expect(seen).toHaveBeenLastCalledWith(null)
    expect(screen.getByRole("button", { name: "Use High" })).toBeVisible()
  })

  it("offers no choice for one effort that is already the model's default", () => {
    render(<Held efforts={["high"]} start={null} defaultEffort="high" />)
    expect(screen.getByText("Default · High")).toBeVisible()
    expect(screen.queryByRole("button")).toBeNull()
  })

  it("keeps a 44px row for the touch targets on a phone", () => {
    render(<Held efforts={five} start="max" compact />)
    expect(screen.getByRole("button", { name: "Use default" })).toHaveClass(
      "h-11"
    )
    expect(
      screen.getByRole("slider").closest("[data-orientation='horizontal']")
        ?.parentElement
    ).toHaveClass("h-11")
  })
})
