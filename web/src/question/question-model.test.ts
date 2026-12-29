import { describe, expect, it } from "vitest"

import { runQuestion, whichPanels, whichService } from "@/test/run-question"

import {
  answerOf,
  answerRows,
  emptyDraft,
  expiredText,
  optionsText,
  withPick,
  withText,
  withTyped,
} from "./question-model"

describe("A draft answer", () => {
  it("has no answer before anything is chosen", () => {
    expect(answerOf(whichService, emptyDraft)).toBeNull()
  })

  it("holds one choice, or the typed text, for a question that takes one", () => {
    const picked = withPick(whichService, emptyDraft, "payment")
    expect(answerOf(whichService, picked)).toEqual({ choices: ["payment"] })
    const typed = withText(whichService, picked, " the cart ")
    expect(answerOf(whichService, typed)).toEqual({ text: "the cart" })
    const back = withPick(whichService, typed, "checkout")
    expect(answerOf(whichService, back)).toEqual({ choices: ["checkout"] })
    expect(answerOf(whichService, withTyped(whichService, back, true))).toEqual(
      { text: "the cart" }
    )
  })

  it("holds several choices in the order of the options, and the text", () => {
    const both = withPick(
      whichPanels,
      withPick(whichPanels, emptyDraft, "Latency"),
      "Error rate"
    )
    expect(answerOf(whichPanels, withText(whichPanels, both, "cost"))).toEqual({
      choices: ["Error rate", "Latency"],
      text: "cost",
    })
    expect(
      answerOf(whichPanels, withPick(whichPanels, both, "Latency"))
    ).toEqual({ choices: ["Error rate"] })
  })

  it("leaves the choice to the agent alone", () => {
    const decided = {
      ...withPick(whichPanels, emptyDraft, "Latency"),
      decided: true,
    }
    expect(answerOf(whichPanels, decided)).toEqual({ decide_for_me: true })
    expect(
      answerOf(whichPanels, withText(whichPanels, decided, "cost"))
    ).toEqual({ choices: ["Latency"], text: "cost" })
  })

  it("is not an answer when the text is blank", () => {
    expect(
      answerOf(whichService, withText(whichService, emptyDraft, "  "))
    ).toBeNull()
  })
})

describe("A settled question in words", () => {
  it("lists each answer under its label", () => {
    expect(
      answerRows(
        runQuestion({
          state: "answered",
          questions: [whichService, whichPanels],
          answers: [
            { choices: [], text: "", decide_for_me: true },
            {
              choices: ["Error rate", "Latency"],
              text: "",
              decide_for_me: false,
            },
          ],
        })
      )
    ).toEqual([
      { label: "Service", answer: "Decide for me" },
      { label: "Panels", answer: "Error rate, Latency" },
    ])
  })

  it("shows the message that answered all of it", () => {
    expect(
      answerRows(runQuestion({ state: "answered", reply: "The cart first" }))
    ).toEqual([{ label: "", answer: "The cart first" }])
  })

  it("says how long it waited", () => {
    expect(expiredText(runQuestion())).toBe(
      "Ended after 7 days without an answer."
    )
    expect(
      expiredText(runQuestion({ expires_at: "2026-11-25T15:00:40Z" }))
    ).toBe("Ended without an answer.")
  })

  it("names the options for a reader", () => {
    expect(optionsText(whichService)).toBe(
      "checkout, payment, or another answer"
    )
  })
})
