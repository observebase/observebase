import { describe, expect, it } from "vitest"

import { threadLineState, threadLineWords } from "./thread-line-state"

const now = Date.parse("2026-12-09T14:00:00Z")

function thread(state?: string, result = "answer", patch = {}) {
  return {
    replies: 2,
    last_reply_at: null,
    resolved_at: null,
    question: null,
    digest:
      state === undefined
        ? null
        : { v: 1, root: "", run: { id: "r1", state, result_kind: result } },
    ...patch,
  }
}

describe("the state of a thread line", () => {
  it.each([
    ["running", "none", "working", null],
    ["input_required", "none", "waiting", "Waiting for an answer"],
    ["succeeded", "answer", "done", null],
    ["succeeded", "none", "done", null],
    ["succeeded", "draft", "done", "Changed"],
    ["succeeded", "proposal", "proposal", "Proposal ready"],
    ["failed", "none", "failed", "Failed"],
    ["canceled", "none", "failed", "Stopped"],
  ])("reads a %s run ending in %s", (run, result, state, words) => {
    const shown = thread(run, result)
    expect(threadLineState(shown)).toBe(state)
    expect(threadLineWords(threadLineState(shown), shown, now)).toBe(words)
  })

  it("waits on the reader while an agent's question is open", () => {
    const question = {
      agent: { kind: "a2a" as const, id: "a1", name: "Triage" },
      text: "Which region?",
    }
    const shown = { ...thread("succeeded"), question }
    expect(threadLineState(shown)).toBe("waiting")
    expect(threadLineWords("waiting", shown, now)).toBe("Waiting on you")
  })

  it("counts the replies of a thread without a run, and names a resolved one", () => {
    expect(threadLineWords("idle", thread(), now)).toBe("2 replies")
    expect(
      threadLineWords("idle", thread(undefined, "none", { replies: 0 }), now)
    ).toBe("No messages yet")
    expect(
      threadLineWords(
        "done",
        thread("succeeded", "answer", { resolved_at: "2026-12-09T13:00:00Z" }),
        now
      )
    ).toBe("Resolved")
  })
})
