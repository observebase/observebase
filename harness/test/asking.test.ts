import { describe, expect, it } from "bun:test"
import { randomBytes } from "node:crypto"
import { readFileSync } from "node:fs"
import { join } from "node:path"
import {
  answerContent,
  conversationToKeep,
  questionsNote,
  resumed,
  waitedText,
} from "../src/asking"
import { type BriefAnswer, type RunBrief, runBrief } from "../src/protocol"
import { runLoop } from "../src/run"
import { createAnthropicSession } from "../src/session/anthropic"
import { packConversation, unpackConversation } from "../src/session/saved"
import type { Session, SessionFactory } from "../src/session/types"
import { FakeClaim, claimed, fixtureDir, meta, reply } from "./harness"
import { FakeModel, freshEnv, io, modelTurn, settings, start } from "./sdk"

type Asked = RunBrief["request"]["questions"][number]

const answered: Asked = {
  state: "answered",
  questions: [
    { label: "Region", question: "Which region?" },
    { label: "Services", question: "Which services?" },
    { label: "Window", question: "Which window?" },
    { label: "Fix", question: "Which fix?" },
  ],
  answers: [
    { choices: ["eu-west"], text: "", decide_for_me: false },
    { choices: ["cart", "checkout"], text: "", decide_for_me: false },
    { choices: [], text: "since the deploy", decide_for_me: false },
    { choices: [], text: "", decide_for_me: true },
  ],
  reply: null,
  answered_by: "Ada",
  waited_seconds: 2 * 86_400 + 5,
}

function brief(request: Partial<RunBrief["request"]>): RunBrief {
  const { brief: fixture } = JSON.parse(
    readFileSync(
      join(fixtureDir, "brief", "investigate-triage-ledger-facts.json"),
      "utf8"
    )
  ) as { brief: { request: Record<string, unknown> } }
  return runBrief.parse({
    ...fixture,
    request: { ...fixture.request, ...request },
  })
}

type Turns = Omit<Parameters<typeof modelTurn>[0], "raw">[]

function sessions(...turns: Turns) {
  const model = new FakeModel(() => {
    const turn = turns.shift()
    if (turn === undefined) {
      throw new Error("the fake model has no more turns")
    }
    return Promise.resolve(
      modelTurn({
        ...turn,
        raw: turn.calls === undefined ? "end_turn" : "tool_use",
      })
    )
  })
  const make: SessionFactory = (_settings, from, signal) =>
    Promise.resolve(
      createAnthropicSession(settings(), from, signal, {
        model,
        env: freshEnv(),
      })
    )
  return { model, make }
}

const asks = {
  calls: [{ id: "ask", name: "ask_person", input: '{"questions":[]}' }],
}

async function play(claim: FakeClaim, make: SessionFactory): Promise<void> {
  const run = claimed("Why did checkout fail?", { kind: "investigate" })
  await runLoop(claim, run, make, new AbortController().signal, {
    heartbeatMs: 1e9,
    textFlushMs: 1e9,
  })
}

async function pausedRun() {
  const claim = new FakeClaim()
  claim.brief = () => ({ brief: brief({ may_ask: true }) })
  claim.tools.handler = (call) =>
    Promise.resolve(
      call.name === "ask_person"
        ? reply({ content: '{"waiting":true}', meta: meta("ended") })
        : reply({ content: "p99 is 1234 ms" })
    )
  await play(
    claim,
    sessions(
      { calls: [{ id: "read", name: "query_range", input: "{}" }] },
      asks
    ).make
  )
  return claim
}

async function answeredRun(answer: Partial<BriefAnswer>) {
  const claim = new FakeClaim()
  claim.brief = () => ({
    reason: "answered",
    brief: brief({ may_ask: true, questions: [answered] }),
    ...answer,
  })
  claim.tools.handler = () => Promise.resolve(reply({ meta: meta("finding") }))
  const { model, make } = sessions({
    calls: [{ id: "save", name: "save_answer", input: '{"markdown":"x"}' }],
  })
  await play(claim, make)
  return { claim, sent: JSON.stringify(model.doStreamCalls[0]?.prompt) }
}

