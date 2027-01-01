import { describe, expect, it } from "vitest"

import type { components } from "@/api/schema.gen"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage } from "@/test/chat-messages"
import { runQuestion } from "@/test/run-question"

import {
  bodyParts,
  clockTime,
  digestMood,
  digestTitle,
  durationText,
  isOwnMessage,
  awaitsAnswer,
  liveRuns,
  messageKind,
  messageTime,
  outcomeWord,
  repliesText,
  runKindWord,
} from "./message-model"

type ContextRef = components["schemas"]["ContextRef"]

function digest(patch: Partially<components["schemas"]["ThreadDigest"]> = {}) {
  return fixture(componentSchemas.ThreadDigest, {
    v: 1,
    root: "Why is checkout slow?",
    ...patch,
  })
}

function withRun(state: string, resultKind: string) {
  return digest({ run: { id: "r1", state, result_kind: resultKind } })
}

function ref(name: string, kind: ContextRef["kind"] = "service") {
  return fixture(componentSchemas.ContextRef, {
    kind,
    id: name,
    parent_id: null,
    name,
    from: null,
    to: null,
  })
}

describe("runKindWord", () => {
  it.each([
    ["investigate", "Investigation"],
    ["revise", "Revise"],
    ["ask", "Ask"],
    ["build", "Build"],
    ["other", null],
    [undefined, null],
  ])("names %s as %s", (kind, word) => {
    expect(runKindWord(kind)).toBe(word)
  })
})

describe("digestMood and outcomeWord", () => {
  it.each([
    ["queued", "answer", "working", null],
    ["running", "answer", "working", null],
    ["canceling", "answer", "working", null],
    ["input_required", "answer", "waiting", null],
    ["failed", "none", "failed", "Failed"],
    ["canceled", "none", "failed", "Stopped"],
    ["succeeded", "answer", "done", null],
    ["succeeded", "observation", "done", null],
    ["succeeded", "proposal", "proposal", "Proposal ready"],
    ["succeeded", "draft", "done", null],
    ["succeeded", "version", "done", null],
    ["succeeded", "partial_version", "done", null],
    ["succeeded", "suggestion", "done", null],
    ["succeeded", "none", "done", null],
  ])("reads a %s run ending in %s as %s", (state, kind, mood, word) => {
    const shown = withRun(state, kind)
    expect(digestMood(shown)).toBe(mood)
    expect(outcomeWord(shown)).toBe(word)
  })

  it("reads a digest with no run by its proposal", () => {
    expect(digestMood(null)).toBe("idle")
    expect(digestMood(digest())).toBe("idle")
    expect(digestMood(digest({ proposal: { title: "Add a panel" } }))).toBe(
      "proposal"
    )
    expect(outcomeWord(digest())).toBeNull()
    expect(outcomeWord(null)).toBeNull()
  })

  it("reads a finished run with a proposal as a proposal", () => {
    const shown = digest({
      run: { id: "r1", state: "succeeded", result_kind: "answer" },
      proposal: { title: "Add a panel" },
    })
    expect(digestMood(shown)).toBe("proposal")
  })
})

describe("durationText", () => {
  it.each([
    ["2026-11-25T14:00:00Z", "2026-11-25T14:00:42Z", "42 s"],
    ["2026-11-25T14:00:00Z", "2026-11-25T14:02:10Z", "2 min 10 s"],
    ["2026-11-25T14:00:00Z", "2026-11-25T14:03:00Z", "3 min"],
    ["2026-11-25T14:00:00Z", "2026-11-25T16:05:00Z", "2h 5m"],
    ["2026-11-25T14:00:00Z", null, null],
    [null, "2026-11-25T14:00:00Z", null],
  ])("measures %s to %s as %s", (from, to, text) => {
    expect(durationText(from, to)).toBe(text)
  })
})

describe("repliesText", () => {
  const now = Date.parse("2026-11-25T14:10:00Z")

  it("counts the replies and says when the last came", () => {
    expect(repliesText(0, null, now)).toBe("no replies")
    expect(repliesText(1, null, now)).toBe("1 reply")
    expect(repliesText(3, "2026-11-25T14:08:00Z", now)).toBe(
      "3 replies · last 2 min ago"
    )
  })
})

