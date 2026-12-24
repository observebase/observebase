import { afterEach, describe, expect, it } from "vitest"

import { pageHasFocus, rowStep } from "./row-keys"

afterEach(() => document.body.replaceChildren())

describe("rowStep", () => {
  it.each([
    [{ key: "j" }, 1],
    [{ key: "k" }, -1],
    [{ key: "J" }, 0],
    [{ key: "Enter" }, 0],
    [{ key: "k", metaKey: true }, 0],
    [{ key: "j", ctrlKey: true }, 0],
    [{ key: "j", altKey: true }, 0],
  ])("reads %o as %i", (init, step) => {
    expect(rowStep(new KeyboardEvent("keydown", init))).toBe(step)
  })
})

describe("pageHasFocus", () => {
  it("holds for the page and the heading a navigation focuses, not a control", () => {
    const main = document.createElement("main")
    const inside = document.createElement("h1")
    const button = document.createElement("button")
    main.append(inside, button)
    const out = document.createElement("h1")
    document.body.append(out, main)
    expect(pageHasFocus(document.body)).toBe(true)
    expect(pageHasFocus(main)).toBe(true)
    expect(pageHasFocus(inside)).toBe(true)
    expect(pageHasFocus(out)).toBe(false)
    expect(pageHasFocus(button)).toBe(false)
    expect(pageHasFocus(null)).toBe(false)
  })
})
