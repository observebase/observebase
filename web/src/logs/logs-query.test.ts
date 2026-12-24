import { describe, expect, it } from "vitest"

import {
  canBuild,
  equivalentField,
  rowLabel,
  rowsOf,
  textOf,
  withoutField,
  withRenamedField,
  type BuilderRow,
} from "./builder"
import { importDiscoverUrl, importSummary, isDiscoverUrl } from "./discover-url"
import {
  appendExists,
  appendIn,
  appendKql,
  appendRange,
  flatClauses,
  kqlText,
  parseKql,
  parseKqlClauses,
} from "./kql"
import { hiddenLevels, levelsParam, parseLevels, pickLevel } from "./levels"
import {
  addPill,
  applyPills,
  decodePills,
  encodePills,
  lineFilter,
  mergePills,
  pillLabel,
  pillOptions,
  pillsBlocked,
  refusedPillIds,
  removePill,
  replacePill,
  unpinnedCleared,
  type NewPill,
  type Pill,
  type PillKind,
} from "./pills"
import { filterTarget, isStreamLabel, withFilter } from "./query-filters"
import {
  formOf,
  kqlFromLucene,
  looksLikeLucene,
  carriedQuery,
  editableQuery,
  splitForm,
  withForm,
} from "./query-form"
import { decodeRison } from "./rison"
import {
  queryModeLabel,
  runPatch,
  searchAfter,
  editorPatch,
  openingEditor,
  validateLogsSearch,
} from "./search"
import { must } from "@/panels/must"

function pill({
  value = "api",
  ...patch
}: Omit<Partial<NewPill>, "value"> & { value?: string | null }): NewPill {
  return {
    kind: "is",
    field: "service",
    ...(value === null ? {} : { value }),
    negate: false,
    pinned: false,
    paused: false,
    ...patch,
  }
}

describe("KQL", () => {
  it.each([
    ["status:500", "status : 500"],
    ['message:"disk full"', 'message : "disk full"'],
    ["a:1 and (b:2 or c:3)", "a : 1 and (b : 2 or c : 3)"],
    ["not level:debug", "not level : debug"],
    ["NOT level:debug OR x:y", "not level : debug or x : y"],
    ["host:web*", "host : web*"],
    ["latency >= 250", "latency >= 250"],
    ["trace:*", "trace : *"],
    ["level:(error or warn)", "level : (error or warn)"],
    ["timeout", "timeout"],
    ['"connection reset"', '"connection reset"'],
    ["path:\\/api", "path : /api"],
  ])("reads %s", (text, printed) => {
    const { node, error } = parseKql(text)
    expect(error).toBeNull()
    expect(kqlText(must(node ?? undefined))).toBe(printed)
  })

  it.each([
    ["status:", 'expected a value after ":"', 6, 7],
    ["(a:1", 'expected ")"', 0, 1],
    ['msg:"open', "unterminated string", 4, 9],
    ["a:1 and", 'expected a value after "and"', 4, 7],
    ["latency > ", 'expected a value after ">"', 8, 9],
  ])("reports where %s goes wrong", (text, message, start, end) => {
    expect(parseKql(text)).toEqual({
      node: null,
      error: { message, start, end },
    })
  })

  it("reads nothing from an empty query and splits clauses", () => {
    expect(parseKql("   ")).toEqual({ node: null, error: null })
    expect(parseKqlClauses("")).toEqual([])
    expect(
      parseKqlClauses("a:1 and b:2")?.map((clause) => [
        clause.start,
        clause.end,
      ])
    ).toEqual([
      [0, 3],
      [8, 11],
    ])
    expect(parseKqlClauses("a:1 or b:2")).toHaveLength(1)
    expect(parseKqlClauses("a:(")).toBeNull()
  })

  it.each([
    ["", 'level:"error"'],
    ["*", 'level:"error"'],
    ["a:1", 'a:1 and level:"error"'],
    ["a:1 or b:2", '(a:1 or b:2) and level:"error"'],
    ["a:(", '(a:() and level:"error"'],
  ])("adds a clause to %j", (text, appended) => {
    expect(appendKql(text, "level", "error", false)).toBe(appended)
  })

  it("adds negated, exists, list and range clauses", () => {
    expect(appendKql("", "msg", 'say "hi"', true)).toBe(
      'not msg:"say \\"hi\\""'
    )
    expect(appendExists("a:1", "trace", true)).toBe("a:1 and not trace:*")
    expect(appendIn("", "level", ["error", "warn"], false)).toBe(
      'level:("error" or "warn")'
    )
    expect(appendIn("a:1", "level", [], false)).toBe("a:1")
    expect(appendRange("", "latency", ">", "250")).toBe("latency > 250")
    expect(appendRange("", "when", "<", "2026-01-01 10:00")).toBe(
      'when < "2026-01-01 10:00"'
    )
  })
})

