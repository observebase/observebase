import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  blockHeading,
  blockStatus,
  blockTally,
  implicitText,
  omittedText,
  outcomeLabel,
  specText,
  splitOptions,
  tallyText,
  type ImportBlock,
} from "./blocks"
import {
  DatasourcesUnresolvedError,
  importFailure,
  previewFailure,
  specFailure,
  toImportError,
} from "./errors"
import {
  automaticFolder,
  defaultFolder,
  folderChoices,
  readRememberedFolder,
  rememberImportFolder,
  requestedFolder,
  sharedFolderTitle,
} from "./folder-choice"
import {
  adminOnlyLinkText,
  linkFailureText,
  looksLikeLink,
} from "./grafana-link"
import {
  exceedsImportLimit,
  formatBytes,
  MAX_IMPORT_BYTES,
  requestBytes,
  summaryLine,
  TOO_LARGE_MESSAGE,
} from "./read-source"
import { countsText, fixPrompt, importStatus } from "./record-summary"
import {
  blockingReason,
  datasourceKindLabel,
  filterCounts,
  filterLines,
  initialFilter,
  reportFilters,
  statusLabel,
  visibleDatasources,
  type ImportReport,
} from "./report"
import { readSpecSource, specSummaryLine } from "./spec-source"

function block(partial: Partial<ImportBlock>): ImportBlock {
  return fixture(componentSchemas.ImportBlock, {
    kind: "panel",
    path: "panels[0]",
    title: "Latency",
    source_type: "timeseries",
    panel_id: "p1",
    outcome: null,
    reason: null,
    options: [],
    implicit: 0,
    omitted: 0,
    blocks: [],
    ...partial,
  })
}

const counts = {
  total: 5,
  imported: 2,
  partial: 1,
  placeholder: 1,
  unverified: 1,
}

const report: ImportReport = fixture(componentSchemas.ImportReport, {
  counts,
  panels: [
    {
      panel_id: "p1",
      title: "Latency",
      type: "timeseries",
      source_type: "timeseries",
      row: null,
      status: "imported",
      reasons: [],
      paths: [],
    },
    {
      panel_id: "p2",
      title: "Errors",
      type: "stat",
      source_type: "stat",
      row: "Overview",
      status: "partial",
      reasons: ["no thresholds"],
      paths: ["a", "b"],
    },
    {
      panel_id: "p3",
      title: "Map",
      type: "placeholder",
      source_type: "geomap",
      row: null,
      status: "placeholder",
      reasons: [],
      paths: [],
    },
  ],
  notes: [
    {
      subject: "dashboard",
      status: "unverified",
      reason: "query failed",
      paths: ["templating[0]"],
    },
  ],
})

