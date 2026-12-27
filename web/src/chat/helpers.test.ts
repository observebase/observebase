import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import type { RequestSummary } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { describe, expect, it, vi } from "vitest"

import { groupChats } from "./chat-list"
import { dashboardChoices, dashboardLabel, subjectLabel } from "./chat-rows"
import {
  alsoRenamed,
  deleteChatText,
  deleteObservationLabel,
  deleteTurnsText,
  savedObservations,
  titleToEdit,
} from "./chat-state"
import type { Chat } from "./chats-queries"
import { parseAskSearch } from "./ask-search"
import { parseChatsSearch } from "./chats-search"
import { collapsedMetaText, collapsesTurn } from "./collapsed-model"
import { examplePrompts, questionPrompts } from "./examples"
import {
  failureAdminLink,
  failureSentence,
  failureText,
  stepRefusalText,
  type FailureFacts,
} from "./failure-text"
import { panelChips, panelTarget } from "./panel-target"
import {
  emptyPromptText,
  isLongPrompt,
  promptCounter,
  promptLength,
} from "./prompt-length"
import {
  historyStep,
  parseStoredHistory,
  pushPrompt,
  stepHistory,
} from "./prompt-history"
import {
  queuedTurnProblem,
  queueEndedText,
  queueStartingText,
} from "./queued-turn"
import { promptToSave, savePromptButtonId } from "./save-prompt-target"
import { keptTitleNote } from "./shared-title"
import {
  chatCommands,
  matchingCommands,
  takeCommand,
  withCommand,
} from "./slash-commands"
import {
  formatRunDuration,
  mayHaveFinding,
  noFindingText,
  offersFollowUps,
  resultFinishedAt,
  showsWorkingRow,
  tookText,
  turnDurationMs,
} from "./turn-model"

function summary(patch: Partially<RequestSummary> = {}): RequestSummary {
  return fixture(componentSchemas.RequestSummary, {
    id: "r1",
    kind: "build",
    intent: "ask",
    base_version: null,
    comment_id: null,
    state: "succeeded",
    status: "succeeded",
    result_kind: "version",
    dashboard_id: "d1",
    dashboard_title: "Checkout",
    observation_id: null,
    observation_title: null,
    pinned_at: null,
    continued_by: null,
    failure_code: null,
    build: null,
    ...patch,
  })
}

function chat(patch: Partially<Chat> = {}): Chat {
  return fixture(componentSchemas.Chat, {
    id: "c1",
    dashboard_id: null,
    dashboard_title: null,
    last_turn_at: "2026-11-25T09:05:00",
    turns: 1,
    ...patch,
  })
}

const uuid = "0b0e5c9e-1111-4a6b-8c7d-9e0f1a2b3c4d"