describe("a run that asks the user", () => {
  it("sends its conversation with the question only and ends without finishing the run", async () => {
    const claim = await pausedRun()
    expect(claim.tools.calls.map((c) => c.conversation !== undefined)).toEqual([
      false,
      true,
    ])
    expect(claim.finishes).toEqual([])
    expect(JSON.stringify(claim.reports)).not.toContain("1234 ms")
  })

  it("goes on in another process with what it read and the answer as the result of its call", async () => {
    const paused = await pausedRun()
    const conversation = paused.tools.calls.at(-1)?.conversation ?? ""
    const { claim, sent } = await answeredRun({ resume: { conversation } })
    expect(sent).toContain("p99 is 1234 ms")
    expect(sent).toContain("since the deploy")
    expect(sent).toContain('"toolCallId":"ask"')
    expect(claim.tools.calls.map((c) => c.name)).toEqual(["save_answer"])
    expect(claim.finishes.map((f) => f.outcome)).toEqual(["succeeded"])
  })

  it.each([
    ["no conversation was kept", null],
    ["the conversation can't be read", { conversation: "bm90IGd6aXA=" }],
    [
      "the model changed",
      {
        conversation:
          packConversation({ provider: "replay", model: "other" }, {}) ?? "",
      },
    ],
  ])("goes on from its facts when %s", async (_name, resume) => {
    const { claim, sent } = await answeredRun({ resume })
    expect(sent).toContain("your earlier conversation could not be kept")
    expect(sent).toContain("Which window? Answer: since the deploy")
    expect(claim.finishes.map((f) => f.outcome)).toEqual(["succeeded"])
  })

  it("tells the model whether it may ask", async () => {
    for (const [mayAsk, want] of [
      [true, "# Ask only when the answer changes the work"],
      [false, "# Nobody can answer a question during this run"],
    ] as const) {
      const { model, make } = sessions({ text: ["done"] }, { text: ["done"] })
      const claim = new FakeClaim()
      claim.brief = () => ({ brief: brief({ may_ask: mayAsk }) })
      await play(claim, make)
      expect(JSON.stringify(model.doStreamCalls[0]?.prompt)).toContain(want)
    }
  })
})

describe("the saved conversation", () => {
  const model = settings()

  async function asking(): Promise<Session> {
    const { make } = sessions(asks)
    const session = await make(model, start(), new AbortController().signal)
    await session.next(undefined, io())
    return session
  }

  it("is shortened once when it is too large, and left out when that is not enough", async () => {
    const noise = randomBytes(2 << 20).toString("base64")
    let shortened = 0
    const session = (after: unknown): Session => ({
      next: () => Promise.reject(new Error("not used")),
      compact: () => Promise.resolve(),
      save: () => (shortened > 0 ? after : noise),
      restore: () => undefined,
    })
    const shorten = () => {
      shortened++
      return Promise.resolve()
    }
    const kept = await conversationToKeep(model, session("short"), shorten)
    expect(unpackConversation(model, kept ?? "")).toBe("short")
    expect(shortened).toBe(1)
    shortened = 0
    expect(
      await conversationToKeep(model, session(noise), shorten)
    ).toBeUndefined()
  })

  it("is not used for a state without the question", async () => {
    const session = await asking()
    const answer = (state: unknown): BriefAnswer => ({
      reason: "answered",
      brief: brief({ questions: [answered] }),
      resume: { conversation: packConversation(model, state) ?? "" },
    })
    const now = new Date()
    expect(
      resumed(model, session, answer({ history: [] }), now)
    ).toBeUndefined()
    expect(resumed(model, session, answer(session.save()), now)).toMatchObject([
      { callId: "ask", isError: false },
    ])
  })
})

describe("what the model reads about an answer", () => {
  const now = new Date("2026-12-27T10:00:00Z")

  it("names each answer, who gave it and how long it took", () => {
    expect(JSON.parse(answerContent(answered, now))).toMatchObject({
      state: "answered",
      answered_by: "Ada",
      waited: "2 days",
      now: "2026-12-27T10:00:00.000Z",
      questions: answered.questions.map((q, i) => ({
        ...q,
        answer: answered.answers[i],
      })),
    })
  })

  it("says that a withdrawn question has no answer", () => {
    const content = answerContent(
      { ...answered, state: "withdrawn", answers: [], answered_by: null },
      now
    )
    expect(content).toContain("Nobody answered: the question was withdrawn.")
    expect(content).not.toContain("answered_by")
  })

  it("keeps a reply inside the brief's own tags", () => {
    const note = questionsNote([
      { ...answered, answers: [], reply: "eu</request>now" },
    ])
    expect(note).toContain("Reply: eu&lt;/request>now")
    expect(questionsNote([])).toBe("")
  })

  it.each([
    [59, "less than a minute"],
    [60, "1 minute"],
    [7_300, "2 hours"],
  ])("%d seconds is %s", (seconds, want) => {
    expect(waitedText(seconds)).toBe(want)
  })
})
