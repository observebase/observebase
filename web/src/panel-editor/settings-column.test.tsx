import { useReducer } from "react"
import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it } from "vitest"

import type { DashlistPanel, DataPanel } from "@/spec"

import { draftReducer, startDraft, type EditablePanel } from "./draft"
import { SettingsColumn } from "./settings-column"

const chart: DataPanel = {
  id: "s1",
  type: "timeseries",
  title: "Errors",
  gridPos: { x: 0, y: 0, w: 12, h: 4 },
  datasource: "prom",
  queries: [{ query: "up" }],
}

const list: DashlistPanel = {
  id: "l1",
  type: "dashlist",
  title: "Team",
  gridPos: { x: 0, y: 0, w: 12, h: 4 },
}

function settings(panel: EditablePanel, readOnly = false) {
  const shown = { panel }
  function Form() {
    const [draft, dispatch] = useReducer(draftReducer, startDraft(1, panel))
    shown.panel = draft.panel
    return (
      <SettingsColumn
        draft={draft.panel}
        dispatch={dispatch}
        readOnly={readOnly}
      />
    )
  }
  render(<Form />)
  const user = userEvent.setup()
  return {
    user,
    draft: () => shown.panel,
    display: () => ("display" in shown.panel ? shown.panel.display : undefined),
    choose: async (label: string, option: string) => {
      await user.click(screen.getByRole("combobox", { name: label }))
      await user.click(await screen.findByRole("option", { name: option }))
    },
  }
}

const box = (name: string) => screen.getByRole("textbox", { name })

describe("the unit", () => {
  it("is stored by its id and cleared by None", async () => {
    const { choose, draft } = settings(chart)
    await choose("Unit", "percent, 0 to 100 (percent)")
    expect(draft()).toHaveProperty("unit", "percent")
    await choose("Unit", "None")
    expect(draft()).not.toHaveProperty("unit")
  })

  it("takes a custom suffix, and stays open while it is retyped", async () => {
    const { user, draft } = settings({ ...chart, unit: "suffix:req" })
    await user.clear(box("Suffix"))
    expect(draft()).not.toHaveProperty("unit")
    await user.type(box("Suffix"), " jobs ")
    expect(draft()).toHaveProperty("unit", "suffix:jobs")
  })

  it("keeps the text when the kind of custom unit changes", async () => {
    const { user, choose, draft } = settings(chart)
    await choose("Unit", "Custom suffix")
    expect(draft()).not.toHaveProperty("unit")
    await user.type(box("Suffix"), "EUR")
    await choose("Unit", "Custom prefix")
    expect(box("Prefix")).toHaveValue("EUR")
    expect(draft()).toHaveProperty("unit", "prefix:EUR")
  })
})

describe("field options", () => {
  it("takes a number that starts with the default", async () => {
    const { user, draft } = settings(chart)
    await user.type(box("Point size"), "4")
    expect(box("Point size")).toHaveValue("4")
    expect(draft()).not.toHaveProperty("pointSize")
    await user.type(box("Point size"), "0")
    expect(draft()).toHaveProperty("pointSize", 40)
  })

  it("keeps the last good value while the entry is wrong", async () => {
    const { user, draft } = settings({ ...chart, decimals: 2 })
    await user.type(box("Decimals"), "x")
    expect(box("Decimals")).toBeInvalid()
    expect(draft()).toHaveProperty("decimals", 2)
    await user.clear(box("Decimals"))
    expect(box("Decimals")).toBeValid()
    expect(draft()).not.toHaveProperty("decimals")
  })

  it("stores a choice and goes back to the default", async () => {
    const { choose, draft } = settings(chart)
    await choose("Line style", "Dashed")
    expect(draft()).toHaveProperty("lineStyle", "dashed")
    await choose("Line style", "Default (Solid)")
    expect(draft()).not.toHaveProperty("lineStyle")
  })

  it("tells off from the default where no default is known", async () => {
    const { choose, draft } = settings(chart)
    await choose("Grid lines", "Off")
    expect(draft()).toHaveProperty("axisGrid", false)
    await choose("Grid lines", "Default")
    expect(draft()).not.toHaveProperty("axisGrid")
  })
})

describe("display options", () => {
  it("adds legend values in the order they are listed and any other after them", async () => {
    const { user, choose, display } = settings(chart)
    await user.click(screen.getByRole("checkbox", { name: "Max" }))
    await user.click(screen.getByRole("checkbox", { name: "Mean" }))
    await choose("More legend values", "Range range")
    expect(display()).toEqual({ legendValues: ["mean", "max", "range"] })
    for (const name of ["Max", "Mean", "Range"]) {
      await user.click(screen.getByRole("checkbox", { name }))
    }
    expect(display()).toBeUndefined()
  })

  it("stops at the most reducers a table footer holds", () => {
    settings({
      ...chart,
      type: "table",
      display: { footer: ["sum", "mean", "min", "max", "count"] },
    })
    expect(screen.getByRole("combobox", { name: "More footer" })).toBeDisabled()
  })

  it("keeps a heatmap's bucket value when its mode changes and drops both on Automatic", async () => {
    const { user, choose, display } = settings({
      ...chart,
      type: "heatmap",
      display: { calculate: true },
    })
    await choose("Value buckets mode", "Count")
    await user.type(box("Value buckets value"), "20")
    await choose("Value buckets mode", "Size")
    expect(display()).toMatchObject({ yBuckets: { mode: "size", value: 20 } })
    await user.type(box("Value buckets value"), "x")
    expect(box("Value buckets value")).toHaveAccessibleDescription(
      "A number above 0."
    )
    expect(display()).toMatchObject({ yBuckets: { mode: "size", value: 20 } })
    await choose("Value buckets mode", "Automatic")
    expect(display()).not.toHaveProperty("yBuckets")
  })

  it("reads a list of names, and stores nothing once it is cleared", async () => {
    const { user, display } = settings({ ...chart, type: "traces" })
    await user.type(box("Services"), "cart, checkout, cart")
    expect(display()).toEqual({ serviceNames: ["cart", "checkout"] })
    await user.clear(box("Services"))
    expect(display()).toBeUndefined()
  })

  it("filters a dashboard list by tags it accepts", async () => {
    const { user, display } = settings(list)
    await user.type(box("Tags"), "prod, Team")
    expect(box("Tags")).toBeInvalid()
    expect(display()).toEqual({ tags: ["prod"] })
    await user.type(box("Search"), "  api  ")
    expect(display()).toMatchObject({ query: "api" })
  })

  it("changes nothing while the panel is read only", async () => {
    const { user, draft } = settings(chart, true)
    await user.type(box("Title"), "!")
    await user.type(box("Point size"), "8")
    await user.click(screen.getByRole("checkbox", { name: "Max" }))
    await waitFor(() => expect(draft()).toEqual(chart))
  })
})