describe("small chat words", () => {
  it("saves the last question of a Home chat as a prompt", () => {
    const turn = {
      id: "r1",
      state: "succeeded" as const,
      prompt: "Why is checkout slow?",
      investigation: false,
    }
    const home = { kind: "home" as const, id: null }
    expect(promptToSave(chat({ subject: home, last_turn: turn }))).toBe(
      "Why is checkout slow?"
    )
    expect(
      promptToSave(
        chat({ subject: home, last_turn: { ...turn, investigation: true } })
      )
    ).toBeNull()
    expect(
      promptToSave(
        chat({ subject: { kind: "dashboard", id: "d1" }, last_turn: turn })
      )
    ).toBeNull()
    expect(promptToSave(chat({ subject: home, last_turn: null }))).toBeNull()
    expect(savePromptButtonId("r1")).toBe("history-save-prompt-r1")
  })

  it("explains a title that stayed", () => {
    expect(keptTitleNote("chat", "kept")).toMatch(
      /observation made from this chat/
    )
    expect(keptTitleNote("observation", "kept")).toMatch(
      /only the user who started it/
    )
    expect(keptTitleNote("chat", "renamed")).toBeNull()
  })

  it("parses the chats search", () => {
    expect(
      parseChatsSearch({
        q: "  slow ",
        dashboard: uuid,
        scope: "all",
        page: "3",
        page_size: "100",
      })
    ).toEqual({
      q: "slow",
      dashboard: uuid,
      scope: "all",
      page: 3,
      page_size: 100,
    })
    expect(
      parseChatsSearch({ q: "x".repeat(201), dashboard: "d1", scope: "mine" })
    ).toEqual({
      q: undefined,
      dashboard: undefined,
      scope: undefined,
      page: undefined,
      page_size: undefined,
    })
    expect(parseChatsSearch({ page: "1", page_size: "50" })).toMatchObject({
      page: undefined,
      page_size: undefined,
    })
  })

  it.each([
    [{}, {}],
    [{ prompt: "  " }, {}],
    [{ prompt: 42 }, { prompt: "42" }],
    [
      { prompt: "why", kind: "investigate" },
      { prompt: "why", kind: "investigate" },
    ],
    [{ prompt: "add", kind: "revise" }, { prompt: "add" }],
    [
      { prompt: "add", kind: "revise", dashboard: uuid },
      { prompt: "add", dashboard: uuid },
    ],
    [{ prompt: "x", dashboard: "nope" }, { prompt: "x" }],
  ])("parses the ask search %j", (search, parsed) => {
    expect(parseAskSearch(search)).toEqual(parsed)
  })

  it("chips and targets the chosen panel", () => {
    const onRemove = vi.fn()
    expect(panelChips(null)).toEqual([])
    expect(panelChips({ id: "p1", title: "", onRemove })).toEqual([
      {
        id: "panel",
        label: "Untitled panel",
        onRemove,
        covers: { kind: "panel", id: "p1" },
      },
    ])
    expect(panelChips({ id: "p1", title: "Errors", onRemove })[0]?.label).toBe(
      "Errors"
    )
    expect(panelTarget(null)).toBeUndefined()
    expect(panelTarget({ id: "p1", title: "", onRemove })).toEqual({
      panelId: "p1",
    })
  })

  it("counts prompt characters near the limit", () => {
    expect(promptLength("  héllo  ")).toBe(5)
    expect(promptCounter("short")).toBeNull()
    expect(promptCounter("x".repeat(3_700))).toEqual({
      text: "3700 of 4000",
      over: false,
    })
    expect(promptCounter("x".repeat(4_001))?.over).toBe(true)
    expect(emptyPromptText({})).toBe(
      "Ask a question or describe a dashboard first."
    )
    expect(emptyPromptText({ dashboardId: "d1" })).toBe(
      "Describe the change you want first."
    )
    expect(isLongPrompt("a\nb")).toBe(false)
    expect(isLongPrompt("a\nb\nc\nd\ne\nf\ng")).toBe(true)
    expect(isLongPrompt("x".repeat(601))).toBe(true)
  })

  it("collapses older finished turns", () => {
    const done = { status: "succeeded" as const, result_kind: "version" }
    const where = {
      behind: 2,
      earlierOnLoad: false,
      opened: false,
      expanded: false,
    }
    expect(collapsesTurn(done, where)).toBe(true)
    expect(collapsesTurn(done, { ...where, behind: 0 })).toBe(false)
    expect(collapsesTurn(done, { ...where, behind: 1 })).toBe(false)
    expect(
      collapsesTurn(done, { ...where, behind: 1, earlierOnLoad: true })
    ).toBe(true)
    expect(collapsesTurn({ ...done, result_kind: "proposal" }, where)).toBe(
      false
    )
    expect(collapsesTurn({ ...done, status: "failed" }, where)).toBe(false)
    expect(collapsedMetaText({ steps: 1, took: "4s", claims: 2 })).toBe(
      "1 step · 4s · 2 claims"
    )
    expect(collapsedMetaText({ steps: 3, claims: 0 })).toBe("3 steps")
    expect(collapsedMetaText({ claims: 1 })).toBe("1 claim")
  })
})

