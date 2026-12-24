import { describe, expect, it } from "vitest"

import { groupChanges, panelTitles, type DiffChange } from "./diff-groups"

const titles = {
  from: new Map([
    ["p1", "Old CPU"],
    ["gone", "Gone"],
  ]),
  to: new Map([
    ["p2", "Errors"],
    ["p1", "CPU"],
  ]),
}

function fields(changes: DiffChange[]) {
  return groupChanges(changes, titles).map(({ key, label, changes: list }) => ({
    key,
    label,
    fields: list.map(({ field }) => field),
  }))
}

describe("panel titles", () => {
  it("reads titles from nested panels, using the id when a title is missing", () => {
    expect(
      panelTitles({
        panels: [
          null,
          { id: "a", title: "A" },
          { id: 2, title: "number id" },
          { title: "no id" },
          { id: "row", panels: [{ id: "b" }, { id: "c", title: 3 }] },
        ],
      })
    ).toEqual(
      new Map([
        ["a", "A"],
        ["row", "row"],
        ["b", "b"],
        ["c", "c"],
      ])
    )
  })

  it.each<[unknown]>([[null], ["spec"], [{}], [{ panels: {} }]])(
    "reads no titles from %j",
    (spec) => {
      expect(panelTitles(spec).size).toBe(0)
    }
  )
})

