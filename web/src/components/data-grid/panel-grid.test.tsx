import { createRef } from "react"
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import {
  footerRowId,
  PanelGrid,
  type PanelGridColumn,
  type PanelGridHandle,
} from "./panel-grid"

type Row = { id: string; name: string; value: number }

const rows: Row[] = [
  { id: "a", name: "checkout", value: 12 },
  { id: "b", name: "cart", value: 3 },
]

function columns(onSort?: () => void): PanelGridColumn<Row>[] {
  return [
    {
      id: "name",
      label: "Service",
      cell: (row) => <button type="button">{row.name}</button>,
      sort: "ascending",
      ...(onSort === undefined ? {} : { onSort }),
      footer: () => "Total",
      pinned: true,
      wrapHeader: true,
    },
    {
      id: "value",
      label: "Requests",
      header: () => <span>Req/s</span>,
      cell: (row) => String(row.value),
      cellStyle: (row) => ({
        backgroundColor: row.value > 10 ? "red" : "green",
      }),
      footer: () => "15",
      width: 120,
      minWidth: 80,
      autoHeight: true,
    },
  ]
}

describe("PanelGrid", () => {
  it("draws rows, headers, footers and its label", async () => {
    render(
      <PanelGrid
        label="Requests by service"
        rows={rows}
        columns={columns()}
        rowId={(row) => row.id}
        rowHeight={28}
        headerHeight={30}
        footerRows={1}
        sizeToContent
        height="rows"
        look="legend"
      />
    )
    const grid = await screen.findByRole("grid", {
      name: "Requests by service",
    })
    expect(
      await within(grid).findByRole("button", { name: "checkout" })
    ).toBeInTheDocument()
    expect(within(grid).getByText("Req/s")).toBeInTheDocument()
    expect(within(grid).getByText("Service")).toBeInTheDocument()
    expect(within(grid).getByText("Total")).toBeInTheDocument()
    expect(within(grid).getByText("15")).toBeInTheDocument()
    expect(within(grid).getByText("12").closest(".ag-cell")).toHaveStyle({
      backgroundColor: "red",
    })
    expect(footerRowId(2)).toBe("footer:2")
  })

  it("sorts from the keyboard on a sortable header", async () => {
    const sort = vi.fn()
    render(
      <PanelGrid
        label="Requests"
        rows={rows}
        columns={columns(sort)}
        rowId={(row) => row.id}
        rowHeight={28}
        headerHeight={30}
      />
    )
    await screen.findByRole("grid", { name: "Requests" })
    const header = await waitFor(() => {
      const found = document.querySelector<HTMLElement>("[aria-sort=ascending]")
      expect(found).not.toBeNull()
      return found
    })
    if (header === null) return
    fireEvent.keyDown(header, { key: "Enter" })
    fireEvent.keyDown(header, { key: "x" })
    expect(sort).toHaveBeenCalledOnce()
  })

  it("renders opened details under their row and relabels itself", async () => {
    const { rerender } = render(
      <PanelGrid
        label="Logs"
        rows={rows}
        columns={columns()}
        rowId={(row) => row.id}
        rowHeight={28}
        headerHeight={30}
        details={{
          open: new Set(["a"]),
          render: (row) => <p>Detail of {row.name}</p>,
        }}
      />
    )
    expect(await screen.findByText("Detail of checkout")).toBeInTheDocument()
    expect(screen.queryByText("Detail of cart")).not.toBeInTheDocument()
    rerender(
      <PanelGrid
        label="Logs again"
        rows={rows}
        columns={columns()}
        rowId={(row) => row.id}
        rowHeight={28}
        headerHeight={30}
      />
    )
    expect(
      await screen.findByRole("grid", { name: "Logs again" })
    ).toBeInTheDocument()
  })

  it("reveals a row now or once it is drawn", async () => {
    const ref = createRef<PanelGridHandle>()
    const onLayout = vi.fn()
    const { rerender } = render(
      <PanelGrid
        ref={ref}
        label="Rows"
        rows={rows}
        columns={columns()}
        rowId={(row) => row.id}
        rowHeight={28}
        headerHeight={30}
        onLayout={onLayout}
      />
    )
    await screen.findByRole("button", { name: "checkout" })
    act(() => {
      ref.current?.reveal("a")
      ref.current?.reveal("later")
    })
    rerender(
      <PanelGrid
        ref={ref}
        label="Rows"
        rows={[...rows, { id: "later", name: "search", value: 1 }]}
        columns={columns()}
        rowId={(row) => row.id}
        rowHeight={28}
        headerHeight={30}
        onLayout={onLayout}
      />
    )
    expect(
      await screen.findByRole("button", { name: "search" })
    ).toBeInTheDocument()
  })
})