describe("slash commands and prompt history", () => {
  it("takes a command followed by a space", () => {
    expect(takeCommand("/import  x", ["import"])).toEqual({
      command: "import",
      rest: "x",
    })
    expect(takeCommand("/investigate x", ["import"])).toBeNull()
    expect(takeCommand("/import", ["import"])).toBeNull()
    expect(matchingCommands("/i", chatCommands(true))).toEqual([
      "investigate",
      "import",
    ])
    expect(matchingCommands("/i", chatCommands(false))).toEqual(["import"])
    expect(matchingCommands("hi", chatCommands(true))).toEqual([])
    expect(withCommand(null, "x")).toBe("x")
    expect(withCommand("import", "x")).toBe("/import x")
  })

  it("keeps the latest prompts first, once each", () => {
    expect(pushPrompt(["a", "b"], "  b ")).toEqual(["b", "a"])
    expect(pushPrompt(["a"], " ")).toEqual(["a"])
    expect(
      pushPrompt(
        Array.from({ length: 20 }, (_, i) => `${i}`),
        "new"
      )
    ).toHaveLength(20)
    expect(parseStoredHistory('["a",1]')).toEqual([])
    expect(parseStoredHistory('["a","b"]')).toEqual(["a", "b"])
  })

  it.each([
    ["ArrowUp", true, false, "older"],
    ["ArrowUp", false, true, "older"],
    ["ArrowUp", false, false, null],
    ["ArrowDown", false, true, "newer"],
    ["ArrowDown", true, false, null],
    ["Enter", true, true, null],
  ] as const)(
    "reads %s with an empty box %s and browsing %s as %s",
    (key, empty, browsing, step) => {
      const plain = { shiftKey: false, altKey: false, ctrlKey: false }
      expect(
        historyStep({ key, ...plain, metaKey: false }, empty, browsing)
      ).toBe(step)
    }
  )

  it("leaves a modified arrow to the box", () => {
    expect(
      historyStep(
        {
          key: "ArrowUp",
          shiftKey: true,
          altKey: false,
          ctrlKey: false,
          metaKey: false,
        },
        true,
        true
      )
    ).toBeNull()
  })

  it("steps through history and back to the draft", () => {
    const history = ["new", "old"]
    const first = stepHistory(
      history,
      { index: -1, draft: "" },
      "older",
      "draft"
    )
    expect(first).toEqual({ cursor: { index: 0, draft: "draft" }, text: "new" })
    const second = stepHistory(
      history,
      first?.cursor ?? { index: 0, draft: "" },
      "older",
      "new"
    )
    expect(second?.text).toBe("old")
    expect(
      stepHistory(
        history,
        second?.cursor ?? { index: 1, draft: "" },
        "older",
        "old"
      )
    ).toBeNull()
    expect(
      stepHistory(history, { index: 0, draft: "draft" }, "newer", "new")?.text
    ).toBe("draft")
    expect(
      stepHistory(history, { index: -1, draft: "" }, "newer", "x")
    ).toBeNull()
  })

  it.each([
    [new ApiError(409, "no_active_turn", "x"), queueEndedText],
    [new ApiError(409, "queued_turn_starting", "x"), queueStartingText],
    [new ApiError(409, "other", "x"), null],
    [new ApiError(500, "no_active_turn", "x"), null],
    [new Error("x"), null],
  ])("words a queue problem %#", (error, text) => {
    expect(queuedTurnProblem(error)).toBe(text)
  })
})

