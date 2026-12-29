import { describe, expect, it } from "vitest"

import { ApiError, NetworkError } from "@/api/errors"
import { observebaseKeys } from "@/api/keys"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"
import { fakeApi } from "@/test/signed-in"

import {
  buildGone,
  buildQuery,
  buildStatusText,
  cancelErrorText,
  continueErrorText,
  continueNoteError,
  newPanelIds,
  planChangeText,
  readBuild,
  saveBuildErrorText,
} from "./build"
import {
  buildBodyState,
  buildPageNotice,
  buildPageTitle,
  runStateText,
} from "./build-page-model"
import {
  costText,
  joinNames,
  latestTurn,
  orderTurns,
  holdsChat,
  runningOwnTurnId,
  shortRequestId,
  stepSummary,
} from "./conversation"
import {
  describeSubmitError,
  isTerminal,
  pollDelayMs,
  pollFailures,
  stopsPolling,
} from "./queries"
import { isSavedAnswerStep, timelinePhases, type Step } from "./request-model"

const progress = (panels: number, planned: number) =>
  fixture(componentSchemas.AgentBuildProgress, {
    panels,
    planned_panels: planned,
    saves: 1,
  })

describe("build status text", () => {
  it.each([
    [{ status: "queued" as const }, "Waiting for the agent"],
    [{ status: "queued" as const, queuePosition: 2 }, "Queued, position 2"],
    [{ status: "queued" as const, canceling: true }, "Canceling"],
    [{ status: "running" as const, canceling: true }, "Canceling"],
    [{ status: "running" as const }, "Waiting for the agent"],
    [
      { status: "running" as const, build: progress(2, 5) },
      "Building, 2 of 5 panels",
    ],
    [
      { status: "running" as const, build: progress(1, 0) },
      "Building, 1 panel",
    ],
    [{ status: "failed" as const, continued: true }, "Continued in a new run"],
    [
      { status: "failed" as const, failureCode: "canceled" },
      "Canceled before anything was built",
    ],
    [
      { status: "failed" as const, build: progress(2, 4) },
      "Stopped at 2 of 4 panels",
    ],
    [
      { status: "failed" as const, build: progress(6, 4) },
      "Stopped with 6 panels",
    ],
    [{ status: "succeeded" as const }, "Finished"],
  ])("describes %j", (input, text) => {
    expect(buildStatusText({ build: null, failureCode: null, ...input })).toBe(
      text
    )
  })

  it.each([
    [[], null],
    [[{ message: "saved (planned 6 -> 4)" }], "Planned 6 panels, built 4."],
    [
      [
        { message: "a (planned 6 -> 5)" },
        { message: "b" },
        { message: "c (planned 5 -> 1)" },
      ],
      "Planned 6 panels, built 1.",
    ],
    [[{ message: "a (planned 1 -> 3)" }], null],
  ])("explains a lowered plan in %j", (steps, text) => {
    expect(planChangeText(steps)).toBe(text)
  })

  it("finds panels and nested panels that are new", () => {
    expect([
      ...newPanelIds(
        { panels: [{ id: "a" }, { id: "row", panels: [{ id: "b" }] }] },
        {
          panels: [
            { id: "a" },
            { id: "c" },
            { id: "row", panels: [{ id: "b" }, { id: "d" }] },
          ],
        }
      ),
    ]).toEqual(["c", "d"])
  })

  it("limits a continue note to the prompt length", () => {
    expect(continueNoteError(` ${"x".repeat(4000)} `)).toBeNull()
    expect(continueNoteError("x".repeat(4001))).toBe(
      "Use at most 4000 characters."
    )
  })

  it.each([
    [
      cancelErrorText,
      "forbidden",
      "Only the user who asked or a Superuser can do this.",
    ],
    [cancelErrorText, "request_finished", "The run already finished."],
    [cancelErrorText, "", "The run could not be canceled."],
    [
      continueErrorText,
      "not_continuable",
      "This build can no longer be continued.",
    ],
    [continueErrorText, "", "The build could not be continued."],
    [
      saveBuildErrorText,
      "forbidden_role",
      "You need Editor access to save it.",
    ],
    [saveBuildErrorText, "build_empty", "Nothing was built yet."],
    [
      saveBuildErrorText,
      "version_conflict",
      "Someone saved a newer version after this build started, so it can't be saved. Open the dashboard and ask again.",
    ],
    [saveBuildErrorText, "", "The build could not be saved."],
  ])("explains a refusal %#", (explain, code, text) => {
    const error = code === "" ? new Error("x") : new ApiError(409, code, "x")
    expect(explain(error)).toBe(text)
  })
})

