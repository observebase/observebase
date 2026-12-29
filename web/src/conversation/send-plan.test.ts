import { describe, expect, it } from "vitest"

import {
  agentLoadOf,
  defaultDelivery,
  deliveryGate,
  flips,
  layoutEditingText,
  noModelReviseText,
  pinnedText,
  reviseBlock,
  storeOf,
  threadPlace,
  ungated,
  type Delivery,
  type Place,
} from "./delivery"
import {
  noSubjectText,
  noteToSelfText,
  planRevise,
  planSend,
  subjectOf,
  threadTargetOf,
  type Draft,
  type Subject,
} from "./send-plan"
import {
  delivering,
  reduceSend,
  sendAt,
  sendIn,
  sentOtherBody,
  type SendEvent,
} from "./send-state"

const user = "@[Grace](user:0b0e5c9e-1111-4a6b-8c7d-9e0f1a2b3c4d)"
const agent = { kind: "builtin" as const, id: null }
const dashboard: Subject = { kind: "dashboard", id: "d1" }
const observation: Subject = { kind: "observation", id: "o1" }
const chat: Place = { kind: "chat", chatId: "c1" }
const newChat: Place = { kind: "chat", chatId: null }
const toAgent: Delivery = { to: "agent", visibleTo: "me" }
const toEveryone: Delivery = { to: "everyone", visibleTo: "everyone" }
const anchor = { kind: "title" as const, pos: { x: 0, y: 0 } }

function draft(patch: Partial<Draft> = {}): Draft {
  return { body: "why", clientId: "k1", ...patch }
}

describe("who a message goes to", () => {
  it.each<[string, Place, string, Delivery]>([
    ["a chat", chat, "hi", toAgent],
    [
      "an ask on the canvas",
      { kind: "canvas", tool: "ask", chatId: null },
      "hi",
      toAgent,
    ],
    ["a canvas comment", { kind: "canvas", tool: "comment" }, "hi", toEveryone],
    [
      "a canvas comment naming the agent",
      { kind: "canvas", tool: "comment" },
      "@observer look",
      { to: "agent", visibleTo: "everyone" },
    ],
    [
      "a thread with an agent",
      threadPlace("t1", { agent, agent_off: false }),
      "hi",
      { to: "agent", visibleTo: "everyone" },
    ],
    [
      "a thread whose agent is off",
      threadPlace("t1", { agent, agent_off: true }),
      "hi",
      toEveryone,
    ],
    [
      "a thread reply naming a user",
      threadPlace("t1", { agent, agent_off: false }),
      `${user} look`,
      toEveryone,
    ],
    [
      "a new thread naming the agent",
      threadPlace(null),
      "@observer look",
      { to: "agent", visibleTo: "everyone" },
    ],
    ["a new thread", threadPlace(null), "hi", toEveryone],
  ])("sends %s to the right place", (_, place, body, delivery) => {
    expect(defaultDelivery(place, body)).toEqual(delivery)
  })

  it.each<[Place, { to: boolean }]>([
    [chat, { to: false }],
    [threadPlace("t1"), { to: true }],
    [{ kind: "canvas", tool: "ask", chatId: null }, { to: false }],
    [{ kind: "canvas", tool: "comment" }, { to: true }],
  ])("lets %j flip only what it allows", (place, flipped) => {
    expect(flips(place)).toEqual(flipped)
  })

  it.each<[Delivery, string | null]>([
    [toEveryone, "thread"],
    [{ to: "agent", visibleTo: "everyone" }, "thread"],
    [toAgent, "chat"],
    [{ to: "everyone", visibleTo: "me" }, null],
  ])("stores %j in %s", (delivery, store) => {
    expect(storeOf(delivery)).toBe(store)
  })
})

