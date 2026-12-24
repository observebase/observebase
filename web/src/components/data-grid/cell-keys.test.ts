import type { GridApi } from "ag-grid-community"
import { afterEach, describe, expect, it, vi } from "vitest"

import { barColumnMinWidth, barShare, markerShare, textWidthCh } from "./bar"
import {
  cellKeyAction,
  focusEntryCell,
  handleCellKey,
  keepKeysOnFocusedControl,
  leaveGridOnTab,
} from "./cell-keys"
import { drawnColumns, drawnRows } from "./grid-dom"
import { tabStaysInHeader } from "./header-keys"

afterEach(() => {
  document.body.replaceChildren()
})

function html(markup: string): HTMLElement {
  const host = document.createElement("div")
  host.append(
    ...Array.from(
      new DOMParser().parseFromString(markup, "text/html").body.childNodes
    )
  )
  document.body.append(host)
  return host
}

function byId(id: string): HTMLElement {
  const element = document.getElementById(id)
  if (element === null) throw new Error(`no #${id}`)
  return element
}

function key(target: HTMLElement, name: string, shift = false) {
  const event = new KeyboardEvent("keydown", {
    key: name,
    shiftKey: shift,
    bubbles: true,
    cancelable: true,
  })
  Object.defineProperty(event, "target", { value: target })
  return event
}

describe("cellKeyAction", () => {
  it.each([
    [
      "Tab from the cell leaves the grid",
      "Tab",
      false,
      0,
      2,
      { kind: "leave" },
    ],
    [
      "Tab moves to the next control",
      "Tab",
      false,
      1,
      2,
      { kind: "focus", stop: 2 },
    ],
    ["Tab past the last control leaves", "Tab", false, 2, 2, { kind: "leave" }],
    [
      "Shift+Tab moves back a control",
      "Tab",
      true,
      2,
      2,
      { kind: "focus", stop: 1 },
    ],
    [
      "Shift+Tab from the first control leaves",
      "Tab",
      true,
      1,
      2,
      { kind: "leave" },
    ],
    ["keys outside the cell are ignored", "Enter", false, -1, 2, null],
    [
      "Escape returns to the cell",
      "Escape",
      false,
      2,
      2,
      { kind: "focus", stop: 0 },
    ],
    ["Escape on the cell does nothing", "Escape", false, 0, 2, null],
    [
      "Enter on a control clicks it",
      "Enter",
      false,
      1,
      2,
      { kind: "click", stop: 1 },
    ],
    [
      "Enter on a cell without controls does nothing",
      "Enter",
      false,
      0,
      0,
      null,
    ],
    [
      "Enter on a cell with one control clicks it",
      "Enter",
      false,
      0,
      1,
      { kind: "click", stop: 1 },
    ],
    [
      "Enter on a cell with controls enters it",
      "Enter",
      false,
      0,
      3,
      { kind: "focus", stop: 1 },
    ],
    ["other keys are ignored", "x", false, 0, 3, null],
  ] as const)("%s", (_, name, shift, stop, count, action) => {
    expect(cellKeyAction(name, shift, stop, count)).toEqual(action)
  })

  it("never lets AG Grid move Tab between cells", () => {
    expect(leaveGridOnTab()).toBe(false)
  })
})