describe("KQL value groups", () => {
  it.each([
    ["a : (x and (y or z))", "a : (x and (y or z))"],
    ["a : (not x)", "a : (not x)"],
    ["a : (*)", "a : (*)"],
    ['a:"x\\n"', 'a : "x\n"'],
  ])("reads and writes %s", (text, written) => {
    const { node, error } = parseKql(text)
    expect(error).toBeNull()
    expect(node === null ? null : kqlText(node)).toBe(written)
  })

  it.each([
    ["a : (x or {y})", "nested queries are not supported", 10],
    ["{a}", "nested queries are not supported", 0],
    ['a:"x\\', "unterminated string", 2],
  ])("rejects %s", (text, message, start) => {
    expect(parseKql(text).error).toMatchObject({ message, start })
  })

  it("refuses more than 200 terms", () => {
    expect(parseKql(Array(202).fill("a").join(" ")).error?.message).toBe(
      "query too complex"
    )
  })

  it.each([
    ["a : (x)", ["a : (x)"]],
    ["a : (x and y)", ["a : (x and y)"]],
    ["not a : (x or y)", ["not a : (x or y)"]],
    ["not (a : 1 or b : 2)", null],
    ["a : (x*)", null],
  ])("flattens %s into clauses", (text, clauses) => {
    const { node } = parseKql(text)
    if (node === null) throw new Error("no query")
    expect(flatClauses(node)?.map(kqlText) ?? null).toEqual(clauses)
  })

  it.each<[string, boolean, string]>([
    ["and", false, "f : \\and"],
    ["a*b", false, "f : a\\*b"],
    ["a*b", true, "f : a*b"],
    ["a:b", false, "f : a\\:b"],
  ])("escapes the bare word %s (wildcard %s)", (value, wildcard, written) => {
    expect(
      kqlText({ kind: "match", field: "f", value, quoted: false, wildcard })
    ).toBe(written)
  })
})

