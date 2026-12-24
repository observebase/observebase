import { describe, expect, it } from "vitest"

import { must } from "@/panels/must"
import type { Variable } from "@/spec"

import { ALL } from "./search"
import {
  compareValues,
  describeFilter,
  keyHint,
  labelsBySavedFilter,
  listedFilterProblem,
  opsFor,
  parseFilter,
  parseFilters,
  validFilter,
} from "./variable-controls/adhoc"
import {
  AUTO,
  applyVariableChange,
  changeVars,
  isGroupByKey,
  normalizeMultiSelection,
  optionTexts,
  resolveSelections,
  sortSelections,
  splitVars,
  unknownValues,
  valuesRange,
  valuesRequests,
  variableDisplay,
} from "./variables"

const variables: Variable[] = [
  {
    name: "ds",
    type: "datasource",
    datasourceType: "prometheus",
    default: "prom",
  },
  {
    name: "job",
    type: "query",
    datasource: "${ds}",
    query: "label_values(job)",
  },
  {
    name: "env",
    type: "custom",
    options: ["prod", "staging"],
    multi: true,
    default: ["prod"],
  },
  { name: "team", type: "constant", value: "payments" },
  {
    name: "window",
    type: "interval",
    options: ["1m", "5m"],
    auto: true,
    default: "5m",
  },
  { name: "filter", type: "textbox", default: "x" },
  {
    name: "adhoc",
    type: "adhoc",
    datasource: "prom",
    default: [{ key: "service", operator: "=", value: "checkout" }],
  },
  { name: "by", type: "groupby", datasource: "prom", default: ["pod"] },
  {
    name: "all",
    type: "query",
    datasource: "prom",
    query: "q",
    includeAll: true,
  },
  { name: "secret", type: "custom", options: ["a"], skipUrlSync: true },
]

describe("resolveSelections", () => {
  it("falls back to each variable's default and waits for unloaded options", () => {
    expect(resolveSelections(variables, {}, {})).toEqual({
      selections: {
        env: ["prod"],
        team: ["payments"],
        window: ["5m"],
        filter: ["x"],
        adhoc: ["service|=|checkout"],
        by: ["pod"],
        all: [ALL],
      },
      pending: true,
      waiting: ["ds", "job", "secret"],
    })
  })

  it("takes valid values from the address and the first loaded option", () => {
    const resolved = resolveSelections(
      variables,
      {
        ds: ["other"],
        env: ["staging", ALL, ""],
        window: [AUTO],
        filter: ["typed"],
        adhoc: ["bad", "|pod|!=|a"],
        by: ["1bad", "node", "node"],
        all: ["x", ALL],
      },
      { ds: ["prom", "other"], job: ["api", "web"], secret: [] }
    )
    expect(resolved).toEqual({
      selections: {
        ds: ["other"],
        job: ["api"],
        env: ["staging"],
        team: ["payments"],
        window: [AUTO],
        filter: ["typed"],
        adhoc: ["|pod|!=|a"],
        by: ["node"],
        all: [ALL],
      },
      pending: false,
      waiting: [],
    })
  })

  it.each([
    ["adhoc", ["nonsense"], [""]],
    ["by", ["1bad"], [""]],
    ["window", ["7m"], ["5m"]],
    ["ds", ["gone"], ["prom"]],
  ])(
    "ignores an invalid %s value from the address",
    (name, values, expected) => {
      const { selections } = resolveSelections(
        variables,
        { [name]: values },
        { ds: ["prom"] }
      )
      expect(selections[name]).toEqual(expected)
    }
  )

  it("keeps an empty value only where a static option offers it", () => {
    const query: Variable = {
      name: "q",
      type: "query",
      datasource: "prom",
      query: "q",
      staticOptions: [{ text: "None", value: "" }],
    }
    expect(resolveSelections([query], { q: ["", "b"] }, {}).selections).toEqual(
      { q: [""] }
    )
  })

  it("chains each variable's request to the selections before it", () => {
    const requests = valuesRequests(variables.slice(0, 3), {}, { ds: ["prom"] })
    expect(requests).toEqual([
      { parents: {}, parentsReady: true },
      { parents: { ds: ["prom"] }, parentsReady: true },
      { parents: { ds: ["prom"] }, parentsReady: false },
    ])
  })
})

