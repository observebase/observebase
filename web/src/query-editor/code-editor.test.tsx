import { createRef } from "react"
import { act, render, screen, waitFor } from "@testing-library/react"
import { currentCompletions, startCompletion } from "@codemirror/autocomplete"
import { EditorView } from "@codemirror/view"
import { describe, expect, it, vi } from "vitest"

import { fakeServer, json, problem } from "@/test/fake-server"

import { byteRangeToIndices } from "./byte-offsets"
import { CodeEditor, type CodeEditorHandle } from "./code-editor"
import { insertPlan } from "./edit-plan"
import { lineAndColumn } from "./line-column"
import { lintQuery, type LintResult } from "./server-lint"

describe("byteRangeToIndices", () => {
  it.each([
    ["abc", 0, 0, { from: 0, to: 3 }],
    ["abc", 1, 2, { from: 1, to: 2 }],
    ["é=x", 2, 3, { from: 1, to: 2 }],
    ["€x", 3, 4, { from: 1, to: 2 }],
    ["😀x", 4, 5, { from: 2, to: 3 }],
    ["abc", 5, 9, { from: 3, to: 3 }],
    ["abc", 2, 1, { from: 3, to: 3 }],
  ])("maps bytes %#", (text, start, end, indices) => {
    expect(byteRangeToIndices(text, start, end)).toEqual(indices)
  })
})

describe("lineAndColumn", () => {
  it.each([
    ["ab\ncd", 0, { line: 1, column: 1 }],
    ["ab\ncd", 4, { line: 2, column: 2 }],
    ["ab", 99, { line: 1, column: 3 }],
    ["ab", -4, { line: 1, column: 1 }],
    ["😀a", 2, { line: 1, column: 2 }],
  ])("finds %j at %i", (text, offset, place) => {
    expect(lineAndColumn(text, offset)).toEqual(place)
  })
})

function viewOf(label: string) {
  const view = EditorView.findFromDOM(
    screen.getByRole("textbox", { name: label })
  )
  if (view === null) throw new Error("no editor")
  return view
}

function editor(props: Partial<Parameters<typeof CodeEditor>[0]> = {}) {
  const onChange = vi.fn()
  const handle = createRef<CodeEditorHandle>()
  const all = {
    value: "SELECT 1",
    onChange,
    datasource: { type: "clickhouse" },
    readOnly: false,
    ariaLabel: "Query A",
    editorRef: handle,
    ...props,
  }
  const result = render(<CodeEditor {...all} />)
  return {
    onChange,
    handle,
    rerender: (next: Partial<typeof all>) =>
      result.rerender(<CodeEditor {...all} {...next} />),
  }
}

describe("CodeEditor", () => {
  it("reports edits and follows a new value", () => {
    const { onChange, rerender } = editor()
    const view = viewOf("Query A")
    act(() => view.dispatch({ changes: { from: 8, insert: " + 1" } }))
    expect(onChange).toHaveBeenLastCalledWith("SELECT 1 + 1")
    rerender({ value: "SELECT 2" })
    expect(viewOf("Query A").state.doc.toString()).toBe("SELECT 2")
  })

  it("becomes read only and takes a new label", () => {
    const { rerender } = editor()
    rerender({ readOnly: true, ariaLabel: "Query B" })
    expect(viewOf("Query B").state.readOnly).toBe(true)
  })

  it("inserts at the cursor and moves the cursor", () => {
    const { handle, onChange } = editor()
    act(() => handle.current?.focusAt(6))
    act(() => handle.current?.editAtCursor(insertPlan(" 42,")))
    expect(onChange).toHaveBeenLastCalledWith("SELECT 42, 1")
    expect(viewOf("Query A").state.selection.main.anchor).toBe(10)
    act(() => handle.current?.closeCompletions())
  })

  it("submits on a plain Enter only", () => {
    const onSubmit = vi.fn()
    editor({ onSubmit })
    const content = screen.getByRole("textbox", { name: "Query A" })
    content.dispatchEvent(
      new KeyboardEvent("keydown", {
        key: "Enter",
        shiftKey: true,
        bubbles: true,
      })
    )
    expect(onSubmit).not.toHaveBeenCalled()
    content.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Enter", bubbles: true })
    )
    expect(onSubmit).toHaveBeenCalledOnce()
  })

  it("completes the names it is given", () => {
    const { rerender } = editor({ value: "", completionNames: ["service"] })
    rerender({ completionNames: ["service", "status"] })
    const view = viewOf("Query A")
    act(() => {
      view.focus()
      startCompletion(view)
    })
    return waitFor(() =>
      expect(currentCompletions(view.state).map((c) => c.label)).toEqual(
        expect.arrayContaining(["service", "status"])
      )
    )
  })

  it("switches a search query to JSON when it starts with a brace", async () => {
    editor({ datasource: { type: "elasticsearch" }, value: "status:500" })
    const view = viewOf("Query A")
    act(() =>
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: '{"a":1}' },
      })
    )
    await act(() => Promise.resolve())
    expect(view.state.doc.toString()).toBe('{"a":1}')
  })

  it("shows the server's lint under the line that has it", async () => {
    fakeServer({
      "POST /datasources/{uid}/lint": {
        diagnostics: [
          { severity: "error", message: "unknown column", start: 7, end: 8 },
        ],
      },
    })
    const onLint = vi.fn<(result: LintResult) => void>()
    editor({ datasource: { type: "clickhouse", uid: "ch" }, onLint })
    await waitFor(() =>
      expect(onLint).toHaveBeenCalledWith({
        status: "ok",
        query: "SELECT 1",
        items: [{ severity: "error", message: "unknown column", from: 7 }],
      })
    )
    await waitFor(() =>
      expect(document.querySelector(".cm-lint-line")).toHaveTextContent(
        "Unknown column."
      )
    )
  })

  it.each([
    [problem(413, "query_too_long"), "This query is too long to lint."],
    [problem(500, "internal"), "Lint is unavailable right now."],
  ])("says why lint is unavailable %#", async (answer, message) => {
    fakeServer({ "POST /datasources/{uid}/lint": answer })
    const onLint = vi.fn<(result: LintResult) => void>()
    editor({ datasource: { type: "clickhouse", uid: "ch" }, onLint })
    await waitFor(() =>
      expect(onLint).toHaveBeenCalledWith({
        status: "unavailable",
        query: "SELECT 1",
        message,
      })
    )
  })

  it("lints an empty query as clean without asking the server", async () => {
    const server = fakeServer({})
    const onLint = vi.fn<(result: LintResult) => void>()
    editor({
      value: " ",
      datasource: { type: "clickhouse", uid: "ch" },
      onLint,
    })
    await waitFor(() =>
      expect(onLint).toHaveBeenCalledWith({
        status: "ok",
        query: " ",
        items: [],
      })
    )
    expect(server.sent).toEqual([])
  })
})

describe("lintQuery", () => {
  it("maps the server's byte offsets to text indices", async () => {
    fakeServer({
      "POST /datasources/{uid}/lint": json({
        diagnostics: [
          { severity: "warning", message: "slow", start: 2, end: 3 },
        ],
      }),
    })
    expect(await lintQuery("ch", "é x")).toEqual({
      status: "ok",
      query: "é x",
      items: [{ severity: "warning", message: "slow", from: 1 }],
    })
  })
})