describe("builder", () => {
  function row(patch: Partial<BuilderRow>): BuilderRow {
    return {
      id: "0",
      field: "level",
      op: "is",
      value: "error",
      values: [],
      ...patch,
    }
  }

  it.each<[Partial<BuilderRow>, string, string]>([
    [{}, "level : error", "level : error"],
    [{ op: "is not" }, "not level : error", "not level : error"],
    [
      { op: "is one of", values: ["a", "b c"] },
      'level : (a or "b c")',
      "level : a or b c",
    ],
    [{ op: "exists" }, "level : *", "level exists"],
    [{ op: "gte", field: "ms", value: "5" }, "ms >= 5", "ms >= 5"],
    [{ op: "lt", field: "at", value: "a b" }, 'at < "a b"', "at < a b"],
    [{ op: "contains", value: "timeout*" }, "timeout*", "timeout*"],
  ])("writes the row %j", (patch, text, label) => {
    expect(textOf([row(patch)])).toBe(text)
    expect(rowLabel(row(patch))).toBe(label)
  })

  it("reads rows back from a flat query and refuses what it cannot show", () => {
    expect(rowsOf("")).toEqual([])
    expect(
      rowsOf(
        'level:error and not service:"a b" and ms > 5 and trace:* and level:(a or b) and boom'
      )?.map((r) => r.op)
    ).toEqual(["is", "is not", "gt", "exists", "is one of", "contains"])
    expect(rowsOf("a:1 or b:2")).toBeNull()
    expect(rowsOf("a:(")).toBeNull()
    expect(rowsOf("level:(a* or b)")).toBeNull()
    expect(canBuild("lucene: a:1")).toBe(false)
    expect(canBuild("a:1")).toBe(true)
  })

  it.each(["kql: a", "kql:a", "  KQL: a"])(
    "reads the text after the prefix of %j",
    (text) => {
      expect(rowsOf(text)).toMatchObject([{ op: "contains", value: "a" }])
      expect(canBuild(text)).toBe(true)
    }
  )

  it("keeps the prefix when it drops or renames a field", () => {
    expect(withoutField("kql: a:1 and b:2", "a")).toBe("kql: b : 2")
    expect(withRenamedField("kql: a:1", "a", "c")).toBe("kql: c : 1")
    expect(withoutField("kql: a:1", "a")).toBe("")
    expect(withoutField("lucene: a:1", "a")).toBeNull()
  })

  it("drops or renames a field", () => {
    expect(withoutField("a:1 and b:2", "a")).toBe("b : 2")
    expect(withoutField("a:1 or b:2", "a")).toBeNull()
    expect(withRenamedField("a:1 and b:2", "a", "attrs.a")).toBe(
      "attrs.a : 1 and b : 2"
    )
    expect(withRenamedField("(", "a", "b")).toBeNull()
  })

  it.each([
    ["service", ["resource.service", "service.keyword"], "resource.service"],
    ["service", ["Service"], "Service"],
    ["x", ["a.x", "b.x"], null],
    ["host.name", ["name"], "name"],
  ])("finds the one field like %s", (field, names, found) => {
    expect(equivalentField(field, names)).toBe(found)
  })
})

describe("query forms", () => {
  it.each([
    ["  lucene: a:1", { form: "lucene", body: "a:1", offset: 10 }],
    ["kql: a", { form: "kql", body: "a", offset: 5 }],
    [' {"query":{}}', { form: "dsl", body: '{"query":{}}', offset: 1 }],
    ["a:1", { form: "kql", body: "a:1", offset: 0 }],
  ])("splits %j", (text, split) => {
    expect(splitForm(text)).toEqual(split)
  })

  it("switches between forms", () => {
    expect(formOf("x", "lucene")).toBe("lucene")
    expect(withForm("", "dsl")).toContain('"match_all"')
    expect(withForm("a:1", "dsl")).toBe("a:1")
    expect(withForm("{}", "kql")).toBe("{}")
    expect(withForm("", "lucene")).toBe("lucene: ")
    expect(withForm("a:1", "lucene")).toBe("lucene: a:1")
    expect(withForm("lucene: a:1", "kql")).toBe("a:1")
  })

  it("names every form but the source's own", () => {
    expect(withForm("a:1", "kql", "lucene")).toBe("kql: a:1")
    expect(withForm("kql: a:1", "lucene", "lucene")).toBe("a:1")
    expect(withForm("*", "kql", "lucene")).toBe("kql: *")
  })

  it.each([
    ["a:1 or b:2", "kql", "lucene", "kql: a:1 or b:2"],
    ["a:1 OR b:2", "lucene", "kql", "lucene: a:1 OR b:2"],
    ["a:1", "lucene", "lucene", "a:1"],
    ["kql: a:1", "lucene", "kql", "kql: a:1"],
    ['{"query":{}}', "kql", "lucene", '{"query":{}}'],
    [" * ", "kql", "lucene", " * "],
  ] as const)("carries %j from %s to %s", (text, from, to, carried) => {
    expect(carriedQuery(text, from, to)).toBe(carried)
  })

  it.each([
    ["*", "lucene", "kql: *"],
    ["", "lucene", "kql: "],
    ["a:1", "lucene", "lucene: a:1"],
    ["kql: a:1", "lucene", "kql: a:1"],
    ["*", "kql", "*"],
  ] as const)("edits %j on a %s source as %j", (text, language, editable) => {
    expect(editableQuery(text, language)).toBe(editable)
  })

  it.each([
    ["+status:500 -level:debug", true, "status:500 not level:debug"],
    ['msg:"a AND b" AND x:1', true, 'msg:"a AND b" and x:1'],
    ["name:jon~2", true, "name:jon"],
    ["a:[1 TO 5]", false, null],
    ["plain words", false, null],
  ])("recognises Lucene in %s", (text, lucene, kql) => {
    expect(looksLikeLucene(text)).toBe(lucene)
    expect(kqlFromLucene(text)).toBe(kql)
  })

  it("leaves Query DSL alone", () => {
    expect(kqlFromLucene('{"query":{}}')).toBeNull()
  })
})