describe("import blocks", () => {
  it.each([
    ["mapped", "ok", "Mapped"],
    ["excluded", "none", "Excluded by decision"],
    ["reported", "warning", "Not imported"],
    ["default", "none", "Grafana default"],
    ["no_effect", "none", "No visible effect"],
    ["bookkeeping", "none", "Editor bookkeeping"],
  ] as const)("labels the %s outcome", (outcome, tone, text) => {
    expect(outcomeLabel(outcome)).toEqual({ tone, text })
  })

  it("splits the options that need no setting from the rest", () => {
    const options = (
      ["mapped", "default", "reported", "no_effect", "bookkeeping"] as const
    ).map((outcome) => ({ path: outcome, outcome, spec: [], reason: null }))
    const { main, implicit } = splitOptions(block({ options }))
    expect(main.map((line) => line.path)).toEqual(["mapped", "reported"])
    expect(implicit.map((line) => line.path)).toEqual([
      "default",
      "no_effect",
      "bookkeeping",
    ])
  })

  it.each([
    [{ kind: "dashboard", source_type: "" }, "Dashboard settings", null],
    [{ kind: "variable", title: "env" }, "Variable env", "timeseries"],
    [{ kind: "row", title: "Overview" }, "Row Overview", "timeseries"],
    [{ kind: "panel", title: "" }, "Untitled panel", "timeseries"],
    [{ kind: "panel" }, "Latency", "timeseries"],
    [{ kind: "query", title: "A" }, "Query A", "timeseries"],
    [
      { kind: "transformation", title: "merge" },
      "Transformation merge",
      "timeseries",
    ],
    [{ kind: "field_config" }, "Field config", "timeseries"],
    [{ kind: "override", title: "byName" }, "Override byName", "timeseries"],
  ] as const)("heads a %j block", (partial, title, subtitle) => {
    expect(blockHeading(block(partial))).toEqual({ title, subtitle })
  })

  it("tallies a block and its children", () => {
    const tally = blockTally(
      block({
        outcome: "excluded",
        implicit: 2,
        omitted: 1,
        options: [
          { path: "a", outcome: "mapped", spec: ["x"], reason: null },
          { path: "b", outcome: "excluded", spec: [], reason: "r" },
          { path: "c", outcome: "reported", spec: [], reason: "r" },
          { path: "d", outcome: "default", spec: [], reason: null },
        ],
        blocks: [
          block({
            outcome: "reported",
            implicit: 1,
            options: [{ path: "e", outcome: "mapped", spec: [], reason: null }],
          }),
        ],
      })
    )
    expect(tally).toEqual({
      mapped: 2,
      excluded: 2,
      reported: 2,
      implicit: 3,
      omitted: 1,
    })
    expect(tallyText(tally)).toBe(
      "2 mapped · 2 excluded · 2 not imported · 3 need no setting"
    )
    expect(
      tallyText({
        mapped: 0,
        excluded: 0,
        reported: 0,
        implicit: 0,
        omitted: 4,
      })
    ).toBe("No options")
  })

  it.each([
    [
      { kind: "panel", panel_id: "p2" },
      { tone: "warning", text: "Partial" },
    ],
    [{ kind: "row", panel_id: "missing" }, null],
    [
      { kind: "variable", path: "templating[0]" },
      { tone: "critical", text: "Unverified" },
    ],
    [{ kind: "variable", path: "templating[1]" }, null],
    [{ kind: "dashboard" }, { tone: "critical", text: "Unverified" }],
    [{ kind: "query" }, null],
  ] as const)("finds the status of a %j block", (partial, status) => {
    expect(blockStatus(block(partial), report)).toEqual(status)
  })

  it("leaves the dashboard unmarked when no dashboard note is unverified", () => {
    expect(
      blockStatus(block({ kind: "dashboard" }), { ...report, notes: [] })
    ).toBeNull()
  })

  it.each([
    [{ outcome: "mapped", spec: ["a", "b"], reason: null }, "→ a, b"],
    [{ outcome: "mapped", spec: [], reason: null }, "Spec field not listed"],
    [{ outcome: "excluded", spec: [], reason: "decided" }, "decided"],
    [{ outcome: "reported", spec: [], reason: null }, ""],
    [{ outcome: "default", spec: [], reason: null }, ""],
  ] as const)("writes the Spec side of %j", (line, text) => {
    expect(specText({ path: "x", ...line, spec: [...line.spec] })).toBe(text)
  })

  it.each([
    [0, null, null],
    [1, "1 option needs no setting", "1 more option is not listed"],
    [3, "3 options need no setting", "3 more options are not listed"],
  ])("counts %i hidden options", (count, implicit, omitted) => {
    expect(implicitText(block({ implicit: count }))).toBe(implicit)
    expect(omittedText(block({ omitted: count }))).toBe(omitted)
  })
})