describe("resolveSelections without saved defaults", () => {
  const bare: Variable[] = [
    { name: "text", type: "textbox" },
    { name: "every", type: "interval", options: [] },
    { name: "step", type: "interval", options: ["1m", "5m"], default: "2m" },
    { name: "filters", type: "adhoc", datasource: "prom" },
    { name: "keys", type: "groupby", datasource: "prom" },
    { name: "ds", type: "datasource", datasourceType: "prometheus" },
    {
      name: "picked",
      type: "datasource",
      datasourceType: "loki",
      default: "x",
    },
    {
      name: "both",
      type: "custom",
      options: ["a", "b"],
      multi: true,
      default: ["a", ALL],
    },
  ]

  it("leaves a variable unset when nothing is saved, chosen or loaded", () => {
    expect(
      resolveSelections(bare, {}, { ds: [], picked: ["loki-a"] }).selections
    ).toEqual({
      text: [""],
      step: ["1m"],
      picked: ["loki-a"],
      both: [ALL],
    })
  })

  it("drops address values that name no filter, key or option", () => {
    expect(
      resolveSelections(
        bare,
        { filters: ["nonsense"], keys: ["1bad"], every: ["5m"] },
        { ds: [] }
      ).selections
    ).toMatchObject({ text: [""], step: ["1m"] })
    expect(
      resolveSelections(bare, { filters: ["nonsense"] }, {}).selections
    ).not.toHaveProperty("filters")
  })

  it("keeps a saved filter or key cleared when the address clears it", () => {
    const saved: Variable[] = [
      {
        name: "filters",
        type: "adhoc",
        datasource: "prom",
        default: [{ key: "job", operator: "=", value: "api" }],
      },
      { name: "keys", type: "groupby", datasource: "prom", default: ["pod"] },
    ]
    expect(
      resolveSelections(saved, { filters: ["nonsense"], keys: ["1bad"] }, {})
        .selections
    ).toEqual({ filters: [""], keys: [""] })
  })

  it("lists only the interval's own options without auto", () => {
    expect(
      resolveSelections(
        [{ name: "step", type: "interval", options: ["1m"] }],
        { step: [AUTO] },
        {}
      ).selections
    ).toEqual({ step: ["1m"] })
  })

  it.each(["filters", "keys"])(
    "forgets %s when it has no saved value to keep off",
    (name) => {
      expect(applyVariableChange(bare, { [name]: ["v"] }, name, [])).toEqual({})
    }
  )

  it("shows plain custom options without separate texts", () => {
    expect(
      variableDisplay(
        { name: "c", type: "custom", options: ["a", "b"] },
        {
          data: undefined,
          last: undefined,
          parentKey: "{}",
          isError: false,
          isFetching: false,
        }
      ).shown
    ).toEqual({ values: ["a", "b"], truncated: false })
  })

  it("sorts selections by name", () => {
    expect(Object.entries(sortSelections({ b: ["1"], a: ["2"] }))).toEqual([
      ["a", ["2"]],
      ["b", ["1"]],
    ])
  })
})

describe("applyVariableChange", () => {
  it("drops the values of later variables that depend on it", () => {
    expect(
      applyVariableChange(
        variables,
        { ds: ["a"], job: ["x"], env: ["prod"], filter: ["f"] },
        "ds",
        ["b"]
      )
    ).toEqual({ ds: ["b"], filter: ["f"] })
  })

  it.each([
    ["adhoc", { adhoc: [""] }],
    ["by", { by: [""] }],
    ["filter", {}],
  ])("records clearing %s so its saved default stays off", (name, expected) => {
    expect(applyVariableChange(variables, { [name]: ["v"] }, name, [])).toEqual(
      expected
    )
  })

  it("keeps a variable that skips the address in the session", () => {
    expect(splitVars(variables, { env: ["prod"], secret: ["a"] })).toEqual({
      url: { env: ["prod"] },
      session: { secret: ["a"] },
    })
    expect(
      changeVars(
        variables,
        { url: { env: ["prod"] }, session: { secret: ["a"] } },
        "secret",
        ["b"]
      )
    ).toEqual({ url: { env: ["prod"] }, session: { secret: ["b"] } })
  })

  it.each([
    [["a"], ["a", ALL], true, [ALL]],
    [[ALL], [ALL, "a"], true, ["a"]],
    [["a"], ["a", "b"], false, ["a", "b"]],
  ])(
    "normalizes %j to %j with all %s",
    (previous, next, includeAll, expected) => {
      expect(normalizeMultiSelection(previous, next, includeAll)).toEqual(
        expected
      )
    }
  )
})

