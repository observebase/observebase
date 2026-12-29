import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type {
  Message,
  Thread,
  ThreadWithMessages,
} from "@/comments/thread-queries"
import { fixture, type Partially } from "@/test/api-fixtures"

import { runQuestion } from "@/test/run-question"

import { threadDigest } from "./thread-digest"

function actor(id: string, label: string) {
  return {
    kind: "user" as const,
    id,
    name: label,
    label,
    origin: null,
    client: null,
    run_id: null,
    acting_for: null,
    agent: null,
  }
}

function thread(partial: Partially<Thread> = {}): Thread {
  return fixture(componentSchemas.Thread, {
    id: "m1",
    status: "open",
    ...partial,
  })
}

function message(partial: Partially<Message>): Message {
  return fixture(componentSchemas.Message, {
    thread_id: "m1",
    is_root: partial.id === "m1",
    actor: actor("u1", "Priya"),
    created_at: "2026-12-01T10:00:00Z",
    ...partial,
  })
}

function answered(id: string, title: string, runId = "r1"): Message {
  return message({
    id,
    actor: actor("u9", "Observer"),
    answer: {
      finding: fixture(componentSchemas.Finding, {
        title,
        agent_request_id: runId,
      }),
      can_save: false,
      run: null,
    },
  })
}

function entry(
  messages: Message[],
  patch: Partially<Thread> = {}
): ThreadWithMessages {
  return { thread: thread(patch), messages }
}

describe("threadDigest", () => {
  it("has no digest for a thread nobody asked an agent in", () => {
    expect(
      threadDigest(entry([message({ id: "m1", body: "Deploy freeze." })]))
    ).toBeNull()
    expect(
      threadDigest(
        entry([
          message({ id: "m1", body: "Keep this panel?" }),
          message({ id: "m2", actor: actor("u2", "Mei") }),
        ])
      )
    ).toBeNull()
  })

  it("names an asked thread after the agent until it answers, never by the comment", () => {
    const digest = threadDigest(
      entry([
        message({
          id: "m1",
          body: "Which routes?",
          run: { id: "r1", status: "running", assigned_kind: "builtin" },
        }),
      ])
    )
    expect(digest).toMatchObject({
      title: "Asked Observer",
      state: "working",
      runId: "r1",
    })
  })

  it("waits while a question of its run is open, also after an answer", () => {
    const asked = message({
      id: "m3",
      actor: { ...actor("u9", "Observer"), run_id: "r1" },
      question: runQuestion(),
    })
    const start = message({
      id: "m1",
      run: { id: "r1", status: "running", assigned_kind: "builtin" },
    })
    expect(threadDigest(entry([start, asked]))?.state).toBe("waiting")
    expect(
      threadDigest(entry([start, answered("m2", "The deploy"), asked]))?.state
    ).toBe("waiting")
  })

  it("takes the title and the run of an agent's answer", () => {
    const digest = threadDigest(
      entry([
        message({ id: "m1", body: "Which routes?" }),
        answered("m2", "/checkout/pay carries 97% of the 5xx"),
        message({ id: "m3", actor: actor("u2", "Mei") }),
      ])
    )
    expect(digest).toMatchObject({
      title: "/checkout/pay carries 97% of the 5xx",
      state: "done",
      runId: "r1",
    })
  })

  it.each([
    ["queued", "working"],
    ["running", "working"],
    ["failed", "failed"],
    ["succeeded", "idle"],
  ] as const)(
    "reads a %s run asked in a reply without an answer as %s",
    (status, state) => {
      const digest = threadDigest(
        entry([
          message({ id: "m1", body: "Which routes?" }),
          message({
            id: "m2",
            run: { id: "r1", status, assigned_kind: "builtin" },
          }),
        ])
      )
      expect(digest).toEqual({ title: "Asked Observer", state, runId: "r1" })
    }
  )

  it.each([
    ["queued", "working"],
    ["running", "working"],
    ["failed", "failed"],
    ["succeeded", "idle"],
  ] as const)(
    "follows a second question whose run is %s, not the first answer",
    (status, state) => {
      const digest = threadDigest(
        entry([
          message({
            id: "m1",
            run: { id: "r1", status: "succeeded", assigned_kind: "builtin" },
          }),
          answered("m2", "The deploy"),
          message({
            id: "m3",
            run: { id: "r2", status, assigned_kind: "builtin" },
          }),
        ])
      )
      expect(digest).toEqual({ title: "The deploy", state, runId: "r2" })
    }
  )

  it("is done once the run of the second question has answered", () => {
    const digest = threadDigest(
      entry([
        message({
          id: "m1",
          run: { id: "r1", status: "failed", assigned_kind: "builtin" },
        }),
        message({
          id: "m2",
          run: { id: "r2", status: "succeeded", assigned_kind: "builtin" },
        }),
        answered("m3", "The deploy", "r2"),
      ])
    )
    expect(digest).toEqual({ title: "The deploy", state: "done", runId: "r2" })
  })

  it("has no digest without a root message", () => {
    expect(threadDigest(entry([message({ id: "m2" })]))).toBeNull()
  })
})
