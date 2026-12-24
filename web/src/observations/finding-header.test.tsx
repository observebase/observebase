import { render, screen, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  FindingHeader,
  hasFindingHeader,
  headerBlocks,
  unverifiedLine,
  type RunFinding,
} from "./finding-header"
import type { Block } from "./queries"

function finding(patch: Partial<RunFinding> = {}): RunFinding {
  return fixture(componentSchemas.ObservationRunFinding, {
    run_id: "r1",
    root_cause: null,
    causes: [],
    onset: null,
    impact: null,
    confidence: null,
    ruled_out: [],
    next_steps: [],
    no_incident: false,
    unverified: [],
    ...patch,
  })
}

type Cause = RunFinding["causes"][number]

function cause(name: string, patch: Partial<Cause> = {}): Cause {
  return fixture(componentSchemas.FindingCause, {
    component: { kind: "service", name, namespace: null },
    kind: "deploy",
    mechanism: `${name} broke`,
    trigger: null,
    onset: null,
    affected: [],
    relation: "independent",
    knock_on_of: null,
    evidence: { facts: [], trace_ids: [], queries: [] },
    estimate: null,
    confidence: null,
    band: null,
    stated: true,
    ...patch,
  })
}

function answer(
  id: string,
  position: number,
  state: Block["state"] = "live",
  runId: string | null = "r1"
): Block {
  return fixture(componentSchemas.ObservationBlock, {
    id,
    kind: "text",
    position,
    state,
    run_id: runId,
  })
}

describe("finding headers", () => {
  it("knows which findings have something to head an answer with", () => {
    expect(hasFindingHeader(finding())).toBe(false)
    expect(hasFindingHeader(finding({ no_incident: true }))).toBe(true)
    expect(hasFindingHeader(finding({ next_steps: ["Roll back"] }))).toBe(true)
  })

  it("heads the first live answer of each run with something to say", () => {
    const blocks = [
      answer("a2", 2),
      answer("a1", 1, "requested"),
      answer("a3", 3),
      answer("x", 0, "live", "r2"),
      answer("y", 4, "live", null),
    ]
    const headers = headerBlocks(blocks, [
      finding({ impact: "Checkout down" }),
      finding({ run_id: "r2" }),
      finding({ run_id: "r3", impact: "none" }),
    ])
    expect([...headers.keys()]).toEqual(["a2"])
    expect(
      headerBlocks(
        [answer("a1", 1, "requested")],
        [finding({ unverified: [{ kind: "fact", text: "x" }] })]
      ).has("a1")
    ).toBe(true)
    expect(headerBlocks(blocks, undefined).size).toBe(0)
  })

  it.each([
    [
      [{ kind: "figure", text: "42%" }],
      "1 figure was not found in what the agent read: 42%",
    ],
    [
      [
        { kind: "figure", text: "42%" },
        { kind: "figure", text: "7s" },
      ],
      "2 figures were not found in what the agent read: 42%, 7s",
    ],
    [
      [
        { kind: "component", text: "api" },
        { kind: "trigger", text: "flag" },
        { kind: "onset", text: "noon" },
      ],
      "1 cause component, 1 trigger key and the onset time were not found in what the agent read: api, flag, noon",
    ],
    [
      [
        { kind: "fact", text: "a" },
        { kind: "fact", text: "b" },
        { kind: "trace_id", text: "t1" },
        { kind: "trace_id", text: "t2" },
        { kind: "component", text: "c1" },
        { kind: "component", text: "c2" },
        { kind: "trigger", text: "k1" },
        { kind: "trigger", text: "k2" },
      ],
      "2 cited facts, 2 trace ids, 2 cause components and 2 trigger keys were not found in what the agent read: a, b, t1, t2, c1, c2, k1, k2",
    ],
    [
      [{ kind: "fact", text: "a" }],
      "1 cited fact was not found in what the agent read: a",
    ],
    [
      [{ kind: "trace_id", text: "t" }],
      "1 trace id was not found in what the agent read: t",
    ],
    [
      [{ kind: "candidate", text: "db" }],
      "1 triage candidate was left open when the investigation ended: db",
    ],
    [
      [
        { kind: "candidate", text: "db" },
        { kind: "candidate", text: "cache" },
        { kind: "onset", text: "noon" },
      ],
      "The onset time was not found in what the agent read: noon. 2 triage candidates were left open when the investigation ended: db, cache",
    ],
  ] as const)("words unverified items %j", (unverified, line) => {
    expect(unverifiedLine(finding({ unverified: [...unverified] }))).toBe(line)
  })

  it("summarises a single root cause with when, impact, confidence and what was ruled out", () => {
    render(
      <FindingHeader
        finding={finding({
          root_cause: {
            component: "checkout",
            kind: "config_or_flag",
            summary: "a flag doubled retries",
          },
          onset: "2026-11-25T10:00:00Z",
          impact: "Checkout errors at 12%",
          confidence: "high",
          ruled_out: ["Database"],
          next_steps: ["Turn the flag off"],
          no_incident: true,
          unverified: [{ kind: "figure", text: "12%" }],
        })}
      />
    )
    const summary = screen.getByRole("region", { name: "Answer summary" })
    expect(summary).toHaveTextContent(
      "checkout · Config or flag - a flag doubled retries"
    )
    expect(within(summary).getByText("Checkout errors at 12%")).toBeVisible()
    expect(within(summary).getByText("high")).toBeVisible()
    expect(within(summary).getByText("Database")).toBeVisible()
    expect(within(summary).getByText("Turn the flag off")).toBeVisible()
    expect(
      screen.getByText("1 figure was not found in what the agent read: 12%")
    ).toBeVisible()
  })

  it("lists several causes, with knock-on and unconfirmed ones apart", () => {
    render(
      <FindingHeader
        finding={finding({
          causes: [
            cause("api", {
              trigger: { kind: "feature_flag", key: "retries", value: "3" },
              band: "high",
            }),
            cause("worker", {
              component: { kind: "pod", name: "worker", namespace: "jobs" },
              knock_on_of: 0,
              relation: "knock_on",
              trigger: { kind: "deploy", key: "v2", value: null },
            }),
            cause("cache", { stated: false, kind: "resource" }),
          ],
        })}
      />
    )
    const summary = screen.getByRole("region", { name: "Answer summary" })
    expect(summary).toHaveTextContent(
      "api · Deploy · high - api broke (retries = 3)"
    )
    expect(summary).toHaveTextContent(
      "jobs/worker · Deploy · knock-on of api - worker broke (v2)"
    )
    expect(within(summary).getByText("Unconfirmed")).toBeVisible()
    expect(summary).toHaveTextContent("cache · Resource - cache broke")
  })

  it("shows only the unverified line when there is nothing else", () => {
    render(
      <FindingHeader
        finding={finding({ unverified: [{ kind: "onset", text: "noon" }] })}
      />
    )
    expect(screen.queryByRole("region", { name: "Answer summary" })).toBeNull()
    expect(
      screen.getByText(
        "The onset time was not found in what the agent read: noon"
      )
    ).toBeVisible()
  })
})
