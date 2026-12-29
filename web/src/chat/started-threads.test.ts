import { describe, expect, it } from "vitest"

import { chatMessage } from "@/test/chat-messages"
import { observerActor, runQuestion } from "@/test/run-question"
import { answeredWith, startedThread } from "@/test/started-threads"

import {
  agentReplyOf,
  openerOf,
  startersToStop,
  threadsByMessage,
  threadTitles,
  withThreadState,
} from "./started-threads"

const second = startedThread({ thread_id: "t2", run_id: "r9" })

describe("where the threads of a question are drawn", () => {
  it("draws them under the answer that started them", () => {
    const threads = [startedThread(), second]
    expect([...threadsByMessage(answeredWith(threads))]).toEqual([
      ["m2", threads],
    ])
  })

  it("draws them under the question until its answer is there", () => {
    const [question] = answeredWith([startedThread()])
    expect([...threadsByMessage(question ? [question] : [])]).toEqual([
      ["m1", [startedThread()]],
    ])
  })

  it("draws the question's own thread at the question, once", () => {
    const own = startedThread({ thread_id: "m1", parent_id: null })
    const moved = chatMessage({ id: "m1", threads: [own] })
    expect(threadsByMessage([moved]).get("m1")).toEqual([own])
    const drawn = chatMessage({
      id: "m1",
      threads: [own],
      thread: {
        replies: 0,
        last_reply_at: null,
        resolved_at: null,
        digest: null,
        queued_turn: null,
        question: null,
      },
    })
    expect(threadsByMessage([drawn]).size).toBe(0)
  })
})

describe("the agent's reply that starts a thread", () => {
  const own = startedThread({ thread_id: "m1", parent_id: null })
  const question = chatMessage({ id: "m1", threads: [own] })
  const reply = chatMessage({
    id: "m2",
    actor: observerActor,
    body: "I'm starting a thread to check the errors.",
    opens_thread: "m1",
  })

  it("holds the thread instead of the question", () => {
    expect([...threadsByMessage([question, reply])]).toEqual([["m2", [own]]])
    expect(agentReplyOf([question, reply], question)).toEqual({
      openedMessage: undefined,
      hasAgentReply: true,
      hasPostedResult: false,
    })
    expect(agentReplyOf([question, reply], reply)).toEqual({
      openedMessage: question,
      hasAgentReply: false,
      hasPostedResult: false,
    })
  })

  it("knows when the thread's result was posted", () => {
    const posted = chatMessage({
      id: "m3",
      result: { thread_id: question.id, title: "Slow cart" },
    })
    expect(agentReplyOf([question, reply, posted], reply).hasPostedResult).toBe(
      true
    )
  })

  it("waits for the answer of a run that still writes it", () => {
    const working = chatMessage({
      id: "m1",
      run: { id: "r1", kind: "ask", state: "running" },
      threads: [startedThread()],
    })
    expect(threadsByMessage([working]).size).toBe(0)
  })
})

describe("stopping every thread", () => {
  it("asks for each run that started a live thread, once", () => {
    expect(
      startersToStop([
        startedThread(),
        second,
        startedThread({ parent_id: "r2", state: "input_required" }),
        startedThread({ parent_id: "r3", state: "canceling" }),
        startedThread({ parent_id: "r4", state: "succeeded" }),
        startedThread({ parent_id: null }),
      ])
    ).toEqual({ runIds: ["r1", "r2"], threads: 3 })
  })
})

describe("the message that opens a started thread", () => {
  it("carries the request, who asked it and when it was resolved", () => {
    const resolved = startedThread({ resolved_at: "2026-11-26T09:00:00Z" })
    expect(openerOf(answeredWith([resolved]), "t1")).toMatchObject({
      id: "t1",
      body: resolved.request,
      actor: { label: "Observer" },
      thread: { resolved_at: "2026-11-26T09:00:00Z" },
    })
    expect(openerOf(answeredWith([resolved]), "t7")).toBeUndefined()
  })

  it("takes a reply as the answer only while the reader can answer", () => {
    const opener = openerOf(answeredWith([startedThread()]), "t1")
    if (opener === undefined) throw new Error("no opener")
    const asked = (canAnswer: boolean) =>
      withThreadState(opener, {
        replies: 1,
        question: runQuestion({ can_answer: canAnswer }),
      }).thread?.question
    expect(asked(true)).toMatchObject({ agent: { name: "Observer" } })
    expect(asked(false)).toBeNull()
  })
})

it("names threads from what started them and from their results", () => {
  const result = chatMessage({
    id: "m3",
    result: { thread_id: "t5", title: "Slowest queries" },
  })
  expect([...threadTitles(answeredWith([startedThread()], [result]))]).toEqual([
    ["t1", "Compare p95 across 5 deploys"],
    ["t5", "Slowest queries"],
  ])
})