describe("when a composer may send to an agent", () => {
  it.each([
    [{ canComment: false }, toAgent, { kind: "hidden" }],
    [{ agentAvailable: false }, toEveryone, { kind: "allowed" }],
    [{ agentAvailable: false }, toAgent, { kind: "no-model" }],
    [{ pinned: true }, toAgent, { kind: "blocked", reason: pinnedText }],
    [
      { layoutEditing: true },
      toAgent,
      { kind: "blocked", reason: layoutEditingText },
    ],
    [{ agentLoad: "loading" as const }, toAgent, { kind: "hold" }],
    [{ agentLoad: "failed" as const }, toAgent, { kind: "unreachable" }],
    [{ agentLoad: "ready" as const }, toAgent, { kind: "allowed" }],
  ])("gates %j", (patch, delivery, gate) => {
    expect(deliveryGate({ ...ungated, ...patch }, delivery)).toEqual(gate)
  })

  it.each([
    [
      { data: { available: true }, status: "success", fetchStatus: "idle" },
      "ready",
    ],
    [{ data: undefined, status: "pending", fetchStatus: "paused" }, "failed"],
    [
      { data: undefined, status: "pending", fetchStatus: "fetching" },
      "loading",
    ],
    [{ data: undefined, status: "error", fetchStatus: "fetching" }, "loading"],
    [{ data: undefined, status: "error", fetchStatus: "idle" }, "failed"],
  ] as const)("reads the agent load of %j", (state, load) => {
    expect(agentLoadOf(state)).toBe(load)
  })

  it("blocks a revise only for a reason the user can act on", () => {
    expect(reviseBlock({ kind: "blocked", reason: "x" }, true)).toBe("x")
    expect(reviseBlock({ kind: "no-model" }, true)).toBe(noModelReviseText)
    expect(reviseBlock({ kind: "no-model" }, false)).toBeNull()
    expect(reviseBlock({ kind: "allowed" }, true)).toBeNull()
  })
})

