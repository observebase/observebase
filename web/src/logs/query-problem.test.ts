import { describe, expect, it } from "vitest"

import { parseKql } from "./kql"
import { problemOf, unreadableKql } from "./query-problem"

function problem(text: string) {
  return problemOf(text, parseKql(text))
}

describe("KQL problems", () => {
  it.each([
    [
      "a : 1)",
      "A closing parenthesis has nothing to close, column 6",
      "This closing parenthesis has no opening parenthesis, or the group is empty. Remove it or add the opening one.",
    ],
    [
      "not",
      "Nothing follows not, column 1",
      "not negates the term after it, for example not log.level : debug.",
    ],
    [
      "a :",
      "A value is missing, column 3",
      'Write a value after the operator, for example log.level : error. Quote a value that has spaces, like message : "payment failed".',
    ],
    [
      "a:{b:1}",
      "Nested queries are not supported, column 3",
      "KQL's field:{ ... } form for nested fields is not supported. Write the query as Query DSL instead.",
    ],
    [
      "*x : 1",
      "A field name cannot start with *, column 1",
      "Put the wildcard after a prefix, for example log.*, or search the value instead of the field name.",
    ],
    [
      'a : "open',
      "A quoted value is never closed, column 5",
      "Add the closing double quote.",
    ],
    [
      "x and kql:a : 1",
      "kql: belongs at the start of the query, column 7",
      "kql: at the very start selects the KQL form. Inside a query, write the field name without it.",
    ],
    [
      `${"(".repeat(23)}a${")".repeat(23)}`,
      "The query is too large, column 21",
      "KQL allows 20 levels of parentheses and 200 terms. Split the query or narrow it with a filter.",
    ],
    [
      "a : b\\ c",
      "Quote the value, column 6",
      'A value with a space needs double quotes, for example message : "payment failed".',
    ],
    [
      "a : 1 and and",
      'Unexpected "and", column 11',
      "Check the query at the marked column. The reader stopped at and.",
    ],
  ])("explains %s", (text, headline, explanation) => {
    expect(problem(text)).toMatchObject({ headline, explanation, fix: null })
  })

  it.each([
    ["(a : 1 and (b : 2) and c : 3", 1, "(a : 1) and (b : 2) and c : 3"],
    ['a : "x\\"(" and (b : 1', 16, 'a : "x\\"(" and (b : 1)'],
    ['"q\\"" (a', 7, '"q\\"" (a)'],
    ["(a : 1  and b : 2", 1, "(a : 1)  and b : 2"],
    ["((a : 1) and b", 1, "((a : 1)) and b"],
    ['(a : "q\\" and" and b', 1, '(a : "q\\" and") and b'],
  ])("closes the open group in %s", (text, column, fixed) => {
    expect(problem(text)).toMatchObject({
      headline: `Missing a closing parenthesis for the group at column ${String(column)}`,
      fix: { text: fixed, label: "Apply the suggested fix" },
    })
  })

  it.each([
    ["(a : 1 : x", 1],
    ['(a : "x\\"(" : y', 1],
    ['(b) (a : ")" : y', 5],
    ["(a : (b) :", 1],
  ])("finds the open group behind a stray token in %s", (text, column) => {
    expect(problem(text)).toMatchObject({
      headline: `Missing a closing parenthesis for the group at column ${String(column)}`,
      fix: null,
    })
  })

  it("offers no fix when one parenthesis cannot close the query", () => {
    expect(problem("(a : 1 and b : (c")?.fix).toBeNull()
  })

  it("rewrites Lucene as KQL, closing its group too", () => {
    expect(problem("a:1 AND (b:2)")).toBeNull()
    expect(problem("a:1 AND (b:2")).toMatchObject({
      luceneSwitch: true,
      fix: { text: "a:1 and (b:2)", label: "Rewrite as KQL" },
    })
    expect(problem("a:1 AND b:")?.fix).toEqual({
      text: "a:1 and b:",
      label: "Rewrite as KQL",
    })
  })

  it("reads only KQL for search datasources, keeping the form prefix in the fix", () => {
    expect(unreadableKql("a : 1)", "prometheus")).toBeNull()
    expect(unreadableKql("lucene:a:(1", "elasticsearch")).toBeNull()
    expect(unreadableKql("kql: (a : 1 and b", "opensearch")).toMatchObject({
      start: 5,
      fix: { text: "kql: (a : 1) and b" },
    })
  })
})