describe("import report", () => {
  it("counts each filter from the lines it shows", () => {
    expect(filterCounts(report)).toEqual({
      attention: 3,
      partial: 1,
      placeholder: 1,
      all: 4,
    })
    for (const { id } of reportFilters) {
      expect(filterCounts(report)[id]).toBe(filterLines(report, id).length)
    }
    const partialNote = {
      ...report,
      notes: [
        {
          subject: "alert rules",
          status: "partial" as const,
          reason: "not imported",
          paths: [],
        },
      ],
    }
    expect(filterCounts(partialNote).partial).toBe(2)
    expect(filterLines(partialNote, "partial").map((line) => line.key)).toEqual(
      ["panel:p2", "note:0"]
    )
    expect(filterLines(partialNote, "placeholder").map((l) => l.key)).toEqual([
      "panel:p3",
    ])
    expect(reportFilters.map((item) => item.label)).toEqual([
      "All",
      "Needs a look",
      "Partial",
      "Placeholders",
    ])
    expect(initialFilter(report)).toBe("attention")
    expect(
      initialFilter({
        ...report,
        panels: report.panels.filter((panel) => panel.status === "imported"),
        notes: [],
      })
    ).toBe("all")
  })

  it("lists panels needing a look and the notes", () => {
    expect(filterLines(report, "attention")).toEqual([
      {
        key: "panel:p2",
        kind: "panel",
        title: "Errors",
        subtitle: "stat · Overview",
        status: "partial",
        reasons: ["no thresholds"],
        paths: "a, b",
      },
      {
        key: "panel:p3",
        kind: "panel",
        title: "Map",
        subtitle: "geomap",
        status: "placeholder",
        reasons: [],
        paths: "",
      },
      {
        key: "note:0",
        kind: "note",
        title: "dashboard",
        subtitle: null,
        status: "unverified",
        reasons: ["query failed"],
        paths: "templating[0]",
      },
    ])
  })

  it.each([
    ["partial", ["panel:p2"]],
    ["placeholder", ["panel:p3"]],
    ["all", ["panel:p1", "panel:p2", "panel:p3", "note:0"]],
  ] as const)("filters to %s", (filter, keys) => {
    expect(filterLines(report, filter).map((line) => line.key)).toEqual(keys)
  })

  it.each([
    ["imported", "ok", "Imported"],
    ["partial", "warning", "Partial"],
    ["placeholder", "warning", "Placeholder"],
    ["unverified", "critical", "Unverified"],
  ] as const)("labels %s panels", (status, tone, text) => {
    expect(statusLabel(status)).toEqual({ tone, text })
  })

  const datasource = (partial: object) =>
    fixture(componentSchemas.ImportSourceDatasource, {
      key: "prom",
      kind: "prometheus",
      panels: 1,
      match: null,
      candidates: [],
      ...partial,
    })

  it("hides datasources no panel uses and that need no choice", () => {
    const shown = visibleDatasources([
      datasource({ key: "a" }),
      datasource({ key: "b", kind: null, panels: 0 }),
      datasource({ key: "c", kind: null, panels: 2 }),
    ])
    expect(shown.map((item) => item.key)).toEqual(["a", "c"])
  })

  it("names the first datasource that needs a choice", () => {
    expect(blockingReason([datasource({ key: "a" })])).toBeNull()
    expect(
      blockingReason([
        datasource({ key: "a", match: "p1", candidates: ["p1"] }),
      ])
    ).toBeNull()
    expect(
      blockingReason([datasource({ key: "b", candidates: ["p1", "p2"] })])
    ).toBe("Choose a datasource for b.")
  })

  it.each([
    ["clickhouse", "ClickHouse"],
    ["loki", "Loki"],
    ["prometheus", "Prometheus"],
    ["tempo", "Tempo"],
    ["jaeger", "jaeger"],
  ])("labels the %s kind", (kind, label) => {
    expect(datasourceKindLabel(kind)).toBe(label)
  })
})

describe("import records", () => {
  it.each([
    [
      { total: 1, imported: 0, partial: 0, placeholder: 0, unverified: 0 },
      "1 panel at import",
    ],
    [
      counts,
      "5 panels at import: 2 imported, 1 partial, 1 placeholder, 1 unverified",
    ],
  ])("counts %j", (value, text) => {
    expect(countsText(value)).toBe(text)
  })

  it.each([
    [counts, { tone: "warning", text: "1 unverified" }],
    [
      { ...counts, unverified: 0, placeholder: 2 },
      { tone: "none", text: "2 placeholders" },
    ],
    [
      { ...counts, unverified: 0, placeholder: 1 },
      { tone: "none", text: "1 placeholder" },
    ],
    [
      { ...counts, unverified: 0, placeholder: 0 },
      { tone: "ok", text: "Imported" },
    ],
  ])("summarises %j", (value, status) => {
    expect(importStatus(value)).toEqual(status)
  })

  it("asks the agent to fix a panel by title or id", () => {
    expect(fixPrompt("Latency", "p1")).toMatch(
      / Fix the unverified panel "Latency" \(p1\)\.$/
    )
    expect(fixPrompt("", "p1")).toMatch(/ Fix the unverified panel p1\.$/)
  })
})

