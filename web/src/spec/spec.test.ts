import { describe, expect, it } from "vitest"

import {
  allPanels,
  compileAnchoredPattern,
  compileNamePattern,
  datasourceRefType,
  datasourceVariableDefaults,
  datasourceVariableName,
  displayWithDefaults,
  findPanel,
  isDashboardQuery,
  isDataPanel,
  isDefaultDisplayValue,
  isExpressionQuery,
  isLayoutPanelShape,
  isPanelQuery,
  isRowPanel,
  panelTitle,
  queryRef,
  resolveDatasourceRef,
  reusesPanel,
  sourcePanelOf,
  type Dashboard,
  type DataPanel,
  type Variable,
} from "./index"

const stat: DataPanel = {
  id: "s",
  type: "stat",
  title: "S",
  gridPos: { x: 0, y: 0, w: 6, h: 4 },
  datasource: "ch",
  queries: [{ query: "SELECT 1" }],
}

const reuser: DataPanel = {
  id: "r1",
  type: "table",
  title: "R",
  gridPos: { x: 6, y: 0, w: 6, h: 4 },
  datasource: "ch",
  queries: [{ source: { panel: "s" } }],
}

const spec: Dashboard = {
  specVersion: "0",
  title: "T",
  time: { from: "now-1h", to: "now" },
  panels: [
    stat,
    {
      id: "row",
      type: "row",
      title: "Row",
      gridPos: { x: 0, y: 4, w: 24, h: 1 },
      panels: [reuser],
    },
  ],
}

describe("patterns", () => {
  it.each([
    ["web-.*", "web-1", true],
    ["web", "web-1", false],
    ["(", "x", null],
  ])("anchors %s", (pattern, value, matches) => {
    const regex = compileAnchoredPattern(pattern)
    expect(regex === null ? null : regex.test(value)).toBe(matches)
  })

  it.each([
    ["/WEB/i", "a-web-b", true],
    ["/web/gy", "a-web", true],
    ["/WEB/ig", "a-web", true],
    ["/WEB/gi", "a-web", true],
    ["/WEB/sim", "a-web", true],
    ["/WEB/ii", "a-web", true],
    ["/we.b/s", "we\nb", true],
    ["/\\u{1F600}/u", "\u{1F600}", true],
    ["/a/dg", "a", true],
    ["/a/uv", "a", null],
    ["/a/x", "a", null],
    ["/web", "web", null],
    ["/(/", "x", null],
    ["web", "web", true],
  ])("compiles the name pattern %s", (pattern, value, matches) => {
    const regex = compileNamePattern(pattern)
    expect(regex === null ? null : regex.test(value)).toBe(matches)
  })
})

describe("datasource references", () => {
  const variables: Variable[] = [
    {
      name: "ds",
      type: "datasource",
      datasourceType: "prometheus",
      default: "prom",
    },
    { name: "env", type: "custom", options: ["a"] },
  ]

  it.each([
    ["${ds}", "ds"],
    ["ds", undefined],
    ["${1ds}", undefined],
  ])("reads the variable name of %s", (ref, name) => {
    expect(datasourceVariableName(ref)).toBe(name)
  })

  it.each([
    ["prom", {}, "prom"],
    ["${ds}", { ds: ["p1"] }, "p1"],
    ["${ds}", { ds: ["p1", "p2"] }, undefined],
    ["${ds}", { ds: ["$__all"] }, undefined],
    ["${ds}", {}, undefined],
  ])("resolves %s with %j", (ref, selections, uid) => {
    expect(resolveDatasourceRef(ref, selections)).toBe(uid)
  })

  it("types a uid by lookup and a variable by its declared type", () => {
    const typeOf = (uid: string) => (uid === "ch" ? "clickhouse" : undefined)
    expect(datasourceRefType("ch", variables, typeOf)).toBe("clickhouse")
    expect(datasourceRefType("${ds}", variables, typeOf)).toBe("prometheus")
    expect(datasourceRefType("${env}", variables, typeOf)).toBeUndefined()
  })

  it("selects each datasource variable's default", () => {
    expect(datasourceVariableDefaults(variables)).toEqual({ ds: ["prom"] })
  })
})