describe("chat rows and groups", () => {
  it("labels a chat's subject", () => {
    expect(
      dashboardLabel({ dashboard_id: null, dashboard_title: null })
    ).toBeNull()
    expect(dashboardLabel({ dashboard_id: "d1", dashboard_title: null })).toBe(
      "A dashboard you cannot see"
    )
    const none = {
      dashboard_id: null,
      dashboard_title: null,
      observation_id: null,
    }
    expect(subjectLabel(none)).toBeNull()
    expect(
      subjectLabel({ ...none, dashboard_id: "d1", dashboard_title: "Checkout" })
    ).toBe("Checkout")
    expect(subjectLabel({ ...none, observation_id: "o1" })).toBe(
      "An observation"
    )
    expect(
      subjectLabel({ ...none, observation_id: "o1", observation_title: null })
    ).toBe("An observation you cannot see")
    expect(
      subjectLabel({ ...none, observation_id: "o1", observation_title: "Slow" })
    ).toBe("Slow")
  })

  it("lists the dashboards to filter by, sorted, with the chosen one", () => {
    expect(
      dashboardChoices(
        [
          chat({ dashboard_id: "d2", dashboard_title: "Payments" }),
          chat({ dashboard_id: "d1", dashboard_title: null }),
          chat(),
        ],
        "d9"
      )
    ).toEqual([
      { id: "d1", label: "A dashboard you cannot see" },
      { id: "d9", label: "Chosen dashboard" },
      { id: "d2", label: "Payments" },
    ])
  })

  it("groups chats by subject with pinned ones first", () => {
    const groups = groupChats([
      chat({ id: "a", dashboard_id: "d1", dashboard_title: "Checkout" }),
      chat({ id: "b", pinned_at: "2026-11-25T10:00:00Z" }),
      chat({ id: "c", observation_id: "o1" }),
      chat({ id: "d" }),
      chat({ id: "e", dashboard_id: "d1", dashboard_title: "Checkout" }),
    ])
    expect(
      groups.map((group) => [
        group.key,
        group.label,
        group.chats.map((each) => each.id),
      ])
    ).toEqual([
      ["pinned", "Pinned", ["b"]],
      ["dashboard:d1", "Checkout", ["a", "e"]],
      ["observation:o1", "An observation", ["c"]],
      ["dashboard:none", "No dashboard or observation", ["d"]],
    ])
  })
})

