import { EditorState, type StateCommand } from "@codemirror/state"
import { describe, expect, it } from "vitest"

import {
  indentItem,
  leaveCode,
  linkOver,
  newline,
  outdentItem,
  toggleMark,
} from "./edit-commands"
import { markdownMarks } from "./markdown-marks"

function stateOf(marked: string): EditorState {
  const anchor = marked.indexOf("|")
  const rest = marked.slice(0, anchor) + marked.slice(anchor + 1)
  const second = rest.indexOf("|")
  return EditorState.create({
    doc: rest.replace("|", ""),
    selection: { anchor, head: second < 0 ? anchor : second },
  })
}

function marked(state: EditorState): string {
  const { from, to } = state.selection.main
  const text = state.doc.toString()
  return from === to
    ? `${text.slice(0, from)}|${text.slice(from)}`
    : `${text.slice(0, from)}|${text.slice(from, to)}|${text.slice(to)}`
}

function run(command: StateCommand, before: string): string | false {
  let state = stateOf(before)
  const done = command({
    state,
    dispatch: (transaction) => {
      state = transaction.state
    },
  })
  return done ? marked(state) : false
}

const enter = newline((state) => markdownMarks(state.doc.toString()).codes)

describe("a new line", () => {
  it.each([
    ["plain|", "plain\n|"],
    ["- one|", "- one\n- |"],
    ["  3) one| two", "  3) one\n  4) | two"],
    ["- [x] done|", "- [x] done\n- [ ] |"],
    ["> said|", "> said\n> |"],
    ["- one\n- |", "- one\n\n|"],
    ["|- one", "\n|- one"],
    ["```sql|", "```sql\n|\n```"],
    ["```\na|\n```", "```\na\n|\n```"],
    ["```\n  - a|\n```", "```\n  - a\n  |\n```"],
    ["```\na\n\n|\n```", "```\na\n```\n|"],
    ["```\na\n```|", "```\na\n```\n|"],
  ])("turns %j into %j", (before, after) => {
    expect(run(enter, before)).toBe(after)
  })
})

describe("a code block inside a list or a quote", () => {
  it.each([
    ["- a\n  ```js|", "- a\n  ```js\n  |\n  ```"],
    ["> ```js|", "> ```js\n> |\n> ```"],
    ["> ```\n> a|\n> ```", "> ```\n> a\n> |\n> ```"],
    ["- ```\n    a|\n  ```", "- ```\n    a\n    |\n  ```"],
  ])("keeps %j inside", (before, after) => {
    expect(run(enter, before)).toBe(after)
  })
})

it("changes nothing while the box is read only", () => {
  const state = EditorState.create({
    doc: "hello",
    extensions: EditorState.readOnly.of(true),
  })
  let changed = false
  for (const command of [enter, toggleMark("**")]) {
    command({ state, dispatch: () => (changed = true) })
  }
  expect(changed).toBe(false)
})

describe("the down arrow", () => {
  const down = leaveCode((state) => markdownMarks(state.doc.toString()).codes)

  it("leaves a code block that ends the message", () => {
    expect(run(down, "```\na\nb|\n```")).toBe("```\na\nb\n```\n|")
  })

  it("moves as usual anywhere else", () => {
    expect(run(down, "```\na|\nb\n```")).toBe(false)
    expect(run(down, "```\na|\n```\nafter")).toBe(false)
    expect(run(down, "plain|")).toBe(false)
  })
})

describe("list depth", () => {
  it("puts an item under the one above it, and back", () => {
    expect(run(indentItem, "1. one\n2. two|")).toBe("1. one\n   2. two|")
    expect(run(outdentItem, "- one\n  - two|")).toBe("- one\n- two|")
  })

  it("leaves Tab to the page outside a list and on its first item", () => {
    expect(run(indentItem, "plain|")).toBe(false)
    expect(run(indentItem, "- one|")).toBe(false)
    expect(run(indentItem, "- one\n  - two|")).toBe(false)
    expect(run(outdentItem, "- one|")).toBe(false)
  })
})

describe("formatting keys", () => {
  it.each([
    ["**", "a |bold | b", "a **|bold|**  b"],
    ["**", "a **|bold|** b", "a |bold| b"],
    ["*", "**|bold|**", "***|bold|***"],
    ["*", "a |", "a *|*"],
    ["`", "a `b|`", "a `b`|"],
  ] as const)("%s turns %j into %j", (mark, before, after) => {
    expect(run(toggleMark(mark), before)).toBe(after)
  })
})

describe("a pasted address", () => {
  const paste = (before: string, text: string) =>
    run(
      (target) =>
        linkOver(
          target,
          text,
          markdownMarks(target.state.doc.toString()).codes
        ),
      before
    )

  it("links the selected words", () => {
    expect(paste("see |the run| now", "https://x.dev/r")).toBe(
      "see [the run](https://x.dev/r)| now"
    )
  })

  it("is pasted as it is without a selection, or when it is not an address", () => {
    expect(paste("see |", "https://x.dev/r")).toBe(false)
    expect(paste("|see|", "javascript:alert(1)")).toBe(false)
  })

  it("replaces words selected in code", () => {
    expect(paste("```sh\ncurl |HOST|\n```", "https://x.dev")).toBe(false)
    expect(paste("run `curl |HOST|`", "https://x.dev")).toBe(false)
  })
})