describe("filter pills", () => {
  const is = pill({})
  const list = pill({
    kind: "oneOf",
    field: "level",
    values: ["error", "warn"],
    value: null,
    negate: true,
  })
  const range = pill({
    kind: "range",
    field: "ms",
    value: "250",
    op: ">",
    pinned: true,
  })
  const exists = pill({
    kind: "exists",
    field: "trace",
    value: null,
    paused: true,
    line: true,
  })

  it("round-trips through the address and drops what it cannot read", () => {
    const pills = [is, list, range, exists].reduce<Pill[]>(addPill, [])
    const encoded = encodePills(pills)
    expect(decodePills(encoded)).toEqual(pills)
    expect(encodePills([])).toBeUndefined()
    expect(decodePills(undefined)).toEqual([])
    expect(decodePills("!!!")).toEqual([])
    expect(
      decodePills(
        btoa(
          JSON.stringify([
            ["is", "a", "b", 99],
            ["weird"],
            ["exists", "x", null, 0],
          ])
        )
      )
    ).toEqual([
      {
        id: "0",
        kind: "exists",
        field: "x",
        negate: false,
        pinned: false,
        paused: false,
      },
    ])
  })

  it.each([
    [is, "service: api"],
    [list, "NOT level: error, warn"],
    [range, "ms > 250"],
    [
      pill({ kind: "exists", field: "trace", negate: true }),
      "NOT trace: exists",
    ],
  ])("labels %j", (next, label) => {
    expect(pillLabel({ ...next, id: "0" })).toBe(label)
  })

  it("adds a filter once, resuming a paused twin", () => {
    const one = addPill([], is)
    expect(addPill(one, is)).toBe(one)
    const paused = [{ ...must(one[0]), paused: true }]
    expect(addPill(paused, is)[0]?.paused).toBe(false)
    const full = Array.from({ length: 50 }, (_, index) =>
      pill({ value: String(index) })
    ).reduce<Pill[]>(addPill, [])
    expect(addPill(full, pill({ value: "x" }))).toBe(full)
    expect(mergePills(full, [pill({ value: "x" })])).toEqual({
      blocked: "Too many filters (50 at most)",
    })
    expect(pillsBlocked([...full, { ...is, id: "x" }])).toBe(
      "Too many filters (50 at most)"
    )
    expect(mergePills([], [pill({ value: "x".repeat(5000) })])).toEqual({
      blocked: expect.stringMatching(/too long to keep in the link/) as string,
    })
  })

  it("replaces, removes and clears filters", () => {
    const pills = [is, range].reduce<Pill[]>(addPill, [])
    expect(replacePill(pills, "0", [pill({ value: "web" })])).toEqual({
      pills: [
        { ...pills[1], id: "0" },
        { ...is, value: "web", id: "1" },
      ],
    })
    expect(replacePill(pills, "9", [])).toEqual({ pills })
    expect(removePill(pills, "0")).toEqual([{ ...pills[1], id: "0" }])
    expect(unpinnedCleared(pills)).toEqual([{ ...pills[1], id: "0" }])
  })

  it("applies active filters to each query language", () => {
    const pills = [is, list, range, exists].reduce<Pill[]>(addPill, [])
    expect(applyPills("x", "elasticsearch", [])).toBe("x")
    expect(applyPills("kql: x", "opensearch", pills)).toBe(
      'kql: x and service:"api" and not level:("error" or "warn") and ms > 250'
    )
    expect(applyPills("lucene: x", "opensearch", pills)).toBeNull()
    expect(applyPills('{app="a"}', "loki", [must(addPill([], is)[0])])).toBe(
      '{app="a", service="api"}'
    )
    expect(applyPills("SELECT 1", "prometheus", pills)).toBeNull()
    expect(refusedPillIds('{app="a"}', "loki", pills)).toEqual(new Set())
    expect(refusedPillIds("x", "elasticsearch", pills)).toEqual(new Set())
    expect(pillOptions("loki")).toEqual({ kinds: ["is"], negate: true })
    expect(pillOptions("elasticsearch").kinds).toHaveLength(4)
  })

  it.each([
    [
      { type: "loki", query: '{app="a"}', stream: false },
      "in",
      "user",
      "ada",
      { pills: [expect.objectContaining({ line: true, value: "ada" })] },
    ],
    [
      { type: "loki", query: '{app="a"}', stream: true },
      "exists",
      "user",
      "",
      { blocked: "Cannot edit this query" },
    ],
    [
      { type: "elasticsearch", query: "lucene: x", stream: false },
      "in",
      "user",
      "ada",
      { blocked: "Switch to KQL to filter from a line" },
    ],
    [
      { type: "elasticsearch", query: "", stream: false },
      "out",
      "user",
      "x".repeat(201),
      { blocked: "Too long to filter" },
    ],
    [
      { type: "elasticsearch", query: "", stream: false },
      "out",
      "service",
      "api",
      { pills: [expect.objectContaining({ negate: true })] },
    ],
  ] as const)(
    "filters from a line in %j",
    (context, action, field, value, result) => {
      expect(lineFilter(context, [], action, field, value)).toEqual(result)
    }
  )

  it("refuses a line filter that is already applied", () => {
    const pills = addPill([], pill({ field: "user", value: "ada" }))
    expect(
      lineFilter(
        { type: "elasticsearch", query: "", stream: false },
        pills,
        "in",
        "user",
        "ada"
      )
    ).toEqual({ blocked: "Already a filter" })
  })
})