describe("digestTitle", () => {
  it("reads a mention in the root as a name", () => {
    expect(
      digestTitle(
        chatMessage({
          body: "Is this one service? @[Grace](user:199d99e9-3557-4d77-8477-f686729448c4)",
        })
      )
    ).toBe("Is this one service? @Grace")
  })

  it("reads a wake in the root in words", () => {
    expect(
      digestTitle(
        chatMessage({
          kind: "wake",
          body: 'annotation.created on annotation "Deploy v2" a1 of dashboard d1',
          wake: {
            trigger_id: "0a1b2c3d-0000-4000-8000-0000000000b1",
            trigger_kind: "event",
            trigger_text: "annotation.created",
            value: '"Deploy v2"',
          },
        })
      )
    ).toBe('Annotation added: "Deploy v2"')
  })

  it("prefers the answer, then the proposal, then the root", () => {
    const answered = chatMessage({
      thread: {
        replies: 0,
        last_reply_at: null,
        resolved_at: null,
        queued_turn: null,
        question: null,
        digest: digest({
          answer: { title: "Deploy raised latency" },
          proposal: { title: "Add a panel" },
        }),
      },
    })
    expect(digestTitle(answered)).toBe("Deploy raised latency")
    const proposed = chatMessage({
      thread: {
        replies: 0,
        last_reply_at: null,
        resolved_at: null,
        queued_turn: null,
        question: null,
        digest: digest({ proposal: { title: "Add a panel" } }),
      },
    })
    expect(digestTitle(proposed)).toBe("Add a panel")
    const rooted = chatMessage({
      thread: {
        replies: 0,
        last_reply_at: null,
        resolved_at: null,
        queued_turn: null,
        question: null,
        digest: digest(),
      },
    })
    expect(digestTitle(rooted)).toBe("Why is checkout slow?")
    expect(digestTitle(chatMessage({ body: "Plain" }))).toBe("Plain")
  })

  it("names a thread under an untitled answer by what that answer found", () => {
    const answer = chatMessage({
      body: "Answered.",
      kind: "run",
      run: { id: "r1", kind: "ask", state: "succeeded" },
    })
    const finding = fixture(componentSchemas.Finding, {
      title: "Which service has the most spans?",
    })
    expect(
      digestTitle(answer, fixture(componentSchemas.AgentRequest, { finding }))
    ).toBe("Which service has the most spans?")
    expect(digestTitle(answer)).toBe("Answered.")
  })
})

describe("bodyParts", () => {
  it("puts each reference where its name sits in the body", () => {
    const { parts, unplaced } = bodyParts("Is payments slower than cart?", [
      ref("cart"),
      ref("payments"),
    ])
    expect(unplaced).toEqual([])
    expect(parts.map((part) => [part.kind, part.text])).toEqual([
      ["text", "Is "],
      ["ref", "payments"],
      ["text", " slower than "],
      ["ref", "cart"],
      ["text", "?"],
    ])
  })

  it("does not find a short name inside another word", () => {
    const short = ref("ch", "datasource")
    expect(bodyParts("which service fails", [short])).toEqual({
      parts: [{ kind: "text", text: "which service fails" }],
      unplaced: [short],
    })
  })

  it("leaves a reference the body never names, and time ranges, unplaced", () => {
    const missing = ref("checkout")
    const range = ref("last hour", "time_range")
    const { parts, unplaced } = bodyParts("Is it slow?", [missing, range])
    expect(parts).toEqual([{ kind: "text", text: "Is it slow?" }])
    expect(unplaced).toHaveLength(2)
    expect(unplaced).toContain(missing)
    expect(unplaced).toContain(range)
  })

  it("never places a query by its datasource's name", () => {
    const query = fixture(componentSchemas.ContextRef, {
      kind: "query",
      id: null,
      parent_id: "loki",
      name: "loki",
      from: null,
      to: null,
      query: "{a}",
    })
    const { parts, unplaced } = bodyParts("Why does loki lag?", [query])
    expect(parts).toEqual([{ kind: "text", text: "Why does loki lag?" }])
    expect(unplaced).toEqual([query])
  })

  it("places a name only once when names overlap", () => {
    const { parts, unplaced } = bodyParts("The cart service", [
      ref("cart"),
      ref("cart service"),
    ])
    expect(parts.filter((part) => part.kind === "ref")).toHaveLength(1)
    expect(unplaced).toHaveLength(1)
  })

  it("names a mentioned user instead of showing the stored markup", () => {
    const id = "199d99e9-3557-4d77-8477-f686729448c4"
    const body = `From one service? @[commenter](user:${id}) and @observer`
    expect(bodyParts(body, []).parts).toEqual([
      { kind: "text", text: "From one service? " },
      { kind: "mention", text: "@commenter" },
      { kind: "text", text: " and " },
      { kind: "mention", text: "@observer" },
    ])
    const user = fixture(componentSchemas.ContextRef, {
      kind: "user",
      id,
      parent_id: null,
      name: "commenter",
      from: null,
      to: null,
    })
    const { parts, unplaced } = bodyParts(`Ask @[commenter](user:${id})`, [
      user,
    ])
    expect(parts).toEqual([
      { kind: "text", text: "Ask " },
      { kind: "mention", text: "@commenter" },
    ])
    expect(unplaced).toEqual([])
  })
})

