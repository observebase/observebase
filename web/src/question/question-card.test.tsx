import { useEffect, useState } from "react"
import { act, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { leaveSession } from "@/lib/auth"
import { fixture, type Partially } from "@/test/api-fixtures"
import { runQuestion, whichPanels, whichService } from "@/test/run-question"
import { editor, fakeApi, problem, renderSignedIn } from "@/test/signed-in"
import type { ObservebaseRequest } from "@/observebase/queries"

import { QuestionSlot } from "./question-slot"
import type { RunQuestion } from "./question-model"

afterEach(leaveSession)

function run(
  question: RunQuestion,
  patch: Partially<ObservebaseRequest> = {}
): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    state: "input_required",
    status: "running",
    requested_by: { kind: "user", id: editor.id, name: editor.name },
    steps: [],
    allowed_actions: [],
    ...patch,
    question,
  })
}

const settled = { settled_at: new Date().toISOString() }

function serve(
  question: RunQuestion,
  patch: Partially<ObservebaseRequest> = {},
  routes: Record<string, unknown> = {}
) {
  return fakeApi({
    "GET /runs/r1": { request: run(question, patch) },
    "POST /runs/r1/question/answer": ({ body }: { body: unknown }) => ({
      request: run(
        {
          ...question,
          ...settled,
          state: "answered",
          answers: (body as { answers: RunQuestion["answers"] }).answers,
          answered_by: { id: editor.id, name: editor.name },
        },
        { state: "running" }
      ),
    }),
    ...routes,
  })
}

function show(question: RunQuestion, thread?: string) {
  return renderSignedIn(
    <QuestionSlot question={question} agent="Observer" thread={thread} />
  )
}

function answers(api: ReturnType<typeof fakeApi>) {
  return api.sent("POST", "/runs/r1/question/answer").map((sent) => sent.body)
}

describe("One question with one choice", () => {
  it("is a named group that says who asks and that it waits on you", async () => {
    const question = runQuestion()
    serve(question)
    await show(question)
    const card = await screen.findByRole("group", { name: /^Observer asks/ })
    expect(card).toHaveTextContent("Waiting on you")
    expect(card).toHaveTextContent("Which one should I look into first?")
    expect(
      within(card).getByRole("button", { name: /^checkout/ })
    ).toHaveTextContent("Slow since 13:40")
    expect(
      within(card).getByRole("button", { name: /^checkout/ })
    ).toHaveTextContent("Recommended")
  })

  it("answers on a click and shrinks to the question and the choice", async () => {
    const question = runQuestion()
    const api = serve(question)
    const { user } = await show(question)
    await user.click(await screen.findByRole("button", { name: "payment" }))
    const card = await screen.findByRole("group", {
      name: /^Observer asks Answered \d\d:\d\d$/,
    })
    expect(answers(api)).toEqual([{ answers: [{ choices: ["payment"] }] }])
    expect(card).toHaveTextContent("Which one should I look into first?")
    expect(card).toHaveTextContent("payment")
    expect(within(card).queryByRole("button")).toBeNull()
    expect(card).toHaveFocus()
    expect(screen.getByRole("status")).toHaveTextContent("Answered")
  })

  it("sends a typed answer with Enter", async () => {
    const question = runQuestion()
    const api = serve(question)
    const { user } = await show(question)
    const field = await screen.findByRole("textbox", {
      name: "Type another answer",
    })
    expect(screen.queryByRole("button", { name: "Send answer" })).toBeNull()
    await user.type(field, "the cart")
    expect(screen.getByRole("button", { name: "Send answer" })).toBeVisible()
    await user.type(field, "{Enter}")
    await waitFor(() =>
      expect(answers(api)).toEqual([{ answers: [{ text: "the cart" }] }])
    )
  })

  it("lets the agent decide", async () => {
    const question = runQuestion()
    const api = serve(question)
    const { user } = await show(question)
    await user.click(
      await screen.findByRole("button", { name: "Decide for me" })
    )
    await waitFor(() =>
      expect(answers(api)).toEqual([{ answers: [{ decide_for_me: true }] }])
    )
  })

  it("keeps the typed answer when it cannot be sent", async () => {
    const question = runQuestion()
    serve(
      question,
      {},
      {
        "POST /runs/r1/question/answer": problem(500, "internal", "broken"),
      }
    )
    const { user } = await show(question)
    const field = await screen.findByRole("textbox", {
      name: "Type another answer",
    })
    await user.type(field, "the cart{Enter}")
    expect(await screen.findByRole("alert")).toBeVisible()
    expect(field).toHaveValue("the cart")
    expect(field).toHaveFocus()
  })

  it("says that the question is closed when someone was faster", async () => {
    const question = runQuestion()
    serve(
      question,
      {},
      {
        "POST /runs/r1/question/answer": problem(
          409,
          "question_settled",
          "settled"
        ),
      }
    )
    const { user } = await show(question)
    await user.click(await screen.findByRole("button", { name: "payment" }))
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "This question is no longer open."
    )
  })

  it("shows the text of the model as text", async () => {
    const question = runQuestion({
      questions: [
        {
          ...whichService,
          question: "<img src=x> ![a](https://evil.test/a.png) [Go](/x)",
        },
      ],
    })
    serve(question)
    const { container } = await show(question)
    await screen.findByRole("group", { name: /^Observer asks/ })
    expect(container).toHaveTextContent("<img src=x>")
    expect(container.querySelector("img, a")).toBeNull()
  })
})