describe("filter pill edge cases", () => {
  const bare = (patch: Partial<Pill>): Pill => ({
    id: "0",
    field: "service",
    negate: false,
    pinned: false,
    paused: false,
    kind: "is",
    ...patch,
  })

  it.each<[Partial<Pill>, string, string, PillKind | undefined]>([
    [{ kind: "is" }, "service: ", 'service:""', "is"],
    [{ kind: "oneOf" }, "service: ", "", undefined],
    [{ kind: "range" }, "service >= ", 'service >= ""', "range"],
    [
      { kind: "exists", negate: true },
      "NOT service: exists",
      "not service:*",
      "exists",
    ],
  ])("writes a %j pill without its values", (patch, label, kql, decoded) => {
    const pill = bare(patch)
    expect(pillLabel(pill)).toBe(label)
    expect(decodePills(encodePills([pill]))[0]?.kind).toBe(decoded)
    expect(applyPills("", "elasticsearch", [pill])).toBe(kql)
  })

  it("keeps at most 50 decoded pills", () => {
    const many = Array.from({ length: 60 }, (_, i) =>
      bare({ id: String(i), value: String(i) })
    )
    expect(decodePills(encodePills(many))).toHaveLength(50)
  })

  it("resumes a paused twin and leaves the others alone", () => {
    const pills = [
      bare({ id: "0", value: "a", paused: true }),
      bare({ id: "1", value: "b" }),
    ]
    expect(addPill(pills, { ...pill({ value: "a" }) })).toEqual([
      { ...must(pills[0]), paused: false },
      pills[1],
    ])
  })

  it("passes a refusal through when a replacement is blocked", () => {
    const many = Array.from({ length: 50 }, (_, i) =>
      bare({ id: String(i), value: String(i) })
    )
    expect(
      replacePill(many, "0", [pill({ value: "x" }), pill({ value: "y" })])
    ).toEqual({ blocked: "Too many filters (50 at most)" })
  })

  it("applies only equality pills to ClickHouse and reports the others refused", () => {
    expect(
      applyPills("SELECT * FROM otel_logs WHERE x = 1", "clickhouse", [
        bare({ field: "ServiceName", value: "api" }),
      ])
    ).toBe("SELECT * FROM otel_logs WHERE x = 1 AND ServiceName = 'api'")
    expect(
      refusedPillIds("SELECT 1", "clickhouse", [bare({ value: "api" })])
    ).toEqual(new Set(["0"]))
    expect(
      refusedPillIds('{app="a"}', "loki", [bare({ kind: "exists" })])
    ).toEqual(new Set())
    expect(refusedPillIds("x", "elasticsearch", [bare({})])).toEqual(new Set())
    expect(applyPills('{app="a"}', "loki", [bare({ kind: "exists" })])).toBe(
      '{app="a"}'
    )
    expect(applyPills('{app="a"}', "loki", [bare({ field: "app" })])).toBe(
      '{app=""}'
    )
  })

  it("passes a refusal through when a line filter would add too many", () => {
    const many = Array.from({ length: 50 }, (_, i) =>
      bare({ id: String(i), value: String(i) })
    )
    expect(
      lineFilter(
        { type: "elasticsearch", query: "*", stream: false },
        many,
        "in",
        "level",
        "error"
      )
    ).toEqual({ blocked: "Too many filters (50 at most)" })
  })
})

