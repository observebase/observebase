import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import {
  customAgentMark,
  keyAgentMark,
  observebaseAgentMark,
} from "@/lib/author"

import { SaidBy } from "./said-by"

describe("SaidBy", () => {
  it.each([
    ["Observer", observebaseAgentMark],
    ["Checkout watcher", customAgentMark("Checkout watcher")],
  ])("leaves %s unnamed in a private chat", (name, mark) => {
    render(
      <SaidBy speaker={{ mark, name }} group={false}>
        Errors rose
      </SaidBy>
    )
    expect(screen.getByText("Errors rose")).toBeVisible()
    expect(screen.queryByText(name)).toBeNull()
  })

  it("names an agent in a shared discussion", () => {
    render(
      <SaidBy speaker={{ mark: observebaseAgentMark, name: "Observer" }} group>
        Errors rose
      </SaidBy>
    )
    expect(screen.getByText("Observer")).toBeVisible()
  })

  it("names an outside agent in a private chat", () => {
    render(
      <SaidBy
        speaker={{ mark: keyAgentMark("CI bot"), name: "CI bot" }}
        group={false}
      >
        Errors rose
      </SaidBy>
    )
    expect(screen.getByText("CI bot")).toBeVisible()
  })
})
