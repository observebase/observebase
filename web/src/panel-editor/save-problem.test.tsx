import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import type { DataPanel } from "@/spec"

import {
  onlyEmptyResult,
  onlyGridOverlap,
  querySources,
  rejectedQueryLines,
  SaveProblem,
  showsProblem,
  splitRejected,
  transientLines,
  withoutQuery,
  type Problem,
} from "./save-problem"

const pointer = "/panels/1"
const refs = ["A", "B"]

const issue = (
  path: string,
  code = "query_failed",
  message = `${code} at ${path}`
) => ({ path, code, message })

const rejected = (issues: ReturnType<typeof issue>[]): Problem => ({
  kind: "rejected",
  issues,
  pointer,
  refs,
})

describe("save problems", () => {
  it("splits issues by query, panel and dashboard and drops transient ones", () => {
    const issues = [
      issue("/panels/1/queries/0/query"),
      issue("/panels/1/queries/1"),
      issue("/panels/1/queries/0", "query_timeout"),
      issue("/panels/1/title"),
      issue("/panels/1"),
      issue("/panels/10/title"),
      issue("/variables/0"),
    ]
    const split = splitRejected(issues, pointer, refs)
    expect([...split.byQuery.keys()]).toEqual(["A", "B"])
    expect(split.panel.map((item) => item.path)).toEqual([
      "/panels/1/title",
      "/panels/1",
    ])
    expect(split.dashboard.map((item) => item.path)).toEqual([
      "/panels/10/title",
      "/variables/0",
    ])
  })

  it.each([
    [[issue("a", "query_empty")], true, false],
    [[issue("a", "grid_overlap")], false, true],
    [[issue("a", "query_empty"), issue("b")], false, false],
    [[], false, false],
  ])("classifies %j", (issues, empty, overlap) => {
    expect(onlyEmptyResult(issues)).toBe(empty)
    expect(onlyGridOverlap(issues)).toBe(overlap)
  })

  it("forgets the issues of a query once it changes", () => {
    const problem = rejected([
      issue("/panels/1/queries/0"),
      issue("/panels/1/queries/1"),
    ])
    expect(withoutQuery(problem, "A")).toEqual({
      ...problem,
      issues: [issue("/panels/1/queries/1")],
      refs: [null, "B"],
    })
    expect(
      withoutQuery(rejected([issue("/panels/1/queries/0")]), "A")
    ).toBeNull()
    expect(withoutQuery(problem, "Z")).toBe(problem)
    expect(withoutQuery({ kind: "gone" }, "A")).toEqual({ kind: "gone" })
  })

  it("puts each query's rejection under its row and hides the banner when nothing else is wrong", () => {
    const problem = rejected([
      issue("/panels/1/queries/0", "unknown_datasource"),
      issue("/panels/1/queries/0", "query_failed", "bad"),
    ])
    expect(rejectedQueryLines(problem)).toEqual(
      new Map([
        [
          "A",
          ["A datasource this panel uses is not configured anymore.", "bad"],
        ],
      ])
    )
    expect(rejectedQueryLines(null)).toEqual(new Map())
    expect(showsProblem(problem)).toBe(false)
    expect(showsProblem(rejected([issue("/panels/1/title")]))).toBe(true)
    expect(showsProblem({ kind: "conflict", latest: 2, conflicts: [] })).toBe(
      false
    )
    expect(showsProblem(null)).toBe(false)
    expect(showsProblem({ kind: "gone" })).toBe(true)
  })

  it("names the query and datasource of each transient issue", () => {
    const panel: DataPanel = {
      id: "s1",
      type: "stat",
      title: "S",
      gridPos: { x: 0, y: 0, w: 1, h: 1 },
      datasource: "prom",
      queries: [
        { query: "a" },
        { query: "b", datasource: "loki" },
        { ref: "C", expression: { type: "math", math: "$A" } },
      ],
    }
    const sources = querySources(panel, (ref) => ref.toUpperCase())
    expect(sources).toEqual([
      { ref: "A", datasource: "PROM" },
      { ref: "B", datasource: "LOKI" },
      { ref: "C", datasource: "PROM" },
    ])
    expect(
      querySources(
        {
          id: "t",
          type: "text",
          gridPos: { x: 0, y: 0, w: 1, h: 1 },
          content: "",
        },
        String
      )
    ).toEqual([])
    expect(
      transientLines(
        [
          issue("/panels/1/queries/1", "query_timeout", "Timed out"),
          issue("/panels/1/queries/1", "query_timeout", "Timed out"),
          issue("/panels/1/queries/9", "internal", "Broke"),
          issue("/panels/1", "datasource_unavailable", "Down"),
          issue("/panels/1/queries/0", "query_failed", "skipped"),
        ],
        pointer,
        [...sources, { ref: "D", datasource: undefined }]
      )
    ).toEqual(["Query B on LOKI: timed out", "Broke", "Down"])
  })
})

describe("the save problem banner", () => {
  function show(problem: Problem) {
    const onRetry = vi.fn()
    const onSaveAnyway = vi.fn()
    const view = render(
      <SaveProblem
        problem={problem}
        panelId="s1"
        onRetry={onRetry}
        onSaveAnyway={onSaveAnyway}
      />
    )
    return { ...view, onRetry, onSaveAnyway, user: userEvent.setup() }
  }

  it("offers to save an empty result anyway", async () => {
    const { user, onSaveAnyway } = show({
      kind: "empty",
      message: "the query returned no data",
    })
    expect(screen.getByRole("alert")).toHaveTextContent(
      "The query returned no data. If that is expected"
    )
    await user.click(screen.getByRole("button", { name: "Save anyway" }))
    expect(onSaveAnyway).toHaveBeenCalledOnce()
  })

  it.each<[Problem, string[]]>([
    [
      { kind: "transient", lines: ["Query A: timed out"] },
      ["could not be checked right now", "Query A: timed out"],
    ],
    [
      rejected([
        issue("/panels/1/title", "invalid", "too long"),
        issue("/variables/0", "invalid", "bad var"),
        issue("/panels/1", "internal"),
      ]),
      [
        "This panel was rejected:",
        "too long",
        "Other problems in this dashboard:",
        "/variables/0: bad var",
      ],
    ],
    [rejected([]), ["This panel was rejected."]],
    [
      {
        kind: "invalid",
        issues: [
          { path: "/title", message: "must be string", scope: "panel" },
          { path: "", message: "bad", scope: "dashboard" },
        ],
      },
      [
        "The panel s1 would not be a valid Spec:",
        "/title: must be string",
        "Other problems in this dashboard:",
        "/: bad",
      ],
    ],
    [
      {
        kind: "clash",
        version: 5,
        issues: [{ path: "/gridPos", message: "overlaps", scope: "panel" }],
      },
      [
        "Your changes do not fit version 5.",
        "What does not fit:",
        "/gridPos: overlaps",
      ],
    ],
    [{ kind: "gone" }, ["This panel no longer exists in the latest version."]],
    [{ kind: "failed", message: "network down" }, ["Network down."]],
  ])("explains %j", (problem, texts) => {
    show(problem)
    for (const text of texts)
      expect(screen.getByRole("alert")).toHaveTextContent(text)
  })

  it("retries a transient problem and shows nothing for a conflict or rows-only rejection", async () => {
    const { user, onRetry, unmount } = show({ kind: "transient", lines: [] })
    await user.click(screen.getByRole("button", { name: "Try again" }))
    expect(onRetry).toHaveBeenCalledOnce()
    unmount()
    const { container } = show(rejected([issue("/panels/1/queries/0")]))
    expect(container).toBeEmptyDOMElement()
  })
})
