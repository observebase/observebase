import { describe, expect, it } from "vitest"

import { ALL } from "@/dashboards/search"
import type { Mapping, Match } from "@/spec"
import { dataPanel, frame, num, str, time, times } from "@/test/panel-frames"

import { prepareFrames, type PreparedFrame } from "../transforms"
import { interpolateDisplayName } from "./display-name"
import {
  appendLinkParams,
  dashboardLinks,
  interpolateText,
  isDataLink,
  oneClickLink,
  panelLinks,
  resolveLink,
  rowValue,
  type LinkScope,
} from "./links"
import { matchMapping, matchSpecial } from "./mappings"
import { compileMatch } from "./match"
import { formatValues, selectedValues } from "./variable-format"
import { createFieldResolver, displayValue } from "."

const wire = frame(
  [
    time(times(3)),
    num("cpu", [1, 5, 9]),
    str("host", ["a", "b", "c"]),
    num("flag", [0, 0, 0]),
  ],
  {
    ref: "B",
    labels: { job: "api", zone: "eu" },
    name: "up",
  }
)

const [prepared] = prepareFrames(dataPanel("table", { datasource: "pg" }), [
  wire,
]) as [PreparedFrame]

function subject(name: string) {
  const field = prepared.fields.find((candidate) => candidate.name === name)
  if (!field) throw new Error(name)
  return { frame: prepared, field, seriesName: `up ${name}` }
}

describe("field matchers", () => {
  it.each<[string, Match, string[]]>([
    ["a query", { query: "B" }, ["Time", "cpu", "host", "flag"]],
    ["a series name", { series: "up cpu" }, ["cpu"]],
    ["a series pattern", { seriesRegex: "/^up (cpu|flag)$/" }, ["cpu", "flag"]],
    ["a broken pattern", { seriesRegex: "/(/" }, []],
    ["a field name", { field: "host" }, ["host"]],
    ["a field type", { fieldType: "string" }, ["host"]],
    [
      "a reduced value",
      { value: { reducer: "max", op: "gt", value: 4 } },
      ["cpu"],
    ],
    [
      "an all-zero field",
      { value: { reducer: "allIsZero", op: "eq", value: 1 } },
      ["flag"],
    ],
    ["the first field", { fields: "first" }, ["Time"]],
    ["the first time field", { fields: "firstTime" }, ["Time"]],
    ["every field", { fields: "all" }, ["Time", "cpu", "host", "flag"]],
  ])("matches %s", (_name, match, names) => {
    const matcher = compileMatch(match)
    expect(
      prepared.fields
        .filter((field) => matcher(subject(field.name)))
        .map((field) => field.name)
    ).toEqual(names)
  })
})

describe("value mappings", () => {
  const mappings: Mapping[] = [
    { value: "1", text: "one", color: "ok" },
    { range: [10, 20], text: "teens" },
    { range: [null, 0] as never, text: "below" },
    { regex: "/^err-(\\d+)$/", text: "error $1" },
    { regex: "/^warn/" },
    { special: "null", text: "missing" },
    { special: "nan", text: "not a number" },
    { special: "empty", text: "blank" },
    { special: "true", text: "yes" },
    { special: "false", text: "no" },
  ]

  it.each<[unknown, string | undefined]>([
    [1, "one"],
    ["1", "one"],
    [15, "teens"],
    ["12.5", "teens"],
    [-3, "below"],
    ["err-42", "error 42"],
    ["warn-1", undefined],
    [null, "missing"],
    [Number.NaN, "not a number"],
    ["", "blank"],
    [true, "yes"],
    ["false", "no"],
  ])("maps %o", (value, text) => {
    const hit = matchMapping(mappings, value)
    expect(hit).not.toBeNull()
    expect(hit?.text).toBe(text)
  })

  it("finds no mapping for an unmapped value and finds a special one by kind", () => {
    expect(matchMapping(mappings, "other")).toBeNull()
    expect(matchSpecial(mappings, "nan")).toEqual({
      special: "nan",
      text: "not a number",
    })
    expect(matchSpecial([], "nan")).toBeNull()
  })

  it("shows a mapped value with its text and color", () => {
    const panel = dataPanel("stat", { mappings, unit: "ms" })
    const config = createFieldResolver(panel).configFor(
      prepared,
      subject("cpu").field
    )
    expect(displayValue(1, config)).toEqual(
      expect.objectContaining({ text: "one", mapped: true })
    )
    expect(displayValue(15, config).text).toBe("teens")
    expect(displayValue(3, config).text).toBe("3 ms")
  })
})

describe("variable formats", () => {
  const values = ["a b", "c'd"]

  it.each([
    ["raw", "a b,c'd"],
    ["csv", "a b,c'd"],
    ["text", "a b + c'd"],
    ["pipe", "a b|c'd"],
    ["json", '["a b","c\'d"]'],
    ["percentencode", "a%20b%2Cc%27d"],
    [undefined, "a%20b%2Cc'd"],
  ] as const)("formats values as %s", (format, text) => {
    expect(formatValues(values, format, encodeURIComponent)).toBe(text)
  })

  it("reads selections and turns All into a word", () => {
    expect(selectedValues({ env: [ALL] }, "env")).toEqual(["All"])
    expect(selectedValues({}, "env")).toBeNull()
  })
})

