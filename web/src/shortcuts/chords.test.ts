import { describe, expect, it } from "vitest"

import {
  chordWindowMs,
  dashboardShortcuts,
  feedKey,
  idleChord,
  keyLabel,
  shortcutText,
  type ChordState,
} from "./chords"

function typed(keys: readonly string[], gapMs = 100) {
  let state: ChordState = idleChord
  const actions: (string | null)[] = []
  keys.forEach((key, index) => {
    const result = feedKey(state, key, index * gapMs)
    state = result.state
    actions.push(result.action)
  })
  return actions
}

describe("feedKey", () => {
  it.each(
    dashboardShortcuts.map((shortcut) => [shortcut.keys.join(" "), shortcut])
  )("turns %s into its action", (_, shortcut) => {
    expect(typed(shortcut.keys).at(-1)).toBe(shortcut.action)
  })

  it("reads a letter in either case and ignores modifier keys", () => {
    expect(typed(["Shift", "E"])).toEqual([null, "edit"])
    expect(typed(["d", "Shift", "R"])).toEqual([null, null, "refresh"])
  })

  it("drops a chord's first key after the chord window", () => {
    expect(typed(["t", "z"], chordWindowMs + 1)).toEqual([null, null])
  })

  it("acts on a single key that follows an unfinished chord", () => {
    expect(typed(["t", "e"])).toEqual([null, "edit"])
  })

  it("ignores keys that start nothing", () => {
    expect(typed(["x", "q"])).toEqual([null, null])
  })

  it("gives every binding a unique key sequence", () => {
    const sequences = dashboardShortcuts.map((shortcut) =>
      shortcut.keys.join(" ")
    )
    expect(new Set(sequences).size).toBe(sequences.length)
  })
})

describe("shortcut labels", () => {
  it.each([
    ["Escape", "Esc"],
    ["ArrowLeft", "←"],
    ["ArrowRight", "→"],
    ["v", "v"],
  ])("labels %s as %s", (key, label) => {
    expect(keyLabel(key)).toBe(label)
  })

  it.each([
    ["shiftBack", "t ←"],
    ["close", "Esc"],
    ["refresh", "d r"],
  ] as const)("writes the keys of %s as %s", (action, text) => {
    expect(shortcutText(action)).toBe(text)
  })
})