describe("reading a build", () => {
  const gone = new ApiError(404, "not_found", "gone")

  it.each([
    [gone, true],
    [new ApiError(404, "other", "x"), false],
    [new ApiError(500, "not_found", "x"), false],
  ])("treats %s as gone: %s", (error, isGone) => {
    expect(buildGone(error)).toBe(isGone)
  })

  it("passes a read through and rethrows other failures", async () => {
    const client = testQueryClient()
    const signal = new AbortController().signal
    await expect(
      readBuild(client, "r1", signal, () => Promise.resolve(3))
    ).resolves.toBe(3)
    const boom = new ApiError(500, "internal", "boom")
    await expect(
      readBuild(client, "r1", signal, () => Promise.reject(boom))
    ).rejects.toBe(boom)
  })

  it("waits out a build that became a version until the reader stops", async () => {
    fakeApi({
      "GET /runs/r1": {
        request: fixture(componentSchemas.AgentRequest, {
          id: "r1",
          state: "succeeded",
          status: "succeeded",
          result_kind: "version",
          dashboard_id: "d1",
        }),
      },
    })
    const client = testQueryClient()
    client.setQueryData(
      observebaseKeys.request("r1"),
      fixture(componentSchemas.AgentRequest, { id: "r1" })
    )
    const controller = new AbortController()
    const reading = readBuild(client, "r1", controller.signal, () =>
      Promise.reject(gone)
    )
    await expect(
      Promise.race([reading, Promise.resolve("waiting")])
    ).resolves.toBe("waiting")
    controller.abort("left")
    await expect(reading).rejects.toBe("left")
  })

  it("rethrows a missing build whose run saved nothing", async () => {
    fakeApi({
      "GET /runs/r1": {
        request: fixture(componentSchemas.AgentRequest, {
          id: "r1",
          state: "failed",
          result_kind: "none",
        }),
      },
    })
    await expect(
      readBuild(testQueryClient(), "r1", new AbortController().signal, () =>
        Promise.reject(gone)
      )
    ).rejects.toBe(gone)
  })

  it("loads the build of a request", async () => {
    fakeApi({
      "GET /runs/r1/build": {
        build: fixture(componentSchemas.AgentBuild, { saves: 2 }),
      },
    })
    const read = await testQueryClient().query(buildQuery("r1", 2))
    expect(read.saves).toBe(2)
  })
})

describe("build page model", () => {
  it.each([
    [
      { requestError: new ApiError(404, "not_found", "x"), hasRequest: false },
      "You can't open this chat. It does not exist, or only the user who asked and Superusers can open it.",
    ],
    [
      { requestError: new ApiError(500, "x", "x"), hasRequest: false },
      "Could not load this build.",
    ],
    [
      {
        requestError: null,
        hasRequest: true,
        buildError: new ApiError(404, "not_found", "x"),
      },
      "Only the user who asked can watch this build.",
    ],
    [{ requestError: null, hasRequest: true }, undefined],
  ])("shows the notice for %#", (input, notice) => {
    expect(buildPageNotice({ buildError: null, ...input })).toBe(notice)
  })

  it("titles the page from the spec, the build or the dashboard", () => {
    expect(
      buildPageTitle({ specTitle: "A", buildTitle: "B", dashboardTitle: "C" })
    ).toBe("A")
    expect(
      buildPageTitle({
        specTitle: undefined,
        buildTitle: null,
        dashboardTitle: "C",
      })
    ).toBe("C")
    expect(
      buildPageTitle({
        specTitle: undefined,
        buildTitle: undefined,
        dashboardTitle: undefined,
      })
    ).toBeUndefined()
  })

  it.each([
    [{ status: "running" as const }, "Building"],
    [{ status: "succeeded" as const }, "Saved"],
    [{ status: "succeeded" as const, result_version: 3 }, "Saved version 3"],
    [{ status: "failed" as const, result_version: 2 }, "Saved version 2"],
    [{ status: "failed" as const, failure_code: "canceled" }, "Stopped"],
    [{ status: "failed" as const }, "Failed"],
  ])("states %j", (input, text) => {
    expect(
      runStateText({ failure_code: null, result_version: null, ...input })
    ).toBe(text)
  })

  it.each([
    [false, 2, "grid"],
    [true, 0, "nothing-saved"],
    [false, 0, "waiting"],
  ] as const)(
    "shows the body for failed %s with %i panels",
    (failed, savedPanels, state) => {
      expect(buildBodyState({ failed, savedPanels })).toBe(state)
    }
  )
})