describe("chat states and outcomes", () => {
  it("starts a rename from the title without its cut mark", () => {
    expect(titleToEdit("Why is checkout slow in the...")).toBe(
      "Why is checkout slow in the"
    )
    expect(titleToEdit("Checkout \u2026")).toBe("Checkout ")
    expect(titleToEdit("Checkout")).toBe("Checkout")
  })

  it("names the one observation a rename also renames", () => {
    const saved = summary({
      result_kind: "observation",
      observation_id: "o1",
      observation_title: "Checkout latency",
    })
    expect(alsoRenamed([saved, summary({ id: "r2" })])).toBe(
      'Also renames the observation "Checkout latency" when you can edit it.'
    )
    expect(alsoRenamed([summary()])).toBeNull()
    expect(
      alsoRenamed([
        saved,
        summary({
          id: "r2",
          result_kind: "observation",
          observation_id: "o2",
          observation_title: "Other",
        }),
      ])
    ).toBeNull()
  })

  it("lists the observations a chat saved", () => {
    const saved = summary({
      result_kind: "observation",
      observation_id: "o1",
      observation_title: "Slow",
    })
    expect(
      savedObservations([
        saved,
        saved,
        summary({ result_kind: "observation", observation_id: "o2" }),
      ])
    ).toEqual([{ id: "o1", title: "Slow" }])
    expect(deleteObservationLabel({ id: "o1", title: "Slow" })).toBe(
      'Also delete the observation "Slow"'
    )
  })

  const left = "It moves to Archived, where you can bring it back."

  it.each([
    [{}, `${left} The dashboard it made stays.`],
    [
      { result_kind: "answer" as const },
      `${left} The answer comes back with it.`,
    ],
    [
      { result_kind: "observation" as const },
      `${left} The answer stays in its observation, which is not deleted.`,
    ],
    [
      { result_kind: "observation" as const, observation_title: "Slow" },
      `${left} The answer stays in the observation "Slow", which is not deleted.`,
    ],
    [
      { result_kind: "suggestion" as const },
      `${left} The panel suggestion stays.`,
    ],
    [{ result_kind: "proposal" as const }, `${left} The proposal stays.`],
    [{ result_kind: "none" as const }, `${left} Nothing else is removed.`],
    [{ result_kind: "draft" as const }, `${left} Nothing else is removed.`],
  ])("warns before deleting one turn %j", (patch, text) => {
    expect(deleteChatText(summary(patch))).toBe(text)
  })

  it("warns that a chosen observation is deleted with the turn", () => {
    expect(
      deleteChatText(
        summary({
          result_kind: "observation",
          observation_id: "o1",
          observation_title: "Slow",
        }),
        new Set(["o1"])
      )
    ).toBe(
      `${left} The observation "Slow" is deleted for everyone, with its blocks, discussion and published RCA revisions, and this cannot be undone.`
    )
  })

  it("says what stays when a whole chat is deleted", () => {
    const turns = [
      summary({ id: "a" }),
      summary({ id: "b", dashboard_id: "d2", dashboard_title: null }),
      summary({
        id: "c",
        result_kind: "observation",
        observation_id: "o1",
        observation_title: "Slow",
      }),
      summary({
        id: "d",
        result_kind: "observation",
        observation_id: "o2",
        observation_title: null,
      }),
      summary({ id: "e", result_kind: "suggestion" }),
      summary({ id: "f", result_kind: "proposal" }),
      summary({ id: "g", result_kind: "proposal" }),
      summary({ id: "h", result_kind: "answer" }),
      summary({ id: "i", result_kind: "none" }),
    ]
    expect(deleteTurnsText(turns)).toBe(
      'All 9 messages in this chat move to Archived, where you can bring them back. What they saved stays: the dashboard "Checkout", a dashboard, the observation "Slow", an observation, a panel suggestion and proposals.'
    )
    expect(
      deleteTurnsText(
        [
          summary({
            id: "a",
            result_kind: "observation",
            observation_id: "o1",
            observation_title: "Slow",
          }),
          summary({
            id: "b",
            result_kind: "observation",
            observation_id: "o2",
            observation_title: "Fast",
          }),
        ],
        new Set(["o1", "o2"])
      )
    ).toBe(
      'All 2 messages in this chat move to Archived, where you can bring them back. The observations "Slow" and "Fast" are deleted for everyone, with their blocks, discussion and published RCA revisions, and this cannot be undone.'
    )
    expect(
      deleteTurnsText([
        summary({ id: "a", result_kind: "none" }),
        summary({ id: "b", result_kind: "suggestion" }),
        summary({ id: "c", result_kind: "suggestion" }),
        summary({ id: "d", result_kind: "answer" }),
        summary({ id: "e", result_kind: "answer" }),
      ])
    ).toBe(
      "All 5 messages in this chat move to Archived, where you can bring them back. What they saved stays: panel suggestions."
    )
    expect(
      deleteTurnsText([
        summary({ id: "a", result_kind: "none" }),
        summary({ id: "b", result_kind: "none" }),
      ])
    ).toMatch(/Nothing else is removed\.$/)
    expect(deleteTurnsText([summary({ result_kind: "none" })])).toBe(
      `${left} Nothing else is removed.`
    )
  })
})