describe("native query filters", () => {
  it("knows stream labels and filter targets", () => {
    expect(isStreamLabel("app", { app: "a" }, undefined)).toBe(true)
    expect(isStreamLabel("app", { app: "a" }, ["job"])).toBe(false)
    expect(isStreamLabel("trace_id", { trace_id: "a" }, undefined)).toBe(false)
    expect(isStreamLabel("missing", {}, undefined)).toBe(false)
    expect(filterTarget("loki", "app", true)).toBe("loki-stream")
    expect(filterTarget("loki", "user", false)).toBe("loki-line")
    expect(filterTarget("clickhouse", "ServiceName", false)).toBe(
      "clickhouse-column"
    )
    expect(filterTarget("clickhouse", "user", false)).toBe(
      "clickhouse-attribute"
    )
  })

  it.each([
    ['{app="a"}', "loki-stream", "env", "prod", false, '{app="a", env="prod"}'],
    ['{app="a"}', "loki-stream", "env", "prod", true, '{app="a", env!="prod"}'],
    [
      '{app="a", env="prod"}',
      "loki-stream",
      "env",
      "prod",
      false,
      '{app="a", env="prod"}',
    ],
    [
      '{app="a"} |= "x"',
      "loki-line",
      "user",
      "ada",
      false,
      '{app="a"} |= "x" | user="ada"',
    ],
    [
      '{app="a"} | json',
      "loki-line",
      "user",
      "ada",
      true,
      '{app="a"} | json | user!="ada"',
    ],
    [
      'sum(rate({app="a"}[5m]))',
      "loki-stream",
      "env",
      "x",
      false,
      'sum(rate({app="a", env="x"}[5m]))',
    ],
    ['{app!="a"}', "loki-stream", "env", "x", true, null],
    ["rate(x)", "loki-line", "env", "x", false, null],
    [
      '{app="a"} | user="ada"',
      "loki-line",
      "user",
      "ada",
      false,
      '{app="a"} | user="ada"',
    ],
  ] as const)(
    "adds a Loki filter to %s",
    (query, target, name, value, negate, result) => {
      expect(withFilter(query, "loki", target, name, value, negate)).toBe(
        result
      )
    }
  )

  it.each([
    [
      "SELECT * FROM otel_logs WHERE x = 1 ORDER BY Timestamp",
      "clickhouse-column",
      "ServiceName",
      "api",
      false,
      "SELECT * FROM otel_logs WHERE x = 1 AND ServiceName = 'api' ORDER BY Timestamp",
    ],
    [
      "SELECT * FROM otel_logs WHERE a = 1 OR b = 2 LIMIT 5",
      "clickhouse-attribute",
      "user",
      "o'k",
      true,
      "SELECT * FROM otel_logs WHERE (a = 1 OR b = 2) AND LogAttributes['user'] != 'o\\'k' LIMIT 5",
    ],
    [
      "SELECT * FROM otel_logs WHERE ServiceName = 'api'",
      "clickhouse-column",
      "ServiceName",
      "api",
      false,
      "SELECT * FROM otel_logs WHERE ServiceName = 'api'",
    ],
    [
      "SELECT * FROM otel_logs",
      "clickhouse-column",
      "ServiceName",
      "api",
      false,
      null,
    ],
    [
      "SELECT * FROM otel_logs",
      "clickhouse-attribute",
      "bad'name",
      "x",
      false,
      null,
    ],
    ["SELECT * FROM otel_logs", "loki-stream", "x", "y", false, null],
  ] as const)(
    "adds a ClickHouse filter to %s",
    (query, target, name, value, negate, result) => {
      expect(withFilter(query, "clickhouse", target, name, value, negate)).toBe(
        result
      )
    }
  )
})

