import { screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { fakeApi, renderSignedIn } from "@/test/signed-in"

import { AgentAnswerText } from "./agent-answer-text"

describe("AgentAnswerText", () => {
  it("renders agent markdown without raw HTML or unsafe links", async () => {
    fakeApi({})
    await renderSignedIn(
      <AgentAnswerText
        markdown={
          'Use <b>bold</b> <img src="x" onerror="alert(1)"> and [run](javascript:alert(1)) or [docs](https://example.test/docs) `rate()` ![chart](https://example.test/c.png) ![](https://example.test/d.png)\n\n<script>alert(1)</script>'
        }
      />
    )

    const docs = await screen.findByRole("link", { name: "docs" })
    expect(docs).toHaveAttribute("href", "https://example.test/docs")
    expect(screen.getByText("rate()").tagName).toBe("CODE")
    expect(screen.getByRole("link", { name: "chart" })).toHaveAttribute(
      "href",
      "https://example.test/c.png"
    )
    expect(
      screen.getByRole("link", { name: "https://example.test/d.png" })
    ).toBeInTheDocument()
    expect(document.querySelector("b, img, script")).toBeNull()
    expect(
      screen.queryByRole("link", { name: "run" })?.getAttribute("href") ?? ""
    ).not.toMatch(/javascript/i)
  })
})