describe("group changes", () => {
  it("puts dashboard settings first, panels in their new order, removed panels, then variables", () => {
    expect(
      fields([
        { op: "replace", path: "/variables/env/default", from: "a", to: "b" },
        { op: "remove", path: "/panels/gone" },
        { op: "replace", path: "/panels/p1/title" },
        { op: "replace", path: "/panels/p2/gridPos/w" },
        { op: "replace", path: "/panels/p2/gridPos/h" },
        { op: "replace", path: "/time/from" },
        { op: "add", path: "/variables/env/label" },
        { op: "add", path: "/panels/new/type" },
      ])
    ).toEqual([
      { key: "dashboard", label: "Dashboard settings", fields: ["time.from"] },
      {
        key: "panel:p2",
        label: 'Panel "Errors"',
        fields: ["size"],
      },
      { key: "panel:p1", label: 'Panel "CPU"', fields: ["title"] },
      { key: "panel:gone", label: 'Panel "Gone"', fields: [""] },
      { key: "panel:new", label: 'Panel "new"', fields: ["type"] },
      {
        key: "variable:env",
        label: 'Variable "env"',
        fields: ["default", "label"],
      },
    ])
  })

  it("names whole-dashboard and top-level order changes", () => {
    expect(
      fields([
        { op: "replace", path: "" },
        { op: "reorder", path: "/panels" },
        { op: "reorder", path: "/variables" },
        { op: "reorder", path: "/tags" },
        { op: "replace", path: "/variables" },
        { op: "replace", path: "/a~1b/c~0d" },
      ])[0]?.fields
    ).toEqual([
      "whole dashboard",
      "panel order",
      "variable order",
      "tags",
      "variables",
      "a/b.c~d",
    ])
  })

  it("writes a panel's moves and resizes as one change in words", () => {
    expect(
      groupChanges(
        [
          { op: "replace", path: "/panels/p1/gridPos/h", from: 8, to: 4 },
          { op: "replace", path: "/panels/p1/gridPos/w", from: 12, to: 9 },
          { op: "replace", path: "/panels/p1/gridPos/x", from: 0, to: 11 },
          { op: "add", path: "/panels/p1/responsive", to: false },
          { op: "replace", path: "/panels/p1/title", from: "a", to: "b" },
        ],
        titles
      )[0]?.changes
    ).toEqual([
      {
        op: "replace",
        field: "position and size",
        from: "Column 1, 12 columns wide, 8 rows high",
        to: "Column 12, 9 columns wide, 4 rows high",
        inWords: true,
      },
      {
        op: "replace",
        field: "on narrow screens",
        from: "Widens to fit when it is too narrow",
        to: "Keeps its size",
        inWords: true,
      },
      { op: "replace", field: "title", from: "a", to: "b" },
    ])
  })

  it("names a move alone, a resize alone and a whole gridPos change", () => {
    const only = (changes: DiffChange[]) =>
      groupChanges(changes, titles)[0]?.changes[0]
    expect(
      only([{ op: "replace", path: "/panels/p1/gridPos/y", from: 0, to: 1 }])
    ).toEqual({
      op: "replace",
      field: "position",
      from: "Row 1",
      to: "Row 2",
      inWords: true,
    })
    expect(
      only([{ op: "replace", path: "/panels/p1/gridPos/w", from: 1, to: 2 }])
    ).toEqual({
      op: "replace",
      field: "size",
      from: "1 column wide",
      to: "2 columns wide",
      inWords: true,
    })
    expect(
      only([
        {
          op: "replace",
          path: "/panels/p1/gridPos",
          from: { x: 0, y: 0, w: 6, h: 1 },
          to: { x: 6, y: 0, w: 6, h: 2 },
        },
      ])
    ).toEqual({
      op: "replace",
      field: "position and size",
      from: "Column 1, 1 row high",
      to: "Column 7, 2 rows high",
      inWords: true,
    })
  })

  it("groups a nested panel's change under the innermost panel", () => {
    expect(
      fields([{ op: "replace", path: "/panels/row/panels/p1/title" }])
    ).toEqual([{ key: "panel:p1", label: 'Panel "CPU"', fields: ["title"] }])
  })

  it.each<[DiffChange["op"], string, string]>([
    ["reorder", "/panels/p1/queries", "query order"],
    ["reorder", "/panels/p1/overrides", "override order"],
    ["reorder", "/panels/p1/panels", "panel order"],
    ["reorder", "/panels/p1/links", "links"],
    ["reorder", "/panels/p1/toString", "toString"],
    ["replace", "/panels/p1/queries", "queries"],
    ["reorder", "/panels/p1/queries/A/x", "queries.A.x"],
    [
      "replace",
      "/panels/p1/overrides/field:cpu/unit",
      'override field "cpu" > unit',
    ],
    ["add", "/panels/p1/overrides/regex:a:b", 'override regex "a:b"'],
    ["add", "/panels/p1/overrides/plain", "overrides.plain"],
    ["add", "/panels/p1/overrides", "overrides"],
  ])("names a %s of %s as %s", (op, path, field) => {
    expect(fields([{ op, path }])[0]?.fields).toEqual([field])
  })

  it("keeps the values a change carries and has no groups without changes", () => {
    expect(
      groupChanges(
        [{ op: "replace", path: "/title", from: "a", to: "b" }],
        titles
      )[0]?.changes
    ).toEqual([{ op: "replace", field: "title", from: "a", to: "b" }])
    expect(groupChanges([], titles)).toEqual([])
  })

  describe("a panel that moves into or out of a row", () => {
    const table = {
      id: "t",
      type: "table",
      title: "QA table",
      gridPos: { x: 0, y: 0, w: 12, h: 8 },
    }
    const logs = {
      id: "l",
      type: "logs",
      title: "QA logs",
      gridPos: { x: 12, y: 0, w: 12, h: 8 },
    }
    const tableInRow = { ...table, gridPos: { x: 0, y: 1, w: 12, h: 8 } }
    const logsInRow = {
      ...logs,
      title: "QA logs, renamed",
      gridPos: { x: 12, y: 1, w: 12, h: 8 },
    }
    const row = {
      id: "r",
      type: "row",
      title: "QA rows",
      gridPos: { x: 0, y: 0, w: 24, h: 1 },
      panels: [tableInRow, logsInRow],
    }
    const flat = panelTitles({ panels: [table, logs] })
    const nested = panelTitles({ panels: [row] })

    function moved(groups: ReturnType<typeof groupChanges>, id: string) {
      return groups.find((group) => group.key === `panel:${id}`)?.changes
    }

    it("reads as moved into the row, with both panel values kept", () => {
      const groups = groupChanges(
        [
          { op: "remove", path: "/panels/t", from: table },
          { op: "remove", path: "/panels/l", from: logs },
          { op: "add", path: "/panels/r", to: row },
        ],
        { from: flat, to: nested }
      )
      expect(moved(groups, "t")).toEqual([
        {
          op: "replace",
          field: "",
          from: table,
          to: tableInRow,
          moved: { from: "No row", to: 'Row "QA rows"', label: "Moved" },
        },
      ])
      expect(moved(groups, "r")).toEqual([
        { op: "add", field: "", from: undefined, to: row },
      ])
      expect(
        groups.flatMap((group) => group.changes.map((c) => c.op))
      ).not.toContain("remove")
    })

    it("says moved and changed when more than the position differs", () => {
      const groups = groupChanges(
        [
          { op: "remove", path: "/panels/l", from: logs },
          { op: "add", path: "/panels/r", to: row },
        ],
        { from: flat, to: nested }
      )
      expect(moved(groups, "l")).toEqual([
        {
          op: "replace",
          field: "",
          from: logs,
          to: logsInRow,
          moved: {
            from: "No row",
            to: 'Row "QA rows"',
            label: "Moved and changed",
          },
        },
      ])
    })

    it("reads as moved out of a removed row", () => {
      const groups = groupChanges(
        [
          { op: "remove", path: "/panels/r", from: row },
          { op: "add", path: "/panels/t", to: table },
          { op: "add", path: "/panels/l", to: logs },
        ],
        { from: nested, to: flat }
      )
      expect(moved(groups, "t")?.[0]?.moved).toEqual({
        from: 'Row "QA rows"',
        to: "No row",
        label: "Moved",
      })
      expect(moved(groups, "l")?.[0]?.moved?.label).toBe("Moved and changed")
      expect(moved(groups, "r")?.map((change) => change.op)).toEqual(["remove"])
    })

    it("reads as moved between two rows that stay", () => {
      const groups = groupChanges(
        [
          { op: "remove", path: "/panels/a/panels/t", from: table },
          { op: "add", path: "/panels/b/panels/t", to: table },
        ],
        {
          from: new Map([
            ["a", "First"],
            ["t", "QA table"],
          ]),
          to: new Map([
            ["b", "Second"],
            ["t", "QA table"],
          ]),
        }
      )
      expect(groups.map((group) => group.key)).toEqual(["panel:t"])
      expect(moved(groups, "t")?.[0]?.moved).toEqual({
        from: 'Row "First"',
        to: 'Row "Second"',
        label: "Moved",
      })
    })
  })
})