describe("turn timing and findings", () => {
  it("reads when a result finished", () => {
    expect(
      resultFinishedAt({
        result_kind: "partial_version",
        finished_at: "b",
        build_saved_at: "a",
      })
    ).toBe("a")
    expect(
      resultFinishedAt({
        result_kind: "version",
        finished_at: "b",
        build_saved_at: "a",
      })
    ).toBe("b")
  })

  it.each([
    [
      { kind: "investigate" as const, result_kind: "none" as const },
      true,
      "The run finished without an answer.",
    ],
    [
      { kind: "build" as const, result_kind: "answer" as const },
      true,
      "The answer is about a dashboard you cannot open.",
    ],
    [
      { kind: "build" as const, result_kind: "observation" as const },
      true,
      "The answer is saved in an observation in a folder you cannot see.",
    ],
    [
      { kind: "build" as const, result_kind: "version" as const },
      false,
      "The request finished without a dashboard.",
    ],
  ])("knows whether %j may hold a finding", (request, may, text) => {
    expect(mayHaveFinding(request)).toBe(may)
    expect(noFindingText(request)).toBe(text)
  })

  it("times a run", () => {
    expect(showsWorkingRow({ status: "running" }, false)).toBe(true)
    expect(showsWorkingRow({ status: "queued" }, false)).toBe(false)
    expect(showsWorkingRow({ status: "running" }, true)).toBe(false)
    expect(turnDurationMs(null, null, 0)).toBeNull()
    expect(turnDurationMs("bad", null, 0)).toBeNull()
    expect(
      turnDurationMs(
        "2026-01-01T00:00:00Z",
        null,
        Date.parse("2026-01-01T00:00:05Z")
      )
    ).toBe(5000)
    expect(
      turnDurationMs("2026-01-01T00:00:05Z", "2026-01-01T00:00:00Z", 0)
    ).toBe(0)
    expect(formatRunDuration(4_900)).toBe("4s")
    expect(formatRunDuration(125_000)).toBe("2m 5s")
    expect(formatRunDuration(3_723_000)).toBe("1h 2m")
    expect(tookText("2026-01-01T00:00:00Z", null)).toBeUndefined()
    expect(tookText(null, "2026-01-01T00:00:00Z")).toBeUndefined()
    expect(tookText("2026-01-01T00:00:00Z", "2026-01-01T00:01:00Z")).toBe(
      "1m 0s"
    )
  })

  it("offers follow-ups after the requester's first finished turn on a dashboard", () => {
    const base = {
      turnCount: 1,
      latest: { status: "succeeded", requested_by: { id: "u1" } },
      viewerId: "u1",
      aboutDashboard: true,
    }
    expect(offersFollowUps(base)).toBe(true)
    expect(offersFollowUps({ ...base, turnCount: 2 })).toBe(false)
    expect(offersFollowUps({ ...base, viewerId: "u2" })).toBe(false)
    expect(offersFollowUps({ ...base, aboutDashboard: false })).toBe(false)
    expect(offersFollowUps({ ...base, latest: undefined })).toBe(false)
  })
})

