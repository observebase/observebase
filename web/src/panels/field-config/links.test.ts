import { describe, expect, it } from "vitest"

import { dataPanel, frame, num, str } from "@/test/panel-frames"

import {
  dashboardLinks,
  interpolateText,
  panelLinks,
  resolveLink,
  rowValue,
  type LinkScope,
} from "./links"

const row = {
  frame: frame([str("host", ["web-1", null]), num("code", [200, 500])]),
  index: 1,
}

const href = (url: string, scope: LinkScope) =>
  resolveLink({ title: "Open", url }, scope)?.href ?? null

describe("link values", () => {
  it("reads a row's value, blank when it is empty and nothing outside the frame", () => {
    expect(rowValue({ vars: {}, row }, "host")).toBe("")
    expect(rowValue({ vars: {}, row }, "code")).toBe("500")
    expect(rowValue({ vars: {}, row: { ...row, index: 5 } }, "code")).toBeNull()
    expect(rowValue({ vars: {}, row }, "nope")).toBeNull()
    expect(rowValue({ vars: {} }, "code")).toBeNull()
  })

  it.each([
    ['${__data.fields["code"]}', "/x/500"],
    ["${__data.fields['code']}", "/x/500"],
    ["${__data.fields.code}", "/x/500"],
  ])("reads data field %s", (token, expected) => {
    expect(href(`/x/${token}`, { vars: {}, row })).toBe(expected)
  })

  it.each<[string, LinkScope, string]>([
    ["${__value.raw}", { vars: {} }, "/x/${__value.raw}"],
    ["${__value.raw}", { vars: {}, value: null }, "/x/"],
    ["${__value.raw}", { vars: {}, value: 4.5 }, "/x/4.5"],
    ["${__value.text}", { vars: {} }, "/x/${__value.text}"],
    ["${__value.text}", { vars: {}, valueText: "ok" }, "/x/ok"],
    ["${__series.name}", { vars: {} }, "/x/${__series.name}"],
    ["${__series.name}", { vars: {}, seriesName: "api" }, "/x/api"],
    ["${__field.name}", { vars: {} }, "/x/${__field.name}"],
    ["${__field.name}", { vars: {}, fieldName: "cpu" }, "/x/cpu"],
    ["${__field.labels.job}", { vars: {} }, "/x/${__field.labels.job}"],
    [
      "${__field.labels.job}",
      { vars: {}, labels: { pod: "p" } },
      "/x/${__field.labels.job}",
    ],
    ["${__field.labels.job}", { vars: {}, labels: { job: "api" } }, "/x/api"],
    ["${__from}", { vars: {}, fromMs: 1000 }, "/x/1000"],
    ["${__to}", { vars: {}, toMs: 2000 }, "/x/2000"],
    ["${__to}", { vars: {} }, "/x/${__to}"],
    ["${not-a-name}", { vars: {} }, "/x/${not-a-name}"],
    ["$env", { vars: { env: ["prod"] } }, "/x/prod"],
    [
      "${__url_time_range}",
      { vars: {}, from: "now-1h" },
      "/x/${__url_time_range}",
    ],
    [
      "${__url_time_range}",
      { vars: {}, from: "now-1h", to: "now" },
      "/x/from=now-1h&to=now",
    ],
    ["${env:queryparam}", { vars: {} }, "/x/${env:queryparam}"],
    [
      "${env.x:queryparam}",
      { vars: { "env.x": ["a"] } },
      "/x/${env.x:queryparam}",
    ],
    [
      "${env:queryparam}",
      { vars: { env: ["a", "b"] } },
      "/x/var-env=a&var-env=b",
    ],
  ])("resolves %s in %o", (token, scope, expected) => {
    const resolved = href(`/x/${token}`, scope)
    expect(resolved === null ? null : decodeURI(resolved)).toBe(expected)
  })

  it("drops a trace link without a trace id and keeps one with", () => {
    const url = "/t/${__value.traceId}"
    expect(href(url, { vars: {}, value: "nope" })).toBeNull()
    expect(href(url, { vars: {}, value: "ABCDEF0123456789" })).toBe(
      "/t/abcdef0123456789"
    )
  })

  it("drops a link whose address cannot be read", () => {
    expect(href("http://[oops", { vars: {} })).toBeNull()
  })

  it("lists only safe panel links that need no data", () => {
    expect(panelLinks(dataPanel("stat"), { vars: {} })).toEqual([])
    expect(
      panelLinks(
        dataPanel("stat", {
          links: [
            { title: "Bad", url: "javascript:void(0)" },
            { title: "Row", url: "/r/${__data.fields.code}" },
            { title: "Ok", url: "/ok" },
          ],
        }),
        { vars: {} }
      ).map(({ title }) => title)
    ).toEqual(["Ok"])
  })

  it("marks a one-click link", () => {
    expect(
      resolveLink({ title: "Go", url: "/go", oneClick: true }, { vars: {} })
    ).toMatchObject({ oneClick: true })
  })

  it("blanks unresolved built-in references in text and keeps others", () => {
    expect(interpolateText("${__value.text} $other", { vars: {} })).toBe(
      " $other"
    )
  })
})

describe("dashboard links", () => {
  const options = { zone: "UTC" }

  it("leaves time out when the range is not known and skips links without a url", () => {
    expect(
      dashboardLinks(
        [
          { title: "Folder", type: "dashboards" } as never,
          { title: "Docs", url: "https://docs.example.com", tooltip: "Read" },
          { title: "Range", url: "/d/x?from=${__from}" },
          { title: "Bad", url: "javascript:alert(1)" },
          { title: "Tab", url: "/d/y", newTab: true },
        ],
        { vars: {}, fromMs: 5, toMs: 6 },
        0,
        options
      )
    ).toEqual([
      {
        title: "Docs",
        href: "https://docs.example.com",
        newTab: false,
        tooltip: "Read",
      },
      { title: "Tab", href: "/d/y", newTab: true },
    ])
    expect(dashboardLinks(undefined, { vars: {} }, 0, options)).toEqual([])
  })
})
