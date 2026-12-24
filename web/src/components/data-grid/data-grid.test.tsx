import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, describe, expect, it, vi } from "vitest"

import { must } from "@/test/must"

import { DataGrid, type DataGridColumn } from "./data-grid"
import { statusMinWidth } from "./layout"

type Row = { id: string; name: string; count: number }

const rows: Row[] = [
  { id: "a", name: "checkout", count: 3 },
  { id: "b", name: "cart", count: 12 },
  { id: "c", name: "search", count: 7 },
]

const rowId = (row: Row) => row.id

function columns(
  overrides: Partial<DataGridColumn<Row>> = {}
): DataGridColumn<Row>[] {
  return [
    {
      id: "name",
      header: "Service",
      cell: (row) => row.name,
      sortable: true,
      ...overrides,
    },
    {
      id: "count",
      header: "Requests",
      cell: (row) => row.count,
      align: "right",
      sortable: true,
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      cell: (row) => (
        <button type="button" aria-label={`Open ${row.name}`}>
          Open
        </button>
      ),
    },
  ]
}

function narrowScreen() {
  const real = window.matchMedia.bind(window)
  vi.spyOn(window, "matchMedia").mockImplementation((query) =>
    Object.defineProperty(real(query), "matches", {
      value: query.includes("max-width"),
    })
  )
}

