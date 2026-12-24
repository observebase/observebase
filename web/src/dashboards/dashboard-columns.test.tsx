import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { dashboardColumns, folderColumnWidth } from "./dashboard-columns"
import {
  ListSelectionProvider,
  RowTitle,
  TitleHeader,
  type ListSelection,
} from "./list-selection"

const flatWidth = 1144

function shownIn(width: number, flat: boolean): string[] {
  return dashboardColumns
    .filter(
      (column) =>
        column.hideBelow === undefined ||
        width >= column.hideBelow + (flat ? folderColumnWidth : 0)
    )
    .map((column) => column.id)
}

describe("dashboard columns", () => {
  it("keeps the datasources column when the folder column joins in the flat view", () => {
    expect(shownIn(flatWidth, true)).toContain("datasources")
    expect(shownIn(flatWidth, true)).not.toContain("views")
    expect(shownIn(flatWidth, false)).toContain("datasources")
  })

  it("drops views and version before datasources as the table narrows", () => {
    const narrower = shownIn(1000, false)
    expect(narrower).toContain("datasources")
    expect(narrower).not.toContain("views")
    expect(narrower).toContain("health")
  })

  it("gives the health column room for a status and its reason", () => {
    const health = dashboardColumns.find((column) => column.id === "health")
    expect(health?.width).toBeGreaterThanOrEqual(220)
  })
})

const selection: ListSelection = {
  selectable: ["a", "b"],
  selected: new Set(),
  toggle: () => undefined,
  togglePage: () => undefined,
}

describe("the title column gutter", () => {
  it("reserves the checkbox gutter only when rows can be selected", () => {
    const { rerender } = render(<RowTitle>read only</RowTitle>)
    expect(screen.getByText("read only")).not.toHaveClass("pl-[30px]")
    rerender(
      <ListSelectionProvider value={selection}>
        <RowTitle>selectable</RowTitle>
      </ListSelectionProvider>
    )
    expect(screen.getByText("selectable")).toHaveClass("pl-[30px]")
  })

  it("shows a plain Title header without a selection", () => {
    render(<TitleHeader />)
    expect(screen.getByText("Title")).toBeInTheDocument()
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument()
  })
})