describe("One question with several choices", () => {
  it("sends the choices and the typed answer together", async () => {
    const question = runQuestion({ questions: [whichPanels] })
    const api = serve(question)
    const { user } = await show(question)
    expect(await screen.findByText("Choose one or more.")).toBeVisible()
    await user.click(screen.getByRole("checkbox", { name: "Latency" }))
    await user.type(
      screen.getByRole("textbox", { name: "Type another answer" }),
      "cost"
    )
    await user.click(screen.getByRole("button", { name: "Send answer" }))
    await waitFor(() =>
      expect(answers(api)).toEqual([
        { answers: [{ choices: ["Latency"], text: "cost" }] },
      ])
    )
  })
})

describe("Several questions", () => {
  const question = runQuestion({ questions: [whichService, whichPanels] })

  it("moves through them as tabs and sends one answer for each", async () => {
    const api = serve(question)
    const { user } = await show(question)
    const first = await screen.findByRole("tab", { name: "Service" })
    expect(first).toHaveAttribute("aria-selected", "true")
    expect(screen.queryByRole("button", { name: "Back" })).toBeNull()
    await user.click(screen.getByRole("radio", { name: /^payment/ }))
    expect(answers(api)).toEqual([])
    expect(screen.getByRole("tab", { name: "Service, answered" })).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Next" }))
    expect(screen.getByText("What should the dashboard show?")).toHaveFocus()
    await user.click(screen.getByRole("checkbox", { name: "Error rate" }))
    await user.click(screen.getByRole("button", { name: "Send answers" }))
    await waitFor(() =>
      expect(answers(api)).toEqual([
        { answers: [{ choices: ["payment"] }, { choices: ["Error rate"] }] },
      ])
    )
    const card = screen.getByRole("group", { name: /^Observer asks/ })
    await waitFor(() => expect(card).toHaveTextContent("Panels"))
    expect(card).toHaveTextContent("Error rate")
  })

  it("goes back to the question that has no answer", async () => {
    const api = serve(question)
    const { user } = await show(question)
    await user.click(await screen.findByRole("tab", { name: "Panels" }))
    await user.click(screen.getByRole("button", { name: "Decide for me" }))
    expect(
      screen.getByRole("button", { name: "Decide for me" })
    ).toHaveAttribute("aria-pressed", "true")
    await user.click(screen.getByRole("button", { name: "Send answers" }))
    expect(screen.getByRole("tab", { name: "Service" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Answer this question too, or let the agent decide."
    )
    expect(answers(api)).toEqual([])
  })
})

describe("A question that takes no answer from here", () => {
  it("names who it waits on for everyone else", async () => {
    const question = runQuestion({ can_answer: false })
    serve(question, {
      requested_by: { kind: "user", id: "u9", name: "Priya Shah" },
    })
    await show(question)
    const card = await screen.findByRole("group", {
      name: /^Observer asks Priya Shah/,
    })
    expect(card).toHaveTextContent("Waiting on Priya Shah")
    expect(card).not.toHaveTextContent("Waiting on you")
    expect(card).toHaveTextContent("checkout, payment, or another answer")
    expect(within(card).queryByRole("button")).toBeNull()
  })

  it("waits for an answer when the run cannot be read", async () => {
    const question = runQuestion({ can_answer: false })
    serve(
      question,
      {},
      {
        "GET /runs/r1": problem(404, "not_found", "not found"),
      }
    )
    await show(question)
    expect(await screen.findByText("Waiting for an answer")).toBeVisible()
  })

  it("names who answered when it was not you", async () => {
    const question = runQuestion({
      ...settled,
      state: "answered",
      reply: "The cart first",
      answered_by: { id: "u9", name: "Priya Shah" },
      can_answer: false,
    })
    serve(question)
    await show(question)
    expect(
      await screen.findByText(/^Answered by Priya Shah \d\d:\d\d$/)
    ).toBeVisible()
    expect(screen.getByText("The cart first")).toBeVisible()
  })

  it("says that it ended and runs the work again", async () => {
    const question = runQuestion({
      ...settled,
      state: "expired",
      can_answer: false,
    })
    const api = serve(
      question,
      { state: "failed", status: "failed", allowed_actions: ["retry"] },
      { "POST /runs/r1/retry": { request: run(question, { id: "r2" }) } }
    )
    const { user } = await show(question)
    expect(
      await screen.findByText("Ended after 7 days without an answer.")
    ).toBeVisible()
    await user.click(await screen.findByRole("button", { name: "Run again" }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/retry")).toHaveLength(1)
    )
  })

  it("says that the run was stopped", async () => {
    const question = runQuestion({ state: "withdrawn", can_answer: false })
    serve(question, { state: "canceled" })
    await show(question)
    expect(
      await screen.findByText(
        "Closed without an answer: the run was stopped or told to finish."
      )
    ).toBeVisible()
    expect(screen.queryByRole("button")).toBeNull()
  })
})

function Closable({ question }: { question: RunQuestion }) {
  const [open, setOpen] = useState(true)
  return (
    <>
      <button type="button" onClick={() => setOpen(!open)}>
        Panel
      </button>
      {open ? <QuestionSlot question={question} agent="Observer" /> : null}
    </>
  )
}

describe("An answer that is not sent yet", () => {
  const typed = { name: "Type another answer" }

  async function reopen(user: Awaited<ReturnType<typeof show>>["user"]) {
    const panel = screen.getByRole("button", { name: "Panel" })
    await user.click(panel)
    expect(screen.queryByRole("group")).toBeNull()
    await user.click(panel)
  }

  it("is still there when the card comes back", async () => {
    const question = runQuestion({ questions: [whichPanels] })
    serve(question)
    const { user } = await renderSignedIn(<Closable question={question} />)
    await user.click(await screen.findByRole("checkbox", { name: "Latency" }))
    await user.type(screen.getByRole("textbox", typed), "cost")
    await reopen(user)
    expect(await screen.findByRole("textbox", typed)).toHaveValue("cost")
    expect(screen.getByRole("checkbox", { name: "Latency" })).toBeChecked()
    expect(sessionStorage).toHaveLength(0)
    expect(localStorage).toHaveLength(0)
  })

  it("stays with its own question", async () => {
    const question = runQuestion()
    serve(question)
    const { user, unmount } = await show(question)
    await user.type(await screen.findByRole("textbox", typed), "the cart")
    unmount()
    await show(runQuestion({ id: "q2" }))
    expect(await screen.findByRole("textbox", typed)).toHaveValue("")
  })

  it("is not shown to another person", async () => {
    const question = runQuestion()
    serve(question)
    const { user, unmount } = await show(question)
    await user.type(await screen.findByRole("textbox", typed), "the cart")
    unmount()
    await renderSignedIn(
      <QuestionSlot question={question} agent="Observer" />,
      {
        principal: { ...editor, id: "u2" },
      }
    )
    expect(await screen.findByRole("textbox", typed)).toHaveValue("")
  })

  it("is gone after the person signs out", async () => {
    const question = runQuestion()
    serve(question)
    const { user, unmount } = await show(question)
    await user.type(await screen.findByRole("textbox", typed), "the cart")
    unmount()
    leaveSession()
    await show(question)
    expect(await screen.findByRole("textbox", typed)).toHaveValue("")
  })

  it.each(["answered", "withdrawn", "expired"] as const)(
    "is forgotten once the question is %s",
    async (state) => {
      const question = runQuestion()
      serve(question)
      const { user, unmount } = await show(question)
      await user.type(await screen.findByRole("textbox", typed), "the cart")
      unmount()
      const ended = await show(runQuestion({ ...settled, state }))
      await screen.findByRole("group", { name: /^Observer asks/ })
      ended.unmount()
      await show(question)
      expect(await screen.findByRole("textbox", typed)).toHaveValue("")
    }
  )
})

const changed = "question-changed"

function Changing({ first, next }: { first: RunQuestion; next: RunQuestion }) {
  const [question, setQuestion] = useState(first)
  useEffect(() => {
    const change = () => setQuestion(next)
    window.addEventListener(changed, change)
    return () => window.removeEventListener(changed, change)
  }, [next])
  return <QuestionSlot question={question} agent="Observer" />
}

function change() {
  act(() => {
    window.dispatchEvent(new Event(changed))
  })
}

describe("A question that changes under the person", () => {
  it.each([
    ["answered", { answers: [{ choices: ["payment"] }] }, "Answered"],
    ["withdrawn", {}, "Closed without an answer"],
    ["expired", {}, "Ended after 7 days"],
  ] as const)(
    "keeps the focus on the card and says it was %s",
    async (state, patch, words) => {
      const question = runQuestion()
      serve(question)
      const { user } = await renderSignedIn(
        <Changing
          first={question}
          next={runQuestion({
            ...settled,
            state,
            answers: "answers" in patch ? [{ choices: ["payment"] }] : [],
          })}
        />
      )
      await user.click(
        await screen.findByRole("textbox", { name: "Type another answer" })
      )
      change()
      expect(
        screen.getByRole("group", { name: /^Observer asks/ })
      ).toHaveFocus()
      expect(screen.getByRole("status")).toHaveTextContent(words)
    }
  )

  it("leaves the focus alone when it is elsewhere", async () => {
    const question = runQuestion()
    serve(question)
    await renderSignedIn(
      <Changing
        first={question}
        next={runQuestion({ ...settled, state: "withdrawn" })}
      />
    )
    await screen.findByRole("textbox", { name: "Type another answer" })
    change()
    expect(document.body).toHaveFocus()
  })
})

describe("The card of a thread in the main chat", () => {
  it("carries the title of the thread", async () => {
    const question = runQuestion()
    serve(question)
    await show(question, "Card gateway dashboard")
    expect(
      await screen.findByRole("group", { name: /^Card gateway dashboard/ })
    ).toHaveTextContent("Waiting on you")
  })
})