describe("handleCellKey", () => {
  function grid() {
    html(`
      <button id="before">Before</button>
      <div id="grid"><div role="grid">
        <div role="columnheader" id="header"><button id="sort">Sort</button><button id="menu">Menu</button></div>
        <div class="ag-cell" id="cell" tabindex="-1">
          <a id="link" href="/x">Open</a>
          <button id="act">Act</button>
          <input id="field" />
        </div>
        <div class="ag-cell" id="single" tabindex="-1"><button id="only">Only</button></div>
      </div></div>
      <button id="after">After</button>
    `)
    return byId("grid")
  }

  it("enters a cell's controls with Enter and returns with Escape", () => {
    const root = grid()
    const enter = key(byId("cell"), "Enter")
    handleCellKey(enter, root)
    expect(enter.defaultPrevented).toBe(true)
    expect(document.activeElement).toBe(byId("link"))
    handleCellKey(key(byId("act"), "Escape"), root)
    expect(document.activeElement).toBe(byId("cell"))
  })

  it("clicks the only control of a cell with Enter", () => {
    const root = grid()
    const click = vi.fn()
    byId("only").addEventListener("click", click)
    handleCellKey(key(byId("single"), "Enter"), root)
    expect(click).toHaveBeenCalledOnce()
  })

  it("moves between a cell's controls with Tab", () => {
    const root = grid()
    handleCellKey(key(byId("link"), "Tab"), root)
    expect(document.activeElement).toBe(byId("act"))
    handleCellKey(key(byId("act"), "Tab", true), root)
    expect(document.activeElement).toBe(byId("link"))
  })

  it("leaves the grid with Tab from the cell", () => {
    const root = grid()
    const forward = key(byId("cell"), "Tab")
    handleCellKey(forward, root)
    expect(forward.defaultPrevented).toBe(true)
    expect(document.activeElement).toBe(byId("after"))
    handleCellKey(key(byId("cell"), "Tab", true), root)
    expect(document.activeElement).toBe(byId("before"))
  })

  it("leaves Enter in a field to the field", () => {
    const root = grid()
    const enter = key(byId("field"), "Enter")
    handleCellKey(enter, root)
    expect(enter.defaultPrevented).toBe(false)
  })

  it("keeps Tab between a header's controls and leaves after the last", () => {
    const root = grid()
    const inside = key(byId("sort"), "Tab")
    handleCellKey(inside, root)
    expect(inside.defaultPrevented).toBe(false)
    const out = key(byId("menu"), "Tab")
    handleCellKey(out, root)
    expect(out.defaultPrevented).toBe(true)
    expect(document.activeElement).toBe(byId("after"))
  })

  it("ignores keys on elements outside its cells", () => {
    const root = grid()
    const event = key(byId("after"), "Enter")
    handleCellKey(event, root)
    expect(event.defaultPrevented).toBe(false)
  })

  it("leaves cells of a nested grid to that grid", () => {
    html(`
      <div id="outer"><div role="grid">
        <div class="ag-full-width-row" id="row">
          <div role="grid" id="inner"><div class="ag-cell" id="nested"><button>Go</button></div></div>
        </div>
      </div></div>
    `)
    const event = key(byId("nested"), "Enter")
    handleCellKey(event, byId("outer"))
    expect(event.defaultPrevented).toBe(false)
  })
})

describe("keepKeysOnFocusedControl", () => {
  function cell() {
    html(`
      <div class="ag-cell" id="cell">
        <a id="link" href="/x">Open</a>
        <button id="button">Go</button>
        <input id="input" />
      </div>
    `)
  }

  it.each([
    ["Enter on a button", "button", "Enter", true],
    ["Space on a button", "button", " ", true],
    ["an arrow on a button", "button", "ArrowDown", true],
    ["an arrow on a link", "link", "ArrowDown", false],
    ["Home in a field", "input", "Home", true],
    ["Home on a button", "button", "Home", false],
    ["a letter on a button", "button", "a", false],
    ["Enter on the cell itself", "cell", "Enter", false],
  ])("keeps %s: %s", (_, id, name, kept) => {
    cell()
    expect(keepKeysOnFocusedControl({ event: key(byId(id), name) })).toBe(kept)
  })

  it("ignores events without an element target", () => {
    const event = new KeyboardEvent("keydown", { key: "Enter" })
    expect(keepKeysOnFocusedControl({ event })).toBe(false)
  })
})

describe("tabStaysInHeader", () => {
  it("keeps Tab inside a header with more controls", () => {
    html(
      `<div role="columnheader"><button id="a">A</button><button id="b">B</button></div><button id="c">C</button>`
    )
    expect(tabStaysInHeader(key(byId("a"), "Tab"))).toBe(true)
    expect(tabStaysInHeader(key(byId("b"), "Tab"))).toBe(false)
    expect(tabStaysInHeader(key(byId("b"), "Tab", true))).toBe(true)
    expect(tabStaysInHeader(key(byId("a"), "Tab", true))).toBe(false)
    expect(tabStaysInHeader(key(byId("a"), "Enter"))).toBe(false)
    expect(tabStaysInHeader(key(byId("c"), "Tab"))).toBe(false)
  })

  it("does nothing in a header without controls", () => {
    html(`<div role="columnheader" id="h" tabindex="-1">Name</div>`)
    expect(tabStaysInHeader(key(byId("h"), "Tab"))).toBe(false)
  })
})