describe("what a send does", () => {
  it("refuses a note only the sender could see that skips the agent", () => {
    expect(
      planSend(chat, null, { to: "everyone", visibleTo: "me" }, draft())
    ).toEqual({ error: noteToSelfText })
  })

  it("asks in a new chat that opens on its own page", () => {
    expect(planSend(newChat, null, toAgent, draft())).toEqual({
      via: "chat.turn",
      input: { prompt: "why", clientId: "k1", kind: "auto" },
      opens: "chat",
    })
  })

  it("searches from a signal home with the signal in the scope", () => {
    const scope = { services: ["cart"], signal: "logs" as const }
    expect(
      planSend(newChat, null, toAgent, draft({ search: true, scope }))
    ).toMatchObject({
      via: "chat.turn",
      input: { kind: "search", signal: "logs", services: ["cart"] },
    })
    expect(planSend(newChat, null, toAgent, draft({ scope }))).toMatchObject({
      input: { kind: "auto", signal: "logs" },
    })
  })

  it("carries the scope only into a new chat", () => {
    const scope = { from: "now-6h", to: "now", services: ["cart"] }
    expect(planSend(newChat, null, toAgent, draft({ scope }))).toMatchObject({
      input: scope,
    })
    const sent = planSend(chat, null, toAgent, draft({ scope }))
    expect(sent).toMatchObject({ input: { chatId: "c1" } })
    expect("input" in sent && "from" in sent.input).toBe(false)
  })

  it("asks about the spot on a dashboard", () => {
    expect(
      planSend(
        { kind: "canvas", tool: "ask", chatId: null },
        dashboard,
        toAgent,
        draft({ target: { anchor, panelId: "p1", blockId: "b1" } })
      )
    ).toEqual({
      via: "chat.turn",
      input: {
        prompt: "why",
        clientId: "k1",
        kind: "ask",
        dashboardId: "d1",
        panelId: "p1",
        anchor,
      },
      opens: "same",
    })
  })

  it("asks about a block of an observation", () => {
    expect(
      planSend(
        chat,
        observation,
        toAgent,
        draft({ target: { blockId: "b1", panelId: "p1" } })
      )
    ).toMatchObject({
      input: { observationId: "o1", blockId: "b1", chatId: "c1" },
    })
  })

  it("starts an investigation on a panel over a range", () => {
    expect(
      planSend(
        chat,
        dashboard,
        toAgent,
        draft({
          command: "investigate",
          target: { panelId: "p1" },
          range: { from: "a", to: "b" },
        })
      )
    ).toEqual({
      via: "chat.turn",
      input: {
        prompt: "why",
        clientId: "k1",
        chatId: "c1",
        kind: "investigate",
        dashboardId: "d1",
        panelId: "p1",
        from: "a",
        to: "b",
      },
      opens: "same",
    })
  })

  it("imports in a chat of its own", () => {
    expect(
      planSend(
        chat,
        dashboard,
        toAgent,
        draft({ body: "{}", command: "import", queues: true })
      )
    ).toEqual({
      via: "chat.turn",
      input: { prompt: "{}", clientId: "k1", kind: "ask" },
      opens: "chat",
    })
  })

  it("leaves the kind of a message about a dashboard to the agent", () => {
    expect(
      planSend(chat, dashboard, toAgent, draft({ target: { panelId: "p1" } }))
    ).toMatchObject({
      via: "chat.turn",
      input: { kind: "auto", dashboardId: "d1", panelId: "p1", chatId: "c1" },
    })
  })

  it("sends a turn and a queued follow-up into the thread it is placed in", () => {
    const inThread: Place = { kind: "chat", chatId: "c1", threadId: "m1" }
    expect(planSend(inThread, null, toAgent, draft())).toMatchObject({
      via: "chat.turn",
      input: { kind: "auto", chatId: "c1", threadId: "m1" },
    })
    expect(
      planSend(inThread, null, toAgent, draft({ queues: true }))
    ).toMatchObject({
      via: "chat.queue",
      chatId: "c1",
      threadId: "m1",
      prompt: "why",
    })
    expect(
      planSend(chat, null, toAgent, draft({ queues: true }))
    ).not.toHaveProperty("threadId")
  })

  it("queues a follow-up in a chat with a run going", () => {
    expect(
      planSend(
        chat,
        null,
        toAgent,
        draft({ queues: true, command: "investigate" })
      )
    ).toEqual({
      via: "chat.queue",
      chatId: "c1",
      prompt: "why",
      kind: "investigate",
    })
    expect(
      planSend(newChat, null, toAgent, draft({ queues: true }))
    ).toMatchObject({
      via: "chat.turn",
    })
  })

  it("carries the references of a message into every send that starts or continues a run", () => {
    const context = [
      { kind: "dashboard" as const, id: "d1" },
      { kind: "service" as const, id: "cart", parent_id: "tempo" },
    ]
    const withRefs = draft({ context })
    expect(planSend(newChat, dashboard, toAgent, withRefs)).toMatchObject({
      via: "chat.turn",
      input: { kind: "auto", context },
    })
    expect(
      planSend(newChat, null, toAgent, { ...withRefs, command: "investigate" })
    ).toMatchObject({
      via: "chat.turn",
      input: { kind: "investigate", context },
    })
    expect(
      planSend(chat, null, toAgent, { ...withRefs, queues: true })
    ).toEqual({
      via: "chat.queue",
      chatId: "c1",
      prompt: "why",
      kind: "auto",
      context,
    })
    expect(
      planSend(
        threadPlace("t1", { agent, agent_off: false }),
        dashboard,
        { to: "agent", visibleTo: "everyone" },
        withRefs
      )
    ).toMatchObject({ via: "thread.reply", context })
    expect(
      planSend(
        threadPlace(null),
        dashboard,
        { to: "agent", visibleTo: "everyone" },
        withRefs
      )
    ).toMatchObject({ via: "thread.open", context })
  })

  it("sends no context field for a message with no references, or an import", () => {
    for (const planned of [
      planSend(newChat, dashboard, toAgent, draft()),
      planSend(newChat, dashboard, toAgent, draft({ context: [] })),
      planSend(chat, null, toAgent, draft({ queues: true, context: [] })),
      planSend(
        newChat,
        null,
        toAgent,
        draft({
          command: "import",
          context: [{ kind: "datasource", id: "prom" }],
        })
      ),
    ]) {
      expect(JSON.stringify(planned)).not.toContain("context")
    }
  })

  it("replies in a thread and lets the server pick the recipient unless chosen", () => {
    const place = threadPlace("t1", { agent, agent_off: false })
    const delivery = { to: "agent" as const, visibleTo: "everyone" as const }
    expect(
      planSend(
        place,
        dashboard,
        delivery,
        draft({ replyToId: "m1", target: { blockId: "b1" } })
      )
    ).toEqual({
      via: "thread.reply",
      threadId: "t1",
      body: "why",
      clientId: "k1",
      blockId: "b1",
      replyToId: "m1",
    })
    expect(
      planSend(place, dashboard, delivery, draft({ toChosen: true }))
    ).toMatchObject({ to: "agent" })
  })

  it("opens a thread on a subject with its spot", () => {
    expect(
      planSend(
        { kind: "canvas", tool: "comment" },
        dashboard,
        toEveryone,
        draft({ target: { anchor, panelId: "p1", blockId: "b1" } })
      )
    ).toEqual({
      via: "thread.open",
      target: "dashboard:d1",
      body: "why",
      to: "everyone",
      clientId: "k1",
      anchor,
      panelId: "p1",
    })
    expect(
      planSend(
        threadPlace(null),
        observation,
        toEveryone,
        draft({ target: { blockId: "b1" } })
      )
    ).toMatchObject({
      via: "thread.open",
      target: "observation:o1",
      blockId: "b1",
    })
    expect(planSend(threadPlace(null), null, toEveryone, draft())).toEqual({
      error: noSubjectText,
    })
  })

  it("applies a finding's change in a thread or a chat", () => {
    expect(planRevise(chat, observation, "f1", "k1")).toEqual({
      error: "Only a dashboard can be revised.",
    })
    expect(planRevise(threadPlace("t1"), dashboard, "f1", "k1")).toEqual({
      via: "thread.apply",
      threadId: "t1",
      answerId: "f1",
    })
    expect(planRevise(chat, dashboard, "f1", "k1")).toEqual({
      via: "chat.turn",
      input: {
        kind: "revise",
        appliesFindingId: "f1",
        dashboardId: "d1",
        clientId: "k1",
        chatId: "c1",
      },
      opens: "same",
    })
    expect(planRevise(threadPlace(null), dashboard, "f1", "k1")).toMatchObject({
      input: { dashboardId: "d1" },
    })
  })

  it.each([
    ["dashboard:d1", dashboard],
    ["observation:o:1", { kind: "observation", id: "o:1" }],
    ["folder:f1", null],
    ["dashboard:", null],
    ["nothing", null],
  ])("reads the subject of %s", (target, subject) => {
    expect(subjectOf(target)).toEqual(subject)
  })

  it("writes the thread target of a subject", () => {
    expect(threadTargetOf({ kind: "proposal", id: "p1" })).toBe("proposal:p1")
  })
})

