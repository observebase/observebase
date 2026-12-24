import { describe, expect, it } from "vitest"

import { chatMessage } from "@/test/chat-messages"
import { fixture } from "@/test/api-fixtures"
import { componentSchemas } from "@/api/schema.zod.gen"
import { agentRunLink, runLink } from "@/lib/links"

import {
  observationSections,
  sectionRunLink,
  recurrenceNote,
  runOutcome,
  whenText,
} from "./observation-sections"
import type { RunThread } from "./queries"

const now = new Date("2026-12-04T15:00:00Z")

function thread(patch: Partial<RunThread> = {}): RunThread {
  return fixture(componentSchemas.CustomAgentRunThread, {
    kind: "thread",
    thread_id: "t1",
    firing_id: null,
    root_kind: "wake",
    at: "2026-12-04T13:41:00Z",
    text: "Deploy on payment",
    by: null,
    trigger_id: "g1",
    trigger_kind: "event",
    reason: null,
    reason_text: null,
    run: { id: "r1", state: "succeeded" },
    finding: null,
    replies: 0,
    question: null,
    ...patch,
  })
}

describe("whenText", () => {
  it("says Today for the current day and the weekday and date for another", () => {
    expect(whenText("2026-12-04T13:41:00Z", now)).toBe("Today, 13:41")
    expect(whenText("2026-12-02T10:12:00Z", now)).toBe("Wed 2 Dec, 10:12")
  })
})

describe("runOutcome", () => {
  it("names a finding, a quiet run, a live run and an ended one", () => {
    const done = { id: "r1", state: "succeeded" }
    expect(runOutcome(done, { title: "x", no_incident: false })).toBe("Finding")
    expect(runOutcome(done, { title: "x", no_incident: true })).toBe(
      "Finding, no incident"
    )
    expect(runOutcome({ id: "r1", state: "running" }, null)).toBe("running")
    expect(runOutcome({ id: "r1", state: "failed" }, null)).toBe("Failed")
    expect(runOutcome({ id: "r1", state: "canceled" }, null)).toBe("Stopped")
    expect(runOutcome(done, null)).toBe("Done")
    expect(runOutcome(null, null)).toBe("No run")
  })
})

describe("recurrenceNote", () => {
  const tue = thread({ thread_id: "a", at: "2026-12-02T10:12:00Z" })
  const thu = thread({ thread_id: "b", at: "2026-12-04T09:40:00Z" })
  const today = thread({ thread_id: "c", at: "2026-12-04T13:41:00Z" })

  it("counts the same trigger's earlier runs in the last week and names the last two", () => {
    expect(recurrenceNote(today, [tue, thu, today])).toBe(
      "3rd time this week, like Wed 10:12 and Fri 09:40"
    )
    expect(recurrenceNote(thu, [tue, thu, today])).toBe(
      "2nd time this week, like Wed 10:12"
    )
  })

  it("says nothing for a first run, another trigger, an older run or Run now", () => {
    expect(recurrenceNote(tue, [tue, thu, today])).toBeNull()
    expect(
      recurrenceNote(today, [thread({ trigger_id: "other" }), today])
    ).toBeNull()
    expect(
      recurrenceNote(today, [thread({ at: "2026-11-20T10:00:00Z" }), today])
    ).toBeNull()
    expect(
      recurrenceNote(thread({ trigger_id: null }), [
        thread({ trigger_id: null }),
      ])
    ).toBeNull()
  })

  it("ends the 11th with th", () => {
    const earlier = Array.from({ length: 10 }, (_, index) =>
      thread({
        thread_id: `e${index}`,
        at: `2026-12-04T0${index}:00:00Z`,
      })
    )
    expect(recurrenceNote(today, [...earlier, today])).toBe(
      "11th time this week, like Fri 08:00 and Fri 09:00"
    )
  })
})

describe("observationSections", () => {
  it("lists runs newest first with the finding, the cause and the recurrence", () => {
    const first = thread({
      thread_id: "t1",
      at: "2026-12-02T10:12:00Z",
      finding: { title: "Older finding", no_incident: false },
    })
    const second = thread({
      thread_id: "t2",
      at: "2026-12-04T13:41:00Z",
      finding: { title: "Newer finding", no_incident: false },
    })
    const messages = [
      chatMessage({
        id: "t2",
        thread: {
          replies: 0,
          digest: {
            v: 1,
            root: "Deploy",
            answer: { leading_cause: "A bad deploy" },
          },
        },
      }),
    ]
    const sections = observationSections([first, second], messages, now)
    expect(sections.map((section) => section.threadId)).toEqual(["t2", "t1"])
    expect(sections[0]).toEqual({
      threadId: "t2",
      runId: "r1",
      running: false,
      when: "Today, 13:41",
      outcome: "Finding",
      title: "Newer finding",
      body: "A bad deploy",
      recurrence: "2nd time this week, like Wed 10:12",
    })
    expect(sections[1]?.body).toBeNull()
  })

  it("leaves out a refused wake, and names a Run now by who ran it", () => {
    const refused = thread({
      kind: "not_woken",
      thread_id: null,
      firing_id: "f1",
    })
    const manual = thread({
      thread_id: "t3",
      root_kind: "system",
      text: "Run now by Priya",
      trigger_id: null,
      trigger_kind: null,
      finding: { title: "Unchanged", no_incident: true },
    })
    const sections = observationSections([refused, manual], [], now)
    expect(sections).toHaveLength(1)
    expect(sections[0]).toMatchObject({
      outcome: "Finding, no incident",
      title: "Unchanged",
      body: "Run now by Priya",
      recurrence: null,
    })
  })

  it("marks a working run and falls back to the wake text for its title", () => {
    const live = thread({ run: { id: "r2", state: "running" } })
    const [section] = observationSections([live], [], now)
    expect(section).toMatchObject({
      running: true,
      outcome: "running",
      title: "Deploy on payment",
      body: null,
    })
  })

  it("takes the run's state from the chat once the run there has ended", () => {
    const live = thread({ run: { id: "r2", state: "running" } })
    const ended = chatMessage({
      id: "t1",
      thread: {
        replies: 1,
        digest: {
          v: 1,
          root: "Deploy",
          run: { id: "r2", state: "succeeded", result_kind: "answer" },
        },
      },
    })
    expect(observationSections([live], [ended], now)[0]).toMatchObject({
      running: false,
      outcome: "Done",
    })
    const older = chatMessage({
      id: "t1",
      thread: {
        replies: 1,
        digest: {
          v: 1,
          root: "Deploy",
          run: { id: "r1", state: "succeeded", result_kind: "answer" },
        },
      },
    })
    expect(observationSections([live], [older], now)[0]).toMatchObject({
      running: true,
      outcome: "running",
    })
  })
})

describe("sectionRunLink", () => {
  const section = { threadId: "t1", runId: "r1" }

  it("opens the run in the agent's chat while the agent exists", () => {
    expect(sectionRunLink("a1", section, false)).toEqual(
      agentRunLink("a1", "t1")
    )
  })

  it("opens a deleted agent's run by its run id", () => {
    expect(sectionRunLink("a1", section, true)).toEqual(runLink("r1"))
  })

  it("keeps the thread when a deleted agent's section has no run", () => {
    expect(sectionRunLink("a1", { threadId: "t1", runId: null }, true)).toEqual(
      agentRunLink("a1", "t1")
    )
  })
})