describe("focusEntryCell", () => {
  function column(id: string) {
    return { getColId: () => id }
  }

  function api(options: {
    columns: string[]
    focused?: {
      rowIndex: number
      column: string
      rowPinned?: "top" | "bottom" | null
    } | null
    rows?: number
    pinned?: number
  }) {
    const columns = options.columns.map(column)
    const setFocusedCell = vi.fn()
    const focused =
      options.focused === undefined || options.focused === null
        ? null
        : {
            rowIndex: options.focused.rowIndex,
            column: column(options.focused.column),
            rowPinned: options.focused.rowPinned ?? null,
          }
    const fake = {
      getAllDisplayedColumns: () => columns,
      getFocusedCell: () => focused,
      getDisplayedRowCount: () => options.rows ?? 0,
      getPinnedTopRowCount: () => options.pinned ?? 0,
      getPinnedBottomRowCount: () => options.pinned ?? 0,
      setFocusedCell,
    }
    return { api: fake as unknown as GridApi, setFocusedCell, columns }
  }

  it("does nothing without columns", () => {
    expect(focusEntryCell(api({ columns: [] }))).toBe(false)
  })

  it("returns to the last focused cell", () => {
    const grid = api({
      columns: ["a", "b"],
      focused: { rowIndex: 2, column: "b" },
      rows: 5,
    })
    expect(focusEntryCell(grid)).toBe(true)
    expect(grid.setFocusedCell).toHaveBeenCalledWith(2, grid.columns[1], null)
  })

  it("falls back to the first column when the focused one is gone", () => {
    const grid = api({
      columns: ["a"],
      focused: { rowIndex: 0, column: "gone" },
      rows: 1,
    })
    expect(focusEntryCell(grid)).toBe(true)
    expect(grid.setFocusedCell).toHaveBeenCalledWith(0, grid.columns[0], null)
  })

  it.each(["top", "bottom"] as const)(
    "returns to a pinned %s row that still exists",
    (pinned) => {
      const grid = api({
        columns: ["a"],
        focused: { rowIndex: 0, column: "a", rowPinned: pinned },
        pinned: 1,
      })
      expect(focusEntryCell(grid)).toBe(true)
      expect(grid.setFocusedCell).toHaveBeenCalledWith(
        0,
        grid.columns[0],
        pinned
      )
    }
  )

  it("starts at the first cell when the focused row is gone", () => {
    const grid = api({
      columns: ["a"],
      focused: { rowIndex: 9, column: "a" },
      rows: 2,
    })
    expect(focusEntryCell(grid)).toBe(true)
    expect(grid.setFocusedCell).toHaveBeenCalledWith(0, grid.columns[0])
  })

  it("does nothing in an empty grid", () => {
    expect(focusEntryCell(api({ columns: ["a"], rows: 0 }))).toBe(false)
  })
})

describe("grid DOM", () => {
  it("finds the first drawn header and row per id", () => {
    const root = html(`
      <div role="columnheader" col-id="a" id="a1"></div>
      <div role="columnheader" col-id="a" id="a2"></div>
      <div role="columnheader" id="none"></div>
      <div role="row" row-id="r1" id="r1"></div>
    `)
    expect(
      [...drawnColumns(root).entries()].map(([id, element]) => [id, element.id])
    ).toEqual([["a", "a1"]])
    expect([...drawnRows(root).keys()]).toEqual(["r1"])
  })
})

describe("bar cells", () => {
  it.each([
    [[], 1],
    [["ab"], 2],
    [["a", "abcdef"], 6],
    [["x".repeat(40)], 16],
  ])("sizes text %j to %i characters", (texts, width) => {
    expect(textWidthCh(texts)).toBe(width)
  })

  it.each([
    [null, 10, 0],
    [Number.NaN, 10, 0],
    [5, 0, 0],
    [5, 10, 0.5],
    [-1, 10, 0],
    [20, 10, 1],
  ])("fills %s of %s as %s", (value, max, share) => {
    expect(barShare(value, max)).toBe(share)
  })

  it.each([
    [null, 10, null],
    [5, 0, null],
    [11, 10, null],
    [5, 10, 0.5],
  ])("marks %s of %s at %s", (value, max, share) => {
    expect(markerShare(value, max)).toBe(share)
  })

  it("leaves room for the text, gap, bar and padding", () => {
    expect(barColumnMinWidth(4)).toBe(32 + 10 + 40 + 28)
    expect(barColumnMinWidth(3, 7.5)).toBe(23 + 10 + 40 + 28)
  })
})