describe("failure texts", () => {
  it("explains a refused step", () => {
    expect(
      stepRefusalText({ message: "x", code: "out_of_scope_datasource" })
    ).toMatch(/outside the scope/)
    expect(stepRefusalText({ message: "x", code: "other" })).toBeNull()
    expect(stepRefusalText("refused: out_of_scope_datasource")).toMatch(
      /outside the scope/
    )
    expect(stepRefusalText("boom")).toBeNull()
  })

  it("links an admin to the setting behind a failure", () => {
    expect(failureAdminLink("daily_spend_limit", true)).toEqual({
      label: "Open settings",
      to: "/settings",
      hash: "agents-and-models",
    })
    expect(failureAdminLink("daily_spend_limit", false)).toBeNull()
    expect(failureAdminLink("daily_run_limit", true)).toEqual({
      label: "Open settings",
      to: "/settings",
      hash: "agents-and-models",
    })
    expect(failureAdminLink("daily_run_limit", false)).toBeNull()
    expect(failureAdminLink(null, true)).toBeNull()
    expect(failureAdminLink("crashed", true)).toBeNull()
  })

  it("links an admin to Models only when the refused key is in Settings", () => {
    expect(
      failureAdminLink("provider_auth", true, "prov-k3m2x7qa/gpt-5")
    ).toEqual({
      label: "Open settings",
      to: "/settings",
      hash: "agents-and-models",
    })
    expect(
      failureAdminLink("provider_auth", false, "prov-k3m2x7qa/gpt-5")
    ).toBeNull()
    expect(
      failureAdminLink("provider_auth", true, "claude-sonnet-5-5")
    ).toBeNull()
    expect(failureAdminLink("provider_auth", true, "meta/llama-3")).toBeNull()
    expect(
      failureAdminLink("provider_auth", true, "prov-k3m2/gpt-5")
    ).toBeNull()
  })

  it("links an admin to Models when the run's model is unknown", () => {
    const models = {
      label: "Open settings",
      to: "/settings",
      hash: "agents-and-models",
    }
    expect(failureAdminLink("provider_auth", true, null)).toEqual(models)
    expect(failureAdminLink("provider_auth", true)).toEqual(models)
    expect(failureAdminLink("provider_auth", false, null)).toBeNull()
  })

  it("words a failure with or without a build to keep", () => {
    expect(failureText(null)).toBeNull()
    expect(failureText("nope")).toBeNull()
    expect(failureText("daily_run_limit")?.meaning).toBe(
      "The limit of agent runs for the day is reached, so the run did not start."
    )
    expect(failureText("canceled")?.next).toBe(
      "Save what was built, continue it, or try again."
    )
    expect(failureText("canceled", false)?.next).toBe("Try again.")
    expect(failureText("refused", false)?.next).toBe("Rephrase the prompt.")
  })

  const facts: FailureFacts = {
    code: "crashed",
    steps: null,
    lastStepFailed: false,
    keepsEvidence: false,
    buildLeft: true,
    admin: false,
    ceiling: null,
  }

  it.each<[Partial<FailureFacts>, { where: string; next: string } | null]>([
    [{ code: null }, null],
    [{ code: "unknown" }, null],
    [
      {},
      {
        where: "The server stopped while it ran this request.",
        next: "Try again.",
      },
    ],
    [
      { steps: 3 },
      {
        where: "The server stopped while it ran this request after step 3.",
        next: "Try again.",
      },
    ],
    [
      { code: "refused", steps: 3 },
      {
        where: "The model declined the request.",
        next: "Rephrase the prompt.",
      },
    ],
    [
      { code: "rate_limited", steps: 2 },
      {
        where:
          "The model returned an error at step 3 (rate limited by the provider).",
        next: "Wait a minute, then try again.",
      },
    ],
    [
      {
        code: "provider_error",
        steps: 2,
        lastStepFailed: true,
        keepsEvidence: true,
      },
      {
        where:
          "The model returned an error at step 2 (the provider answered with an error).",
        next: "Evidence so far is kept.",
      },
    ],
    [
      {
        code: "provider_auth",
        steps: 2,
        lastStepFailed: true,
        model: "claude-sonnet-5-5",
      },
      {
        where:
          "The model provider refused the server's API key; it may have expired or been revoked.",
        next: "Ask an admin to replace the key in the server's OBSERVEBASE_LLM_* environment, then try again.",
      },
    ],
    [
      { code: "provider_auth", admin: true, model: null },
      {
        where:
          "The model provider refused the server's API key; it may have expired or been revoked.",
        next: "Replace the key in Settings > Agents and models, or the server's OBSERVEBASE_LLM_* environment, then try again.",
      },
    ],
    [
      { code: "provider_auth" },
      {
        where:
          "The model provider refused the server's API key; it may have expired or been revoked.",
        next: "Ask an admin to replace the key in Settings > Agents and models, or the server's OBSERVEBASE_LLM_* environment, then try again.",
      },
    ],
    [
      { code: "provider_auth", admin: true, model: "claude-sonnet-5-5" },
      {
        where:
          "The model provider refused the server's API key; it may have expired or been revoked.",
        next: "Replace the key in the server's OBSERVEBASE_LLM_* environment, then try again.",
      },
    ],
    [
      {
        code: "provider_auth",
        admin: true,
        keepsEvidence: true,
        model: "prov-k3m2x7qa/gpt-5",
      },
      {
        where:
          "The model provider refused the server's API key; it may have expired or been revoked.",
        next: "Replace the key in Settings > Agents and models, then try again.",
      },
    ],
    [
      { code: "provider_auth", model: "prov-k3m2x7qa/gpt-5" },
      {
        where:
          "The model provider refused the server's API key; it may have expired or been revoked.",
        next: "Ask an admin to replace the key in Settings > Agents and models, then try again.",
      },
    ],
    [
      { code: "nothing_new", steps: 14, keepsEvidence: true },
      {
        where:
          "The run ended because its last reads found nothing new after step 14.",
        next: "Evidence so far is kept.",
      },
    ],
    [
      { code: "nothing_new", steps: 14 },
      {
        where:
          "The run ended because its last reads found nothing new after step 14.",
        next: "Try again and name the metric, service or table you want.",
      },
    ],
    [
      { code: "call_ceiling" },
      {
        where:
          "Stopped at its call ceiling. Its evidence and hypotheses are kept.",
        next: "",
      },
    ],
    [
      {
        code: "call_ceiling",
        ceiling: {
          calls: 40,
          stage: "test",
          open: ["H1", "H2", "H3"],
          evidence: 1,
        },
      },
      {
        where:
          "Stopped at the 40-call ceiling in Test. H1, H2 and H3 are still open; 1 piece of evidence is kept.",
        next: "",
      },
    ],
    [
      {
        code: "call_ceiling",
        ceiling: { calls: null, stage: null, open: ["H1"], evidence: 4 },
      },
      {
        where:
          "Stopped at its call ceiling. H1 is still open; 4 pieces of evidence are kept.",
        next: "",
      },
    ],
    [
      { code: "daily_spend_limit" },
      {
        where:
          "The daily agent spend limit is reached. An admin can raise it in Settings, or try again after midnight UTC.",
        next: "",
      },
    ],
    [
      { code: "daily_spend_limit", admin: true, spendLimitUsd: 25 },
      {
        where:
          "The daily agent spend limit ($25.00) is reached. An admin can raise it in Settings.",
        next: "",
      },
    ],
    [
      { code: "daily_spend_limit", admin: true },
      {
        where:
          "The daily agent spend limit is reached. An admin can raise it in Settings.",
        next: "",
      },
    ],
    [
      { code: "daily_run_limit" },
      {
        where:
          "The limit of agent runs for the day is reached. An admin can raise it in Settings, or try again after midnight UTC.",
        next: "",
      },
    ],
    [
      { code: "daily_run_limit", admin: true },
      {
        where:
          "The limit of agent runs for the day is reached. An admin can raise it in Settings.",
        next: "",
      },
    ],
  ])("says where a run stopped %j", (patch, sentence) => {
    expect(failureSentence({ ...facts, ...patch })).toEqual(sentence)
  })
})