describe("variableDisplay", () => {
  const query = must(variables[1])
  const loaded = { values: ["a", "b"], truncated: false }
  const base = {
    data: undefined,
    last: undefined,
    parentKey: "{}",
    isError: false,
    isFetching: true,
  }

  it.each([
    [
      "loading",
      base,
      { status: "loading", shown: undefined, selectable: undefined },
    ],
    [
      "ready",
      { ...base, data: loaded },
      { status: "ready", shown: loaded, selectable: ["a", "b"] },
    ],
    [
      "refreshing",
      { ...base, last: { data: loaded, parentKey: "{}" } },
      { status: "refreshing", shown: loaded, selectable: ["a", "b"] },
    ],
    [
      "error",
      {
        ...base,
        isError: true,
        isFetching: false,
        last: { data: loaded, parentKey: "old" },
      },
      { status: "error", shown: undefined, selectable: undefined },
    ],
  ])("shows a query variable as %s", (_, request, expected) => {
    expect(variableDisplay(query, request)).toEqual(expected)
  })

  it("shows local options without loading", () => {
    const custom: Variable = {
      name: "c",
      type: "custom",
      options: [{ text: "Production", value: "prod" }, "dev"],
    }
    expect(variableDisplay(custom, base)).toEqual({
      status: "ready",
      shown: {
        values: ["prod", "dev"],
        texts: ["Production", "dev"],
        truncated: false,
      },
      selectable: ["prod", "dev"],
    })
    expect(variableDisplay(must(variables[4]), base).selectable).toEqual([
      AUTO,
      "1m",
      "5m",
    ])
    expect(variableDisplay(must(variables[3]), base).status).toBe("ready")
  })

  it("names options by their text when the server sends texts", () => {
    const text = optionTexts({ values: ["a", "a", "b"], texts: ["A", "A2"] })
    expect(["a", "b", "c"].map(text)).toEqual(["A", "b", "c"])
    expect(optionTexts(undefined)("x")).toBe("x")
  })

  it("follows the time range only for variables that refresh with it", () => {
    const now = { from: "now-1h" }
    const atLoad = { from: "now-6h" }
    const refreshing: Variable = {
      name: "r",
      type: "query",
      datasource: "prom",
      query: "q",
      refresh: "timeRange",
    }
    expect(valuesRange(query, now, atLoad)).toBe(atLoad)
    expect(valuesRange(refreshing, now, atLoad)).toBe(now)
    expect(valuesRange(must(variables[2]), now, atLoad)).toBe(now)
  })

  it("lists selected values the loaded options do not have", () => {
    const state = { truncated: false, status: "ready", options: ["prod"] }
    expect(
      unknownValues([
        {
          ...state,
          variable: must(variables[2]),
          selected: ["prod", "qa", ALL, ""],
        },
        {
          ...state,
          variable: must(variables[1]),
          selected: ["x"],
          truncated: true,
        },
        { ...state, variable: must(variables[3]), selected: ["x"] },
        { ...state, variable: must(variables[2]), selected: ["prod"] },
      ])
    ).toEqual([{ name: "env", label: "env", values: ["qa"] }])
  })
})

describe("ad hoc filters", () => {
  it.each([
    ["a|=|b", { key: "a", op: "=", value: "b" }],
    ["|a|!~|b|c", { key: "a", op: "!~", value: "b|c", condition: "or" }],
    ["a|<|1", { key: "a", op: "<", value: "1" }],
    ["a=b", null],
    ["a|=", null],
    ["|=|b", null],
    ["a|~|b", null],
  ])("parses %s", (text, filter) => {
    expect(parseFilter(text)).toEqual(filter)
  })

  it("keeps at most twenty filters", () => {
    expect(
      parseFilters(Array.from({ length: 25 }, (_, i) => `k|=|${i}`))
    ).toHaveLength(20)
  })

  it.each([
    [{ key: "a.b", op: ">" as const, value: "1" }, "clickhouse", true],
    [{ key: "a.b", op: "=" as const, value: "1" }, "prometheus", false],
    [{ key: "a", op: ">" as const, value: "1" }, "prometheus", false],
    [{ key: "a", op: "=~" as const, value: "1" }, undefined, true],
  ])("validates %j for %s", (filter, type, valid) => {
    expect(validFilter(filter, type)).toBe(valid)
  })

  it("describes, hints and labels filters", () => {
    expect(opsFor("clickhouse")).toContain("<")
    expect(keyHint("clickhouse")).toBe("Use a column name.")
    expect(keyHint("loki")).toBe("Use a label name.")
    expect(
      describeFilter({ key: "a", op: "=", value: "b" }, { keyLabel: "A" })
    ).toBe("A = b")
    expect(
      labelsBySavedFilter([
        {
          key: "a",
          operator: "=",
          value: "b",
          valueLabel: "B",
          condition: "or",
        },
        { key: "c", operator: "=", value: "d" },
      ])
    ).toEqual(new Map([["|a|=|b", { keyLabel: undefined, valueLabel: "B" }]]))
  })

  it.each([
    [{ key: "x", value: "1" }, ["a"], ["1"], "key"],
    [{ key: "a", value: "2" }, ["a"], ["1"], "value"],
    [{ key: "a", value: "1" }, ["a"], ["1"], null],
  ])("finds the unlisted part of %j", (filter, keys, values, problem) => {
    expect(listedFilterProblem(filter, keys, values)).toBe(problem)
  })

  it.each([
    ["10", "9", 1],
    ["1e2", "100", 0],
    ["b", "a", 1],
    ["a", "b", -1],
    ["a", "a", 0],
  ])("compares %s with %s", (cell, value, order) => {
    expect(compareValues(cell, value)).toBe(order)
  })

  it.each([
    ["pod", true],
    ["_a1", true],
    ["1a", false],
    ["a-b", false],
  ])("accepts %s as a group by key: %s", (key, valid) => {
    expect(isGroupByKey(key)).toBe(valid)
  })
})