describe("import source", () => {
  it("measures the request the way the server reads it", () => {
    expect(requestBytes("{}", {})).toBe(
      JSON.stringify({ json: "{}", mapping: {} }).length
    )
    expect(requestBytes("é", {})).toBe(
      JSON.stringify({ json: "é", mapping: {} }).length + 1
    )
    expect(exceedsImportLimit("{}")).toBe(false)
    expect(exceedsImportLimit("x".repeat(MAX_IMPORT_BYTES))).toBe(true)
  })

  it.each([
    [10, "1 KB"],
    [1500, "2 KB"],
    [999_999, "1000 KB"],
    [1_000_000, "1.0 MB"],
    [2_345_678, "2.3 MB"],
  ])("writes %i bytes as %s", (bytes, text) => {
    expect(formatBytes(bytes)).toBe(text)
  })

  it.each([
    [
      { bytes: 2000, schema_version: 39, panels: 3, rows: 2, variables: 1 },
      "2 KB · Grafana schema 39 · 3 panels in 2 rows · 1 variable",
    ],
    [
      { bytes: 2000, schema_version: 0, panels: 1, rows: 0, variables: 0 },
      "2 KB · 1 panel · 0 variables",
    ],
  ])("summarises %j", (partial, text) => {
    expect(summaryLine(fixture(componentSchemas.ImportSummary, partial))).toBe(
      text
    )
  })

  it("reads an exported Spec and counts nested panels", () => {
    const text = JSON.stringify({
      specVersion: "0",
      title: "Shop",
      panels: [{ type: "stat" }, { type: "row", panels: [{}, {}] }, 7],
      variables: [{ name: "env" }],
    })
    const source = readSpecSource(text)
    expect(source).toMatchObject({ title: "Shop", panels: 3, variables: 1 })
    expect(source === null ? "" : specSummaryLine(source)).toBe(
      "ObserveSpec dashboard · 3 panels · 1 variable"
    )
    expect(
      specSummaryLine({ title: "", panels: 1, variables: 2, spec: {} })
    ).toBe("ObserveSpec dashboard · 1 panel · 2 variables")
  })

  it.each([
    ["not json", "hello"],
    ["broken json", "{ nope"],
    ["a Grafana dashboard", JSON.stringify({ title: "x", panels: [] })],
    ["an array", "[]"],
  ])("does not take %s for a Spec", (_, text) => {
    expect(readSpecSource(text)).toBeNull()
  })

  it("fills a missing Spec title and variables", () => {
    expect(
      readSpecSource(JSON.stringify({ specVersion: "0", panels: [] }))
    ).toMatchObject({
      title: "",
      panels: 0,
      variables: 0,
    })
  })
})

describe("import folder", () => {
  const folder = (
    title: string,
    options: { general?: boolean; create?: boolean } = {}
  ) =>
    fixture(componentSchemas.Folder, {
      title,
      general: options.general ?? false,
      permissions: {
        manage: false,
        edit: false,
        comment: false,
        create: options.create ?? true,
      },
    })

  it("offers shared folders the user can create in", () => {
    expect(
      folderChoices([
        folder("General", { general: true }),
        folder("Payments"),
        folder("Locked", { create: false }),
      ])
    ).toEqual(["Payments"])
  })

  it("asks for a folder only when it is offered", () => {
    expect(requestedFolder("Payments", ["Payments"])).toBe("Payments")
    expect(requestedFolder(automaticFolder, ["Payments"])).toBeUndefined()
  })

  it.each([
    [{ title: "Payments", general: false, personal: false }, "Payments"],
    [{ title: "General", general: true, personal: false }, null],
    [{ title: "Mine", general: false, personal: true }, null],
  ])("remembers only a shared folder %j", (imported, title) => {
    localStorage.clear()
    expect(sharedFolderTitle(imported)).toBe(title)
    rememberImportFolder(imported)
    expect(readRememberedFolder()).toBe(title)
  })

  it("starts on the remembered folder while it is still offered", () => {
    expect(defaultFolder("Payments", ["Payments"])).toBe("Payments")
    expect(defaultFolder("Gone", ["Payments"])).toBe(automaticFolder)
    expect(defaultFolder(null, ["Payments"])).toBe(automaticFolder)
  })
})

describe("Grafana links", () => {
  it.each([
    ["https://grafana.example.com/d/abc", true],
    ["  http://grafana.example.com/d/abc  ", true],
    ["ftp://grafana.example.com", false],
    ['{"title": "x"}', false],
    ["https://a.example/{x}", false],
    ["https://a.example/x y", false],
  ])("treats %j as a link: %s", (text, link) => {
    expect(looksLikeLink(text)).toBe(link)
  })

  it.each([
    [
      new Error("x"),
      "Could not fetch the dashboard from that link. Try again, or paste the JSON.",
    ],
    [new ApiError(403, "forbidden_role", "admins only"), adminOnlyLinkText],
    [
      new ApiError(502, "grafana_unavailable", "down"),
      "Grafana did not answer. Try again, or paste the JSON.",
    ],
    [
      new ApiError(404, "dashboard_not_found", "dashboard not found"),
      "Dashboard not found.",
    ],
    [
      new ApiError(400, "outbound_domain_not_allowed", "domain not allowed"),
      "Domain not allowed.",
    ],
    [
      new ApiError(403, "private_address_refused", "address not allowed"),
      "Address not allowed.",
    ],
    [
      new ApiError(500, "internal", "boom"),
      "Could not fetch the dashboard from that link. Try again, or paste the JSON.",
    ],
  ])("explains a failed link %#", (error, text) => {
    expect(linkFailureText(error)).toBe(text)
  })
})

