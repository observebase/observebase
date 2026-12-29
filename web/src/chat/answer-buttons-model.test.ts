import { describe, expect, it } from "vitest"

import { answerButtons, type AnswerFacts } from "./answer-buttons-model"

const nothing: AnswerFacts = {
  proposalId: null,
  revises: null,
  savedDashboardId: null,
  observationId: null,
  discussedId: null,
  canSave: false,
}

function kinds(facts: Partial<AnswerFacts>) {
  return answerButtons({ ...nothing, ...facts }).map((button) => button.kind)
}

describe("the buttons under an answer", () => {
  it("shows none when there is nothing to do", () => {
    expect(kinds({})).toEqual([])
  })

  it("offers to save, then to open what was saved", () => {
    expect(kinds({ canSave: true })).toEqual(["save"])
    expect(kinds({ observationId: "o1" })).toEqual(["saved"])
  })

  it("does not link the observation the answer is discussed in", () => {
    expect(kinds({ observationId: "o1", discussedId: "o1" })).toEqual([])
    expect(kinds({ observationId: "o2", discussedId: "o1" })).toEqual(["saved"])
  })

  it("keeps the first two, changes before links", () => {
    expect(
      kinds({
        proposalId: "p1",
        revises: "d1",
        savedDashboardId: "d1",
        canSave: true,
      })
    ).toEqual(["proposal", "revise"])
    expect(kinds({ revises: "d1", canSave: true })).toEqual(["revise", "save"])
    expect(kinds({ savedDashboardId: "d1", canSave: true })).toEqual([
      "dashboard",
      "save",
    ])
  })
})
