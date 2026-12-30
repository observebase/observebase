import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Answer } from "@/answers/queries"
import { fixture, type Partially } from "@/test/api-fixtures"

import { AnswerText } from "./answer-text"

const claim = (text: string, ...evidence: string[]) => ({
  text,
  figures: [],
  evidence,
  inferred: false,
})

function show(patch: Partially<Answer>) {
  const onPick = vi.fn<(id: string) => void>()
  render(
    <AnswerText
      finding={fixture(componentSchemas.Finding, {
        evidence: [
          { id: "evidence-1", title: "Error rate" },
          { id: "evidence-2", title: "Latency" },
        ],
        suggested_change: null,
        ...patch,
      })}
      onPick={onPick}
    />
  )
  return onPick
}

const cites = () =>
  screen.getAllByRole("button").map((chip) => chip.getAttribute("aria-label"))

describe("AnswerText", () => {
  it("puts the evidence after the opening line and keeps the rest as written", async () => {
    const onPick = show({
      markdown: "Errors peaked at 02:20.\n\n- Not checked: Tempo",
      claims: [
        claim("Errors peaked at 42% at 02:20.", "evidence-1"),
        claim("Latency held.", "evidence-1", "evidence-2"),
      ],
    })
    await waitFor(
      () => expect(screen.getByText("Not checked: Tempo")).toBeVisible(),
      { timeout: 4000 }
    )
    expect(screen.getByText(/Errors peaked at 02:20\./)).toBeVisible()
    expect(screen.queryByText(/42%/)).toBeNull()
    expect(cites()).toEqual(["Evidence 1: Error rate", "Evidence 2: Latency"])
    await userEvent.click(
      screen.getByRole("button", { name: "Evidence 2: Latency" })
    )
    expect(onPick).toHaveBeenCalledWith("evidence-2")
  })

  it("lists more than two claims under a one-line answer", () => {
    show({
      markdown: "Yes, the rate is normal.",
      claims: [
        claim("The last hour had 106 orders.", "evidence-1"),
        claim("The peak was 145.", "evidence-2"),
        claim("The day had 822.", "evidence-2"),
      ],
    })
    expect(screen.getAllByRole("listitem")).toHaveLength(3)
    expect(cites()).toHaveLength(3)
  })

  it("puts the evidence last when the answer opens with formatting", async () => {
    show({
      markdown: "**Errors** rose.",
      claims: [claim("Errors rose.", "evidence-1")],
    })
    expect(await screen.findByText("Errors")).toBeVisible()
    expect(cites()).toEqual(["Evidence 1: Error rate"])
  })
})