describe("the send state of a composer", () => {
  const failure = { text: "no", invalid: false }
  const started = { requestId: "r1" } as never

  function run(events: SendEvent[], start = sendAt("a", "k1")) {
    return events.reduce(reduceSend, start)
  }

  it("holds, sends, opens and starts", () => {
    const state = run([
      { type: "hold_started", place: "a" },
      { type: "send_started", place: "a", body: "why" },
      { type: "delivered", place: "a", started, clientId: "k2" },
    ])
    expect(state.send).toEqual({ status: "opening", started })
    expect(state.clientId).toBe("k2")
    expect(delivering(state.send)).toBe(true)
    expect(run([{ type: "opened", place: "a" }], state).send).toEqual({
      status: "started",
      started,
    })
  })

  it("ends a hold only when it is the same hold", () => {
    const held = run([{ type: "hold_started", place: "a" }])
    expect(held.send).toEqual({ status: "holding", hold: 1 })
    expect(run([{ type: "hold_ended", place: "a", hold: 9 }], held)).toBe(held)
    expect(
      run([{ type: "hold_ended", place: "a", hold: 1 }], held).send
    ).toEqual({
      status: "idle",
    })
    expect(run([{ type: "hold_cancelled", place: "a" }], held).send).toEqual({
      status: "idle",
    })
    expect(run([{ type: "hold_started", place: "a" }], held)).toBe(held)
  })

  it("records each body sent so a retry can tell an edit", () => {
    const state = run([
      { type: "send_started", place: "a", body: "one" },
      { type: "failed", place: "a", failure },
    ])
    expect(state.send).toEqual({ status: "failed", failure })
    expect(sentOtherBody(state, "one")).toBe(false)
    expect(sentOtherBody(state, "two")).toBe(true)
    expect(run([{ type: "edited", place: "a" }], state).send).toEqual({
      status: "idle",
    })
  })

  it("keeps an opening send through a late failure and a superseded one", () => {
    const opening = run([
      { type: "send_started", place: "a", body: "x" },
      { type: "delivered", place: "a", started: null, clientId: "k2" },
    ])
    expect(run([{ type: "failed", place: "a", failure }], opening)).toBe(
      opening
    )
    expect(
      run(
        [{ type: "superseded", place: "a", failure, clientId: "k3" }],
        opening
      )
    ).toBe(opening)
    expect(run([{ type: "opened", place: "a" }], opening).send).toEqual({
      status: "idle",
    })
  })

  it("fails a send another one replaced", () => {
    const state = run([
      { type: "send_started", place: "a", body: "x" },
      { type: "send_started", place: "a", body: "y" },
      { type: "superseded", place: "a", failure, clientId: "k3" },
    ])
    expect(state.send).toEqual({ status: "failed", failure })
    expect(state.clientId).toBe("k3")
    expect(
      run([{ type: "failed", place: "a", failure: null }], state).send
    ).toEqual({
      status: "idle",
    })
  })

  it("ignores events for another place and resets on a new one", () => {
    const state = run([{ type: "send_started", place: "a", body: "x" }])
    expect(run([{ type: "hold_started", place: "b" }], state)).toBe(state)
    expect(run([{ type: "placed", place: "a", clientId: "k9" }], state)).toBe(
      state
    )
    const moved = run([{ type: "placed", place: "b", clientId: "k9" }], state)
    expect(moved).toMatchObject({ place: "b", clientId: "k9", sentBodies: [] })
    expect(sendIn(moved, "a")).toEqual({ status: "idle" })
    expect(sendIn(state, "a")).toEqual({ status: "sending" })
    expect(
      run([{ type: "delivered", place: "b", started, clientId: "x" }], moved)
    ).toBe(moved)
    expect(run([{ type: "opened", place: "b" }], moved)).toBe(moved)
  })
})
