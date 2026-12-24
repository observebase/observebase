import { describe, expect, it } from "vitest"

import { filterQuery } from "./facets"
import { withPatternFilter } from "./patterns"
import { withFilter } from "./query-filters"

const selected = "SELECT * FROM otel_logs"

function byLine(query: string) {
  return withFilter(
    query,
    "clickhouse",
    "clickhouse-column",
    "ServiceName",
    "api",
    false
  )
}

function byField(query: string) {
  return filterQuery("clickhouse", query, "ServiceName", "api", "in")
}

function byPattern(query: string) {
  return withPatternFilter("clickhouse", query, "token <*>", "in", "server")
}

describe("a filter added to a ClickHouse query", () => {
  it.each([
    ["a search for limit", "WHERE Body ILIKE '%rate limit%'", "LIMIT 5"],
    [
      "a search for order by",
      "WHERE Body = 'order by phone'",
      "ORDER BY Timestamp",
    ],
    ["a quoted quote", "WHERE Body = 'it\\'s the limit'", "LIMIT 5"],
    ["a field named limit", "WHERE LogAttributes['limit'] = '5'", "LIMIT 5"],
    ["a search for select", "WHERE Body = 'select where'", "LIMIT 5"],
    ["a quoted column", 'WHERE "group by" = 1', "LIMIT 5"],
    ["a group", "WHERE a = 1", "GROUP BY Body HAVING count() > 1"],
    ["settings", "WHERE a = 1", "SETTINGS max_threads = 2"],
    ["a map named settings", "WHERE settings['tier'] = 'gold'", "LIMIT 5"],
    ["a column named settings", "WHERE a = 1 AND settings = 2", "LIMIT 5"],
    [
      "a column named settings before real ones",
      "WHERE settings = 2 AND a = 1",
      "SETTINGS max_threads=2, readonly = 1",
    ],
    ["a quoted column named limit", "WHERE `limit` = 5 AND a = 1", "LIMIT 5"],
    ["a column named limit after a dot", "WHERE t.limit = 5", "LIMIT 5"],
    ["settings after a dot", "WHERE t.settings = 5 AND a = 1", "LIMIT 5"],
  ])("goes after the whole condition with %s", (_, where, tail) => {
    const query = `${selected} ${where} ${tail}`
    const condition = where.slice("WHERE ".length)
    expect(byLine(query)).toBe(
      `${selected} ${where} AND ServiceName = 'api' ${tail}`
    )
    expect(byField(query)).toBe(
      `${selected} WHERE (${condition}) AND ServiceName = 'api' ${tail}`
    )
    expect(byPattern(query)).toBe(
      `${selected} WHERE (${condition}) AND match(Body, 'token .*?') ${tail}`
    )
  })

  it("is refused where the text that looks like a condition is quoted", () => {
    const query = "SELECT 'where' FROM otel_logs LIMIT 5"
    expect(byLine(query)).toBeNull()
    expect(byField(query)).toBeNull()
    expect(byPattern(query)).toBeNull()
  })

  it("is refused in a query with a second select", () => {
    const query = `${selected} WHERE a IN (SELECT b FROM c WHERE d = 1)`
    expect(byLine(query)).toBeNull()
    expect(byField(query)).toBeNull()
    expect(byPattern(query)).toBeNull()
  })
})

describe("a filter added to a query that names its language", () => {
  it.each(["kql: status:500", "kql:status:500"])("keeps it for %j", (query) => {
    expect(filterQuery("elasticsearch", query, "level", "error", "in")).toBe(
      `${query} and level:"error"`
    )
  })
})

describe("including a value the query excludes", () => {
  it.each([
    ["elasticsearch", 'not level:"error"', 'level:"error"'],
    ["elasticsearch", "not level : error", 'level:"error"'],
    [
      "opensearch",
      'kql: a:1 and not level:"error" and (b:2 or c:3)',
      'kql: a:1 and level:"error" and (b:2 or c:3)',
    ],
    [
      "elasticsearch",
      'a:1 or not level:"error"',
      '(a:1 or not level:"error") and level:"error"',
    ],
    [
      "elasticsearch",
      'not level:"errors"',
      'not level:"errors" and level:"error"',
    ],
    ["elasticsearch", 'a:1 and level : "error"', null],
    [
      "loki",
      '{app="a"} | json | level!="error" | line_format "x"',
      '{app="a"} | json | level="error" | line_format "x"',
    ],
    [
      "loki",
      '{app="a"} | level!="error" or a="b"',
      '{app="a"} | level!="error" or a="b" | level="error"',
    ],
    [
      "clickhouse",
      `${selected} WHERE ((a = 1) AND level != 'error') AND b = 2 LIMIT 5`,
      `${selected} WHERE ((a = 1) AND level = 'error') AND b = 2 LIMIT 5`,
    ],
    [
      "clickhouse",
      `${selected} WHERE level != 'error' OR a = 1`,
      `${selected} WHERE (level != 'error' OR a = 1) AND level = 'error'`,
    ],
    [
      "clickhouse",
      `${selected} WHERE NOT (a = 1 AND level != 'error')`,
      `${selected} WHERE (NOT (a = 1 AND level != 'error')) AND level = 'error'`,
    ],
    [
      "clickhouse",
      `${selected} WHERE log_level = 'error'`,
      `${selected} WHERE (log_level = 'error') AND level = 'error'`,
    ],
    ["clickhouse", `${selected} WHERE (a = 1) AND level = 'error'`, null],
  ])("changes only that condition of the %s query %j", (type, query, next) => {
    expect(filterQuery(type, query, "level", "error", "in")).toBe(next)
  })

  it.each([
    "a = 1 AND level != 'error' AND b = 2 OR c = 3",
    "(level != 'error' AND a = 1) = (b = 2)",
    "\"x AND level != 'error' AND y\" = 1",
  ])("adds to a ClickHouse condition it cannot take apart: %s", (condition) => {
    const query = `${selected} WHERE ${condition}`
    expect(filterQuery("clickhouse", query, "level", "error", "in")).toBe(
      `${selected} WHERE (${condition}) AND level = 'error'`
    )
  })

  it("adds a pill whose value the ClickHouse query excludes", () => {
    const query = `${selected} WHERE NOT ServiceName = 'api'`
    expect(byLine(query)).toBe(`${query} AND ServiceName = 'api'`)
    const held = `${selected} WHERE a = 1 AND ServiceName = 'api'`
    expect(byLine(held)).toBe(held)
  })
})

describe("filtering for a pattern the query filters out", () => {
  it.each([
    [
      "elasticsearch",
      'a:1 and not (message:"user" and message:"logged in")',
      'a:1 and message:"user" and message:"logged in"',
    ],
    ["elasticsearch", 'message:"logged in" and message:"user"', null],
    [
      "loki",
      '{app="a"} !~ "user .*? logged in" | json',
      '{app="a"} |~ "user .*? logged in" | json',
    ],
    [
      "clickhouse",
      `${selected} WHERE (a = 1) AND NOT match(Body, 'user .*? logged in')`,
      `${selected} WHERE (a = 1) AND match(Body, 'user .*? logged in')`,
    ],
  ])("changes only that condition of the %s query %j", (type, query, next) => {
    expect(
      withPatternFilter(type, query, "user <*> logged in", "in", "server")
    ).toBe(next)
  })
})