describe("messageKind and clockTime", () => {
  it("shows a run message as an answer", () => {
    expect(
      messageKind(
        chatMessage({
          kind: "run",
          run: { id: "r1", kind: "ask", state: "succeeded" },
        })
      )
    ).toBe("answer")
    expect(messageKind(chatMessage())).toBe("message")
    expect(messageKind(chatMessage({ kind: "run", run: null }))).toBe("message")
  })

  it("reads a time of day and ignores a bad stamp", () => {
    expect(clockTime("2026-11-25T14:00:00Z")).toMatch(/^\d\d:\d\d$/)
    expect(clockTime("nope")).toBe("")
  })

  it.each([
    ["2026-12-30T20:56:00", "Dec 30, 20:56"],
    ["2025-12-30T20:56:00", "Dec 30, 2025, 20:56"],
    ["nope", ""],
  ])("writes the date and time of %s", (at, text) => {
    expect(messageTime(at, new Date("2026-12-31T12:00:00"))).toBe(text)
  })
})

describe("awaitsAnswer", () => {
  const running = { id: "r1", kind: "ask", state: "running" }

  it("waits on a question whose run still works", () => {
    expect(awaitsAnswer(chatMessage({ run: running }))).toBe(true)
    expect(
      awaitsAnswer(chatMessage({ run: { ...running, state: "queued" } }))
    ).toBe(true)
  })

  it("does not wait once the run ends, on an answer, or on a thread root", () => {
    expect(
      awaitsAnswer(chatMessage({ run: { ...running, state: "succeeded" } }))
    ).toBe(false)
    expect(awaitsAnswer(chatMessage({ run: null }))).toBe(false)
    expect(awaitsAnswer(chatMessage({ kind: "run", run: running }))).toBe(false)
    const thread = chatMessage({
      run: running,
      thread: fixture(componentSchemas.ChatMessageThread, {
        replies: 1,
        last_reply_at: "2026-11-25T14:00:00Z",
        resolved_at: null,
        queued_turn: null,
        question: null,
        digest: digest(),
      }),
    })
    expect(awaitsAnswer(thread)).toBe(false)
  })
})

describe("liveRuns", () => {
  const run = { id: "r1", kind: "ask", state: "running" }
  const start = chatMessage({ id: "m1", run })

  it("shows a run once, under the message that started it", () => {
    expect([...liveRuns([start])]).toEqual([["m1", "r1"]])
    const asked = chatMessage({ id: "m2", run, question: runQuestion() })
    expect([...liveRuns([start, asked])]).toEqual([["m1", "r1"]])
  })

  it("goes on after the question once that is answered", () => {
    const answered = chatMessage({
      id: "m2",
      run,
      question: runQuestion({ state: "answered" }),
    })
    expect([...liveRuns([start, answered])]).toEqual([["m2", "r1"]])
  })

  it("leaves out a run that has its own card", () => {
    expect([...liveRuns([start], "r1")]).toEqual([])
  })
})

describe("isOwnMessage", () => {
  const actor = chatMessage().actor

  it("is the viewer's own message when they wrote it themselves", () => {
    expect(isOwnMessage(actor, "u1")).toBe(true)
  })

  it("is not the viewer's when someone else wrote it", () => {
    expect(isOwnMessage(actor, "u2")).toBe(false)
  })

  it("is not the viewer's when an agent wrote it for them", () => {
    expect(
      isOwnMessage(
        { ...actor, agent: { kind: "mcp", name: "Claude", client: "Claude" } },
        "u1"
      )
    ).toBe(false)
    expect(isOwnMessage({ ...actor, run_id: "r1" }, "u1")).toBe(false)
  })

  it("is not the viewer's when a key wrote it", () => {
    expect(isOwnMessage({ ...actor, kind: "service_account" }, "u1")).toBe(
      false
    )
  })
})