function rowElement(name: string) {
  return must(
    screen.getByText(name).closest<HTMLElement>("[role=row]") ?? undefined
  )
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe("DataGrid", () => {
  it("sorts from a header by click or keyboard and marks the direction", async () => {
    const onSort = vi.fn()
    const user = userEvent.setup()
    render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns()}
        rowId={rowId}
        sort={{ key: "count", direction: "descending" }}
        onSort={onSort}
        busy
      />
    )
    const grid = await screen.findByRole("grid", { name: "Services" })
    expect(grid.closest("[aria-busy=true]")).not.toBeNull()
    const sorted = await waitFor(() =>
      must(
        grid.querySelector<HTMLElement>("[aria-sort=descending]") ?? undefined
      )
    )
    expect(sorted).toHaveTextContent("Requests")
    expect(grid.querySelector("[aria-sort=none]")).toHaveTextContent("Service")
    await user.click(within(grid).getByRole("button", { name: "Service" }))
    fireEvent.keyDown(sorted, { key: "Enter" })
    fireEvent.keyDown(sorted, { key: "a" })
    expect(onSort.mock.calls).toEqual([["name"], ["count"]])
  })

  it("titles a plain header with its full text while it is cut", async () => {
    render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns({ header: "sum(rate(a_very_long_metric_name))" })}
        rowId={rowId}
      />
    )
    const grid = await screen.findByRole("grid", { name: "Services" })
    const header = must(
      within(grid)
        .getAllByText("sum(rate(a_very_long_metric_name))")
        .find((element) => element.className.includes("truncate"))
    )
    fireEvent.pointerEnter(header)
    expect(header).not.toHaveAttribute("title")
    Object.defineProperty(header, "scrollWidth", { value: 300 })
    Object.defineProperty(header, "clientWidth", { value: 100 })
    fireEvent.pointerEnter(header)
    expect(header).toHaveAttribute(
      "title",
      "sum(rate(a_very_long_metric_name))"
    )
  })

  it("titles a sortable header with its full text while it is cut", async () => {
    render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns({ header: "sum(rate(a_very_long_metric_name))" })}
        rowId={rowId}
        onSort={vi.fn()}
      />
    )
    const grid = await screen.findByRole("grid", { name: "Services" })
    const button = await within(grid).findByRole("button", {
      name: "sum(rate(a_very_long_metric_name))",
    })
    const header = must(
      button.querySelector<HTMLElement>(".truncate") ?? undefined
    )
    Object.defineProperty(header, "scrollWidth", { value: 300 })
    Object.defineProperty(header, "clientWidth", { value: 100 })
    fireEvent.pointerEnter(header)
    expect(header).toHaveAttribute(
      "title",
      "sum(rate(a_very_long_metric_name))"
    )
  })

  it("leaves headers unsortable without a handler and relabels itself", async () => {
    const { rerender } = render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns()}
        rowId={rowId}
      />
    )
    const grid = await screen.findByRole("grid", { name: "Services" })
    expect(
      within(grid).queryByRole("button", { name: "Service" })
    ).not.toBeInTheDocument()
    expect(grid.querySelector("[aria-sort]")).toBeNull()
    rerender(
      <>
        <h2 id="title">Busy services</h2>
        <DataGrid
          labelledBy="title"
          rows={rows}
          columns={columns()}
          rowId={rowId}
        />
      </>
    )
    expect(
      await screen.findByRole("grid", { name: "Busy services" })
    ).toBeInTheDocument()
  })

  it("pins action columns to the right and keeps status columns wide", async () => {
    render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={[
          ...columns().slice(0, 2),
          {
            id: "status",
            header: "Status",
            status: true,
            width: 80,
            cell: () => "Healthy",
          },
          ...columns().slice(2),
        ]}
        rowId={rowId}
      />
    )
    const grid = await screen.findByRole("grid", { name: "Services" })
    await waitFor(() => {
      expect(
        grid.querySelector(".ag-grid-pinned-right-cells [col-id=actions]")
      ).not.toBeNull()
    })
    expect(
      grid.querySelector(".ag-grid-pinned-right-cells [col-id=status]")
    ).toBeNull()
    const status = must(
      grid.querySelector<HTMLElement>("[role=columnheader][col-id=status]") ??
        undefined
    )
    expect(parseInt(status.style.width, 10)).toBeGreaterThanOrEqual(
      statusMinWidth
    )
  })

  it("lines a numeric header up with its right-aligned values", async () => {
    render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns()}
        rowId={rowId}
      />
    )
    const grid = await screen.findByRole("grid", { name: "Services" })
    const label = within(grid).getByText("Requests")
    expect(label.parentElement).toHaveClass("justify-end")
  })

  it("shows its empty state instead of an empty grid", () => {
    render(
      <DataGrid
        label="Services"
        rows={[]}
        columns={columns()}
        rowId={rowId}
        empty={<p>No services match these filters.</p>}
      />
    )
    expect(
      screen.getByText("No services match these filters.")
    ).toBeInTheDocument()
    expect(screen.queryByRole("grid")).not.toBeInTheDocument()
  })

  it("highlights, selects and tags rows and clears the highlight on leaving", async () => {
    const onHighlightRow = vi.fn()
    render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns()}
        rowId={rowId}
        highlightedRowId="a"
        selectedRowIds={new Set(["b"])}
        rowAttributes={(row) => ({ "data-service": row.name })}
        onHighlightRow={onHighlightRow}
        compact
        bare
      />
    )
    await screen.findByText("checkout")
    expect(rowElement("checkout")).toHaveClass("bg-selection!")
    expect(rowElement("cart")).toHaveClass("row-selected")
    expect(rowElement("search")).toHaveAttribute("data-service", "search")
    fireEvent.pointerOver(
      must(document.querySelector(".ag-header") ?? undefined)
    )
    expect(onHighlightRow).toHaveBeenLastCalledWith(null)
    onHighlightRow.mockClear()
    fireEvent.pointerLeave(
      must(screen.getByRole("grid").closest("[data-layout]") ?? undefined)
    )
    expect(onHighlightRow).toHaveBeenCalledExactlyOnceWith(null)
  })

  it("draws an opened detail under its row", async () => {
    render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns()}
        rowId={rowId}
        detail={{
          open: new Set(["b"]),
          render: (row) => <p>Attempts of {row.name}</p>,
        }}
        fullWidthRow={{
          is: (row) => row.id === "c",
          render: (row) => <p>Whole {row.name}</p>,
        }}
      />
    )
    expect(await screen.findByText("Attempts of cart")).toBeInTheDocument()
    expect(screen.queryByText("Attempts of checkout")).not.toBeInTheDocument()
    expect(await screen.findByText("Whole search")).toBeInTheDocument()
  })

  it("lays each row out as a card on a narrow screen", async () => {
    narrowScreen()
    const onHighlightRow = vi.fn()
    render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns()}
        rowId={rowId}
        onHighlightRow={onHighlightRow}
        fullWidthRow={{
          is: (row) => row.id === "c",
          render: (row) => <p>Whole {row.name}</p>,
        }}
      />
    )
    const grid = await screen.findByRole("grid", { name: "Services" })
    expect(grid.closest("[data-layout]")).toHaveAttribute(
      "data-layout",
      "narrow"
    )
    const card = await waitFor(() =>
      must(grid.querySelector<HTMLElement>("[data-narrow-row]") ?? undefined)
    )
    expect(card.querySelector("[data-cell=name]")).toHaveTextContent("checkout")
    expect(card.querySelector("[data-cell=count]")).toHaveAttribute(
      "data-label",
      "Requests"
    )
    expect(
      within(card).getByRole("button", { name: "Open checkout" })
    ).toBeInTheDocument()
    expect(await screen.findByText("Whole search")).toBeInTheDocument()
    fireEvent.pointerEnter(card)
    expect(onHighlightRow).toHaveBeenCalledWith("a")
  })

  it("fills the height of its scroll parent once it holds many rows and reveals a row", async () => {
    const many = Array.from({ length: 150 }, (_, index) => ({
      id: `r${index}`,
      name: `service ${index}`,
      count: index,
    }))
    const { rerender } = render(
      <div style={{ overflowY: "auto" }}>
        <DataGrid
          label="Many"
          rows={many}
          columns={columns()}
          rowId={rowId}
          revealRowId="r140"
          keepScrollOnPrepend
        />
      </div>
    )
    const grid = await screen.findByRole("grid", { name: "Many" })
    const box = must(
      grid.closest<HTMLElement>("[data-dom-layout]") ?? undefined
    )
    expect(box).toHaveAttribute("data-dom-layout", "normal")
    await waitFor(() => {
      expect(box.style.height).not.toBe("")
    })
    act(() => {
      window.dispatchEvent(new Event("resize"))
    })
    rerender(
      <div>
        <DataGrid
          label="Many"
          rows={[{ id: "new", name: "new service", count: 0 }, ...many]}
          columns={columns()}
          rowId={rowId}
          revealRowId="r1"
          keepScrollOnPrepend
        />
      </div>
    )
    expect(
      await screen.findByRole("grid", { name: "Many" })
    ).toBeInTheDocument()
  })

  it("keeps the rows in reading order when the same rows come back reordered", async () => {
    const { rerender } = render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns()}
        rowId={rowId}
      />
    )
    await screen.findByRole("button", { name: "Open cart" })
    const names = () =>
      screen
        .getAllByRole("button", { name: /^Open / })
        .map((button) => button.getAttribute("aria-label"))
    rerender(
      <DataGrid
        label="Services"
        rows={rows.toReversed()}
        columns={columns()}
        rowId={rowId}
      />
    )
    await waitFor(() =>
      expect(names()).toEqual(["Open search", "Open cart", "Open checkout"])
    )
  })

  it("moves focus to the next row's control after a row is removed", async () => {
    const { rerender } = render(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns()}
        rowId={rowId}
      />
    )
    await screen.findByRole("button", { name: "Open cart" })
    const removal = { rowId: "b", control: "button" }
    rerender(
      <DataGrid
        label="Services"
        rows={rows}
        columns={columns()}
        rowId={rowId}
        focusAfterRemoving={removal}
      />
    )
    rerender(
      <DataGrid
        label="Services"
        rows={rows.filter((row) => row.id !== "b")}
        columns={columns()}
        rowId={rowId}
        focusAfterRemoving={removal}
      />
    )
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Open search" })).toHaveFocus()
    })
  })

  it("leaves focus alone when it sits outside the grid", async () => {
    const { rerender } = render(
      <>
        <input aria-label="Elsewhere" />
        <DataGrid
          label="Services"
          rows={rows}
          columns={columns()}
          rowId={rowId}
        />
      </>
    )
    await screen.findByRole("button", { name: "Open cart" })
    const removal = { rowId: "c", control: "button" }
    rerender(
      <>
        <input aria-label="Elsewhere" />
        <DataGrid
          label="Services"
          rows={rows}
          columns={columns()}
          rowId={rowId}
          focusAfterRemoving={removal}
        />
      </>
    )
    const elsewhere = screen.getByRole("textbox", { name: "Elsewhere" })
    act(() => {
      elsewhere.focus()
    })
    rerender(
      <>
        <input aria-label="Elsewhere" />
        <DataGrid
          label="Services"
          rows={rows.slice(0, 2)}
          columns={columns()}
          rowId={rowId}
          focusAfterRemoving={removal}
        />
      </>
    )
    await waitFor(() => {
      expect(screen.queryByText("search")).not.toBeInTheDocument()
    })
    expect(elsewhere).toHaveFocus()
  })
})
