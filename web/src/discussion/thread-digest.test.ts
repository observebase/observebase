import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type {
  Message,
  Thread,
  ThreadWithMessages,
} from "@/comments/thread-queries"
import { fixture, type Partially } from "@/test/api-fixtures"

import { repliesLine, threadDigest } from "./thread-digest"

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

function answered(id: string, title: string): Message {
  return message({
    id,
    actor: actor("u9", "Observer"),
    answer: {
      finding: fixture(componentSchemas.Finding, {
        title,
        agent_request_id: "r1",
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
      threadId: "m1",
      head: "Ask in a thread",
      title: "Asked Observer",
      answered: false,
      replies: 0,
    })
  })

  it("takes the title of an agent's answer and says it asked", () => {
    const digest = threadDigest(
      entry([
        message({ id: "m1", body: "Which routes?" }),
        answered("m2", "/checkout/pay carries 97% of the 5xx"),
        message({ id: "m3", actor: actor("u2", "Mei") }),
      ])
    )
    expect(digest).toMatchObject({
      head: "Ask in a thread · Answer",
      title: "/checkout/pay carries 97% of the 5xx",
      answered: true,
      replies: 2,
    })
    expect(digest === null ? "" : repliesLine(digest)).toBe("2 replies")
  })

  it("keeps the asking head while the agent has not answered, and marks a resolved thread", () => {
    const digest = threadDigest(
      entry(
        [
          message({
            id: "m1",
            body: "Which routes?\nSecond line",
            run: { id: "r1", status: "running", assigned_kind: "builtin" },
          }),
          message({ id: "m2" }),
        ],
        { status: "resolved" }
      )
    )
    expect(digest).toMatchObject({
      head: "Ask in a thread · Resolved",
      title: "Asked Observer",
    })
  })

  it("says it asked when a reply carries the run", () => {
    const digest = threadDigest(
      entry([
        message({ id: "m1", body: "Which routes?" }),
        message({
          id: "m2",
          run: { id: "r1", status: "running", assigned_kind: "builtin" },
        }),
      ])
    )
    expect(digest?.head).toBe("Ask in a thread")
  })

  it("has no digest without a root message", () => {
    expect(threadDigest(entry([message({ id: "m2" })]))).toBeNull()
  })
})