describe("import errors", () => {
  const unresolved = {
    error: "Datasources unresolved",
    code: "datasources_unresolved",
    datasources: [
      {
        key: "prom",
        name: null,
        type: "prometheus",
        kind: "prometheus",
        panels: 1,
        match: null,
        matched_by: null,
        candidates: ["a", "b"],
      },
    ],
  }

  it("keeps the datasources of an unresolved import", () => {
    const error = toImportError(new Response(null, { status: 422 }), unresolved)
    expect(error).toBeInstanceOf(DatasourcesUnresolvedError)
    expect(importFailure(error)).toEqual({
      message: "Choose a datasource for each row first.",
      retry: false,
      datasources: unresolved.datasources,
    })
  })

  it.each([
    ["another status", 400, unresolved],
    ["no datasources", 422, { error: "x", code: "datasources_unresolved" }],
    [
      "malformed datasources",
      422,
      { ...unresolved, datasources: [{ key: 1 }] },
    ],
  ])("keeps a plain API error for %s", (_, status, body) => {
    const error = toImportError(new Response(null, { status }), body)
    expect(error).toBeInstanceOf(ApiError)
    expect(error).not.toBeInstanceOf(DatasourcesUnresolvedError)
  })

  it.each([
    [
      new ApiError(413, "too_large", "x"),
      { message: TOO_LARGE_MESSAGE, retry: false },
    ],
    [
      new ApiError(422, "not_a_dashboard", "That is not a dashboard."),
      { message: "That is not a dashboard.", retry: false },
    ],
    [
      new ApiError(422, "invalid_mapping", "Bad mapping."),
      { message: "Bad mapping.", retry: false, resetMapping: true },
    ],
    [
      new ApiError(500, "internal", "boom"),
      { message: "Could not read this dashboard. Try again.", retry: true },
    ],
    [
      new ApiError(
        422,
        "not_a_dashboard",
        "the JSON is not a Grafana dashboard: it has no panels or rows"
      ),
      {
        message:
          "The JSON is not a Grafana dashboard: it has no panels or rows.",
        retry: false,
      },
    ],
  ])("explains a failed preview %#", (error, failure) => {
    expect(previewFailure(error)).toEqual(failure)
  })

  it("explains a preview that never reached the server", () => {
    expect(previewFailure(new Error("offline"))).toMatchObject({ retry: true })
  })

  it.each([
    [
      new ApiError(429, "busy", "x"),
      "Another import is still running. Try again in a moment.",
    ],
    [new ApiError(413, "too_large", "x"), TOO_LARGE_MESSAGE],
    [
      new ApiError(422, "invalid_spec", "x", [
        { path: "/a", code: "invalid", message: "panel overlaps..." },
      ]),
      "The converted dashboard could not be saved: panel overlaps.",
    ],
    [
      new ApiError(422, "invalid_spec", "x"),
      "The converted dashboard could not be saved.",
    ],
    [new ApiError(500, "internal", "x"), "Could not import. Try again."],
  ])("explains a failed import %#", (error, message) => {
    expect(importFailure(error)).toEqual({ message, retry: false })
  })

  it.each([
    [
      new ApiError(422, "invalid_spec", "x", [
        { path: "/a", code: "invalid", message: "bad title." },
      ]),
      "This Spec could not be saved: bad title.",
    ],
    [new ApiError(422, "invalid_spec", "x"), "This Spec could not be saved."],
    [
      new ApiError(403, "forbidden", "x"),
      "You cannot create dashboards in this folder.",
    ],
    [
      new ApiError(500, "internal", "x"),
      "Could not create the dashboard. Try again.",
    ],
  ])("explains a failed Spec save %#", (error, message) => {
    expect(specFailure(error)).toEqual({ message, retry: false })
  })
})
