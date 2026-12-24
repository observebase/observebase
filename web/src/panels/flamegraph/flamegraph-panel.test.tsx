import { fireEvent, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import type { DataPanel } from "@/spec"
import { dataPanel, frame, num, str } from "@/test/panel-frames"
import {
  renderPanel,
  textsDrawn,
  preparePanelEnvironment,
} from "@/test/panel-render"

import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import {
  brokenOrderReason,
  colorOf,
  flameModel,
  missingFieldsReason,
  nodeAt,
  packagePrefix,
  stepFocus,
  zoomForFocus,
  zoomTo,
  type FlameProfile,
} from "./flame-model"

preparePanelEnvironment()

const rows: [number, string, number, number][] = [
  [0, "total", 100, 0],
  [1, "main.a", 60, 10],
  [2, "pkg/c.run", 50, 50],
  [1, "main.b", 40, 40],
]

function profile(extra: WireFrame["fields"] = []): WireFrame {
  return frame([
    num(
      "level",
      rows.map((row) => row[0])
    ),
    str(
      "label",
      rows.map((row) => row[1])
    ),
    num(
      "value",
      rows.map((row) => row[2])
    ),
    num(
      "self",
      rows.map((row) => row[3])
    ),
    ...extra,
  ])
}

function flame(extra: Partial<DataPanel> = {}) {
  return dataPanel("flamegraph", { datasource: "pg", ...extra })
}

function graph() {
  return screen.getByRole("group", { name: /^Flame graph/ })
}

function modelOf(wire: WireFrame): FlameProfile {
  const panel = flame()
  const model = flameModel(
    prepareFrames(panel, [wire]),
    createFieldResolver(panel)
  )
  if (model.reason !== null) throw new Error(model.reason)
  return model
}

describe("flame graph panel", () => {
  it("draws every frame and describes the graph", async () => {
    await renderPanel(flame(), [profile()])
    expect(graph()).toHaveAccessibleName(
      "Flame graph with 4 frames and 3 levels"
    )
    expect(textsDrawn()).toEqual(
      expect.arrayContaining(["total", "main.a", "main.b"])
    )
  })

  it("shows a frame's total and self on hover", async () => {
    await renderPanel(flame({ unit: "ms" }), [profile()])
    fireEvent.pointerMove(graph(), { clientX: 400, clientY: 27 })
    const tip = await screen.findByRole("tooltip")
    expect(tip).toHaveTextContent("main.b")
    expect(tip).toHaveTextContent("Total40 ms (40.00%)")
    expect(tip).toHaveTextContent("Self40 ms")
    fireEvent.pointerLeave(graph())
    expect(screen.queryByRole("tooltip")).toBeNull()
  })

  it("zooms into a clicked frame and resets", async () => {
    const { user } = await renderPanel(flame(), [profile()])
    const reset = screen.getByRole("button", { name: "Reset" })
    expect(reset).toBeDisabled()
    fireEvent.click(graph(), { clientX: 100, clientY: 27 })
    expect(reset).toBeEnabled()
    await user.click(reset)
    expect(reset).toBeDisabled()
  })

  it("moves focus with the keyboard, zooms with Enter and resets with Escape", async () => {
    const { user } = await renderPanel(flame(), [profile()])
    graph().focus()
    await user.keyboard("{Home}")
    expect(
      screen.getByText(/^total, total 100 \(100\.00%\), self 0, level 1$/)
    ).toBeInTheDocument()
    await user.keyboard("{ArrowDown}{ArrowDown}")
    expect(screen.getByText(/^pkg\/c\.run, total 50/)).toBeInTheDocument()
    await user.keyboard("{Enter}")
    expect(screen.getByRole("button", { name: "Reset" })).toBeEnabled()
    await user.keyboard("{Escape}")
    expect(screen.getByRole("button", { name: "Reset" })).toBeDisabled()
    await user.keyboard("{ArrowUp}{ArrowRight}")
    expect(screen.getByText(/^main\.b, total 40/)).toBeInTheDocument()
  })

  it("highlights frames that match a search", async () => {
    const { user } = await renderPanel(flame(), [profile()])
    await user.type(
      screen.getByRole("searchbox", { name: "Search frames" }),
      "main"
    )
    expect(screen.getByRole("searchbox")).toHaveValue("main")
    expect(textsDrawn()).toContain("main.a")
  })

  it("notes that a diff profile shows its left side", async () => {
    await renderPanel(flame(), [
      profile([
        num("valueRight", [1, 1, 1, 1]),
        num("selfRight", [1, 1, 1, 1]),
      ]),
    ])
    expect(
      screen.getByText("Diff profiles show the left side.")
    ).toBeInTheDocument()
  })

  it.each([
    [
      "missing fields",
      frame([num("level", [0]), str("label", ["x"])]),
      missingFieldsReason,
    ],
    [
      "a level that jumps",
      frame([
        num("level", [0, 2]),
        str("label", ["a", "b"]),
        num("value", [1, 1]),
        num("self", [1, 1]),
      ]),
      brokenOrderReason,
    ],
    [
      "an empty profile",
      frame([
        num("level", [0]),
        str("label", ["a"]),
        num("value", [0]),
        num("self", [0]),
      ]),
      "No profile to show.",
    ],
  ])("explains %s", async (_name, wire, text) => {
    await renderPanel(flame(), [wire])
    expect(screen.getByText(text)).toBeInTheDocument()
  })
})

describe("flame model", () => {
  it.each([
    ["pkg/sub.Func", "pkg/sub"],
    ["std::vec::push", "std::vec"],
    ["main", "main"],
  ])("finds the package of %s", (label, prefix) => {
    expect(packagePrefix(label)).toBe(prefix)
  })

  it("colors frames of one package alike", () => {
    expect(colorOf("pkg.a")).toBe(colorOf("pkg.b"))
  })

  it("finds the frame at a level and position", () => {
    const model = modelOf(profile())
    const all = { start: 0, end: 100 }
    expect(nodeAt(model, all, 1, 0.7)).toBe(3)
    expect(nodeAt(model, all, 2, 0.55)).toBeNull()
    expect(nodeAt(model, all, 5, 0.5)).toBeNull()
    expect(zoomTo(model, 3)).toEqual({ start: 60, end: 100 })
    expect(zoomTo(model, 99)).toEqual(all)
  })

  it("steps focus and keeps it at the edges", () => {
    const model = modelOf(profile())
    expect(stepFocus(model, null, "ArrowDown")).toBe(0)
    expect(stepFocus(model, 0, "ArrowUp")).toBe(0)
    expect(stepFocus(model, 3, "ArrowDown")).toBe(3)
    expect(stepFocus(model, 1, "ArrowLeft")).toBe(1)
    expect(stepFocus(model, 2, "ArrowUp")).toBe(1)
  })

  it("zooms out to the ancestor that holds a frame focused outside the view", () => {
    const model = modelOf(profile())
    expect(zoomForFocus(model, 2, 1)).toBe(2)
    expect(zoomForFocus(model, 2, 3)).toBeNull()
    expect(zoomForFocus(model, null, 3)).toBeNull()
    expect(must(model.nodes[3]).share).toBe(0.4)
  })
})
