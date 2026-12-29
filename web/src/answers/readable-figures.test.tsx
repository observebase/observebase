import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { AnswerMarkdown } from "./answer-markdown"
import { figureParts, pageParts } from "./readable-figures"

function shown(text: string): string {
  return figureParts(text)
    .map((part) => part.text)
    .join("")
}

describe("figures in an agent's answer", () => {
  it.each([
    ["averaged 0.29912428161289256/s", "averaged 0.299/s"],
    ["peaked at 1.2749575014166195/s", "peaked at 1.27/s"],
    ["1.04712041885% of requests", "1.05% of requests"],
    ["read 0.012499947916883681/s", "read 0.0125/s"],
    ["took 15000.00001 ms", "took 15000 ms"],
    ["availability was 99.9967%", "availability was 99.9967%"],
    ["a success ratio of 0.99996", "a success ratio of 0.99996"],
    ["summed to 3.0000000000000004", "summed to 3"],
    ["16.3 of 1550", "16.3 of 1550"],
    ["version 1.27.50000.3", "version 1.27.50000.3"],
    ["build v1.20261215", "build v1.20261215"],
    ["a share of 0.00000004321", "a share of 0.00000004321"],
  ])("%j reads %j", (text, want) => {
    expect(shown(text)).toBe(want)
  })

  it("keeps the exact value as a title, and code as it was written", () => {
    render(
      <AnswerMarkdown
        agent
        markdown={"- **flagd**: 0.29912428161289256/s, from `x > 0.12345678`"}
      />
    )
    expect(screen.getByTitle("0.29912428161289256")).toHaveTextContent("0.299")
    expect(screen.getByText("x > 0.12345678")).toBeInTheDocument()
  })

  it("leaves a user's own figures alone", () => {
    render(<AnswerMarkdown agent={false} markdown="0.29912428161289256" />)
    expect(screen.getByText("0.29912428161289256")).toBeInTheDocument()
  })
})

describe("pageParts", () => {
  const id = "271be47c-0d7f-43a8-abeb-c8655a103eef"

  it("links a bare or titled observation", () => {
    expect(pageParts(`Per /o/${id} (Checkout).`)).toEqual([
      { text: "Per " },
      { text: "observation", href: `/o/${id}` },
      { text: " (Checkout)." },
    ])
    expect(pageParts(`[Checkout](/o/${id})`)).toEqual([
      { text: "Checkout", href: `/o/${id}` },
    ])
  })

  it("leaves other addresses alone", () => {
    const text = `https://example.com/o/${id} and /o/none`
    expect(pageParts(text)).toEqual([{ text }])
  })
})