describe("logs addresses", () => {
  it("keeps only valid values", () => {
    expect(
      validateLogsSearch({
        q: "x",
        ask: "",
        page: "2",
        from: "now-1h",
        to: "bogus",
        levels: "error,warning",
        view: "patterns",
        tail: "1",
      })
    ).toMatchObject({
      q: "x",
      ask: undefined,
      page: 2,
      from: undefined,
      to: undefined,
      levels: "error,warning",
      view: "patterns",
      tail: "1",
    })
    expect(
      validateLogsSearch({
        from: "now-1h",
        to: "now",
        line: "12:abc",
        cols: "a,b",
        saved: "nope",
      })
    ).toMatchObject({
      from: "now-1h",
      to: "now",
      line: "12:abc",
      saved: undefined,
    })
    expect(validateLogsSearch({ order: "oldest" }).order).toBe("oldest")
    expect(validateLogsSearch({ order: "newest" }).order).toBeUndefined()
    expect(validateLogsSearch({ page_size: "250" }).page_size).toBe(250)
    expect(validateLogsSearch({ size: "250" })).not.toHaveProperty("size")
    expect(queryModeLabel({ type: "loki" })).toBe("LogQL")
    expect(queryModeLabel({ type: "clickhouse" })).toBe("SQL")
  })

  it("reads and writes the editor mode", () => {
    expect(validateLogsSearch({ editor: "builder" }).editor).toBe("builder")
    expect(validateLogsSearch({ editor: "nope" }).editor).toBeUndefined()
    expect(openingEditor({ q: "x" })).toEqual({ hasQuery: true, hasAsk: false })
    expect(openingEditor({ ask: "why" })).toEqual({
      hasQuery: false,
      hasAsk: true,
    })
    expect(openingEditor({ q: "x", editor: "ask" })).toEqual({
      hasQuery: false,
      hasAsk: true,
    })
    expect(openingEditor({ editor: "builder" })).toEqual({
      hasQuery: true,
      hasAsk: false,
    })
    expect(editorPatch({ q: "x" }, "code")).toBeNull()
    expect(editorPatch({ q: "x" }, "builder")).toEqual({ editor: "builder" })
    expect(editorPatch({ q: "x", editor: "builder" }, "code")).toEqual({
      editor: "code",
    })
    expect(editorPatch({}, "ask")).toEqual({ editor: "ask" })
  })

  it("starts a run on the first page and drops the question once the query changes", () => {
    expect(searchAfter({ q: "a", page: 3 }, { q: "b" })).toEqual({
      q: "b",
      page: undefined,
    })
    expect(searchAfter({ q: "a", page: 3 }, { order: "oldest" })).toEqual({
      q: "a",
      page: undefined,
      order: "oldest",
    })
    expect(searchAfter({ q: "a", page: 3 }, { view: "patterns" })).toEqual({
      q: "a",
      page: 3,
      view: "patterns",
    })
    expect(
      runPatch({
        text: "a",
        current: { q: "a" },
        asked: undefined,
        alongside: { page: 2 },
      })
    ).toEqual({ page: 2 })
    expect(
      runPatch({
        text: "b",
        current: { q: "a" },
        asked: "why?",
        alongside: undefined,
      })
    ).toEqual({ q: "b", ask: "why?" })
  })

  it.each([
    [undefined, undefined, []],
    ["warning,error,bogus", ["error", "warning"], ["info", "other"]],
    ["", undefined, []],
    ["error,warning,info,other", undefined, []],
  ] as const)("reads the shown levels %j", (raw, shown, hidden) => {
    const levels = parseLevels(raw)
    expect(levels).toEqual(shown)
    expect([...hiddenLevels(levels)].sort()).toEqual([...hidden].sort())
  })

  it("toggles a level", () => {
    expect(levelsParam(undefined)).toBeUndefined()
    expect(levelsParam(["error"])).toBe("error")
    expect(pickLevel(undefined, "error", false)).toEqual(["error"])
    expect(pickLevel(["error"], "error", false)).toBeUndefined()
    expect(pickLevel(undefined, "error", true)).toEqual([
      "warning",
      "info",
      "other",
    ])
    expect(pickLevel(["warning"], "error", true)).toEqual(["error", "warning"])
  })
})

