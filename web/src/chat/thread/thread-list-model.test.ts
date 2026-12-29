import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { runQuestion } from "@/test/run-question"
import { answeredWith, startedThread } from "@/test/started-threads"
import { root } from "@/test/thread-fixtures"

import { discussionCounts } from "./discussion-counts"
import {
  threadsOfChat,
  chatThreads,
  discussionThreads,
  groupThreads,
} from "./thread-list-model"

function labelled(threads: Parameters<typeof groupThreads>[0]) {
  return groupThreads(threads).map(({ label, threads: inGroup }) => [
    label,
    inGroup.map(({ id, detail }) => [id, detail]),
  ])
}

describe("the threads of a private chat", () => {
  const messages = [
    ...answeredWith([
      startedThread(),
      startedThread({ thread_id: "t2", state: "input_required" }),
      startedThread({ thread_id: "t3", state: "failed" }),
      startedThread({
        thread_id: "t4",
        state: "succeeded",
        result: "Lag cleared",
        resolved_at: "2026-11-26T09:00:00Z",
      }),
    ]),
    { ...root(), id: "m9" },
  ]

  it("are grouped by what they need, with a line about each", () => {
    expect(labelled(chatThreads(messages, false))).toEqual([
      ["Waiting on you", [["t2", null]]],
      ["Working", [["t1", "Reading traces for 2026.12.02-1"]]],
      [
        "Done",
        [
          ["m9", null],
          ["t3", "Failed"],
        ],
      ],
      ["Resolved", [["t4", "Lag cleared"]]],
    ])
  })

  it("open a run of the agent in the agent's own chat, and hide a hidden one", () => {
    const run = (hidden: boolean) => ({
      ...root(),
      chat_id: "feed",
      automated: {
        trigger: "event" as const,
        state: "succeeded",
        result_hidden: hidden,
      },
    })
    expect(chatThreads([run(false)], false)).toMatchObject([
      { id: "m1", otherChatId: "feed" },
    ])
    expect(chatThreads([run(true)], false)).toEqual([])
    expect(threadsOfChat(chatThreads([...messages, run(false)], false))).toBe(5)
  })

  it.each([
    ["running", "working", "Reading the deploys"],
    ["input_required", "waiting", null],
    ["failed", "failed", "Failed"],
  ])(
    "follow a second question whose run is %s, not the run that ended before it",
    (runState, state, detail) => {
      const asked = startedThread({
        thread_id: "m1",
        run_id: "r2",
        state: runState,
        step: "Reading the deploys",
      })
      expect(
        chatThreads([{ ...root(), threads: [asked] }], false)
      ).toMatchObject([
        {
          title: "payment timed out after its 13:40 deploy",
          state,
          detail,
          waitingRunId: state === "waiting" ? "r2" : null,
        },
      ])
    }
  )

  it("do not wait on a reader who cannot answer", () => {
    expect(
      groupThreads(chatThreads(messages, true)).map(({ label }) => label)
    ).toEqual(["Working", "Done", "Resolved"])
  })
})

describe("the threads of a discussion", () => {
  function entry(id: string, patch: object, replies: object[] = []) {
    const message = (over: object) =>
      fixture(componentSchemas.Message, {
        thread_id: id,
        created_at: "2026-11-25T14:00:00Z",
        body: "Requests drop",
        ...over,
      })
    return {
      thread: fixture(componentSchemas.Thread, { id, status: "open" }),
      messages: [
        message({ id, is_root: true, ...patch }),
        ...replies.map((reply, index) =>
          message({ id: `${id}-${index}`, is_root: false, ...reply })
        ),
      ],
    }
  }
  const threads = [
    entry("t1", {}),
    entry("t2", {}, [{ body: "That matches the deploy" }]),
    entry("t3", { run: { id: "r1", status: "running" } }, [
      { question: runQuestion() },
    ]),
  ]

  it("leave out a message that nobody answered", () => {
    const listed = groupThreads(discussionThreads(threads))
    expect(
      listed.map(({ label, threads: each }) => [
        label,
        each.map(({ id }) => id),
      ])
    ).toEqual([
      ["Waiting on you", ["t3"]],
      ["Conversations", ["t2"]],
    ])
    expect(discussionCounts(threads)).toEqual({ total: 2, unresolved: 2 })
  })

  it("count an old thread whose main messages have no first message", () => {
    const old = entry("t4", { is_root: false, body: "Is this new?" }, [
      { body: "Yes, since noon" },
    ])
    expect(discussionThreads([old])).toMatchObject([
      { id: "t4", title: "Is this new?", state: "idle" },
    ])
    expect(discussionCounts([old])).toEqual({ total: 1, unresolved: 1 })
  })
})