describe("display defaults", () => {
  it("fills defaults under the given values and drops undefined ones", () => {
    const display = displayWithDefaults("stat", {
      graph: false,
      colorMode: undefined,
    })
    expect(display).toMatchObject({ graph: false, colorMode: "value" })
  })

  it("copies defaults so a caller cannot change them", () => {
    const first = displayWithDefaults("table", null)
    for (const key of Object.keys(first)) first[key] = "changed"
    expect(displayWithDefaults("table", null)).not.toEqual(first)
  })

  it.each([
    ["stat", "colorMode", "value", true],
    ["stat", "colorMode", "background", false],
    ["stat", "colorMode", { value: true }, false],
    ["stat", "unknown", undefined, false],
    ["dashlist", "nope", 1, false],
  ] as const)(
    "knows whether %s %s=%j is the default",
    (type, key, value, is) => {
      expect(isDefaultDisplayValue(type, key, value)).toBe(is)
    }
  )

  it.each([
    [["value", "percent"], true],
    [["percent", "value"], false],
    [["value"], false],
    [{ value: true }, false],
  ])("compares the piechart legend %j by value", (value, is) => {
    expect(isDefaultDisplayValue("piechart", "legendShow", value)).toBe(is)
  })
})

describe("panels", () => {
  it("walks panels and rows with JSON pointers", () => {
    expect(
      allPanels(spec).map(({ panel, pointer, row }) => [
        panel.id,
        pointer,
        row?.id,
      ])
    ).toEqual([
      ["s", "/panels/0", undefined],
      ["row", "/panels/1", undefined],
      ["r1", "/panels/1/panels/0", "row"],
    ])
    expect(findPanel(spec, "r1")?.row?.id).toBe("row")
    expect(findPanel(spec, "x")).toBeUndefined()
  })

  it("tells panel kinds apart", () => {
    const row = findPanel(spec, "row")?.panel
    expect(row && isRowPanel(row)).toBe(true)
    expect(row && isDataPanel(row)).toBe(false)
    expect(isDataPanel(stat)).toBe(true)
    expect(isLayoutPanelShape(stat)).toBe(true)
    expect(isLayoutPanelShape(row)).toBe(false)
    expect(isLayoutPanelShape({ id: 1, type: "stat" })).toBe(false)
    expect(isLayoutPanelShape(null)).toBe(false)
  })

  it("titles a panel by its id when it has no title", () => {
    expect(panelTitle({ id: "p", title: "CPU" })).toBe("CPU")
    expect(panelTitle({ id: "p" })).toBe("p")
  })

  it("classifies queries and names them by letter", () => {
    const expression = {
      ref: "B",
      expression: { type: "math" as const, math: "$A + 1" },
    }
    expect(isExpressionQuery(expression)).toBe(true)
    expect(isDashboardQuery({ source: { panel: "s" } })).toBe(true)
    expect(isPanelQuery({ query: "up" })).toBe(true)
    expect(queryRef({ query: "up" }, 2)).toBe("C")
    expect(queryRef({ query: "up", ref: "cpu" }, 0)).toBe("cpu")
  })

  it("finds the panel whose data another panel reuses", () => {
    expect(reusesPanel(reuser)).toBe(true)
    expect(reusesPanel(stat)).toBe(false)
    expect(sourcePanelOf(spec, reuser)?.id).toBe("s")
    expect(sourcePanelOf(spec, stat)).toBeUndefined()
    expect(
      sourcePanelOf(spec, {
        ...reuser,
        queries: [{ source: { panel: "row" } }],
      })
    ).toBeUndefined()
  })
})