describe("display names", () => {
  const scope = {
    frame: prepared,
    fieldName: "cpu",
    seriesName: "up cpu",
    vars: { env: ["prod", "dev"] },
  }

  it.each([
    ["${__series.name}", "up cpu"],
    ["${__field.displayName}", "up cpu"],
    ["${__field.name} in ${__data.refId}", "cpu in B"],
    ["${__field.labels}", 'job="api", zone="eu"'],
    ["${__field.labels.zone} [[env]]", "eu prod, dev"],
    ["$env", "prod, dev"],
    ["${env:pipe}", "prod|dev"],
    ["${__field.labels.none} $missing", "${__field.labels.none} $missing"],
  ])("fills %s", (template, text) => {
    expect(interpolateDisplayName(template, scope)).toBe(text)
  })
})

describe("links", () => {
  const scope: LinkScope = {
    vars: { env: ["prod", "a&b"], one: ["x"] },
    from: "now-1h",
    to: "now",
    fromMs: 1000,
    toMs: 2000,
    row: { frame: wire, index: 1 },
    labels: { job: "api" },
    seriesName: "up",
    fieldName: "cpu",
    value: 5,
    valueText: "5 ms",
  }

  it.each([
    ["https://x.io/${__data.fields.host}", "https://x.io/b"],
    ['https://x.io/${__data.fields["cpu"]}', "https://x.io/5"],
    [
      "https://x.io/${__data.fields.missing}",
      "https://x.io/${__data.fields.missing}",
    ],
    [
      "https://x.io/?v=${__value.raw}&t=${__value.text}",
      "https://x.io/?v=5&t=5%20ms",
    ],
    [
      "https://x.io/${__series.name}/${__field.name}/${__field.labels.job}",
      "https://x.io/up/cpu/api",
    ],
    [
      "https://x.io/?${__url_time_range}&${__all_variables}",
      "https://x.io/?from=now-1h&to=now&var-env=prod&var-env=a%26b&var-one=x",
    ],
    [
      "https://x.io/?${env:queryparam}&f=${__from}&t=${__to}",
      "https://x.io/?var-env=prod&var-env=a%26b&f=1000&t=2000",
    ],
    ["https://x.io/?e=${env:csv}&o=$one", "https://x.io/?e=prod,a&b&o=x"],
    ["${one}", "x"],
  ])("resolves %s", (url, href) => {
    expect(resolveLink({ title: "Go ${__value.text}", url }, scope)).toEqual(
      expect.objectContaining({ title: "Go 5 ms", href, newTab: false })
    )
  })

  it.each([
    "javascript:alert(1)",
    "data:text/html,x",
    "https://x.io/${__value.traceId}",
  ])("refuses %s", (url) => {
    expect(
      resolveLink({ title: "x", url }, { ...scope, value: "nope" })
    ).toBeNull()
  })

  it("tells data links from panel links and picks a one-click link", () => {
    expect(isDataLink({ title: "x", url: "https://x.io/${__value.raw}" })).toBe(
      true
    )
    expect(
      isDataLink({ title: "x", url: "https://x.io", oneClick: true })
    ).toBe(true)
    expect(isDataLink({ title: "x", url: "https://x.io" })).toBe(false)
    const panel = dataPanel("stat", {
      links: [
        { title: "Docs", url: "https://docs.io" },
        { title: "Row", url: "https://x.io/${__value.raw}" },
        { title: "Range", url: "https://x.io/${__from}" },
      ],
    })
    expect(panelLinks(panel, { vars: {} }).map((link) => link.title)).toEqual([
      "Docs",
    ])
    const one = {
      title: "a",
      href: "https://a.io",
      newTab: false,
      oneClick: true as const,
    }
    expect(oneClickLink([one])).toBe(one)
    expect(oneClickLink([one, one])).toBeUndefined()
  })

  it("fills text and blanks references it cannot fill", () => {
    expect(
      interpolateText("${__value.text} of ${__nope} and $other", scope)
    ).toBe("5 ms of  and $other")
    expect(rowValue({ vars: {} }, "host")).toBeNull()
    expect(
      rowValue({ vars: {}, row: { frame: wire, index: 9 } }, "host")
    ).toBeNull()
  })

  it.each([
    [
      "https://x.io/d",
      { keepTime: true, includeVars: true },
      "https://x.io/d?from=now-1h&to=now&var-env=prod",
    ],
    [
      "https://x.io/d?a=1#top",
      { keepTime: true },
      "https://x.io/d?a=1&from=now-1h&to=now#top",
    ],
    ["https://x.io/d?", { includeVars: true }, "https://x.io/d?var-env=prod"],
    ["mailto:a@b.c", { keepTime: true }, "mailto:a@b.c"],
    ["https://x.io/d", {}, "https://x.io/d"],
  ])("appends dashboard parameters to %s", (href, options, expected) => {
    expect(
      appendLinkParams(href, options, {
        vars: { env: ["prod"] },
        from: "now-1h",
        to: "now",
      })
    ).toBe(expected)
  })

  it("resolves dashboard links against the time range", () => {
    const now = Date.parse("2026-11-21T11:00:00Z")
    const links = dashboardLinks(
      [
        {
          title: "Same",
          url: "https://x.io/?f=${__from}",
          keepTime: true,
          tooltip: "Opens x",
        },
        { title: "None" },
        { title: "Bad", url: "javascript:x" },
      ],
      { vars: {}, from: "now-1h", to: "now" },
      now,
      { timezone: "UTC" } as never
    )
    expect(links).toEqual([
      expect.objectContaining({
        title: "Same",
        href: `https://x.io/?f=${String(now - 3_600_000)}&from=now-1h&to=now`,
        tooltip: "Opens x",
      }),
    ])
  })
})
