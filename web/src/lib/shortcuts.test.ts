import { describe, expect, it } from "vitest"

import {
  isEditableTarget,
  isModChord,
  isModEnter,
  modChordLabel,
  sendsOnEnter,
} from "./shortcuts"

const chord = {
  key: "k",
  metaKey: false,
  ctrlKey: false,
  altKey: false,
  shiftKey: false,
}

describe("isEditableTarget", () => {
  it.each([
    ["input", true],
    ["textarea", true],
    ["select", true],
    ["button", false],
  ])("treats a %s as editable: %s", (tag, editable) => {
    expect(isEditableTarget(document.createElement(tag))).toBe(editable)
  })

  it("treats content-editable elements as editable and nothing else", () => {
    expect(
      isEditableTarget({
        tagName: "DIV",
        isContentEditable: true,
      } as unknown as EventTarget)
    ).toBe(true)
    expect(isEditableTarget(null)).toBe(false)
    expect(isEditableTarget(window)).toBe(false)
  })
})

describe("isModChord", () => {
  it.each([
    [{ ...chord, metaKey: true }, true],
    [{ ...chord, ctrlKey: true, key: "K" }, true],
    [{ ...chord, ctrlKey: true, shiftKey: true }, false],
    [{ ...chord, metaKey: true, altKey: true }, false],
    [chord, false],
    [{ ...chord, metaKey: true, key: "j" }, false],
  ])("isModChord(%j, k) is %s", (event, expected) => {
    expect(isModChord(event, "k")).toBe(expected)
  })
})

describe("isModEnter", () => {
  it.each([
    [{ key: "Enter", metaKey: true, ctrlKey: false }, true],
    [{ key: "Enter", metaKey: false, ctrlKey: true }, true],
    [{ key: "Enter", metaKey: false, ctrlKey: false }, false],
    [{ key: "a", metaKey: true, ctrlKey: false }, false],
  ])("isModEnter(%j) is %s", (event, expected) => {
    expect(isModEnter(event)).toBe(expected)
  })
})

describe("sendsOnEnter", () => {
  const enter = {
    key: "Enter",
    shiftKey: false,
    nativeEvent: { isComposing: false },
  }

  it.each([
    [enter, false, true],
    [enter, true, false],
    [{ ...enter, shiftKey: true }, false, false],
    [{ ...enter, nativeEvent: { isComposing: true } }, false, false],
    [{ ...enter, key: "a" }, false, false],
  ])("sendsOnEnter(%j, coarse %s) is %s", (event, coarse, expected) => {
    expect(sendsOnEnter(event, coarse)).toBe(expected)
  })
})

describe("modChordLabel", () => {
  it.each([
    ["Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0)", "⌘K"],
    ["Mozilla/5.0 (iPhone; CPU iPhone OS 17_0)", "⌘K"],
    ["Mozilla/5.0 (X11; Linux x86_64)", "Ctrl K"],
  ])("labels the chord on %s as %s", (agent, label) => {
    expect(modChordLabel(agent, "k")).toBe(label)
  })
})