describe("conversation helpers", () => {
  it("orders turns by time and keeps the root first when it is missing", () => {
    expect(orderTurns("r0", undefined)).toEqual(["r0"])
    expect(
      orderTurns("r0", [
        { id: "b", created_at: "2026-01-02" },
        { id: "a", created_at: "2026-01-02" },
        { id: "z", created_at: "2026-01-01" },
        { id: "z", created_at: "2026-01-01" },
      ])
    ).toEqual(["r0", "z", "a", "b"])
    expect(orderTurns("a", [{ id: "a", created_at: "2026-01-01" }])).toEqual([
      "a",
    ])
  })

  it("finds the viewer's newest running turn", () => {
    const turn = (id: string, status: string, owner: string) => ({
      id,
      status,
      requested_by: { id: owner },
    })
    expect(
      runningOwnTurnId(
        [
          turn("1", "running", "u1"),
          undefined,
          turn("2", "queued", "u1"),
          turn("3", "running", "u2"),
          turn("4", "succeeded", "u1"),
        ],
        "u1"
      )
    ).toBe("2")
  })

  it("does not hold the chat for a run that waits for an outside agent", () => {
    const queued = { id: "1", status: "queued", requested_by: { id: "u1" } }
    const waiting = { ...queued, id: "2", waits_until: "2026-01-02T00:00:00Z" }
    expect(holdsChat(queued)).toBe(true)
    expect(holdsChat(waiting)).toBe(false)
    expect(runningOwnTurnId([queued, waiting], "u1")).toBe("1")
  })

  it("does not hold the chat for a run that works in a thread", () => {
    const main = { id: "1", status: "running", requested_by: { id: "u1" } }
    const thread = { ...main, id: "2", thread_id: "t1" }
    expect(holdsChat({ ...main, thread_id: null })).toBe(true)
    expect(holdsChat(thread)).toBe(false)
    expect(runningOwnTurnId([main, thread], "u1")).toBe("1")
  })

  it("picks the latest turn by time, then id", () => {
    const turn = (id: string, created_at: string) => ({
      id,
      created_at,
      status: "succeeded" as const,
      failure_code: null,
      result_version: null,
    })
    expect(
      latestTurn(turn("a", "2026-01-01"), [
        turn("c", "2026-01-02"),
        turn("b", "2026-01-02"),
      ]).id
    ).toBe("c")
    expect(latestTurn(turn("a", "2026-01-01"), undefined).id).toBe("a")
  })

  it.each([
    [null, undefined],
    [undefined, undefined],
    [0, "$0.00"],
    [0.004, "under $0.01"],
    [1.234, "about $1.23"],
  ])("states the cost %s", (cost, text) => {
    expect(costText(cost)).toBe(text)
  })

  it.each([
    [[], undefined, undefined, "No steps recorded"],
    [[{ phase: "query" }], undefined, undefined, "Ran 1 step"],
    [
      [{ phase: "query" }, { phase: "repair" }],
      "4s",
      "$0.10",
      "Ran 2 steps in 4s for $0.10, retried 1 time",
    ],
    [
      [{ phase: "repair" }, { phase: "repair" }],
      undefined,
      undefined,
      "Ran 2 steps, retried 2 times",
    ],
  ])("summarises steps %#", (steps, took, cost, text) => {
    expect(stepSummary(steps, took, cost)).toBe(text)
  })

  it("shortens ids and joins names", () => {
    expect(shortRequestId("7a1b2c3d-4e5f")).toBe("7a1b2c3d")
    expect(joinNames([])).toBe("")
    expect(joinNames(["Ada"])).toBe("Ada")
    expect(joinNames(["Ada", "Grace", "Linus"])).toBe("Ada, Grace and Linus")
  })
})