describe("example prompts", () => {
  const dashboards = [
    {
      id: "d1",
      title: "A very long dashboard title that keeps on going",
      canEdit: true,
      updatedBy: "u2",
    },
    { id: "d2", title: "Mine", canEdit: true, updatedBy: "u1" },
    { id: "d3", title: "Locked", canEdit: false, updatedBy: "u1" },
  ]

  it("suggests changes to the user's own dashboard and questions for the sources", () => {
    expect(
      examplePrompts({
        types: ["prometheus", "loki"],
        dashboards,
        canBuild: true,
        userId: "u1",
      })
    ).toEqual([
      {
        label: "Add a latency row to Mine",
        prompt: "Add a latency row to Mine",
        dashboardId: "d2",
      },
      {
        label: "Service health by pod, last 6h",
        prompt: "Service health by pod, last 6h",
      },
      {
        label: "Which services had the most errors in the last hour?",
        prompt: "Which services had the most errors in the last hour?",
      },
      {
        label: "Which routes are slowest right now?",
        prompt: "Which routes are slowest right now?",
      },
    ])
    expect(
      examplePrompts({
        types: ["prometheus"],
        dashboards,
        canBuild: true,
        userId: "u9",
      })[0]?.label
    ).toBe("Add a latency row to A very long dashboard title that keeps o...")
  })

  it("asks only questions of someone who cannot build", () => {
    expect(
      examplePrompts({
        types: ["clickhouse"],
        dashboards: [],
        canBuild: false,
        userId: "u1",
      }).map((example) => example.label)
    ).toEqual(["Which services had the most errors in the last hour?"])
    expect(
      examplePrompts({
        types: ["clickhouse", "jaeger"],
        dashboards: [],
        canBuild: true,
        userId: "u1",
      }).map((example) => example.label)
    ).toEqual([
      "Error logs by service, last hour",
      "Slowest traces by service, last hour",
      "Which services had the most errors in the last hour?",
      "Which routes are slowest right now?",
    ])
    expect(
      questionPrompts({ types: ["tempo"] }).map((example) => example.label)
    ).toEqual(["Which routes are slowest right now?"])
    expect(questionPrompts({ types: [] })).toEqual([])
  })
})