describe("Discover links", () => {
  const base = "https://kibana.example.com/app/discover#/?"
  const link = (params: string) => base + params

  it("recognises a Discover link", () => {
    expect(isDiscoverUrl(link("_a=()"))).toBe(true)
    expect(isDiscoverUrl("https://kibana.example.com/app/dashboards")).toBe(
      false
    )
    expect(() => importDiscoverUrl("nope")).toThrow("not a Discover link")
  })

  it("reads the query, range, columns and filters", () => {
    const result = importDiscoverUrl(
      link(
        "_g=(time:(from:now-15m,to:now))&_a=(columns:!(message,host),query:(language:kuery,query:'level:error'),filters:!((meta:(key:service,type:phrase,negate:!f,params:(query:api))),(meta:(key:level,type:phrases,negate:!t,params:!(warn,info))),(meta:(type:custom))))"
      )
    )
    expect(result).toEqual({
      q: "level:error",
      from: "now-15m",
      to: "now",
      cols: ["message", "host"],
      pills: [
        expect.objectContaining({
          kind: "is",
          field: "service",
          value: "api",
          negate: false,
        }),
        expect.objectContaining({
          kind: "oneOf",
          field: "level",
          values: ["warn", "info"],
          negate: true,
        }),
      ],
      dropped: 1,
    })
    expect(importSummary(result)).toBe(
      "Filled from a Discover link: query, time range, 2 columns, 2 filters. 1 filter from the URL was not applied."
    )
  })

  it("reads Lucene queries and says when nothing could be used", () => {
    expect(
      importDiscoverUrl(link("_a=(query:(language:lucene,query:'a:1'))")).q
    ).toBe("lucene: a:1")
    expect(() => importDiscoverUrl(link("_a=(a:1)x"))).toThrow(
      "_a: unexpected text after the value at offset 5"
    )
    const empty = importDiscoverUrl(link("_x=1"))
    expect(importSummary(empty)).toBe(
      "Nothing in that Discover link could be used."
    )
    expect(importSummary({ ...empty, dropped: 2 })).toMatch(
      /2 filters from the URL were not applied/
    )
  })
})

describe("rison", () => {
  it.each([
    [
      "(a:1,b:!t,c:!n,d:'x y',e:!(1,2))",
      { a: 1, b: true, c: null, d: "x y", e: [1, 2] },
    ],
    ["!f", false],
    ["'it!'s'", "it's"],
    ["-1.5e2", -150],
    ["word", "word"],
    ["()", {}],
  ])("decodes %s", (text, value) => {
    expect(decodeRison(text)).toEqual(value)
  })

  it.each(["(a:1", "'open", "!x", "(a)", "!(1,", ""])("refuses %s", (text) => {
    expect(() => decodeRison(text)).toThrow()
  })
})