describe("request steps", () => {
  const step = (patch: Partial<Step>): Step =>
    fixture(componentSchemas.AgentStep, {
      attempt: 1,
      phase: "query",
      tool: "query",
      status: "ok",
      message: "ran",
      duration_ms: 10,
      ...patch,
    })

  it("recognises a saved answer step", () => {
    const saved = step({
      tool: "save_answer",
      message: "Saved the answer",
    })
    expect(isSavedAnswerStep(saved)).toBe(true)
    expect(isSavedAnswerStep({ ...saved, status: "error" })).toBe(false)
    expect(isSavedAnswerStep(step({}))).toBe(false)
  })

  it("groups steps into phases with tool counts, errors and time", () => {
    const phases = timelinePhases([
      step({ tool: "a" }),
      step({ tool: "a", status: "error" }),
      step({ tool: "b", phase: "save" }),
      step({ tool: "b", phase: "repair" }),
      step({ tool: "b", phase: "repair" }),
      step({ tool: "c", attempt: 2, phase: "repair" }),
      step({ tool: "c", attempt: 2, phase: "save" }),
    ])
    expect(
      phases.map((phase) => [
        phase.phase,
        phase.tools,
        phase.errors,
        phase.durationMs,
      ])
    ).toEqual([
      ["query", [{ tool: "a", count: 2 }], 1, 20],
      ["save", [{ tool: "b", count: 1 }], 0, 10],
      ["repair", [{ tool: "b", count: 1 }], 0, 10],
      ["repair", [{ tool: "b", count: 1 }], 0, 10],
      ["repair", [{ tool: "c", count: 1 }], 0, 10],
      ["save", [{ tool: "c", count: 1 }], 0, 10],
    ])
  })
})

describe("request polling and status", () => {
  it("counts failures since the last good answer", () => {
    const query = { state: { dataUpdateCount: 1, errorUpdateCount: 2 } }
    expect(pollFailures(query)).toBe(0)
    query.state.errorUpdateCount = 4
    expect(pollFailures(query)).toBe(2)
    query.state.dataUpdateCount = 2
    expect(pollFailures(query)).toBe(0)
  })

  it.each([
    [null, 0, 10_000],
    [new Error("x"), 1, 1000],
    [new Error("x"), 3, 4000],
    [new Error("x"), 10, 8000],
    [new ApiError(429, "x", "x", [], undefined, 500), 1, 1000],
    [new ApiError(429, "x", "x", [], undefined, 5000), 1, 5000],
  ])("waits after %s with %i failures", (error, failures, delay) => {
    expect(pollDelayMs(error, failures, 10_000)).toBe(delay)
  })

  it.each([
    [new ApiError(404, "x", "x"), true],
    [new ApiError(403, "x", "x"), true],
    [new ApiError(503, "x", "x"), false],
    [new NetworkError("x"), false],
  ])("stops polling on %s: %s", (error, stops) => {
    expect(stopsPolling(error)).toBe(stops)
  })

  it("knows a finished request", () => {
    const request = fixture(componentSchemas.AgentRequest, { status: "failed" })
    expect(isTerminal(request)).toBe(true)
    expect(isTerminal({ ...request, status: "running" })).toBe(false)
    expect(isTerminal(undefined)).toBe(false)
  })

  it.each([
    [
      new ApiError(400, "invalid", "prompt is empty"),
      { message: "Prompt is empty.", inline: true, invalid: true },
    ],
    [
      new ApiError(429, "agent_busy", "x"),
      {
        message:
          "The agent is busy with other requests; try again in a moment.",
        inline: true,
        invalid: false,
      },
    ],
    [
      new ApiError(429, "too_many_requests", "you have 3 running"),
      {
        message: "You have 3 running. Try again when one finishes.",
        inline: true,
        invalid: false,
      },
    ],
    [
      new ApiError(429, "rate_limited", "x"),
      {
        message: "Too many requests; try again in a moment.",
        inline: true,
        invalid: false,
      },
    ],
    [
      new ApiError(503, "agent_unavailable", "x"),
      {
        message: "No model is connected, so the agent is off.",
        inline: true,
        invalid: false,
      },
    ],
    [
      new ApiError(409, "invalid_transition", "x"),
      {
        message: "This request can no longer be tried again.",
        inline: false,
        invalid: false,
      },
    ],
    [
      new Error("x"),
      {
        message: "The request could not be sent.",
        inline: false,
        invalid: false,
      },
    ],
  ])("describes a refused send %#", (error, described) => {
    expect(describeSubmitError(error)).toEqual(described)
  })
})
